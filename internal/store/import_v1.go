package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
	_ "modernc.org/sqlite"
)

// ImportSummary opsummerer hvad der blev importeret fra en v1-database (read-only).
type ImportSummary struct {
	Users        int `json:"users"`
	APIKeys      int `json:"api_keys"`
	Settings     int `json:"settings"`
	Vehicles     int `json:"vehicles"`
	Chargers     int `json:"chargers"`
	Sessions     int `json:"sessions"`
	Trips        int `json:"trips"`
	Telemetry    int `json:"telemetry"`
	LearnedBands int `json:"learned_bands"`
}

// ImportFromV1 læser en eksisterende EV Ledger v1 SQLite-fil (read-only) ind i v2's rene relationsskema.
// Tvinger ALTID dry_run=1 ved import, så v2 aldrig sender kommandoer til ladeboks/bil uden eksplicit brugervalg.
func (d *DB) ImportFromV1(v1DBPath string) (*ImportSummary, error) {
	src, err := sql.Open("sqlite", fmt.Sprintf("file:%s?mode=ro", v1DBPath))
	if err != nil {
		return nil, fmt.Errorf("åbn v1-database: %w", err)
	}
	defer src.Close()

	sum := &ImportSummary{}

	// 1. Brugere (bevarer scrypt password-hashes så brugerens v1-login virker direkte!)
	if rows, err := src.Query(`SELECT id, username, password_hash, role, COALESCE(display_name,''), COALESCE(rfid_tag,''), COALESCE(created_at,''), COALESCE(last_login,'') FROM users`); err == nil {
		for rows.Next() {
			var id, un, ph, role, dn, rfid, ca, ll string
			if rows.Scan(&id, &un, &ph, &role, &dn, &rfid, &ca, &ll) == nil {
				d.mu.Lock()
				_, e := d.sql.Exec(`INSERT OR REPLACE INTO users (id, username, password_hash, role, display_name, rfid_tag, created_at, last_login) VALUES (?,?,?,?,?,?,?,?)`,
					id, un, ph, role, dn, rfid, ca, ll)
				d.mu.Unlock()
				if e == nil {
					sum.Users++
				}
			}
		}
		rows.Close()
	}

	// 2. API-nøgler (SHA-256 hashes er 100 % kompatible)
	if rows, err := src.Query(`SELECT id, name, key_hash, prefix, role, COALESCE(created_at,''), COALESCE(last_used,'') FROM api_keys`); err == nil {
		for rows.Next() {
			var id, name, kh, pref, role, ca, lu string
			if rows.Scan(&id, &name, &kh, &pref, &role, &ca, &lu) == nil {
				d.mu.Lock()
				_, e := d.sql.Exec(`INSERT OR REPLACE INTO api_keys (id, name, key_hash, prefix, role, created_at, last_used) VALUES (?,?,?,?,?,?,?)`,
					id, name, kh, pref, role, ca, lu)
				d.mu.Unlock()
				if e == nil {
					sum.APIKeys++
				}
			}
		}
		rows.Close()
	}

	// 3. Indstillinger (undtagen hemmelige v1-krypterede blobs der hører til v1's Fernet-nøgle)
	if rows, err := src.Query(`SELECT key, value FROM settings`); err == nil {
		for rows.Next() {
			var k, v string
			if rows.Scan(&k, &v) == nil {
				if strings.HasPrefix(v, "enc:") {
					continue
				}
				if d.SetSetting(k, v) == nil {
					sum.Settings++
				}
			}
		}
		rows.Close()
	}
	// SIKKERHEDSKRAV: v2 starter ALTID i Dry-Run (Shadow-mode) ved import!
	_ = d.SetSetting("dry_run", "1")
	_ = d.SetSetting("imported_from_v1_at", time.Now().UTC().Format(time.RFC3339))

	// 4. Biler
	if rows, err := src.Query(`
		SELECT id, name, COALESCE(model_key,'custom'), COALESCE(body_style,'sedan'),
		       COALESCE(capacity_kwh,60), COALESCE(chemistry,'nmc'), COALESCE(charge_mode,'smart'),
		       COALESCE(target_soc,80), COALESCE(min_soc,20), session_target_soc,
		       COALESCE(ready_by,'07:00'), COALESCE(price_cap,2.0), cheap_price_limit,
		       COALESCE(week_plan_enabled,0), COALESCE(week_plan,'{}'), COALESCE(one_time_deadline,''), one_time_target_soc,
		       soc, range_km, COALESCE(plugged,0), COALESCE(charging,0),
		       COALESCE(image_url,''), COALESCE(api_driver,'manual'), COALESCE(ha_config,'{}'),
		       COALESCE(commute_config,'{}'), COALESCE(last_api_sync,''), COALESCE(color,'#38bdf8')
		FROM vehicles`); err == nil {
		for rows.Next() {
			var v domain.Vehicle
			var mode string
			var wpEn, plugged, charging int
			var sessTgt, cheapLim, oneTgt, soc, rng sql.NullFloat64
			if rows.Scan(
				&v.ID, &v.Name, &v.ModelKey, &v.BodyStyle,
				&v.CapacityKwh, &v.Chemistry, &mode,
				&v.TargetSoc, &v.MinSoc, &sessTgt,
				&v.ReadyBy, &v.PriceCap, &cheapLim,
				&wpEn, &v.WeekPlanJSON, &v.OneTimeDeadline, &oneTgt,
				&soc, &rng, &plugged, &charging,
				&v.ImageURL, &v.APIDriver, &v.HAConfigJSON,
				&v.CommuteConfigJSON, &v.LastAPISync, &v.Color,
			) == nil {
				v.ChargeMode, v.DefaultChargeMode = domain.ChargeMode(mode), string(domain.ModeSmart)
				switch v.ChargeMode {
				case domain.ModePriceCap:
					v.DefaultChargeMode = mode
				case domain.ModeSmart, domain.ModeNow, domain.ModePause, domain.ModeOff, domain.ModeManual:
				default: // Solladning findes ikke i v2
					v.ChargeMode = domain.ModeSmart
				}
				v.ModelName = prettyModelName(v.ModelKey)
				v.WeekPlanEnabled = wpEn != 0
				v.Plugged = plugged != 0
				v.Charging = charging != 0
				v.SessionTargetSoc = ptrFloat(sessTgt)
				v.CheapPriceLimit = ptrFloat(cheapLim)
				v.OneTimeTargetSoc = ptrFloat(oneTgt)
				v.Soc = ptrFloat(soc)
				v.RangeKm = ptrFloat(rng)
				v.SupportsCommands = strings.Contains(strings.ToLower(v.APIDriver), "tesla") || strings.Contains(strings.ToLower(v.HAConfigJSON), "lock")
				if d.SaveVehicle(v) == nil {
					sum.Vehicles++
				}
			}
		}
		rows.Close()
	}

	// 5. Ladere
	if rows, err := src.Query(`
		SELECT id, name, COALESCE(driver,'simulator'), COALESCE(config,'{}'),
		       COALESCE(max_current,16), COALESCE(min_current,6), COALESCE(phases,3),
		       COALESCE(supports_phase_switch,0), COALESCE(main_fuse_a,25),
		       COALESCE(active_vehicle_id,''), COALESCE(circuit_id,''), COALESCE(enabled,1)
		FROM chargers`); err == nil {
		for rows.Next() {
			var c domain.Charger
			var ps, en int
			if rows.Scan(&c.ID, &c.Name, &c.Driver, &c.ConfigJSON, &c.MaxCurrentA, &c.MinCurrentA, &c.Phases, &ps, &c.MainFuseA, &c.ActiveVehicleID, &c.CircuitID, &en) == nil {
				c.SupportsPhaseSwitch = ps != 0
				c.Enabled = en != 0
				if d.SaveCharger(c) == nil {
					sum.Chargers++
				}
			}
		}
		rows.Close()
	}

	// 5b. Sikringsgrupper (circuits)
	if rows, err := src.Query(`SELECT id, name, COALESCE(max_current_a,25), COALESCE(max_power_w,0), COALESCE(parent_id,''), COALESCE(created_at,'') FROM circuits`); err == nil {
		for rows.Next() {
			var c domain.Circuit
			if rows.Scan(&c.ID, &c.Name, &c.MaxCurrentA, &c.MaxPowerW, &c.ParentID, &c.CreatedAt) == nil {
				_ = d.SaveCircuit(c)
			}
		}
		rows.Close()
	}

	// 5c. Solceller & Målere (solar_sites)
	if rows, err := src.Query(`SELECT id, name, COALESCE(driver,'ha_bridge'), COALESCE(template_id,''), COALESCE(config,'{}'), COALESCE(battery_priority,'car_first'), COALESCE(battery_grid_lock,1), COALESCE(cloud_buffer_s,180), COALESCE(export_price,0), COALESCE(enabled,1), COALESCE(created_at,'') FROM solar_sites`); err == nil {
		for rows.Next() {
			var s domain.SolarSite
			var gl, en int
			if rows.Scan(&s.ID, &s.Name, &s.Driver, &s.TemplateID, &s.ConfigJSON, &s.BatteryPriority, &gl, &s.CloudBufferS, &s.ExportPrice, &en, &s.CreatedAt) == nil {
				if strings.HasPrefix(s.ConfigJSON, "enc:") {
					s.ConfigJSON = "{}"
				}
				s.BatteryGridLock = gl != 0
				s.Enabled = en != 0
				_ = d.SaveSolarSite(s)
			}
		}
		rows.Close()
	}

	// 6. Ladesessioner
	if rows, err := src.Query(`
		SELECT id, COALESCE(vehicle_id,''), COALESCE(vehicle_name,''), COALESCE(charger_id,''), COALESCE(charger_name,''),
		       COALESCE(kind,'home'), started_at, COALESCE(ended_at,''), COALESCE(kwh,0), COALESCE(cost,0),
		       COALESCE(currency,'DKK'), COALESCE(solar_share_pct,0), start_soc, end_soc, COALESCE(location_name,''), COALESCE(note,'')
		FROM charge_sessions`); err == nil {
		for rows.Next() {
			var s domain.ChargeSession
			var s0, s1 sql.NullFloat64
			if rows.Scan(&s.ID, &s.VehicleID, &s.VehicleName, &s.ChargerID, &s.ChargerName, &s.Kind, &s.StartedAt, &s.EndedAt,
				&s.Kwh, &s.Cost, &s.Currency, &s.SolarSharePct, &s0, &s1, &s.LocationName, &s.Note) == nil {
				d.mu.Lock()
				_, e := d.sql.Exec(`
					INSERT OR REPLACE INTO charge_sessions (id, vehicle_id, vehicle_name, charger_id, charger_name, kind, started_at, ended_at, kwh, cost, currency, solar_share_pct, start_soc, end_soc, location_name, note)
					VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
					s.ID, s.VehicleID, s.VehicleName, s.ChargerID, s.ChargerName, s.Kind, s.StartedAt, s.EndedAt,
					s.Kwh, s.Cost, s.Currency, s.SolarSharePct, s0, s1, s.LocationName, s.Note)
				d.mu.Unlock()
				if e == nil {
					sum.Sessions++
				}
			}
		}
		rows.Close()
	}

	// 7. Køreture
	if rows, err := src.Query(`
		SELECT id, COALESCE(vehicle_id,''), COALESCE(vehicle_name,''), started_at, COALESCE(ended_at,''),
		       COALESCE(distance_km,0), start_odometer_km, end_odometer_km, start_soc, end_soc, outside_temp_c,
		       COALESCE(is_business,0), COALESCE(business_purpose,''), start_lat, start_lon, end_lat, end_lon
		FROM trips`); err == nil {
		for rows.Next() {
			var id, vid, vn, st, en, purp string
			var dist float64
			var biz int
			var o0, o1, s0, s1, tmp, slat, slon, elat, elon sql.NullFloat64
			if rows.Scan(&id, &vid, &vn, &st, &en, &dist, &o0, &o1, &s0, &s1, &tmp, &biz, &purp, &slat, &slon, &elat, &elon) == nil {
				d.mu.Lock()
				_, e := d.sql.Exec(`
					INSERT OR REPLACE INTO trips (id, vehicle_id, vehicle_name, started_at, ended_at, distance_km, start_odometer_km, end_odometer_km, start_soc, end_soc, outside_temp_c, business, purpose, start_lat, start_lon, end_lat, end_lon)
					VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
					id, vid, vn, st, en, dist, o0, o1, s0, s1, tmp, biz, purp, slat, slon, elat, elon)
				d.mu.Unlock()
				if e == nil {
					sum.Trips++
				}
			}
		}
		rows.Close()
	}

	// 8. Migrér kv_archive JSON-blobs (veh_tel_* og charge_rate:*) ind i rigtige typede v2-tabeller!
	if rows, err := src.Query(`SELECT key, value FROM kv_archive`); err == nil {
		for rows.Next() {
			var k, val string
			if rows.Scan(&k, &val) != nil {
				continue
			}
			if strings.HasPrefix(k, "veh_tel_") {
				vid := strings.TrimPrefix(k, "veh_tel_")
				var m map[string]any
				if json.Unmarshal([]byte(val), &m) == nil {
					tel := domain.VehicleTelemetry{
						VehicleID:      vid,
						Awake:          asBool(m["awake"]),
						Locked:         asBoolPtr(m["locked"]),
						ClimateOn:      asBoolPtr(m["climate_on"]),
						SentryMode:     asBoolPtr(m["sentry_mode"]),
						DefrostOn:      asBoolPtr(m["defrost_on"]),
						InsideTempC:    asFloatPtr(m["inside_temp_c"]),
						OutsideTempC:   asFloatPtr(m["outside_temp_c"]),
						DriverTempC:    asFloatPtr(m["driver_temp_c"]),
						OdometerKm:     asFloatPtr(m["odometer_km"]),
						ShiftState:     asStr(m["shift_state"]),
						SpeedKmh:       asFloatPtr(m["speed_kmh"]),
						Latitude:       asFloatPtr(m["latitude"]),
						Longitude:      asFloatPtr(m["longitude"]),
						ChargeLimitSoc: asFloatPtr(m["charge_limit_soc"]),
						ChargerPowerKw: asFloatPtr(m["charger_power_kw"]),
						IsHome:         asBoolPtr(m["is_home"]),
						LocationName:   asStr(m["location_name"]),
						UpdatedAt:      time.Now().UTC().Format(time.RFC3339),
					}
					if d.SaveVehicleTelemetry(tel) == nil {
						sum.Telemetry++
					}
				}
			} else if strings.HasPrefix(k, "charge_rate:") {
				vid := strings.TrimPrefix(k, "charge_rate:")
				var m map[string]struct {
					Kw float64 `json:"kw"`
					N  int     `json:"n"`
				}
				if json.Unmarshal([]byte(val), &m) == nil {
					for bStr, item := range m {
						if b, err := strconv.Atoi(bStr); err == nil && item.N > 0 && item.Kw > 0.5 {
							if d.SaveLearnedRate(vid, domain.RateBand{Band: b, Kw: item.Kw, Samples: item.N}) == nil {
								sum.LearnedBands++
							}
						}
					}
				}
			}
		}
		rows.Close()
	}

	d.AppendEvent("system", "info", "", "Importerede data fra EV Ledger v1 (prøvekørsel er slået til)", "import_v1",
		FormatCountSummary(sum.Users, sum.Vehicles, sum.Chargers, sum.Sessions, sum.Trips))
	return sum, nil
}

func prettyModelName(key string) string {
	switch strings.ToLower(key) {
	case "tesla_model_3_rwd", "tesla_model_3_rwd_lfp", "tesla_m3_rwd_lfp_60", "tesla_m3_rwd":
		return "Tesla Model 3 RWD"
	case "tesla_model_3_awd", "tesla_model_3_lr", "tesla_m3_lr":
		return "Tesla Model 3 Long Range"
	case "tesla_model_y_rwd", "tesla_my_rwd":
		return "Tesla Model Y RWD"
	case "tesla_model_y_lr", "tesla_my_lr":
		return "Tesla Model Y Long Range"
	default:
		s := strings.ReplaceAll(key, "_", " ")
		if s == "" || s == "custom" {
			return "Elbil"
		}
		return strings.ToUpper(s[:1]) + s[1:]
	}
}

func asStr(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func asBool(v any) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	if f, ok := v.(float64); ok {
		return f != 0
	}
	return false
}

func asBoolPtr(v any) *bool {
	if v == nil {
		return nil
	}
	b := asBool(v)
	return &b
}

func asFloatPtr(v any) *float64 {
	if f, ok := v.(float64); ok {
		return &f
	}
	return nil
}
