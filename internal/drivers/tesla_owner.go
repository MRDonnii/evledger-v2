package drivers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
)

const (
	teslaOwnerBaseURL  = "https://owner-api.teslamotors.com"
	teslaAuthTokenURL  = "https://auth.tesla.com/oauth2/v3/token"
	teslaOwnerClientID = "ownerapi"
	teslaFleetEUURL    = "https://fleet-api.prd.eu.vn.cloud.tesla.com"
)

// VehiclePollResult er resultatet af ét gratis, søvn-sikkert bil-poll.
type VehiclePollResult struct {
	Online    bool
	Awake     bool
	Soc       *float64
	RangeKm   *float64
	Plugged   *bool
	Charging  *bool
	Telemetry domain.VehicleTelemetry
	ReadAt    time.Time
	Error     string
}

// TeslaOwnerClient læser live-status via det gratis Tesla Owner API (vækker aldrig sovende biler!)
// og sender evt. bilkommandoer via Tesla Fleet API, hvis fleet-tokens findes i secrets.json.
type TeslaOwnerClient struct {
	vehicleID string
	secrets   *SecretsStore
	client    *http.Client

	mu               sync.Mutex
	cfg              map[string]any
	cached           *VehiclePollResult
	lastPoll         time.Time
	fastPollUntil    time.Time
	settleFastUntil  time.Time
	settleUntil      time.Time
	lastUnsettledSig string
	backoffUntil     time.Time
	failCount        int
	lastError        string

	lastGeoLat  float64
	lastGeoLon  float64
	lastGeoName string
	lastGeoAt   time.Time
}

func NewTeslaOwnerClient(vehicleID string, cfg map[string]any, secrets *SecretsStore) *TeslaOwnerClient {
	cp := make(map[string]any, len(cfg))
	for k, v := range cfg {
		cp[k] = v
	}
	return &TeslaOwnerClient{
		vehicleID: vehicleID,
		cfg:       cp,
		secrets:   secrets,
		client:    SharedHTTPClient,
	}
}

func (t *TeslaOwnerClient) Configured() bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return cfgString(t.cfg, "accessToken", "access_token", "refreshToken", "refresh_token") != ""
}

func (t *TeslaOwnerClient) SupportsCommands() bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return cfgString(t.cfg, "fleetAccessToken", "fleetRefreshToken") != ""
}

func (t *TeslaOwnerClient) PollFast(d time.Duration) {
	t.mu.Lock()
	until := time.Now().Add(d)
	if until.After(t.fastPollUntil) {
		t.fastPollUntil = until
	}
	t.lastPoll = time.Time{}
	t.mu.Unlock()
}

const (
	parkedPollTTL    = 5 * time.Minute  // Parkeret eller sovende bil: hold igen, så den kan falde i søvn
	settlePollTTL    = 15 * time.Second // 0–3 min efter parkering/ulåsning/åben dør: fang lukning & walk-away lock hurtigt
	settleSlowTTL    = 45 * time.Second // 3–15 min hvis bilen stadig er vågen og ulåst/åben: fang låsning før bilen sover
	settleFastWindow = 3 * time.Minute  // Varighed af 15s-trinnet uden ny ændring
	settleWindow     = 15 * time.Minute // Maks. samlet varighed uden ny ændring, så bilen altid får lov at sove
	drivingPollTTL   = 5 * time.Second  // Bilen kører: live GPS, fart og retning
	pollSlack        = 500 * time.Millisecond

	// Mister bilen kortvarigt mobilforbindelsen under kørsel (tunnel, dødt område), holdes seneste måling så længe.
	drivingGrace = 2 * time.Minute

	// Kan Tesla ikke svare, må den seneste måling højst være så gammel, før den ikke længere regnes for frisk.
	staleAfter = 15 * time.Minute
)

// isUnsettled er sand når en vågen, parkeret bil er ulåst eller har en åben dør, frunk eller bagagerum.
func isUnsettled(res *VehiclePollResult) bool {
	if res == nil || !res.Awake {
		return false
	}
	if res.Telemetry.Locked != nil && !*res.Telemetry.Locked {
		return true
	}
	if d := res.Telemetry.Details; d != nil {
		if d.DoorFL || d.DoorFR || d.DoorRL || d.DoorRR || d.TrunkOpen || d.FrunkOpen {
			return true
		}
	}
	return false
}

