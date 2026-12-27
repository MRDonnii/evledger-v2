package drivers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/teslamotors/vehicle-command/pkg/account"
	"github.com/teslamotors/vehicle-command/pkg/cache"
	"github.com/teslamotors/vehicle-command/pkg/protocol"
	"github.com/teslamotors/vehicle-command/pkg/vehicle"
)

// Delte sessionscaches på tværs af Fleet-kald (undgår gentagne nøgle-handshakes med bilen).
var (
	fleetSessionOnce  sync.Once
	fleetSessionCache *cache.SessionCache
)

func sharedFleetSessions() *cache.SessionCache {
	fleetSessionOnce.Do(func() {
		fleetSessionCache = cache.New(64)
	})
	return fleetSessionCache
}

func (t *TeslaOwnerClient) fleetBaseURL() string {
	t.mu.Lock()
	region := strings.ToUpper(strings.TrimSpace(cfgString(t.cfg, "region", "fleetRegion")))
	t.mu.Unlock()
	switch region {
	case "NA":
		return "https://fleet-api.prd.na.vn.cloud.tesla.com"
	case "CN":
		return "https://fleet-api.prd.cn.vn.cloud.tesla.cn"
	default:
		return teslaFleetEUURL
	}
}

func (t *TeslaOwnerClient) fleetHost() string {
	u, err := url.Parse(t.fleetBaseURL())
	if err != nil || u.Host == "" {
		return "fleet-api.prd.eu.vn.cloud.tesla.com"
	}
	return u.Host
}

func (t *TeslaOwnerClient) fleetKeyPath() string {
	t.mu.Lock()
	kp := strings.TrimSpace(cfgString(t.cfg, "private_key_path", "privateKeyPath"))
	t.mu.Unlock()
	if kp != "" {
		if _, err := os.Stat(kp); err == nil {
			return kp
		}
	}
	for _, candidate := range []string{"/data/tesla_fleet.key", "tesla_fleet.key"} {
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	return ""
}

func (t *TeslaOwnerClient) refreshFleetTokenLocked(ctx context.Context, force bool) (string, error) {
	access := cfgString(t.cfg, "fleetAccessToken", "fleet_access_token")
	refresh := cfgString(t.cfg, "fleetRefreshToken", "fleet_refresh_token")
	clientID := cfgString(t.cfg, "fleetClientId", "fleet_client_id", "clientId")
	exp := int64(cfgFloat(t.cfg, "fleet_expires_at", "fleetExpiresAt"))

	if !force && access != "" && (exp == 0 || time.Now().Unix() < exp-120) {
		return access, nil
	}
	if refresh == "" || clientID == "" {
		if access != "" {
			return access, nil
		}
		return "", fmt.Errorf("Tesla Fleet refresh-token eller client_id mangler")
	}

	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("client_id", clientID)
	form.Set("refresh_token", refresh)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, teslaAuthTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "EVLedger-v2/2.0")

	resp, err := t.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 240))
		return "", fmt.Errorf("Tesla Fleet token refresh HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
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
		t.cfg["fleetAccessToken"] = out.AccessToken
	}
	if out.RefreshToken != "" {
		t.cfg["fleetRefreshToken"] = out.RefreshToken
	}
	if out.ExpiresIn <= 0 {
		out.ExpiresIn = 28800
	}
	t.cfg["fleet_expires_at"] = float64(time.Now().Unix() + out.ExpiresIn)
	if t.secrets != nil {
		_ = t.secrets.UpdateVehicleConfig(t.vehicleID, t.cfg)
	}
	return cfgString(t.cfg, "fleetAccessToken"), nil
}

func (t *TeslaOwnerClient) getFleetToken(ctx context.Context, force bool) (string, string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	vin := strings.TrimSpace(cfgString(t.cfg, "vin"))
	if vin == "" {
		return "", "", fmt.Errorf("bilens VIN mangler i Tesla-konfigurationen")
	}
	tok, err := t.refreshFleetTokenLocked(ctx, force)
	if err != nil {
		return "", vin, err
	}
	return tok, vin, nil
}

