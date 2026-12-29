package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
)

// --- Users, Sessions & API Keys ---

func (d *DB) HasUsers() (bool, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	var n int
	err := d.sql.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n)
	return n > 0, err
}

func (d *DB) CreateUser(u domain.User) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(
		`INSERT INTO users (id, username, password_hash, role, display_name, rfid_tag, created_at, last_login)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		u.ID, u.Username, u.PasswordHash, u.Role, u.DisplayName, u.RFIDTag,
		u.CreatedAt.UTC().Format(time.RFC3339), u.LastLogin,
	)
	return err
}

func (d *DB) GetUserByUsername(username string) (*domain.User, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	var u domain.User
	var createdStr string
	err := d.sql.QueryRow(
		`SELECT id, username, password_hash, role, display_name, rfid_tag, created_at, last_login
		 FROM users WHERE username = ?`, username,
	).Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &u.DisplayName, &u.RFIDTag, &createdStr, &u.LastLogin)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	u.CreatedAt, _ = time.Parse(time.RFC3339, createdStr)
	return &u, nil
}

func (d *DB) ListUsers() ([]domain.User, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.sql.Query(`SELECT id, username, role, display_name, rfid_tag, created_at, last_login FROM users ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.User
	for rows.Next() {
		var u domain.User
		var created string
		if err := rows.Scan(&u.ID, &u.Username, &u.Role, &u.DisplayName, &u.RFIDTag, &created, &u.LastLogin); err != nil {
			return nil, err
		}
		u.CreatedAt, _ = time.Parse(time.RFC3339, created)
		out = append(out, u)
	}
	return out, nil
}

func (d *DB) UpdateUser(id, displayName, role, rfidTag, newPasswordHash string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if newPasswordHash != "" {
		_, err := d.sql.Exec(
			`UPDATE users SET display_name = ?, role = ?, rfid_tag = ?, password_hash = ? WHERE id = ?`,
			displayName, role, rfidTag, newPasswordHash, id,
		)
		return err
	}
	_, err := d.sql.Exec(
		`UPDATE users SET display_name = ?, role = ?, rfid_tag = ? WHERE id = ?`,
		displayName, role, rfidTag, id,
	)
	return err
}

func (d *DB) DeleteUser(id string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(`DELETE FROM users WHERE id = ?`, id)
	return err
}

func (d *DB) CreateSession(tokenHash, userID string, expires time.Time) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = d.sql.Exec(`UPDATE users SET last_login = ? WHERE id = ?`, now, userID)
	_, err := d.sql.Exec(
		`INSERT INTO auth_sessions (token_hash, user_id, expires_at, created_at, mfa) VALUES (?, ?, ?, ?, 0)`,
		tokenHash, userID, expires.UTC().Format(time.RFC3339), now,
	)
	return err
}

func (d *DB) GetUserBySessionHash(tokenHash string) (*domain.User, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	var u domain.User
	var expiresStr, createdStr string
	err := d.sql.QueryRow(
		`SELECT s.expires_at, u.id, u.username, u.role, u.display_name, u.rfid_tag, u.created_at, u.last_login
		 FROM auth_sessions s JOIN users u ON u.id = s.user_id WHERE s.token_hash = ?`, tokenHash,
	).Scan(&expiresStr, &u.ID, &u.Username, &u.Role, &u.DisplayName, &u.RFIDTag, &createdStr, &u.LastLogin)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if exp, err := time.Parse(time.RFC3339, expiresStr); err == nil && time.Now().UTC().After(exp) {
		return nil, nil
	}
	u.CreatedAt, _ = time.Parse(time.RFC3339, createdStr)
	return &u, nil
}

func (d *DB) DeleteSession(tokenHash string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(`DELETE FROM auth_sessions WHERE token_hash = ?`, tokenHash)
	return err
}

func (d *DB) InsertAPIKey(ak domain.APIKey) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(
		`INSERT INTO api_keys (id, name, key_hash, prefix, role, created_at, last_used) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		ak.ID, ak.Name, ak.KeyHash, ak.Prefix, ak.Role, ak.CreatedAt, ak.LastUsed,
	)
	return err
}

func (d *DB) GetAPIKeyByHash(keyHash string) (*domain.APIKey, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	var ak domain.APIKey
	err := d.sql.QueryRow(
		`SELECT id, name, key_hash, prefix, role, created_at, last_used FROM api_keys WHERE key_hash = ?`, keyHash,
	).Scan(&ak.ID, &ak.Name, &ak.KeyHash, &ak.Prefix, &ak.Role, &ak.CreatedAt, &ak.LastUsed)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return &ak, err
}

func (d *DB) TouchAPIKey(id string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(`UPDATE api_keys SET last_used = ? WHERE id = ?`, time.Now().UTC().Format(time.RFC3339), id)
	return err
}

func (d *DB) ListAPIKeys() ([]domain.APIKey, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.sql.Query(`SELECT id, name, prefix, role, created_at, last_used FROM api_keys ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.APIKey
	for rows.Next() {
		var ak domain.APIKey
		if err := rows.Scan(&ak.ID, &ak.Name, &ak.Prefix, &ak.Role, &ak.CreatedAt, &ak.LastUsed); err != nil {
			return nil, err
		}
		out = append(out, ak)
	}
	return out, nil
}

func (d *DB) DeleteAPIKey(id string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(`DELETE FROM api_keys WHERE id = ?`, id)
	return err
}

// --- Settings ---