func unsettledSignature(res *VehiclePollResult) string {
	if res == nil {
		return ""
	}
	locked := "nil"
	if res.Telemetry.Locked != nil {
		if *res.Telemetry.Locked {
			locked = "1"
		} else {
			locked = "0"
		}
	}
	var doors, trunk, frunk bool
	if d := res.Telemetry.Details; d != nil {
		doors = d.DoorFL || d.DoorFR || d.DoorRL || d.DoorRR
		trunk = d.TrunkOpen
		frunk = d.FrunkOpen
	}
	return fmt.Sprintf("drv=%t|l=%s|d=%t|t=%t|f=%t", res.Telemetry.IsDriving(), locked, doors, trunk, frunk)
}

// updateSettleWindowLocked opdaterer det korte efter-polling-vindue, så lukning af døre/bagagerum og walk-away-låsning
// altid fanges inden bilen falder i søvn, men stopper straks når bilen er låst og lukket (eller efter settleWindow uden ændring).
func (t *TeslaOwnerClient) updateSettleWindowLocked(prev, res *VehiclePollResult, now time.Time) {
	if res == nil || !res.Awake {
		t.settleFastUntil = time.Time{}
		t.settleUntil = time.Time{}
		t.lastUnsettledSig = ""
		return
	}
	wasDriving := prev != nil && prev.Telemetry.IsDriving()
	sig := unsettledSignature(res)

	if res.Telemetry.IsDriving() {
		// Under kørsel polles der hvert 5. sekund; husk signaturen så overgang til P straks starter settle-vinduet.
		t.lastUnsettledSig = sig
		return
	}

	if !isUnsettled(res) {
		// Parkeret, låst og alle døre/bagagerum/frunk lukket: stop hurtig polling med det samme.
		t.settleFastUntil = time.Time{}
		t.settleUntil = time.Time{}
		t.lastUnsettledSig = sig
		return
	}

	// Bilen er vågen og ulåst eller har åben dør/bagagerum/frunk.
	// Start/forny vinduet ved overgang fra kørsel, opvågning, eller når en dør/klap/lås ændrer sig.
	if wasDriving || prev == nil || !prev.Awake || sig != t.lastUnsettledSig {
		t.settleFastUntil = now.Add(settleFastWindow)
		t.settleUntil = now.Add(settleWindow)
	}
	t.lastUnsettledSig = sig
}

// drivingLocked er sand når seneste måling viser en vågen bil i bevægelse, og målingen er frisk nok til at stole på.
func (t *TeslaOwnerClient) drivingLocked() bool {
	return t.cached != nil && t.cached.Awake && t.cached.Telemetry.IsDriving() &&
		time.Since(t.cached.ReadAt) < drivingGrace
}

func (t *TeslaOwnerClient) ttlLocked() time.Duration {
	now := time.Now()
	normal := parkedPollTTL
	// Også en forældet kørselsmåling skal tjekkes hurtigt, ellers står bilen som kørende i minutter efter turen.
	if t.cached != nil && t.cached.Telemetry.IsDriving() {
		normal = drivingPollTTL
	} else if t.cached != nil && t.cached.Awake && now.Before(t.settleFastUntil) {
		normal = settlePollTTL
	} else if t.cached != nil && t.cached.Awake && now.Before(t.settleUntil) {
		normal = settleSlowTTL
	}
	if now.Before(t.fastPollUntil) && normal > 60*time.Second {
		return 60 * time.Second
	}
	return normal
}