func (t *TeslaOwnerClient) wakeUpFleetREST(ctx context.Context, token, vin string) error {
	u := fmt.Sprintf("%s/api/1/vehicles/%s/wake_up", t.fleetBaseURL(), vin)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", "EVLedger-v2/2.0")
	resp, err := t.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
		return fmt.Errorf("wake_up HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return nil
}

// WakeUp vækker bilen direkte via Tesla Fleet API.
func (t *TeslaOwnerClient) WakeUp(ctx context.Context) error {
	tok, vin, err := t.getFleetToken(ctx, false)
	if err != nil {
		return err
	}
	if err := t.wakeUpFleetREST(ctx, tok, vin); err != nil {
		if strings.Contains(err.Error(), "401") {
			tok, vin, rerr := t.getFleetToken(ctx, true)
			if rerr == nil {
				return t.wakeUpFleetREST(ctx, tok, vin)
			}
		}
		return err
	}
	return nil
}

// SendFleetCommand sender enhver Tesla-app kommando direkte gennem Tesla Vehicle Command Protocol (kryptografisk signeret).
func (t *TeslaOwnerClient) SendFleetCommand(ctx context.Context, command string, params map[string]any) error {
	cmd := strings.ToLower(strings.TrimSpace(command))
	if cmd == "wake" || cmd == "wake_up" {
		if err := t.WakeUp(ctx); err != nil {
			return err
		}
		t.PollFast(3 * time.Minute)
		return nil
	}

	keyPath := t.fleetKeyPath()
	if keyPath == "" {
		return fmt.Errorf("Tesla Fleet privat nøgle (/data/tesla_fleet.key) ikke fundet")
	}
	privKey, err := protocol.LoadPrivateKey(keyPath)
	if err != nil {
		return fmt.Errorf("indlæs Tesla Fleet nøgle: %w", err)
	}

	tok, vin, err := t.getFleetToken(ctx, false)
	if err != nil {
		return err
	}

	runOnce := func(accessToken string) error {
		cmdCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()

		acct, err := account.New(accessToken, "EVLedger-v2/2.0")
		if err != nil {
			return fmt.Errorf("Tesla Fleet konto: %w", err)
		}
		if acct.Host == "" {
			acct.Host = t.fleetHost()
		}
		car, err := acct.GetVehicle(cmdCtx, vin, privKey, sharedFleetSessions())
		if err != nil {
			return fmt.Errorf("Tesla Fleet bil: %w", err)
		}
		if err := car.Connect(cmdCtx); err != nil {
			return err
		}
		defer car.Disconnect()

		if err := car.StartSession(cmdCtx, nil); err != nil {
			return err
		}
		defer func() {
			_ = car.UpdateCachedSessions(sharedFleetSessions())
		}()

		return dispatchFleetCommand(cmdCtx, car, cmd, params)
	}

	err = runOnce(tok)
	if err == nil {
		t.PollFast(5 * time.Minute)
		return nil
	}

	// Token udløbet -> genopfrisk og prøv igen
	errLow := strings.ToLower(err.Error())
	if strings.Contains(errLow, "401") || strings.Contains(errLow, "unauthorized") || strings.Contains(errLow, "invalid token") {
		if newTok, _, rerr := t.getFleetToken(ctx, true); rerr == nil {
			tok = newTok
			if err = runOnce(tok); err == nil {
				t.PollFast(5 * time.Minute)
				return nil
			}
			errLow = strings.ToLower(err.Error())
		}
	}

	// Bil sover / offline / 408 -> væk bilen automatisk og prøv op til 2 gange
	if isAsleepErr(errLow) {
		for attempt := 0; attempt < 2; attempt++ {
			_ = t.wakeUpFleetREST(ctx, tok, vin)
			wait := 6 * time.Second
			if attempt == 1 {
				wait = 8 * time.Second
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(wait):
			}
			if err = runOnce(tok); err == nil {
				t.PollFast(5 * time.Minute)
				return nil
			}
			errLow = strings.ToLower(err.Error())
			if !isAsleepErr(errLow) {
				break
			}
		}
	}

	return err
}

func isAsleepErr(errLow string) bool {
	for _, needle := range []string{"408", "asleep", "offline", "unavailable", "not 'online'", "vehicle is not online", "timeout", "deadline exceeded"} {
		if strings.Contains(errLow, needle) {
			return true
		}
	}
	return false
}

func paramBool(params map[string]any, keys ...string) bool {
	for _, k := range keys {
		if v, ok := params[k]; ok {
			switch b := v.(type) {
			case bool:
				return b
			case float64:
				return b != 0
			case int:
				return b != 0
			case string:
				l := strings.ToLower(strings.TrimSpace(b))
				return l == "true" || l == "1" || l == "on" || l == "yes"
			}
		}
	}
	return false
}

func parseSeatPosition(raw string) (vehicle.SeatPosition, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "fl", "front_left", "driver", "0":
		return vehicle.SeatFrontLeft, true
	case "fr", "front_right", "passenger", "1":
		return vehicle.SeatFrontRight, true
	case "rl", "rear_left", "2":
		return vehicle.SeatSecondRowLeft, true
	case "rc", "rear_center", "4":
		return vehicle.SeatSecondRowCenter, true
	case "rr", "rear_right", "5":
		return vehicle.SeatSecondRowRight, true
	default:
		return vehicle.SeatUnknown, false
	}
}