func (d *DB) GetSettings() (map[string]string, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.sql.Query(`SELECT key, value FROM settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]string)
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, nil
}

func (d *DB) SetSetting(key, value string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(`INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}

// SaveRuntime gemmer motorens hukommelse (plan, styring, igangværende ladning), så en genstart ikke glemmer den.
func (d *DB) SaveRuntime(key, value string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(`INSERT INTO runtime_state (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`,
		key, value, time.Now().UTC().Format(time.RFC3339))
	return err
}

// LoadRuntime henter gemt hukommelse. Tom tekst betyder, at der ikke er noget gemt.
func (d *DB) LoadRuntime(key string) string {
	d.mu.RLock()
	defer d.mu.RUnlock()
	var v string
	_ = d.sql.QueryRow(`SELECT value FROM runtime_state WHERE key = ?`, key).Scan(&v)
	return v
}

func (d *DB) DeleteRuntime(key string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(`DELETE FROM runtime_state WHERE key = ?`, key)
	return err
}

// --- Vehicles ---

func (d *DB) ListVehicles() ([]domain.Vehicle, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.sql.Query(`
		SELECT id, name, model_key, model_name, body_style, capacity_kwh, chemistry,
		       COALESCE(vin,''), COALESCE(rfid_tag,''), COALESCE(priority,1),
		       charge_mode, COALESCE(default_charge_mode,''), COALESCE(plan_strategy,'daily'),
		       target_soc, min_soc, session_target_soc, ready_by, price_cap, cheap_price_limit,
		       COALESCE(bonus_soc,90), COALESCE(lfp_calibration_days,14),
		       week_plan_enabled, week_plan_json, COALESCE(smart_days_json,'{}'),
		       one_time_deadline, one_time_target_soc,
		       soc, range_km, plugged, charging, image_url, api_driver, ha_config_json,
		       commute_config_json, COALESCE(notify_morning_receipt,1), COALESCE(notify_evening_warning,1),
		       COALESCE(notify_cheap_fill,1), last_api_sync, supports_commands, color
		FROM vehicles ORDER BY priority ASC, name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Vehicle
	for rows.Next() {
		var v domain.Vehicle
		var mode string
		var wpEn, plugged, charging, cmds, nMorn, nEve, nCheap int
		var sessTgt, cheapLim, oneTgt, soc, rng sql.NullFloat64
		if err := rows.Scan(
			&v.ID, &v.Name, &v.ModelKey, &v.ModelName, &v.BodyStyle, &v.CapacityKwh, &v.Chemistry,
			&v.VIN, &v.RFIDTag, &v.Priority,
			&mode, &v.DefaultChargeMode, &v.PlanStrategy,
			&v.TargetSoc, &v.MinSoc, &sessTgt, &v.ReadyBy, &v.PriceCap, &cheapLim,
			&v.BonusSoc, &v.LFPCalibrationDays,
			&wpEn, &v.WeekPlanJSON, &v.SmartDaysJSON,
			&v.OneTimeDeadline, &oneTgt,
			&soc, &rng, &plugged, &charging, &v.ImageURL, &v.APIDriver, &v.HAConfigJSON,
			&v.CommuteConfigJSON, &nMorn, &nEve, &nCheap, &v.LastAPISync, &cmds, &v.Color,
		); err != nil {
			return nil, err
		}
		v.ChargeMode = domain.ChargeMode(mode)
		v.WeekPlanEnabled = wpEn != 0
		v.Plugged = plugged != 0
		v.Charging = charging != 0
		v.SupportsCommands = cmds != 0
		v.NotifyMorningReceipt = nMorn != 0
		v.NotifyEveningWarning = nEve != 0
		v.NotifyCheapFill = nCheap != 0
		if v.Priority <= 0 {
			v.Priority = 1
		}
		if v.BonusSoc <= 0 {
			v.BonusSoc = 90
		}
		if sessTgt.Valid {
			val := sessTgt.Float64
			v.SessionTargetSoc = &val
		}
		if cheapLim.Valid {
			val := cheapLim.Float64
			v.CheapPriceLimit = &val
		}
		if oneTgt.Valid {
			val := oneTgt.Float64
			v.OneTimeTargetSoc = &val
		}
		if soc.Valid {
			val := soc.Float64
			v.Soc = &val
		}
		if rng.Valid {
			val := rng.Float64
			v.RangeKm = &val
		}
		out = append(out, v)
	}
	return out, nil
}

func (d *DB) SaveVehicle(v domain.Vehicle) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if v.Priority <= 0 {
		v.Priority = 1
	}
	if v.PlanStrategy == "" {
		v.PlanStrategy = "daily"
	}
	if v.BonusSoc <= 0 {
		v.BonusSoc = 90
	}
	if v.WeekPlanJSON == "" {
		v.WeekPlanJSON = "{}"
	}
	if v.SmartDaysJSON == "" {
		v.SmartDaysJSON = "{}"
	}
	if v.HAConfigJSON == "" {
		v.HAConfigJSON = "{}"
	}
	if v.CommuteConfigJSON == "" {
		v.CommuteConfigJSON = "{}"
	}
	_, err := d.sql.Exec(`
		INSERT INTO vehicles (
			id, name, model_key, model_name, body_style, capacity_kwh, chemistry,
			vin, rfid_tag, priority, charge_mode, default_charge_mode, plan_strategy,
			target_soc, min_soc, session_target_soc, ready_by, price_cap, cheap_price_limit,
			bonus_soc, lfp_calibration_days, week_plan_enabled, week_plan_json, smart_days_json,
			one_time_deadline, one_time_target_soc,
			soc, range_km, plugged, charging, image_url, api_driver, ha_config_json,
			commute_config_json, notify_morning_receipt, notify_evening_warning, notify_cheap_fill,
			last_api_sync, supports_commands, color
		) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			name=excluded.name, model_key=excluded.model_key, model_name=excluded.model_name,
			body_style=excluded.body_style, capacity_kwh=excluded.capacity_kwh, chemistry=excluded.chemistry,
			vin=excluded.vin, rfid_tag=excluded.rfid_tag, priority=excluded.priority,
			charge_mode=excluded.charge_mode, default_charge_mode=excluded.default_charge_mode,
			plan_strategy=excluded.plan_strategy, target_soc=excluded.target_soc, min_soc=excluded.min_soc,
			session_target_soc=excluded.session_target_soc, ready_by=excluded.ready_by, price_cap=excluded.price_cap,
			cheap_price_limit=excluded.cheap_price_limit, bonus_soc=excluded.bonus_soc,
			lfp_calibration_days=excluded.lfp_calibration_days, week_plan_enabled=excluded.week_plan_enabled,
			week_plan_json=excluded.week_plan_json, smart_days_json=excluded.smart_days_json,
			one_time_deadline=excluded.one_time_deadline, one_time_target_soc=excluded.one_time_target_soc,
			soc=excluded.soc, range_km=excluded.range_km, plugged=excluded.plugged, charging=excluded.charging,
			image_url=excluded.image_url, api_driver=excluded.api_driver, ha_config_json=excluded.ha_config_json,
			commute_config_json=excluded.commute_config_json, notify_morning_receipt=excluded.notify_morning_receipt,
			notify_evening_warning=excluded.notify_evening_warning, notify_cheap_fill=excluded.notify_cheap_fill,
			last_api_sync=excluded.last_api_sync, supports_commands=excluded.supports_commands, color=excluded.color`,
		v.ID, v.Name, v.ModelKey, v.ModelName, v.BodyStyle, v.CapacityKwh, v.Chemistry,
		v.VIN, v.RFIDTag, v.Priority, string(v.ChargeMode), v.DefaultChargeMode, v.PlanStrategy,
		v.TargetSoc, v.MinSoc, nullFloat(v.SessionTargetSoc), v.ReadyBy, v.PriceCap, nullFloat(v.CheapPriceLimit),
		v.BonusSoc, v.LFPCalibrationDays, boolInt(v.WeekPlanEnabled), v.WeekPlanJSON, v.SmartDaysJSON,
		v.OneTimeDeadline, nullFloat(v.OneTimeTargetSoc),
		nullFloat(v.Soc), nullFloat(v.RangeKm), boolInt(v.Plugged), boolInt(v.Charging), v.ImageURL, v.APIDriver,
		v.HAConfigJSON, v.CommuteConfigJSON, boolInt(v.NotifyMorningReceipt), boolInt(v.NotifyEveningWarning),
		boolInt(v.NotifyCheapFill), v.LastAPISync, boolInt(v.SupportsCommands), v.Color,
	)
	return err
}

func (d *DB) DeleteVehicle(id string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(`DELETE FROM vehicles WHERE id = ?`, id)
	return err
}

func (d *DB) GetVehicleTelemetry(vehicleID string) (*domain.VehicleTelemetry, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	var t domain.VehicleTelemetry
	var awake int
	var locked, climate, sentry, defrost, isHome sql.NullInt64
	var inT, outT, drvT, odo, spd, lat, lon, hdg, lim, pwr sql.NullFloat64
	var detailsRaw string
	err := d.sql.QueryRow(`
		SELECT vehicle_id, awake, locked, climate_on, sentry_mode, defrost_on,
		       inside_temp_c, outside_temp_c, driver_temp_c, odometer_km, shift_state,
		       speed_kmh, latitude, longitude, heading, charge_limit_soc, charger_power_kw,
		       is_home, location_name, COALESCE(details_json, '{}'), updated_at
		FROM vehicle_telemetry WHERE vehicle_id = ?`, vehicleID,
	).Scan(
		&t.VehicleID, &awake, &locked, &climate, &sentry, &defrost,
		&inT, &outT, &drvT, &odo, &t.ShiftState, &spd, &lat, &lon, &hdg, &lim, &pwr,
		&isHome, &t.LocationName, &detailsRaw, &t.UpdatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	t.Awake = awake != 0
	t.Locked = ptrBool(locked)
	t.ClimateOn = ptrBool(climate)
	t.SentryMode = ptrBool(sentry)
	t.DefrostOn = ptrBool(defrost)
	t.IsHome = ptrBool(isHome)
	t.InsideTempC = ptrFloat(inT)
	t.OutsideTempC = ptrFloat(outT)
	t.DriverTempC = ptrFloat(drvT)
	t.OdometerKm = ptrFloat(odo)
	t.SpeedKmh = ptrFloat(spd)
	t.Latitude = ptrFloat(lat)
	t.Longitude = ptrFloat(lon)
	t.Heading = ptrFloat(hdg)
	t.ChargeLimitSoc = ptrFloat(lim)
	t.ChargerPowerKw = ptrFloat(pwr)
	if detailsRaw != "" && detailsRaw != "{}" {
		var det domain.VehicleDetails
		if json.Unmarshal([]byte(detailsRaw), &det) == nil {
			t.Details = &det
		}
	}
	return &t, nil
}

func (d *DB) SaveVehicleTelemetry(t domain.VehicleTelemetry) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	detailsRaw := "{}"
	if t.Details != nil {
		if b, err := json.Marshal(t.Details); err == nil {
			detailsRaw = string(b)
		}
	}
	_, err := d.sql.Exec(`
		INSERT INTO vehicle_telemetry (
			vehicle_id, awake, locked, climate_on, sentry_mode, defrost_on,
			inside_temp_c, outside_temp_c, driver_temp_c, odometer_km, shift_state,
			speed_kmh, latitude, longitude, heading, charge_limit_soc, charger_power_kw,
			is_home, location_name, details_json, updated_at
		) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(vehicle_id) DO UPDATE SET
			awake=excluded.awake, locked=excluded.locked, climate_on=excluded.climate_on,
			sentry_mode=excluded.sentry_mode, defrost_on=excluded.defrost_on,
			inside_temp_c=excluded.inside_temp_c, outside_temp_c=excluded.outside_temp_c,
			driver_temp_c=excluded.driver_temp_c, odometer_km=excluded.odometer_km,
			shift_state=excluded.shift_state, speed_kmh=excluded.speed_kmh,
			latitude=excluded.latitude, longitude=excluded.longitude,
			heading=excluded.heading, charge_limit_soc=excluded.charge_limit_soc, charger_power_kw=excluded.charger_power_kw,
			is_home=excluded.is_home, location_name=excluded.location_name,
			details_json=excluded.details_json, updated_at=excluded.updated_at`,
		t.VehicleID, boolInt(t.Awake), nullBool(t.Locked), nullBool(t.ClimateOn), nullBool(t.SentryMode), nullBool(t.DefrostOn),
		nullFloat(t.InsideTempC), nullFloat(t.OutsideTempC), nullFloat(t.DriverTempC), nullFloat(t.OdometerKm), t.ShiftState,
		nullFloat(t.SpeedKmh), nullFloat(t.Latitude), nullFloat(t.Longitude), nullFloat(t.Heading), nullFloat(t.ChargeLimitSoc), nullFloat(t.ChargerPowerKw),
		nullBool(t.IsHome), t.LocationName, detailsRaw, t.UpdatedAt,
	)
	return err
}

// --- Learned Charge Rates ---

func (d *DB) GetLearnedRates(vehicleID string) (map[int]domain.RateBand, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.sql.Query(`SELECT band, kw, samples FROM learned_charge_rates WHERE vehicle_id = ?`, vehicleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int]domain.RateBand)
	for rows.Next() {
		var rb domain.RateBand
		if err := rows.Scan(&rb.Band, &rb.Kw, &rb.Samples); err != nil {
			return nil, err
		}
		out[rb.Band] = rb
	}
	return out, nil
}

func (d *DB) SaveLearnedRate(vehicleID string, rb domain.RateBand) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(`
		INSERT INTO learned_charge_rates (vehicle_id, band, kw, samples, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(vehicle_id, band) DO UPDATE SET kw=excluded.kw, samples=excluded.samples, updated_at=excluded.updated_at`,
		vehicleID, rb.Band, rb.Kw, rb.Samples, time.Now().UTC().Format(time.RFC3339),
	)
	return err
}

// --- Active Plans ---

// UpdateVehicleLive gemmer kun målingerne fra bilen. Brugerens valg (tilstand, mål, klar kl.) røres aldrig,
// så et valg, der laves, mens bilen bliver spurgt, ikke bliver skrevet over.
func (d *DB) UpdateVehicleLive(v domain.Vehicle) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(`UPDATE vehicles SET soc=?, range_km=?, plugged=?, charging=?, last_api_sync=?, supports_commands=? WHERE id=?`,
		nullFloat(v.Soc), nullFloat(v.RangeKm), boolInt(v.Plugged), boolInt(v.Charging), v.LastAPISync, boolInt(v.SupportsCommands), v.ID)
	return err
}

// EndOneTimeMode sætter bilen tilbage til sin normale tilstand, men kun hvis den stadig står på den gamle.
func (d *DB) EndOneTimeMode(vehicleID, from, to string) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	res, err := d.sql.Exec(`UPDATE vehicles SET charge_mode=? WHERE id=? AND charge_mode=?`, to, vehicleID, from)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ClearSessionTarget fjerner målet, der kun gjaldt denne ene gang.
func (d *DB) ClearSessionTarget(vehicleID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(`UPDATE vehicles SET session_target_soc=NULL WHERE id=?`, vehicleID)
	return err
}

// ClearOneTimePlan fjerner engangs-afgangen, men kun den, der er udløbet.
func (d *DB) ClearOneTimePlan(vehicleID, deadline string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(`UPDATE vehicles SET one_time_deadline='', one_time_target_soc=NULL WHERE id=? AND one_time_deadline=?`, vehicleID, deadline)
	return err
}

func (d *DB) SaveActivePlan(vehicleID, mode string, targetSoc float64, deadline string, blocks []domain.PlanBlock) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	raw, _ := json.Marshal(blocks)
	_, err := d.sql.Exec(`
		INSERT INTO active_plans (vehicle_id, mode, target_soc, deadline, blocks_json, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(vehicle_id) DO UPDATE SET mode=excluded.mode, target_soc=excluded.target_soc,
		deadline=excluded.deadline, blocks_json=excluded.blocks_json, updated_at=excluded.updated_at`,
		vehicleID, mode, targetSoc, deadline, string(raw), time.Now().UTC().Format(time.RFC3339),
	)
	return err
}

func (d *DB) ClearActivePlan(vehicleID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(`DELETE FROM active_plans WHERE vehicle_id = ?`, vehicleID)
	return err
}

// --- Chargers ---

func (d *DB) ListChargers() ([]domain.Charger, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.sql.Query(`
		SELECT id, name, driver, config_json, max_current_a, min_current_a, phases,
		       supports_phase_switch, main_fuse_a, active_vehicle_id, circuit_id, enabled
		FROM chargers ORDER BY name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Charger
	for rows.Next() {
		var c domain.Charger
		var ps, en int
		if err := rows.Scan(
			&c.ID, &c.Name, &c.Driver, &c.ConfigJSON, &c.MaxCurrentA, &c.MinCurrentA, &c.Phases,
			&ps, &c.MainFuseA, &c.ActiveVehicleID, &c.CircuitID, &en,
		); err != nil {
			return nil, err
		}
		c.SupportsPhaseSwitch = ps != 0
		c.Enabled = en != 0
		out = append(out, c)
	}
	return out, nil
}

func (d *DB) SaveCharger(c domain.Charger) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(`
		INSERT INTO chargers (
			id, name, driver, config_json, max_current_a, min_current_a, phases,
			supports_phase_switch, main_fuse_a, active_vehicle_id, circuit_id, enabled
		) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			name=excluded.name, driver=excluded.driver, config_json=excluded.config_json,
			max_current_a=excluded.max_current_a, min_current_a=excluded.min_current_a,
			phases=excluded.phases, supports_phase_switch=excluded.supports_phase_switch,
			main_fuse_a=excluded.main_fuse_a, active_vehicle_id=excluded.active_vehicle_id,
			circuit_id=excluded.circuit_id, enabled=excluded.enabled`,
		c.ID, c.Name, c.Driver, c.ConfigJSON, c.MaxCurrentA, c.MinCurrentA, c.Phases,
		boolInt(c.SupportsPhaseSwitch), c.MainFuseA, c.ActiveVehicleID, c.CircuitID, boolInt(c.Enabled),
	)
	return err
}

func (d *DB) DeleteCharger(id string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(`DELETE FROM chargers WHERE id = ?`, id)
	return err
}

// --- Circuits ---

func (d *DB) ListCircuits() ([]domain.Circuit, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.sql.Query(`SELECT id, name, max_current_a, max_power_w, parent_id, created_at FROM circuits ORDER BY name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Circuit{}
	for rows.Next() {
		var c domain.Circuit
		if err := rows.Scan(&c.ID, &c.Name, &c.MaxCurrentA, &c.MaxPowerW, &c.ParentID, &c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

func (d *DB) SaveCircuit(c domain.Circuit) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if c.CreatedAt == "" {
		c.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	_, err := d.sql.Exec(`
		INSERT INTO circuits (id, name, max_current_a, max_power_w, parent_id, created_at)
		VALUES (?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET name=excluded.name, max_current_a=excluded.max_current_a,
		max_power_w=excluded.max_power_w, parent_id=excluded.parent_id`,
		c.ID, c.Name, c.MaxCurrentA, c.MaxPowerW, c.ParentID, c.CreatedAt,
	)
	return err
}

func (d *DB) DeleteCircuit(id string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(`DELETE FROM circuits WHERE id = ?`, id)
	return err
}

// --- Solar Sites ---

func (d *DB) ListSolarSites() ([]domain.SolarSite, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.sql.Query(`
		SELECT id, name, driver, template_id, config_json, battery_priority,
		       battery_grid_lock, cloud_buffer_s, export_price, enabled, created_at
		FROM solar_sites ORDER BY name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.SolarSite{}
	for rows.Next() {
		var s domain.SolarSite
		var gl, en int
		if err := rows.Scan(&s.ID, &s.Name, &s.Driver, &s.TemplateID, &s.ConfigJSON,
			&s.BatteryPriority, &gl, &s.CloudBufferS, &s.ExportPrice, &en, &s.CreatedAt); err != nil {
			return nil, err
		}
		s.BatteryGridLock = gl != 0
		s.Enabled = en != 0
		out = append(out, s)
	}
	return out, nil
}

func (d *DB) SaveSolarSite(s domain.SolarSite) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if s.CreatedAt == "" {
		s.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	if s.ConfigJSON == "" {
		s.ConfigJSON = "{}"
	}
	if s.BatteryPriority == "" {
		s.BatteryPriority = "car_first"
	}
	_, err := d.sql.Exec(`
		INSERT INTO solar_sites (
			id, name, driver, template_id, config_json, battery_priority,
			battery_grid_lock, cloud_buffer_s, export_price, enabled, created_at
		) VALUES (?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			name=excluded.name, driver=excluded.driver, template_id=excluded.template_id,
			config_json=excluded.config_json, battery_priority=excluded.battery_priority,
			battery_grid_lock=excluded.battery_grid_lock, cloud_buffer_s=excluded.cloud_buffer_s,
			export_price=excluded.export_price, enabled=excluded.enabled`,
		s.ID, s.Name, s.Driver, s.TemplateID, s.ConfigJSON, s.BatteryPriority,
		boolInt(s.BatteryGridLock), s.CloudBufferS, s.ExportPrice, boolInt(s.Enabled), s.CreatedAt,
	)
	return err
}

func (d *DB) DeleteSolarSite(id string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(`DELETE FROM solar_sites WHERE id = ?`, id)
	return err
}

// --- Sessions, Trips & History ---

func (d *DB) ListSessions(limit int) ([]domain.ChargeSession, error) {
	if limit <= 0 || limit > 2000 {
		limit = 200
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.sql.Query(`
		SELECT id, vehicle_id, vehicle_name, charger_id, charger_name, kind, started_at, ended_at,
		       kwh, cost, currency, solar_share_pct, start_soc, end_soc, location_name, note
		FROM charge_sessions ORDER BY started_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.ChargeSession
	for rows.Next() {
		var s domain.ChargeSession
		var s0, s1 sql.NullFloat64
		if err := rows.Scan(
			&s.ID, &s.VehicleID, &s.VehicleName, &s.ChargerID, &s.ChargerName, &s.Kind, &s.StartedAt, &s.EndedAt,
			&s.Kwh, &s.Cost, &s.Currency, &s.SolarSharePct, &s0, &s1, &s.LocationName, &s.Note,
		); err != nil {
			return nil, err
		}
		s.StartSoc = ptrFloat(s0)
		s.EndSoc = ptrFloat(s1)
		out = append(out, s)
	}
	return out, nil
}

func (d *DB) LatestHomeSession(vehicleID string) (*domain.ChargeSession, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	var s domain.ChargeSession
	var s0, s1 sql.NullFloat64
	err := d.sql.QueryRow(`
		SELECT id, vehicle_id, vehicle_name, charger_id, charger_name, kind, started_at, ended_at,
		       kwh, cost, currency, solar_share_pct, start_soc, end_soc, location_name, note
		FROM charge_sessions WHERE vehicle_id = ? AND kind = 'home' AND kwh >= 0.5
		ORDER BY started_at DESC LIMIT 1`, vehicleID,
	).Scan(
		&s.ID, &s.VehicleID, &s.VehicleName, &s.ChargerID, &s.ChargerName, &s.Kind, &s.StartedAt, &s.EndedAt,
		&s.Kwh, &s.Cost, &s.Currency, &s.SolarSharePct, &s0, &s1, &s.LocationName, &s.Note,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	s.StartSoc = ptrFloat(s0)
	s.EndSoc = ptrFloat(s1)
	return &s, nil
}

func (d *DB) ListTrips(limit int) ([]domain.Trip, error) {
	if limit <= 0 || limit > 2000 {
		limit = 200
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.sql.Query(`
		SELECT id, vehicle_id, vehicle_name, started_at, ended_at, distance_km,
		       start_odometer_km, end_odometer_km, start_soc, end_soc, outside_temp_c,
		       business, purpose, start_lat, start_lon, end_lat, end_lon
		FROM trips ORDER BY started_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Trip
	for rows.Next() {
		var t domain.Trip
		var biz int
		var o0, o1, s0, s1, temp, slat, slon, elat, elon sql.NullFloat64
		if err := rows.Scan(
			&t.ID, &t.VehicleID, &t.VehicleName, &t.StartedAt, &t.EndedAt, &t.DistanceKm,
			&o0, &o1, &s0, &s1, &temp, &biz, &t.Purpose, &slat, &slon, &elat, &elon,
		); err != nil {
			return nil, err
		}
		t.Business = biz != 0
		t.StartOdometerKm = ptrFloat(o0)
		t.EndOdometerKm = ptrFloat(o1)
		t.StartSoc = ptrFloat(s0)
		t.EndSoc = ptrFloat(s1)
		t.OutsideTempC = ptrFloat(temp)
		t.StartLat = ptrFloat(slat)
		t.StartLon = ptrFloat(slon)
		t.EndLat = ptrFloat(elat)
		t.EndLon = ptrFloat(elon)
		out = append(out, t)
	}
	return out, nil
}

func (d *DB) UpdateTripBusiness(id string, business bool, purpose string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(`UPDATE trips SET business = ?, purpose = ? WHERE id = ?`, boolInt(business), purpose, id)
	return err
}

func (d *DB) SaveSession(s domain.ChargeSession) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(`
		INSERT INTO charge_sessions(
			id, vehicle_id, vehicle_name, charger_id, charger_name, kind, started_at, ended_at,
			kwh, cost, currency, solar_share_pct, start_soc, end_soc, location_name, note
		) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			vehicle_id=excluded.vehicle_id, vehicle_name=excluded.vehicle_name,
			charger_id=excluded.charger_id, charger_name=excluded.charger_name,
			kind=excluded.kind, ended_at=excluded.ended_at,
			kwh=excluded.kwh, cost=excluded.cost, currency=excluded.currency,
			solar_share_pct=excluded.solar_share_pct,
			start_soc=COALESCE(charge_sessions.start_soc, excluded.start_soc),
			end_soc=COALESCE(excluded.end_soc, charge_sessions.end_soc),
			location_name=excluded.location_name, note=excluded.note`,
		s.ID, s.VehicleID, s.VehicleName, s.ChargerID, s.ChargerName, s.Kind, s.StartedAt, s.EndedAt,
		s.Kwh, s.Cost, s.Currency, s.SolarSharePct, nullFloat(s.StartSoc), nullFloat(s.EndSoc), s.LocationName, s.Note,
	)
	return err
}

func (d *DB) SaveTrip(t domain.Trip) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(`
		INSERT INTO trips(
			id, vehicle_id, vehicle_name, started_at, ended_at, distance_km,
			start_odometer_km, end_odometer_km, start_soc, end_soc, outside_temp_c,
			business, purpose, start_lat, start_lon, end_lat, end_lon
		) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			ended_at=excluded.ended_at, distance_km=excluded.distance_km,
			end_odometer_km=excluded.end_odometer_km, end_soc=excluded.end_soc,
			end_lat=excluded.end_lat, end_lon=excluded.end_lon`,
		t.ID, t.VehicleID, t.VehicleName, t.StartedAt, t.EndedAt, t.DistanceKm,
		nullFloat(t.StartOdometerKm), nullFloat(t.EndOdometerKm), nullFloat(t.StartSoc), nullFloat(t.EndSoc),
		nullFloat(t.OutsideTempC), boolInt(t.Business), t.Purpose,
		nullFloat(t.StartLat), nullFloat(t.StartLon), nullFloat(t.EndLat), nullFloat(t.EndLon),
	)
	if err != nil || len(t.Route) < 2 {
		return err
	}
	pts, err := json.Marshal(t.Route)
	if err != nil {
		return err
	}
	_, err = d.sql.Exec(`INSERT INTO trip_routes(trip_id, points_json) VALUES (?,?)
		ON CONFLICT(trip_id) DO UPDATE SET points_json=excluded.points_json`, t.ID, string(pts))
	return err
}

// AttachTripRoutes lægger den kørte vej på de ture, der har en.
func (d *DB) AttachTripRoutes(trips []domain.Trip) error {
	d.mu.RLock()
	defer d.mu.RUnlock()
	for i := range trips {
		var raw string
		err := d.sql.QueryRow(`SELECT points_json FROM trip_routes WHERE trip_id = ?`, trips[i].ID).Scan(&raw)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(raw), &trips[i].Route); err != nil {
			trips[i].Route = nil
		}
	}
	return nil
}

func (d *DB) HistoryOverview() (*domain.HistoryOverview, error) { return d.HistoryOverviewFor("") }

// HistoryOverviewFor er det samme for én bil. Tomt id = alle biler.
func (d *DB) HistoryOverviewFor(vehicleID string) (*domain.HistoryOverview, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	ov := &domain.HistoryOverview{Months: []domain.MonthSummary{}}
	_ = d.sql.QueryRow(`SELECT COUNT(*), COALESCE(SUM(kwh),0), COALESCE(SUM(cost),0) FROM charge_sessions WHERE ?1 = '' OR vehicle_id = ?1`, vehicleID).
		Scan(&ov.SessionsCount, &ov.TotalKwh, &ov.TotalCost)
	if ov.TotalKwh > 0.1 {
		ov.AvgPricePerKwh = ov.TotalCost / ov.TotalKwh
	}
	_ = d.sql.QueryRow(`SELECT COUNT(*), COALESCE(SUM(distance_km),0) FROM trips WHERE ?1 = '' OR vehicle_id = ?1`, vehicleID).
		Scan(&ov.TripsCount, &ov.TotalKm)

	byMonth := make(map[string]*domain.MonthSummary)
	sRows, err := d.sql.Query(`
		SELECT substr(started_at, 1, 7) AS m, COUNT(*), COALESCE(SUM(kwh),0), COALESCE(SUM(cost),0)
		FROM charge_sessions WHERE length(started_at) >= 7 AND (?1 = '' OR vehicle_id = ?1) GROUP BY m`, vehicleID)
	if err == nil {
		defer sRows.Close()
		for sRows.Next() {
			var m string
			var cnt int
			var kwh, cost float64
			if sRows.Scan(&m, &cnt, &kwh, &cost) == nil {
				avg := 0.0
				if kwh > 0.1 {
					avg = cost / kwh
				}
				byMonth[m] = &domain.MonthSummary{Month: m, Sessions: cnt, Kwh: kwh, Cost: cost, AvgPrice: avg}
			}
		}
	}
	tRows, err := d.sql.Query(`
		SELECT substr(started_at, 1, 7) AS m, COALESCE(SUM(distance_km),0)
		FROM trips WHERE length(started_at) >= 7 AND (?1 = '' OR vehicle_id = ?1) GROUP BY m`, vehicleID)
	if err == nil {
		defer tRows.Close()
		for tRows.Next() {
			var m string
			var km float64
			if tRows.Scan(&m, &km) == nil {
				ms := byMonth[m]
				if ms == nil {
					ms = &domain.MonthSummary{Month: m}
					byMonth[m] = ms
				}
				ms.DistanceKm = km
			}
		}
	}

	keys := make([]string, 0, len(byMonth))
	for k := range byMonth {
		keys = append(keys, k)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(keys)))
	for _, k := range keys {
		ov.Months = append(ov.Months, *byMonth[k])
	}
	return ov, nil
}

// LedgerStatBucket holder i dag / denne måned / i år / total energi og omkostning (til HA Energy & v1-compat).
type LedgerStatBucket struct {
	EnergyTodayKwh float64 `json:"energy_today_kwh"`
	CostToday      float64 `json:"cost_today"`
	EnergyMonthKwh float64 `json:"energy_month_kwh"`
	CostMonth      float64 `json:"cost_month"`
	EnergyYearKwh  float64 `json:"energy_year_kwh"`
	CostYear       float64 `json:"cost_year"`
	EnergyTotalKwh float64 `json:"energy_total_kwh"`
	CostTotal      float64 `json:"cost_total"`
}

// DailySocUse er de procent, bilen plejer at bruge på en dag med kørsel (den midterste dag de seneste fire uger).
// Der skal være mindst fem dage at regne på, ellers er svaret 0.
func (d *DB) DailySocUse(vehicleID string, now time.Time) float64 {
	rows, err := d.sql.Query(`SELECT substr(started_at,1,10), SUM(start_soc-end_soc) FROM trips
		WHERE vehicle_id=? AND started_at>=? AND start_soc>end_soc AND end_soc>0 GROUP BY 1`,
		vehicleID, now.UTC().AddDate(0, 0, -28).Format(time.RFC3339))
	if err != nil {
		return 0
	}
	defer rows.Close()
	var days []float64
	for rows.Next() {
		var day string
		var used float64
		if rows.Scan(&day, &used) == nil {
			days = append(days, used)
		}
	}
	if len(days) < 5 {
		return 0
	}
	sort.Float64s(days)
	return days[len(days)/2]
}

// LedgerStats beregner samlede og per-bil nøgletal for i dag, denne måned, i år og total.
func (d *DB) LedgerStats(nowLocal time.Time) (LedgerStatBucket, map[string]LedgerStatBucket) {
	today := nowLocal.Format("2006-01-02")
	month := nowLocal.Format("2006-01")
	year := nowLocal.Format("2006")

	var totals LedgerStatBucket
	byVeh := map[string]LedgerStatBucket{}

	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.sql.Query(`SELECT vehicle_id, started_at, kwh, cost FROM charge_sessions`)
	if err != nil {
		return totals, byVeh
	}
	defer rows.Close()

	add := func(b *LedgerStatBucket, started string, kwh, cost float64) {
		b.EnergyTotalKwh += kwh
		b.CostTotal += cost
		if strings.HasPrefix(started, year) {
			b.EnergyYearKwh += kwh
			b.CostYear += cost
		}
		if strings.HasPrefix(started, month) {
			b.EnergyMonthKwh += kwh
			b.CostMonth += cost
		}
		if strings.HasPrefix(started, today) {
			b.EnergyTodayKwh += kwh
			b.CostToday += cost
		}
	}

	for rows.Next() {
		var vid, started string
		var kwh, cost float64
		if rows.Scan(&vid, &started, &kwh, &cost) != nil {
			continue
		}
		add(&totals, started, kwh, cost)
		if vid != "" {
			b := byVeh[vid]
			add(&b, started, kwh, cost)
			byVeh[vid] = b
		}
	}

	roundB := func(b LedgerStatBucket) LedgerStatBucket {
		r2 := func(v float64) float64 { return float64(int(v*100+0.5)) / 100 }
		b.EnergyTodayKwh = r2(b.EnergyTodayKwh)
		b.CostToday = r2(b.CostToday)
		b.EnergyMonthKwh = r2(b.EnergyMonthKwh)
		b.CostMonth = r2(b.CostMonth)
		b.EnergyYearKwh = r2(b.EnergyYearKwh)
		b.CostYear = r2(b.CostYear)
		b.EnergyTotalKwh = r2(b.EnergyTotalKwh)
		b.CostTotal = r2(b.CostTotal)
		return b
	}
	totals = roundB(totals)
	for k, v := range byVeh {
		byVeh[k] = roundB(v)
	}
	return totals, byVeh
}

// --- Event Log ---

func (d *DB) AppendEvent(category, severity, entityID, message, reason, result string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, _ = d.sql.Exec(
		`INSERT INTO event_log (timestamp, category, severity, entity_id, message, reason, result) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		time.Now().UTC().Format(time.RFC3339), category, severity, entityID, message, reason, result,
	)
	// Hold loggen slank (seneste 2000 hændelser)
	_, _ = d.sql.Exec(`DELETE FROM event_log WHERE id NOT IN (SELECT id FROM event_log ORDER BY id DESC LIMIT 2000)`)
}

func (d *DB) ListEvents(limit int) ([]domain.EventLogEntry, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.sql.Query(`SELECT id, timestamp, category, severity, entity_id, message, reason, result FROM event_log ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.EventLogEntry
	for rows.Next() {
		var e domain.EventLogEntry
		if err := rows.Scan(&e.ID, &e.Timestamp, &e.Category, &e.Severity, &e.EntityID, &e.Message, &e.Reason, &e.Result); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

// --- Price Cache ---

func (d *DB) SavePrices(slots []domain.PriceSlot) error {
	if len(slots) == 0 {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	cutoff := time.Now().UTC().Add(-48 * time.Hour).Format(time.RFC3339)
	_, _ = tx.Exec(`DELETE FROM price_cache WHERE start_utc < ?`, cutoff)
	stmt, err := tx.Prepare(`
		INSERT INTO price_cache (start_utc, end_utc, price, estimated, co2) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(start_utc) DO UPDATE SET end_utc=excluded.end_utc, price=excluded.price,
		estimated=excluded.estimated, co2=excluded.co2`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	defer stmt.Close()
	for _, s := range slots {
		if _, err := stmt.Exec(s.Start.UTC().Format(time.RFC3339), s.End.UTC().Format(time.RFC3339), s.Price, boolInt(s.Estimated), nullFloat(s.CO2)); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func (d *DB) LoadPrices() ([]domain.PriceSlot, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.sql.Query(`SELECT start_utc, end_utc, price, estimated, co2 FROM price_cache ORDER BY start_utc ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.PriceSlot
	for rows.Next() {
		var st, en string
		var price float64
		var est int
		var co2 sql.NullFloat64
		if err := rows.Scan(&st, &en, &price, &est, &co2); err != nil {
			return nil, err
		}
		t0, err0 := time.Parse(time.RFC3339, st)
		t1, err1 := time.Parse(time.RFC3339, en)
		if err0 != nil || err1 != nil {
			continue
		}
		out = append(out, domain.PriceSlot{
			Start: t0, End: t1, Price: price, Estimated: est != 0, CO2: ptrFloat(co2),
		})
	}
	return out, nil
}

// --- Helpers ---

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func nullFloat(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

func nullBool(p *bool) any {
	if p == nil {
		return nil
	}
	return boolInt(*p)
}

func ptrFloat(n sql.NullFloat64) *float64 {
	if !n.Valid {
		return nil
	}
	v := n.Float64
	return &v
}

func ptrBool(n sql.NullInt64) *bool {
	if !n.Valid {
		return nil
	}
	v := n.Int64 != 0
	return &v
}

func FormatCountSummary(users, vehicles, chargers, sessions, trips int) string {
	return fmt.Sprintf("brugere=%d biler=%d ladere=%d sessioner=%d ture=%d", users, vehicles, chargers, sessions, trips)
}