func (t *TeslaOwnerClient) refreshOwnerTokenLocked(ctx context.Context, force bool) (string, error) {
	access := cfgString(t.cfg, "accessToken", "access_token")
	refresh := cfgString(t.cfg, "refreshToken", "refresh_token")
	exp := int64(cfgFloat(t.cfg, "expires_at", "expiration"))
	if !force && access != "" && (exp == 0 || time.Now().Unix() < exp-120) {
		return access, nil
	}
	if refresh == "" {
		if access != "" {
			return access, nil
		}
		return "", fmt.Errorf("Tesla refreshToken mangler")
	}
	body, _ := json.Marshal(map[string]string{
		"grant_type":    "refresh_token",
		"client_id":     teslaOwnerClientID,
		"refresh_token": refresh,
		"scope":         "openid email offline_access",
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, teslaAuthTokenURL, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "EVLedger-v2/2.0")
	resp, err := t.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
		return "", fmt.Errorf("Tesla token refresh HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int64  `json:"expires_in"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", err
	}
	if out.AccessToken != "" {
		t.cfg["accessToken"] = out.AccessToken
	}
	if out.RefreshToken != "" {
		t.cfg["refreshToken"] = out.RefreshToken
	}
	if out.ExpiresIn <= 0 {
		out.ExpiresIn = 28800
	}
	t.cfg["expires_at"] = float64(time.Now().Unix() + out.ExpiresIn)
	if t.secrets != nil {
		_ = t.secrets.UpdateVehicleConfig(t.vehicleID, t.cfg)
	}
	return cfgString(t.cfg, "accessToken"), nil
}

func (t *TeslaOwnerClient) fetchProducts(ctx context.Context, token string) (string, []map[string]any, error) {
	do := func(tok string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, teslaOwnerBaseURL+"/api/1/products", nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("User-Agent", "EVLedger-v2/2.0")
		return t.client.Do(req)
	}
	resp, err := do(token)
	if err != nil {
		return token, nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		resp.Body.Close()
		t.mu.Lock()
		newTok, rerr := t.refreshOwnerTokenLocked(ctx, true)
		t.mu.Unlock()
		if rerr != nil {
			return token, nil, rerr
		}
		token = newTok
		resp, err = do(token)
		if err != nil {
			return token, nil, err
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return token, nil, fmt.Errorf("Tesla /products HTTP %d", resp.StatusCode)
	}
	var body struct {
		Response []map[string]any `json:"response"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return token, nil, err
	}
	return token, body.Response, nil
}

// Poll henter frisk bil-telemetri uden at vække bilen, hvis den sover.
func (t *TeslaOwnerClient) Poll(ctx context.Context, homeLat, homeLon float64, force bool) *VehiclePollResult {
	if !t.Configured() {
		return nil
	}
	t.mu.Lock()
	if !force && t.cached != nil && time.Since(t.lastPoll) < t.ttlLocked()-pollSlack {
		cp := *t.cached
		t.mu.Unlock()
		return &cp
	}
	if !force && time.Now().Before(t.backoffUntil) {
		errMsg := t.lastError
		cached := t.cached
		t.mu.Unlock()
		if cached != nil {
			cp := *cached
			cp.Error = errMsg
			if time.Since(cp.ReadAt) > staleAfter {
				cp.Online = false // For gammel til at styre efter. Så spørges Home Assistant i stedet.
			}
			return &cp
		}
		return &VehiclePollResult{Online: false, Error: errMsg}
	}
	tok, err := t.refreshOwnerTokenLocked(ctx, false)
	vid := cfgString(t.cfg, "vehicle_id")
	vin := cfgString(t.cfg, "vin")
	nameHint := strings.ToLower(cfgString(t.cfg, "display_name"))
	// Kører bilen allerede, ved vi den er vågen: spar opslaget i /products og halvér antallet af kald.
	skipLookup := !force && vid != "" && t.drivingLocked()
	t.mu.Unlock()

	if err != nil {
		return t.noteFailure(err)
	}
	if skipLookup {
		return t.fetchVehicleData(ctx, tok, vid, homeLat, homeLon)
	}

	tok, rows, err := t.fetchProducts(ctx, tok)
	if err != nil {
		return t.noteFailure(err)
	}

	var match map[string]any
	for _, r := range rows {
		rVid := fmt.Sprint(r["id_s"])
		if rVid == "" || rVid == "<nil>" {
			rVid = fmt.Sprint(r["id"])
		}
		rVin, _ := r["vin"].(string)
		rName, _ := r["display_name"].(string)
		if vid != "" && rVid == vid {
			match = r
			break
		}
		if match == nil && vin != "" && rVin == vin {
			match = r
		}
		if match == nil && nameHint != "" && strings.ToLower(rName) == nameHint {
			match = r
		}
		if match == nil && rVin != "" {
			match = r
		}
	}
	if match == nil {
		return t.noteFailure(fmt.Errorf("ingen Tesla fundet på kontoen"))
	}

	newVid := fmt.Sprint(match["id_s"])
	if newVid == "" || newVid == "<nil>" {
		newVid = fmt.Sprint(match["id"])
	}
	if newVid != "" && newVid != vid {
		t.mu.Lock()
		t.cfg["vehicle_id"] = newVid
		if t.secrets != nil {
			_ = t.secrets.UpdateVehicleConfig(t.vehicleID, t.cfg)
		}
		t.mu.Unlock()
		vid = newVid
	}

	// Søvn-sikker tjek: hvis bilen sover, rør IKKE vehicle_data!
	stateStr, _ := match["state"].(string)
	if strings.ToLower(stateStr) != "online" {
		return t.offlineSnapshot()
	}
	return t.fetchVehicleData(ctx, tok, vid, homeLat, homeLon)
}

// fetchVehicleData må kun kaldes når bilen er vågen. Kaldet vækker den ikke (svarer 408 hvis den sover).
func (t *TeslaOwnerClient) fetchVehicleData(ctx context.Context, tok, vid string, homeLat, homeLon float64) *VehiclePollResult {
	started := time.Now()
	endpoints := url.QueryEscape("charge_state;vehicle_state;climate_state;drive_state;location_data")
	u := fmt.Sprintf("%s/api/1/vehicles/%s/vehicle_data?endpoints=%s", teslaOwnerBaseURL, vid, endpoints)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return t.noteFailure(err)
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("User-Agent", "EVLedger-v2/2.0")
	resp, err := t.client.Do(req)
	if err != nil {
		return t.noteFailure(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusRequestTimeout {
		return t.offlineSnapshot()
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return t.noteFailure(fmt.Errorf("Tesla vehicle_data HTTP %d", resp.StatusCode))
	}

	var raw struct {
		Response struct {
			ChargeState struct {
				UsableBatteryLevel      *float64 `json:"usable_battery_level"`
				BatteryLevel            *float64 `json:"battery_level"`
				BatteryRange            *float64 `json:"battery_range"`
				ChargingState           string   `json:"charging_state"`
				ChargeLimitSoc          *float64 `json:"charge_limit_soc"`
				ChargerPower            *float64 `json:"charger_power"`
				ChargePortDoorOpen      bool     `json:"charge_port_door_open"`
				ChargePortLatch         string   `json:"charge_port_latch"`
				ChargeCurrentRequest    *int     `json:"charge_current_request"`
				ChargeCurrentRequestMax *int     `json:"charge_current_request_max"`
				ChargerVoltage          *int     `json:"charger_voltage"`
				ChargerPhases           *int     `json:"charger_phases"`
				ChargeRate              *float64 `json:"charge_rate"`
				MinutesToFullCharge     *int     `json:"minutes_to_full_charge"`
				ChargeEnergyAdded       *float64 `json:"charge_energy_added"`
				BatteryHeaterOn         bool     `json:"battery_heater_on"`
			} `json:"charge_state"`
			VehicleState struct {
				Odometer       *float64 `json:"odometer"`
				Locked         *bool    `json:"locked"`
				SentryMode     *bool    `json:"sentry_mode"`
				ValetMode      bool     `json:"valet_mode"`
				IsUserPresent  bool     `json:"is_user_present"`
				CarVersion     string   `json:"car_version"`
				DF             int      `json:"df"`
				DR             int      `json:"dr"`
				PF             int      `json:"pf"`
				PR             int      `json:"pr"`
				FT             int      `json:"ft"`
				RT             int      `json:"rt"`
				FDWindow       int      `json:"fd_window"`
				FPWindow       int      `json:"fp_window"`
				RDWindow       int      `json:"rd_window"`
				RPWindow       int      `json:"rp_window"`
				TpmsPressureFL *float64 `json:"tpms_pressure_fl"`
				TpmsPressureFR *float64 `json:"tpms_pressure_fr"`
				TpmsPressureRL *float64 `json:"tpms_pressure_rl"`
				TpmsPressureRR *float64 `json:"tpms_pressure_rr"`
				TpmsWarnFL     bool     `json:"tpms_soft_warning_fl"`
				TpmsWarnFR     bool     `json:"tpms_soft_warning_fr"`
				TpmsWarnRL     bool     `json:"tpms_soft_warning_rl"`
				TpmsWarnRR     bool     `json:"tpms_soft_warning_rr"`
				SpeedLimitMode struct {
					Active          bool     `json:"active"`
					CurrentLimitMph *float64 `json:"current_limit_mph"`
				} `json:"speed_limit_mode"`
				SoftwareUpdate struct {
					Status       string `json:"status"`
					Version      string `json:"version"`
					DownloadPerc int    `json:"download_perc"`
					InstallPerc  int    `json:"install_perc"`
				} `json:"software_update"`
			} `json:"vehicle_state"`
			ClimateState struct {
				InsideTemp              *float64 `json:"inside_temp"`
				OutsideTemp             *float64 `json:"outside_temp"`
				DriverTempSetting       *float64 `json:"driver_temp_setting"`
				PassengerTempSetting    *float64 `json:"passenger_temp_setting"`
				IsClimateOn             *bool    `json:"is_climate_on"`
				DefrostMode             *int     `json:"defrost_mode"`
				IsFrontDefrosterOn      bool     `json:"is_front_defroster_on"`
				IsRearDefrosterOn       bool     `json:"is_rear_defroster_on"`
				IsPreconditioning       bool     `json:"is_preconditioning"`
				BatteryHeater           bool     `json:"battery_heater"`
				ClimateKeeperMode       string   `json:"climate_keeper_mode"`
				CabinOverheatProtection string   `json:"cabin_overheat_protection"`
				BioweaponMode           bool     `json:"bioweapon_mode"`
				FanStatus               int      `json:"fan_status"`
				SeatHeaterLeft          int      `json:"seat_heater_left"`
				SeatHeaterRight         int      `json:"seat_heater_right"`
				SeatHeaterRearLeft      int      `json:"seat_heater_rear_left"`
				SeatHeaterRearCenter    int      `json:"seat_heater_rear_center"`
				SeatHeaterRearRight     int      `json:"seat_heater_rear_right"`
				AutoSeatClimateLeft     bool     `json:"auto_seat_climate_left"`
				AutoSeatClimateRight    bool     `json:"auto_seat_climate_right"`
				SteeringWheelHeater     bool     `json:"steering_wheel_heater"`
			} `json:"climate_state"`
			DriveState struct {
				ShiftState      string   `json:"shift_state"`
				Speed           *float64 `json:"speed"`
				Latitude        *float64 `json:"latitude"`
				Longitude       *float64 `json:"longitude"`
				NativeLatitude  *float64 `json:"native_latitude"`
				NativeLongitude *float64 `json:"native_longitude"`
				Heading         *float64 `json:"heading"`
			} `json:"drive_state"`
		} `json:"response"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return t.noteFailure(err)
	}

	now := time.Now().UTC()
	cs := raw.Response.ChargeState
	vs := raw.Response.VehicleState
	cl := raw.Response.ClimateState
	ds := raw.Response.DriveState

	soc := cs.UsableBatteryLevel
	if soc == nil {
		soc = cs.BatteryLevel
	}
	var rangeKm *float64
	if cs.BatteryRange != nil {
		v := math.Round(*cs.BatteryRange*1.60934*10) / 10
		rangeKm = &v
	}
	plugged := cs.ChargingState != "" && !strings.EqualFold(cs.ChargingState, "Disconnected")
	charging := strings.EqualFold(cs.ChargingState, "Charging")

	var odoKm *float64
	if vs.Odometer != nil {
		v := math.Round(*vs.Odometer*1.60934*10) / 10
		odoKm = &v
	}
	var speedKmh *float64
	if ds.Speed != nil {
		v := math.Round(*ds.Speed*1.60934*10) / 10
		speedKmh = &v
	} else {
		z := 0.0
		speedKmh = &z
	}
	shift := ds.ShiftState
	if shift == "" {
		shift = "P"
	}
	lat := ds.Latitude
	if lat == nil {
		lat = ds.NativeLatitude
	}
	lon := ds.Longitude
	if lon == nil {
		lon = ds.NativeLongitude
	}

	var defrostOn *bool
	if cl.DefrostMode != nil {
		b := *cl.DefrostMode != 0
		defrostOn = &b
	}

	var isHome *bool
	locName := ""
	if lat != nil && lon != nil && homeLat != 0 && homeLon != 0 {
		h := haversineMeters(*lat, *lon, homeLat, homeLon) <= 180.0
		isHome = &h
		if h {
			locName = "Hjemme"
		}
	}
	if lat != nil && lon != nil && (isHome == nil || !*isHome) {
		moving := (&domain.VehicleTelemetry{Awake: true, ShiftState: shift, SpeedKmh: speedKmh}).IsDriving()
		locName = t.reverseGeocodeShort(ctx, *lat, *lon, moving)
	}

	var chargeRateKmh *float64
	if cs.ChargeRate != nil {
		v := math.Round(*cs.ChargeRate*1.60934*10) / 10
		chargeRateKmh = &v
	}
	var speedLimitKmh *float64
	if vs.SpeedLimitMode.CurrentLimitMph != nil {
		v := math.Round(*vs.SpeedLimitMode.CurrentLimitMph * 1.60934)
		speedLimitKmh = &v
	}
	cop := strings.ToLower(strings.TrimSpace(cl.CabinOverheatProtection))
	switch cop {
	case "nofanonly", "no_fan", "fan_only":
		cop = "no_fan"
	case "on":
		cop = "on"
	default:
		cop = "off"
	}
	keeper := strings.ToLower(strings.TrimSpace(cl.ClimateKeeperMode))
	if keeper == "" {
		keeper = "off"
	}

	details := &domain.VehicleDetails{
		DoorFL:              vs.DF != 0,
		DoorFR:              vs.PF != 0,
		DoorRL:              vs.DR != 0,
		DoorRR:              vs.PR != 0,
		FrunkOpen:           vs.FT != 0,
		TrunkOpen:           vs.RT != 0,
		WindowFL:            vs.FDWindow != 0,
		WindowFR:            vs.FPWindow != 0,
		WindowRL:            vs.RDWindow != 0,
		WindowRR:            vs.RPWindow != 0,
		ChargePortOpen:      cs.ChargePortDoorOpen,
		ChargePortLatch:     cs.ChargePortLatch,
		PassengerTempC:      roundPtr(cl.PassengerTempSetting, 1),
		ClimateKeeper:       keeper,
		Preconditioning:     cl.IsPreconditioning,
		BatteryHeater:       cl.BatteryHeater || cs.BatteryHeaterOn,
		FrontDefrost:        cl.IsFrontDefrosterOn || (defrostOn != nil && *defrostOn),
		RearDefrost:         cl.IsRearDefrosterOn || (defrostOn != nil && *defrostOn),
		BioweaponMode:       cl.BioweaponMode,
		CabinOverheat:       cop,
		FanStatus:           cl.FanStatus,
		SeatHeaterFL:        cl.SeatHeaterLeft,
		SeatHeaterFR:        cl.SeatHeaterRight,
		SeatHeaterRL:        cl.SeatHeaterRearLeft,
		SeatHeaterRC:        cl.SeatHeaterRearCenter,
		SeatHeaterRR:        cl.SeatHeaterRearRight,
		AutoSeatFL:          cl.AutoSeatClimateLeft,
		AutoSeatFR:          cl.AutoSeatClimateRight,
		SteeringWheelHeater: cl.SteeringWheelHeater,
		TpmsFL:              roundPtr(vs.TpmsPressureFL, 2),
		TpmsFR:              roundPtr(vs.TpmsPressureFR, 2),
		TpmsRL:              roundPtr(vs.TpmsPressureRL, 2),
		TpmsRR:              roundPtr(vs.TpmsPressureRR, 2),
		TpmsWarnFL:          vs.TpmsWarnFL,
		TpmsWarnFR:          vs.TpmsWarnFR,
		TpmsWarnRL:          vs.TpmsWarnRL,
		TpmsWarnRR:          vs.TpmsWarnRR,
		ChargingAmps:        cs.ChargeCurrentRequest,
		ChargingAmpsMax:     cs.ChargeCurrentRequestMax,
		ChargerVoltage:      cs.ChargerVoltage,
		ChargerPhases:       cs.ChargerPhases,
		ChargeRateKmh:       chargeRateKmh,
		MinutesToFull:       cs.MinutesToFullCharge,
		ChargingState:       cs.ChargingState,
		ChargeEnergyAdded:   roundPtr(cs.ChargeEnergyAdded, 2),
		ValetMode:           vs.ValetMode,
		SpeedLimitActive:    vs.SpeedLimitMode.Active,
		SpeedLimitKmh:       speedLimitKmh,
		UserPresent:         vs.IsUserPresent,
		CarVersion:          strings.Split(vs.CarVersion, " ")[0],
		SwUpdateStatus:      vs.SoftwareUpdate.Status,
		SwUpdateVersion:     vs.SoftwareUpdate.Version,
		SwUpdateDownload:    vs.SoftwareUpdate.DownloadPerc,
		SwUpdateInstall:     vs.SoftwareUpdate.InstallPerc,
		FleetConnected:      t.SupportsCommands(),
	}

	tel := domain.VehicleTelemetry{
		VehicleID:      t.vehicleID,
		Awake:          true,
		Locked:         vs.Locked,
		ClimateOn:      cl.IsClimateOn,
		SentryMode:     vs.SentryMode,
		DefrostOn:      defrostOn,
		InsideTempC:    roundPtr(cl.InsideTemp, 1),
		OutsideTempC:   roundPtr(cl.OutsideTemp, 1),
		DriverTempC:    roundPtr(cl.DriverTempSetting, 1),
		OdometerKm:     odoKm,
		ShiftState:     shift,
		SpeedKmh:       speedKmh,
		Latitude:       lat,
		Longitude:      lon,
		Heading:        ds.Heading,
		ChargeLimitSoc: cs.ChargeLimitSoc,
		ChargerPowerKw: cs.ChargerPower,
		IsHome:         isHome,
		LocationName:   locName,
		Details:        details,
		UpdatedAt:      now.Format(time.RFC3339),
	}

	res := &VehiclePollResult{
		Online:    true,
		Awake:     true,
		Soc:       soc,
		RangeKm:   rangeKm,
		Plugged:   &plugged,
		Charging:  &charging,
		Telemetry: tel,
		ReadAt:    now,
	}

	t.mu.Lock()
	prev := t.cached
	t.cached = res
	t.updateSettleWindowLocked(prev, res, now)
	t.lastPoll = started // Regnes fra kaldets start, så svartiden ikke lægges oven i 5-sekunders takten
	t.failCount = 0
	t.backoffUntil = time.Time{}
	t.lastError = ""
	t.mu.Unlock()
	return res
}

// offlineSnapshot bruges når Tesla ikke kan nå bilen. Kørte den for et øjeblik siden, er det et dødt område
// og ikke søvn, så seneste måling beholdes lidt endnu i stedet for at afslutte turen.
func (t *TeslaOwnerClient) offlineSnapshot() *VehiclePollResult {
	t.mu.Lock()
	if t.drivingLocked() {
		t.lastPoll = time.Now()
		cp := *t.cached
		t.mu.Unlock()
		return &cp
	}
	t.mu.Unlock()
	return t.asleepSnapshot()
}

func (t *TeslaOwnerClient) asleepSnapshot() *VehiclePollResult {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now().UTC()
	var tel domain.VehicleTelemetry
	var soc, rangeKm *float64
	var plugged, charging *bool
	if t.cached != nil {
		tel = t.cached.Telemetry
		soc = t.cached.Soc
		rangeKm = t.cached.RangeKm
		plugged = t.cached.Plugged
		charging = t.cached.Charging
	}
	tel.VehicleID = t.vehicleID
	tel.Awake = false
	tel.ShiftState = "P"
	t.settleFastUntil = time.Time{}
	t.settleUntil = time.Time{}
	t.lastUnsettledSig = ""
	z := 0.0
	tel.SpeedKmh = &z
	f := false
	tel.ClimateOn = &f
	tel.DefrostOn = &f
	if tel.Details == nil {
		tel.Details = &domain.VehicleDetails{}
	}
	tel.Details.Preconditioning = false
	tel.Details.FrontDefrost = false
	tel.Details.RearDefrost = false
	tel.Details.FanStatus = 0
	tel.Details.FleetConnected = cfgString(t.cfg, "fleetAccessToken", "fleetRefreshToken") != ""
	tel.UpdatedAt = now.Format(time.RFC3339)

	res := &VehiclePollResult{
		Online:    true,
		Awake:     false,
		ReadAt:    now,
		Soc:       soc,
		RangeKm:   rangeKm,
		Plugged:   plugged,
		Charging:  charging,
		Telemetry: tel,
	}
	t.cached = res
	t.lastPoll = time.Now()
	t.failCount = 0
	t.backoffUntil = time.Time{}
	return res
}

func (t *TeslaOwnerClient) noteFailure(err error) *VehiclePollResult {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.failCount++
	exp := t.failCount - 1
	if exp > 4 {
		exp = 4
	}
	wait := math.Min(900.0, 60.0*math.Pow(2, float64(exp)))
	// Et enkelt netværksudfald under kørsel må ikke fryse kortet i et helt minut. HTTP-fejl (fx 429) holder fuld pause.
	var netErr *url.Error
	if errors.As(err, &netErr) && t.drivingLocked() {
		wait = 10
	}
	t.backoffUntil = time.Now().Add(time.Duration(wait) * time.Second)
	t.lastError = err.Error()
	return &VehiclePollResult{Online: false, Error: t.lastError}
}

func roundPtr(p *float64, decimals int) *float64 {
	if p == nil {
		return nil
	}
	pow := math.Pow(10, float64(decimals))
	v := math.Round(*p*pow) / pow
	return &v
}

type nominatimAddress struct {
	Road         string `json:"road"`
	Pedestrian   string `json:"pedestrian"`
	Footway      string `json:"footway"`
	HouseNumber  string `json:"house_number"`
	Suburb       string `json:"suburb"`
	City         string `json:"city"`
	Town         string `json:"town"`
	Village      string `json:"village"`
	Municipality string `json:"municipality"`
}

func formatShortDanishAddress(addr nominatimAddress) string {
	street := strings.TrimSpace(addr.Road)
	if street == "" {
		street = strings.TrimSpace(addr.Pedestrian)
	}
	if street == "" {
		street = strings.TrimSpace(addr.Footway)
	}
	house := strings.TrimSpace(addr.HouseNumber)
	city := strings.TrimSpace(addr.City)
	if city == "" {
		city = strings.TrimSpace(addr.Town)
	}
	if city == "" {
		city = strings.TrimSpace(addr.Village)
	}
	if city == "" {
		city = strings.TrimSpace(addr.Suburb)
	}
	if city == "" {
		city = strings.TrimSpace(addr.Municipality)
	}

	if street != "" && house != "" {
		return street + " " + house
	}
	if street != "" && city != "" {
		return street + ", " + city
	}
	if street != "" {
		return street
	}
	return city
}

// reverseGeocodeShort slår bilens adresse op. Under kørsel spørges højst hvert 30. sekund for at skåne Nominatim.
func (t *TeslaOwnerClient) reverseGeocodeShort(ctx context.Context, lat, lon float64, moving bool) string {
	t.mu.Lock()
	if moving && !t.lastGeoAt.IsZero() && time.Since(t.lastGeoAt) < 30*time.Second {
		name := t.lastGeoName
		t.mu.Unlock()
		return name
	}
	sameSpot := !t.lastGeoAt.IsZero() && haversineMeters(lat, lon, t.lastGeoLat, t.lastGeoLon) <= 60.0
	if sameSpot && t.lastGeoName != "" {
		name := t.lastGeoName
		t.mu.Unlock()
		return name
	}
	if sameSpot && time.Since(t.lastGeoAt) < 10*time.Minute {
		name := t.lastGeoName
		t.mu.Unlock()
		return name
	}
	t.mu.Unlock()

	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	u := fmt.Sprintf("https://nominatim.openstreetmap.org/reverse?format=jsonv2&lat=%.5f&lon=%.5f&zoom=18&addressdetails=1", lat, lon)
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, u, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", "EVLedger-v2/2.0 (homelab)")
	req.Header.Set("Accept-Language", "da,en;q=0.5")
	resp, err := t.client.Do(req)
	if err != nil {
		t.mu.Lock()
		t.lastGeoLat, t.lastGeoLon, t.lastGeoAt = lat, lon, time.Now()
		t.mu.Unlock()
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		t.mu.Lock()
		t.lastGeoLat, t.lastGeoLon, t.lastGeoAt = lat, lon, time.Now()
		t.mu.Unlock()
		return ""
	}
	var payload struct {
		Address nominatimAddress `json:"address"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.mu.Lock()
		t.lastGeoLat, t.lastGeoLon, t.lastGeoAt = lat, lon, time.Now()
		t.mu.Unlock()
		return ""
	}
	short := formatShortDanishAddress(payload.Address)
	t.mu.Lock()
	t.lastGeoLat = lat
	t.lastGeoLon = lon
	t.lastGeoName = short
	t.lastGeoAt = time.Now()
	t.mu.Unlock()
	return short
}

func haversineMeters(lat1, lon1, lat2, lon2 float64) float64 {
	const R = 6371000.0
	dLat := (lat2 - lat1) * math.Pi / 180
	dLon := (lon2 - lon1) * math.Pi / 180
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1*math.Pi/180)*math.Cos(lat2*math.Pi/180)*
			math.Sin(dLon/2)*math.Sin(dLon/2)
	return R * 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
}
