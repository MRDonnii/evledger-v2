package drivers

import (
	"bytes"
	"context"
	"encoding/json"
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
	Online      bool
	Awake       bool
	Soc         *float64
	RangeKm     *float64
	Plugged     *bool
	Charging    *bool
	Telemetry   domain.VehicleTelemetry
	ReadAt      time.Time
	Error       string
}

// TeslaOwnerClient læser live-status via det gratis Tesla Owner API (vækker aldrig sovende biler!)
// og sender evt. bilkommandoer via Tesla Fleet API, hvis fleet-tokens findes i secrets.json.
type TeslaOwnerClient struct {
	vehicleID string
	secrets   *SecretsStore
	client    *http.Client

	mu            sync.Mutex
	cfg           map[string]any
	cached        *VehiclePollResult
	lastPoll      time.Time
	fastPollUntil time.Time
	backoffUntil  time.Time
	failCount     int
	lastError     string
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

func (t *TeslaOwnerClient) ttlLocked() time.Duration {
	normal := 5 * time.Minute
	if t.cached != nil && t.cached.Awake {
		sh := strings.ToUpper(t.cached.Telemetry.ShiftState)
		if sh == "D" || sh == "R" || sh == "N" {
			normal = 30 * time.Second
		}
	}
	if time.Now().Before(t.fastPollUntil) && normal > 60*time.Second {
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
	if !force && t.cached != nil && time.Since(t.lastPoll) < t.ttlLocked() {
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
			return &cp
		}
		return &VehiclePollResult{Online: false, Error: errMsg}
	}
	tok, err := t.refreshOwnerTokenLocked(ctx, false)
	vid := cfgString(t.cfg, "vehicle_id")
	vin := cfgString(t.cfg, "vin")
	nameHint := strings.ToLower(cfgString(t.cfg, "display_name"))
	t.mu.Unlock()

	if err != nil {
		return t.noteFailure(err)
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
		return t.asleepSnapshot()
	}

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
		return t.asleepSnapshot()
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return t.noteFailure(fmt.Errorf("Tesla vehicle_data HTTP %d", resp.StatusCode))
	}

	var raw struct {
		Response struct {
			ChargeState struct {
				UsableBatteryLevel *float64 `json:"usable_battery_level"`
				BatteryLevel       *float64 `json:"battery_level"`
				BatteryRange       *float64 `json:"battery_range"`
				ChargingState      string   `json:"charging_state"`
				ChargeLimitSoc     *float64 `json:"charge_limit_soc"`
				ChargerPower       *float64 `json:"charger_power"`
			} `json:"charge_state"`
			VehicleState struct {
				Odometer   *float64 `json:"odometer"`
				Locked     *bool    `json:"locked"`
				SentryMode *bool    `json:"sentry_mode"`
			} `json:"vehicle_state"`
			ClimateState struct {
				InsideTemp        *float64 `json:"inside_temp"`
				OutsideTemp       *float64 `json:"outside_temp"`
				DriverTempSetting *float64 `json:"driver_temp_setting"`
				IsClimateOn       *bool    `json:"is_climate_on"`
				DefrostMode       *int     `json:"defrost_mode"`
			} `json:"climate_state"`
			DriveState struct {
				ShiftState      string   `json:"shift_state"`
				Speed           *float64 `json:"speed"`
				Latitude        *float64 `json:"latitude"`
				Longitude       *float64 `json:"longitude"`
				NativeLatitude  *float64 `json:"native_latitude"`
				NativeLongitude *float64 `json:"native_longitude"`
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
		ChargeLimitSoc: cs.ChargeLimitSoc,
		ChargerPowerKw: cs.ChargerPower,
		IsHome:         isHome,
		LocationName:   locName,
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
	t.cached = res
	t.lastPoll = time.Now()
	t.failCount = 0
	t.backoffUntil = time.Time{}
	t.lastError = ""
	t.mu.Unlock()
	return res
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
	z := 0.0
	tel.SpeedKmh = &z
	f := false
	tel.ClimateOn = &f
	tel.DefrostOn = &f
	tel.UpdatedAt = now.Format(time.RFC3339)

	res := &VehiclePollResult{
		Online:    true,
		Awake:     false,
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

func haversineMeters(lat1, lon1, lat2, lon2 float64) float64 {
	const R = 6371000.0
	dLat := (lat2 - lat1) * math.Pi / 180
	dLon := (lon2 - lon1) * math.Pi / 180
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1*math.Pi/180)*math.Cos(lat2*math.Pi/180)*
			math.Sin(dLon/2)*math.Sin(dLon/2)
	return R * 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
}