func parseHeatLevel(lvl int) vehicle.Level {
	switch {
	case lvl <= 0:
		return vehicle.LevelOff
	case lvl == 1:
		return vehicle.LevelLow
	case lvl == 2:
		return vehicle.LevelMed
	default:
		return vehicle.LevelHigh
	}
}

func dispatchFleetCommand(ctx context.Context, car *vehicle.Vehicle, cmd string, params map[string]any) error {
	switch cmd {
	// --- Adgang & karosseri ---
	case "lock", "door_lock":
		return car.Lock(ctx)
	case "unlock", "door_unlock":
		return car.Unlock(ctx)
	case "open_frunk":
		return car.OpenFrunk(ctx)
	case "open_trunk", "actuate_trunk":
		return car.ActuateTrunk(ctx)
	case "close_trunk":
		return car.CloseTrunk(ctx)
	case "vent_windows":
		return car.VentWindows(ctx)
	case "close_windows":
		return car.CloseWindows(ctx)
	case "remote_start", "remote_drive":
		return car.RemoteDrive(ctx)

	// --- Klima, varme & sæder ---
	case "climate_on":
		return car.ClimateOn(ctx)
	case "climate_off":
		return car.ClimateOff(ctx)
	case "set_temperature", "set_temps":
		drv := cfgFloat(params, "driver_temp", "temp", "temperature", "value")
		if drv < 15 || drv > 28 {
			return fmt.Errorf("ugyldig temperatur: %.1f°C (skal være 15–28)", drv)
		}
		pass := cfgFloat(params, "passenger_temp")
		if pass < 15 || pass > 28 {
			pass = drv
		}
		return car.ChangeClimateTemp(ctx, float32(math.Round(drv*2)/2), float32(math.Round(pass*2)/2))
	case "defrost_on":
		return car.SetPreconditioningMax(ctx, true, true)
	case "defrost_off":
		return car.SetPreconditioningMax(ctx, false, true)
	case "set_seat_heater":
		seatStr := cfgString(params, "seat", "position")
		pos, ok := parseSeatPosition(seatStr)
		if !ok {
			return fmt.Errorf("ukendt sæde: %q", seatStr)
		}
		lvl := int(cfgFloat(params, "level", "value"))
		return car.SetSeatHeater(ctx, map[vehicle.SeatPosition]vehicle.Level{pos: parseHeatLevel(lvl)})
	case "set_auto_seat":
		seatStr := cfgString(params, "seat", "position")
		enabled := paramBool(params, "on", "enabled")
		if seatStr == "all" || seatStr == "" {
			return car.AutoSeatAndClimate(ctx, []vehicle.SeatPosition{vehicle.SeatFrontLeft, vehicle.SeatFrontRight}, enabled)
		}
		pos, ok := parseSeatPosition(seatStr)
		if !ok {
			return fmt.Errorf("ukendt sæde: %q", seatStr)
		}
		return car.AutoSeatAndClimate(ctx, []vehicle.SeatPosition{pos}, enabled)
	case "steering_heater_on":
		return car.SetSteeringWheelHeater(ctx, true)
	case "steering_heater_off":
		return car.SetSteeringWheelHeater(ctx, false)
	case "set_steering_heater":
		return car.SetSteeringWheelHeater(ctx, paramBool(params, "on", "enabled"))
	case "set_climate_keeper":
		modeStr := strings.ToLower(strings.TrimSpace(cfgString(params, "mode", "value")))
		var mode vehicle.ClimateKeeperMode
		switch modeStr {
		case "on", "keep":
			mode = vehicle.ClimateKeeperModeOn
		case "dog":
			mode = vehicle.ClimateKeeperModeDog
		case "camp":
			mode = vehicle.ClimateKeeperModeCamp
		default:
			mode = vehicle.ClimateKeeperModeOff
		}
		return car.SetClimateKeeperMode(ctx, mode, true)
	case "set_cabin_overheat":
		modeStr := strings.ToLower(strings.TrimSpace(cfgString(params, "mode", "value")))
		switch modeStr {
		case "on", "ac":
			return car.SetCabinOverheatProtection(ctx, true, false)
		case "no_fan", "fan_only":
			return car.SetCabinOverheatProtection(ctx, true, true)
		default:
			return car.SetCabinOverheatProtection(ctx, false, false)
		}
	case "set_cabin_overheat_temp":
		lvlStr := strings.ToLower(strings.TrimSpace(cfgString(params, "level", "value")))
		lvl := vehicle.LevelHigh
		switch lvlStr {
		case "low", "30", "1":
			lvl = vehicle.LevelLow
		case "med", "medium", "35", "2":
			lvl = vehicle.LevelMed
		}
		return car.SetCabinOverheatProtectionTemperature(ctx, lvl)
	case "set_bioweapon":
		return car.SetBioweaponDefenseMode(ctx, paramBool(params, "on", "enabled"), true)

	// --- Opladning ---
	case "open_charge_port":
		return car.OpenChargePort(ctx)
	case "close_charge_port":
		return car.CloseChargePort(ctx)
	case "charge_start":
		return car.ChargeStart(ctx)
	case "charge_stop":
		return car.ChargeStop(ctx)
	case "set_charge_limit":
		pct := int32(math.Round(cfgFloat(params, "percent", "value")))
		if pct < 50 || pct > 100 {
			return fmt.Errorf("ugyldig ladegrænse: %d %% (skal være 50–100)", pct)
		}
		return car.ChangeChargeLimit(ctx, pct)
	case "set_charging_amps":
		amps := int32(math.Round(cfgFloat(params, "amps", "charging_amps", "value")))
		if amps < 5 || amps > 32 {
			return fmt.Errorf("ugyldig ladestrøm: %d A (skal være 5–32)", amps)
		}
		return car.SetChargingAmps(ctx, amps)

	// --- Sikkerhed & Find bil ---
	case "sentry_on":
		return car.SetSentryMode(ctx, true)
	case "sentry_off":
		return car.SetSentryMode(ctx, false)
	case "flash", "flash_lights":
		return car.FlashLights(ctx)
	case "honk", "honk_horn":
		return car.HonkHorn(ctx)
	case "set_valet":
		on := paramBool(params, "on", "enabled")
		pin := strings.TrimSpace(cfgString(params, "pin", "password"))
		if on {
			if len(pin) != 4 {
				return fmt.Errorf("Valet PIN skal være 4 cifre")
			}
			return car.EnableValetMode(ctx, pin)
		}
		return car.DisableValetMode(ctx)
	case "set_speed_limit":
		kmh := cfgFloat(params, "kmh", "limit_kmh", "value")
		if kmh < 80 || kmh > 193 {
			return fmt.Errorf("hastighedsgrænse skal være mellem 80 og 193 km/t")
		}
		return car.SpeedLimitSetLimitMPH(ctx, kmh/1.60934)
	case "activate_speed_limit":
		pin := strings.TrimSpace(cfgString(params, "pin"))
		if len(pin) != 4 {
			return fmt.Errorf("PIN skal være 4 cifre")
		}
		return car.ActivateSpeedLimit(ctx, pin)
	case "deactivate_speed_limit":
		pin := strings.TrimSpace(cfgString(params, "pin"))
		if len(pin) != 4 {
			return fmt.Errorf("PIN skal være 4 cifre")
		}
		return car.DeactivateSpeedLimit(ctx, pin)
	case "set_guest_mode":
		return car.SetGuestMode(ctx, paramBool(params, "on", "enabled"))

	// --- Medie, strøm & software ---
	case "media_toggle":
		return car.ToggleMediaPlayback(ctx)
	case "media_next":
		return car.MediaNextTrack(ctx)
	case "media_prev":
		return car.MediaPreviousTrack(ctx)
	case "volume_up":
		return car.VolumeUp(ctx)
	case "volume_down":
		return car.VolumeDown(ctx)
	case "set_volume":
		vol := float32(cfgFloat(params, "volume", "value"))
		if vol < 0 || vol > 11 {
			return fmt.Errorf("lydstyrke skal være 0–11")
		}
		return car.SetVolume(ctx, vol)
	case "set_low_power":
		return car.SetLowPowerMode(ctx, paramBool(params, "on", "enabled"))
	case "set_accessory_power":
		return car.SetKeepAccessoryPowerMode(ctx, paramBool(params, "on", "enabled"))
	case "schedule_software_update":
		delaySec := int64(cfgFloat(params, "delay_sec", "offset_sec"))
		if delaySec < 0 {
			delaySec = 0
		}
		return car.ScheduleSoftwareUpdate(ctx, time.Duration(delaySec)*time.Second)
	case "cancel_software_update":
		return car.CancelSoftwareUpdate(ctx)

	default:
		return fmt.Errorf("ukendt Tesla Fleet kommando: %s", cmd)
	}
}
