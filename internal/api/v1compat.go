package api

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
)

// registerV1Compat monterer 100% v1-kompatible REST/SSE-endpoints under /api/*,
// så både den native iPhone-app (evledger-ios), Home Assistant-integrationen (145 entiteter)
// og Kontrolrum/MCP-værktøjer kan tale direkte med EV Ledger v2 uden omskrivning!
func (s *Server) registerV1Compat(mux *http.ServeMux) {
	// Auth & API-nøgler
	mux.HandleFunc("GET /api/auth/me", s.handleAuthMe)
	mux.HandleFunc("POST /api/auth/setup", s.handleAuthSetup)
	mux.HandleFunc("POST /api/auth/login", s.handleAuthLogin)
	mux.HandleFunc("POST /api/auth/logout", s.handleAuthLogout)
	mux.HandleFunc("GET /api/api-keys", s.requireAdmin(s.handleListAPIKeys))
	mux.HandleFunc("POST /api/api-keys", s.requireAdmin(s.handleCreateAPIKey))
	mux.HandleFunc("DELETE /api/api-keys/{id}", s.requireAdmin(s.handleDeleteAPIKey))

	// Live state, priser, SSE, checks, regnskab
	mux.HandleFunc("GET /api/state", s.requireAuth(s.handleV1State))
	mux.HandleFunc("GET /api/prices", s.requireAuth(s.handleV1Prices))
	mux.HandleFunc("GET /api/events", s.requireAuth(s.handleSSE))
	mux.HandleFunc("GET /api/sessions", s.requireAuth(s.handleSessions))
	mux.HandleFunc("GET /api/trips", s.requireAuth(s.handleTrips))
	mux.HandleFunc("PATCH /api/trips/{id}", s.requireWriter(s.handlePatchTrip))
	mux.HandleFunc("GET /api/history/summary", s.requireAuth(s.handleV1HistorySummary))
	mux.HandleFunc("GET /api/checks", s.requireAuth(s.handleV1Checks))
	mux.HandleFunc("GET /api/export/sessions.csv", s.requireAuth(s.handleExportSessionsCSV))
	mux.HandleFunc("GET /api/system/update/check", s.requireAuth(s.handleV1UpdateCheck))

	// Bil-, ladeboks-, indstillings- og HA-styringsendpoints
	mux.HandleFunc("GET /api/vehicles", s.requireAuth(s.handleListVehicles))
	mux.HandleFunc("POST /api/vehicles", s.requireAdmin(s.handleCreateVehicle))
	mux.HandleFunc("PATCH /api/vehicles/{id}", s.requireWriter(s.handlePatchVehicle))
	mux.HandleFunc("DELETE /api/vehicles/{id}", s.requireAdmin(s.handleDeleteVehicle))
	mux.HandleFunc("POST /api/vehicles/{id}/command", s.requireWriter(s.handleVehicleCommand))
	mux.HandleFunc("POST /api/vehicles/{id}/sync", s.requireWriter(s.handleV1VehicleSync))
	mux.HandleFunc("POST /api/vehicles/{id}/cheap-fill", s.requireWriter(s.handleV1CheapFill))
	mux.HandleFunc("GET /api/vehicles/{id}/climate-plan", s.requireAuth(s.handleGetClimatePlan))
	mux.HandleFunc("POST /api/vehicles/{id}/climate-plan", s.requireWriter(s.handleUpdateClimatePlan))
	mux.HandleFunc("PATCH /api/vehicles/{id}/climate-plan", s.requireWriter(s.handleUpdateClimatePlan))

	mux.HandleFunc("GET /api/chargers", s.requireAuth(s.handleListChargers))
	mux.HandleFunc("POST /api/chargers", s.requireAdmin(s.handleCreateCharger))
	mux.HandleFunc("PATCH /api/chargers/{id}", s.requireWriter(s.handlePatchChargerFull))
	mux.HandleFunc("DELETE /api/chargers/{id}", s.requireAdmin(s.handleDeleteCharger))
	mux.HandleFunc("POST /api/chargers/{id}/zaptec/command", s.requireWriter(s.handleV1ZaptecCommand))
	mux.HandleFunc("POST /api/guest/start", s.requireWriter(s.handleGuestStart))
	mux.HandleFunc("POST /api/guest/stop", s.requireWriter(s.handleGuestStop))

	mux.HandleFunc("GET /api/circuits", s.requireAuth(s.handleListCircuits))
	mux.HandleFunc("POST /api/circuits", s.requireAdmin(s.handleCreateCircuit))
	mux.HandleFunc("DELETE /api/circuits/{id}", s.requireAdmin(s.handleDeleteCircuit))

	mux.HandleFunc("GET /api/solar", s.requireAuth(s.handleListSolar))
	mux.HandleFunc("POST /api/solar", s.requireAdmin(s.handleCreateSolar))
	mux.HandleFunc("PATCH /api/solar/{id}", s.requireAdmin(s.handlePatchSolar))
	mux.HandleFunc("DELETE /api/solar/{id}", s.requireAdmin(s.handleDeleteSolar))

	mux.HandleFunc("GET /api/users", s.requireAdmin(s.handleListUsers))
	mux.HandleFunc("POST /api/users", s.requireAdmin(s.handleCreateUser))
	mux.HandleFunc("PATCH /api/users/{id}", s.requireAdmin(s.handlePatchUser))
	mux.HandleFunc("DELETE /api/users/{id}", s.requireAdmin(s.handleDeleteUser))

	mux.HandleFunc("GET /api/settings", s.requireAdmin(s.handleGetFullSettings))
	mux.HandleFunc("PUT /api/settings", s.requireAdmin(s.handlePatchFullSettings))
	mux.HandleFunc("PATCH /api/settings", s.requireAdmin(s.handlePatchFullSettings))
	mux.HandleFunc("POST /api/prices/stromligning/discover", s.requireAdmin(s.handleStromligningDiscover))
	mux.HandleFunc("POST /api/ha/test", s.requireAdmin(s.handleHATest))
	mux.HandleFunc("POST /api/selftest", s.requireAdmin(s.handleSelftest))
	mux.HandleFunc("GET /api/remote-access/status", s.requireAdmin(s.handleRemoteAccessStatus))
	mux.HandleFunc("GET /api/backup/list", s.requireAdmin(s.handleBackupList))
	mux.HandleFunc("POST /api/backup/now", s.requireAdmin(s.handleBackupNow))
	mux.HandleFunc("GET /api/backup/download", s.requireAdmin(s.handleBackupDownload))
	mux.HandleFunc("GET /api/export/trips.csv", s.requireAuth(s.handleExportTripsCSV))
	mux.HandleFunc("POST /api/ha-bridge/push", s.requireWriter(s.handleV1HABridgePush))
	mux.HandleFunc("POST /api/checks/{id}/fix", s.requireWriter(s.handleV1FixCheck))
	mux.HandleFunc("GET /api/map/chargers", s.requireAuth(s.handleMapChargers))
	mux.HandleFunc("POST /api/map/chargers/refresh", s.requireWriter(s.handleMapChargersRefresh))
	mux.HandleFunc("GET /api/map/trips", s.requireAuth(s.handleMapTrips))
}

func copenhagenNow() time.Time {
	loc, err := time.LoadLocation("Europe/Copenhagen")
	if err != nil {
		return time.Now()
	}
	return time.Now().In(loc)
}

func deriveV1ChargeStatus(vv domain.VehicleView) string {
	if vv.Status.Code == "guest_charging" { // Det er gæstens bil, der lader, ikke denne
		return "idle"
	}
	return v1Status(vv.Status.Code)
}

// v1Status oversætter til de ord, Home Assistant allerede kender. Alt andet bliver til "idle", og sætningen forklarer resten.
func v1Status(code string) string {
	switch code {
	case "not_plugged", "scheduled_charging", "user_started", "deadline_guard", "target_reached", "waiting_cheap", "manual", "charging_now":
		return code
	case "waiting_trip":
		return "waiting_cheap"
	case "stopped", "stopping", "guest_hold":
		return "paused"
	case "disabled":
		return "manual"
	case "guest_charging", "away_charging":
		return "charging_now"
	}
	return "idle"
}

// v1Mode: Home Assistant kalder Stop for "off".
func v1Mode(m domain.ChargeMode) string {
	if m == domain.ModePause {
		return string(domain.ModeOff)
	}
	return string(m)
}

// chargeNeed: rækker batteriet til den kørsel, bilen plejer at have, ned til den reserve, der er valgt?
// charge_now er under reserven, charge_tonight rækker ikke til i morgen, og wait kan vente days dage.
func (s *Server) chargeNeed(v domain.Vehicle, now time.Time) (enabled bool, action string, days int) {
	var cfg struct {
		Enabled     bool    `json:"enabled"`
		ComfortSoc  float64 `json:"comfort_soc"`
		RoundTripKm float64 `json:"round_trip_km"`
		WhPerKm     float64 `json:"wh_per_km"`
	}
	_ = json.Unmarshal([]byte(v.CommuteConfigJSON), &cfg)
	if !cfg.Enabled || v.Soc == nil {
		return false, "wait", 0
	}
	perDay := s.db.DailySocUse(v.ID, now)
	if perDay == 0 && cfg.RoundTripKm > 0 && v.CapacityKwh > 0 {
		if cfg.WhPerKm <= 0 {
			cfg.WhPerKm = 180
		}
		perDay = cfg.RoundTripKm * cfg.WhPerKm / 1000 / v.CapacityKwh * 100
	}
	if perDay <= 0 {
		return false, "wait", 0
	}
	spare := *v.Soc - cfg.ComfortSoc
	if spare < 0 {
		return true, "charge_now", 0
	}
	if days = min(7, int(spare/perDay)); days == 0 {
		return true, "charge_tonight", 0
	}
	return true, "wait", days
}

func (s *Server) handleV1State(w http.ResponseWriter, _ *http.Request, _ *domain.User) {
	st := s.eng.State()
	settings, _ := s.db.GetSettings()
	refundEnabled := settings["refund_enabled"] == "1" || strings.EqualFold(settings["refund_enabled"], "true")
	refundRate, _ := strconv.ParseFloat(settings["refund_rate_kr"], 64)

	totals, byVeh := s.db.LedgerStats(copenhagenNow())

	vehMap := make(map[string]any, len(st.Vehicles))
	for _, vv := range st.Vehicles {
		v := vv.Vehicle
		var nextStart, nextEnd any
		if len(vv.Blocks) > 0 {
			nextStart = vv.Blocks[0].Start.UTC().Format(time.RFC3339)
			nextEnd = vv.Blocks[0].End.UTC().Format(time.RFC3339)
		}
		blocks := make([]map[string]any, 0, len(vv.Blocks))
		for _, b := range vv.Blocks {
			blocks = append(blocks, map[string]any{
				"start":     b.Start.UTC().Format(time.RFC3339),
				"end":       b.End.UTC().Format(time.RFC3339),
				"kwh":       b.Kwh,
				"cost":      b.Cost,
				"kw":        b.Kw,
				"amps":      b.Amps,
				"throttled": b.Throttled,
			})
		}

		var commuteAdvice any
		if vv.Assistant != nil {
			enabled, action, days := s.chargeNeed(v, copenhagenNow())
			commuteAdvice = map[string]any{
				"enabled":        enabled,
				"action":         action,
				"can_wait_days":  days,
				"summary":        vv.Assistant.Headline,
				"recommendation": vv.Assistant.Detail,
				"lfp_tip":        vv.Assistant.LFPTip,
				"best_day_label": vv.Assistant.BestWindowText,
				"best_price":     vv.Assistant.BestPrice,
				"savings_kr":     vv.Assistant.SavingsKr,
			}
		}

		isPlugged := v.Plugged || v.Charging
		var chargeReport any
		if vv.ChargeReport != nil && isPlugged && vv.Status.Code == "target_reached" {
			r := vv.ChargeReport
			chargeReport = map[string]any{
				"session_id":   r.SessionID,
				"vehicle_name": r.VehicleName,
				"started_at":   r.StartedAt,
				"finished_at":  r.FinishedAt,
				"soc_start":    r.SocStart,
				"soc_end":      r.SocEnd,
				"kwh":          r.Kwh,
				"cost":         r.Cost,
				"avg_price":    r.AvgPrice,
				"saved":        r.SavedKr,
				"currency":     r.Currency,
				"reached":      true,
			}
		}

		var commuteCfg any = map[string]any{}
		if v.CommuteConfigJSON != "" {
			var parsed map[string]any
			if json.Unmarshal([]byte(v.CommuteConfigJSON), &parsed) == nil {
				commuteCfg = parsed
			}
		}

		resolvedImg := v.ImageURL
		if isPlugged && strings.HasPrefix(v.ImageURL, "/api/uploads/") {
			ext := filepath.Ext(v.ImageURL)
			base := strings.TrimSuffix(filepath.Base(v.ImageURL), ext)
			if !strings.HasSuffix(base, "_charging") {
				cand := base + "_charging" + ext
				if _, err := os.Stat(filepath.Join(s.uploadsDir, cand)); err == nil {
					resolvedImg = "/api/uploads/" + cand
				}
			}
		}

		vehMap[v.ID] = map[string]any{
			"id":                   v.ID,
			"name":                 v.Name,
			"model_key":            v.ModelKey,
			"model_name":           v.ModelName,
			"capacity_kwh":         v.CapacityKwh,
			"chemistry":            v.Chemistry,
			"charge_mode":          v1Mode(v.ChargeMode),
			"default_charge_mode":  v.DefaultChargeMode,
			"charge_status":        deriveV1ChargeStatus(vv),
			"target_soc":           v.TargetSoc,
			"effective_target_soc": vv.EffectiveTarget,
			"session_target_soc":   v.SessionTargetSoc,
			"min_soc":              v.MinSoc,
			"ready_by":             v.ReadyBy,
			"price_cap":            v.PriceCap,
			"soc":                  v.Soc,
			"range_km":             v.RangeKm,
			"plugged":              isPlugged,
			"charging":             v.Charging,
			"last_api_sync":        v.LastAPISync,
			"resolved_image_url":   resolvedImg,
			"default_image_url":    v.ImageURL,
			"supports_commands":    v.SupportsCommands,
			"telemetry":            flatTelemetry(vv.Telemetry),
			"climate_plan":         vv.ClimatePlan,
			"active_trip_route":    routeOrEmpty(vv.ActiveTripRoute),
			"deadline":             vv.Deadline,
			"one_time_active":      v.OneTimeDeadline != "",
			"one_time_deadline":    v.OneTimeDeadline,
			"one_time_target_soc":  v.OneTimeTargetSoc,
			"charge_now":           vv.ChargeNow,
			"planned_kwh":          vv.PlannedKwh,
			"planned_cost":         vv.PlannedCost,
			"next_start":           nextStart,
			"next_end":             nextEnd,
			"plan_if_plugged":      !v.Plugged && len(vv.Blocks) > 0,
			"plan_power_kw":        vv.PlanPowerKw,
			"plan_power_learned":   vv.PlanPowerLearned,
			"blocks":               blocks,
			"charge_report":        chargeReport,
			"commute_advice":       commuteAdvice,
			"commute_config":       commuteCfg,
			"week_plan_enabled":    v.WeekPlanEnabled,
			"lfp_calibration_due":  false,
			"status":               vv.Status,
			"status_text":          vv.Status.Text,
		}
	}

	chgMap := make(map[string]any, len(st.Chargers))
	for _, cv := range st.Chargers {
		c := cv.Charger
		t := cv.Telemetry
		guestActive := st.Guest != nil && st.Guest.Active && st.Guest.ChargerID == c.ID
		activeVehicle := c.ActiveVehicleID
		if guestActive || cv.Status.Code == "guest_hold" {
			activeVehicle = "" // Det er gæstens bil, der sidder i
		}
		var fault any
		if t.FaultCode != "" {
			fault = map[string]any{
				"code":     t.FaultCode,
				"message":  t.FaultMessage,
				"severity": "warning",
			}
		}
		chgMap[c.ID] = map[string]any{
			"id":                  c.ID,
			"name":                c.Name,
			"driver":              c.Driver,
			"max_current":         c.MaxCurrentA,
			"min_current":         c.MinCurrentA,
			"phases":              c.Phases,
			"active_phases":       t.ActivePhases,
			"active_vehicle_id":   activeVehicle,
			"active_vehicle_name": cv.ActiveVehicleName,
			"enabled":             c.Enabled,
			"state":               string(t.State),
			"power_w":             t.PowerW,
			"energy_kwh":          t.EnergyKwh,
			"current_a":           t.CurrentA,
			"online":              t.Online,
			"status":              v1Status(cv.Status.Code),
			"status_text":         cv.Status.Text,
			"guest_active":        guestActive,
			"status_explain":      cv.StatusExplain,
			"dry_run":             cv.DryRun,
			"fuse_throttled":      false,
			"solar_power_w":       0.0,
			"grid_power_w":        t.PowerW,
			"fault":               fault,
		}
	}

	circuits, _ := s.db.ListCircuits()
	if circuits == nil {
		circuits = []domain.Circuit{}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"version":      st.Version,
		"updated_at":   st.UpdatedAt,
		"price_now":    st.PriceNow,
		"co2_now":      s.eng.CO2Now(),
		"price_source": st.PriceSource,
		"currency":     st.Currency,
		"ha": map[string]any{
			"connected": st.HAConnected,
		},
		"site": map[string]any{
			"grid_w":              st.Site.GridW,
			"pv_w":                st.Site.PVW,
			"house_w":             st.Site.HouseW,
			"has_solar":           st.Site.HasSolar,
			"has_battery":         st.Site.HasBattery,
			"surplus_w":           st.Site.SurplusW,
			"charger_total_w":     st.Site.ChargerTotalW,
			"online":              st.Site.Online,
			"battery_grid_locked": false,
		},
		"stats": map[string]any{
			"totals":     totals,
			"by_vehicle": byVeh,
		},
		"guest":          st.Guest,
		"chargers":       chgMap,
		"vehicles":       vehMap,
		"circuits":       circuits,
		"ocpp_connected": st.OCPPConnected,
		"dry_run":        st.DryRun,
		"refund_enabled": refundEnabled,
		"refund_rate_kr": refundRate,
	})
}

func (s *Server) handleV1Prices(w http.ResponseWriter, _ *http.Request, _ *domain.User) {
	slots, src := s.eng.Prices()
	realSlots := make([]map[string]any, 0, len(slots))
	forecastSlots := make([]map[string]any, 0, len(slots))
	for _, sl := range slots {
		row := map[string]any{
			"start":     sl.Start.UTC().Format(time.RFC3339),
			"end":       sl.End.UTC().Format(time.RFC3339),
			"price":     sl.Price,
			"estimated": sl.Estimated,
			"co2":       sl.CO2,
		}
		if sl.Estimated {
			forecastSlots = append(forecastSlots, row)
		} else {
			realSlots = append(realSlots, row)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"source":   src,
		"currency": "DKK",
		"slots":    realSlots,
		"forecast": forecastSlots,
	})
}

func (s *Server) handleV1HistorySummary(w http.ResponseWriter, _ *http.Request, _ *domain.User) {
	trips, _ := s.db.ListTrips(2000)
	sessions, _ := s.db.ListSessions(2000)
	all, err := s.v1History("", trips, sessions)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// Hver bil har sine egne tal, så den ene bil aldrig viser den andens ture og ladninger.
	vehicles, _ := s.db.ListVehicles()
	per := make(map[string]any, len(vehicles))
	for _, v := range vehicles {
		if h, err := s.v1History(v.ID, trips, sessions); err == nil {
			per[v.ID] = h
		}
	}
	all["vehicles"] = per
	writeJSON(w, http.StatusOK, all)
}

// v1History samler historikken for én bil. Tomt id = alle biler.
func (s *Server) v1History(vehicleID string, trips []domain.Trip, sessions []domain.ChargeSession) (map[string]any, error) {
	ov, err := s.db.HistoryOverviewFor(vehicleID)
	if err != nil {
		return nil, err
	}
	nowLocal := copenhagenNow()
	todayPrefix := nowLocal.Format("2006-01-02")
	curYear := nowLocal.Format("2006")
	prevYear := strconv.Itoa(nowLocal.Year() - 1)

	todayKm := 0.0
	var lastTrip any
	var odoKm any
	for _, t := range trips {
		if vehicleID != "" && t.VehicleID != vehicleID {
			continue
		}
		if lastTrip == nil {
			lastTrip = map[string]any{
				"distance_km":    t.DistanceKm,
				"started_at":     t.StartedAt,
				"ended_at":       t.EndedAt,
				"start_soc":      t.StartSoc,
				"end_soc":        t.EndSoc,
				"outside_temp_c": t.OutsideTempC,
			}
			if t.EndOdometerKm != nil {
				odoKm = *t.EndOdometerKm
			}
		}
		if strings.HasPrefix(t.StartedAt, todayPrefix) {
			todayKm += t.DistanceKm
		}
	}

	var lastCharge any
	unpriced := 0
	var yearKwh, prevYearKwh, prevYearCost float64
	yearMonths := make([]map[string]any, 0, 12)
	for _, ss := range sessions {
		if vehicleID != "" && ss.VehicleID != vehicleID {
			continue
		}
		if lastCharge == nil {
			lastCharge = map[string]any{
				"kwh":               math.Round(ss.Kwh*100) / 100,
				"price":             math.Round(ss.Cost*100) / 100,
				"price_currency":    ss.Currency,
				"started_at":        ss.StartedAt,
				"ended_at":          ss.EndedAt,
				"start_battery_pct": ss.StartSoc,
				"end_battery_pct":   ss.EndSoc,
				"location_name":     ss.LocationName,
			}
		}
		if ss.Kwh > 0.5 && ss.Cost <= 0.001 {
			unpriced++
		}
	}
	for _, m := range ov.Months {
		if strings.HasPrefix(m.Month, curYear) {
			yearKwh += m.Kwh
			yearMonths = append(yearMonths, map[string]any{
				"month":       m.Month,
				"cost":        math.Round(m.Cost*100) / 100,
				"kwh":         math.Round(m.Kwh*10) / 10,
				"home_cost":   math.Round(m.Cost*100) / 100,
				"public_cost": 0.0,
				"charges":     m.Sessions,
				"unpriced":    0,
			})
		} else if strings.HasPrefix(m.Month, prevYear) {
			prevYearKwh += m.Kwh
			prevYearCost += m.Cost
		}
	}

	return map[string]any{
		"sessions_count":        ov.SessionsCount,
		"total_kwh":             math.Round(ov.TotalKwh*100) / 100,
		"total_cost":            math.Round(ov.TotalCost*100) / 100,
		"avg_price_per_kwh":     math.Round(ov.AvgPricePerKwh*100) / 100,
		"trips_count":           ov.TripsCount,
		"total_km":              math.Round(ov.TotalKm*10) / 10,
		"distance_today_km":     math.Round(todayKm*10) / 10,
		"charges_needing_price": unpriced,
		"last_trip":             lastTrip,
		"last_charge":           lastCharge,
		"odometer_km":           odoKm,
		"months":                ov.Months,
		"cost_chart": map[string]any{
			"kwh":               math.Round(yearKwh*10) / 10,
			"previous_year":     math.Round(prevYearCost*100) / 100,
			"previous_year_kwh": math.Round(prevYearKwh*10) / 10,
			"unpriced":          unpriced,
			"months":            yearMonths,
		},
	}, nil
}

func (s *Server) handleV1Checks(w http.ResponseWriter, _ *http.Request, _ *domain.User) {
	st := s.eng.State()
	checks := st.Checks
	if checks == nil {
		checks = []domain.CheckFinding{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"checks": checks})
}

func (s *Server) handleV1UpdateCheck(w http.ResponseWriter, _ *http.Request, _ *domain.User) {
	st := s.eng.State()
	writeJSON(w, http.StatusOK, map[string]any{
		"current_version":  st.Version,
		"latest_version":   st.Version,
		"update_available": false,
	})
}

func (s *Server) handleV1VehicleSync(w http.ResponseWriter, r *http.Request, u *domain.User) {
	id := r.PathValue("id")
	wake := strings.EqualFold(r.URL.Query().Get("wake"), "true") || r.URL.Query().Get("wake") == "1"
	if err := s.eng.SyncVehicle(r.Context(), id, wake, u.Username); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleV1CheapFill(w http.ResponseWriter, r *http.Request, u *domain.User) {
	id := r.PathValue("id")
	var body struct {
		Night  string `json:"night"`
		Answer string `json:"answer"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if strings.EqualFold(body.Answer, "yes") {
		defer s.eng.BeginChoice()()
		s.saving.Lock()
		defer s.saving.Unlock()
		if vehicles, err := s.db.ListVehicles(); err == nil {
			for _, v := range vehicles {
				if v.ID == id {
					tgt := 100.0
					v.SessionTargetSoc = &tgt
					_ = s.db.SaveVehicle(v)
					break
				}
			}
		}
	}
	s.db.AppendEvent("vehicle", "info", id, fmt.Sprintf("Billig opfyldning (%s): %s af %s", body.Night, body.Answer, u.Username), "bruger", "ok")
	s.eng.TriggerTick()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleV1PatchCharger(w http.ResponseWriter, r *http.Request, u *domain.User) {
	defer s.eng.BeginChoice()()
	s.saving.Lock()
	defer s.saving.Unlock()
	id := r.PathValue("id")
	chargers, err := s.db.ListChargers()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var target *domain.Charger
	for i := range chargers {
		if chargers[i].ID == id {
			target = &chargers[i]
			break
		}
	}
	if target == nil {
		writeError(w, http.StatusNotFound, "Ladeboks ikke fundet")
		return
	}
	var patch struct {
		MaxCurrent      *float64 `json:"max_current"`
		MinCurrent      *float64 `json:"min_current"`
		ActiveVehicleID *string  `json:"active_vehicle_id"`
		Enabled         *bool    `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
		writeError(w, http.StatusBadRequest, "Ugyldig JSON")
		return
	}
	oldMax := target.MaxCurrentA
	if patch.MaxCurrent != nil && *patch.MaxCurrent >= 6 && *patch.MaxCurrent <= 32 {
		target.MaxCurrentA = *patch.MaxCurrent
	}
	if patch.MinCurrent != nil && *patch.MinCurrent >= 6 && *patch.MinCurrent <= 16 {
		target.MinCurrentA = *patch.MinCurrent
	}
	if patch.ActiveVehicleID != nil {
		target.ActiveVehicleID = *patch.ActiveVehicleID
	}
	if patch.Enabled != nil {
		target.Enabled = *patch.Enabled
	}
	if err := s.db.SaveCharger(*target); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.db.AppendEvent("charge", "info", target.ID, fmt.Sprintf("%s opdateret af %s (max=%.0f A)", target.Name, u.Username, target.MaxCurrentA), "bruger", "gemt")
	if target.MaxCurrentA != oldMax {
		s.eng.SetMaxCurrent(r.Context(), *target, u.Username)
	}
	s.eng.TriggerTick()
	writeJSON(w, http.StatusOK, target)
}

func (s *Server) handleV1HABridgePush(w http.ResponseWriter, r *http.Request, _ *domain.User) {
	var body struct {
		Vehicles []struct {
			VehicleID string   `json:"vehicle_id"`
			Soc       *float64 `json:"soc"`
			Plugged   *bool    `json:"plugged"`
			Charging  *bool    `json:"charging"`
		} `json:"vehicles"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Ugyldig JSON")
		return
	}
	vehicles, _ := s.db.ListVehicles()
	for _, upd := range body.Vehicles {
		for _, v := range vehicles {
			if v.ID == upd.VehicleID {
				if upd.Soc != nil {
					v.Soc = upd.Soc
				}
				if upd.Plugged != nil {
					v.Plugged = *upd.Plugged
				}
				if upd.Charging != nil {
					v.Charging = *upd.Charging
				}
				_ = s.db.UpdateVehicleLive(v)
				break
			}
		}
	}
	s.eng.TriggerTick()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleV1ZaptecCommand(w http.ResponseWriter, r *http.Request, u *domain.User) {
	id := r.PathValue("id")
	var body struct {
		Command string `json:"command"`
		Value   any    `json:"value"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Command == "" {
		writeError(w, http.StatusBadRequest, "Mangler command")
		return
	}
	msg, err := s.eng.SendZaptecCommand(r.Context(), id, body.Command, body.Value, u.Username)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": msg})
}

func (s *Server) handleV1FixCheck(w http.ResponseWriter, _ *http.Request, _ *domain.User) {
	s.eng.TriggerTick()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGetClimatePlan(w http.ResponseWriter, r *http.Request, _ *domain.User) {
	id := r.PathValue("id")
	cp, err := s.eng.GetClimatePlan(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, cp)
}

func (s *Server) handleUpdateClimatePlan(w http.ResponseWriter, r *http.Request, u *domain.User) {
	id := r.PathValue("id")
	var patch map[string]any
	if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
		writeError(w, http.StatusBadRequest, "Ugyldig JSON")
		return
	}
	cp, err := s.eng.UpdateClimatePlan(r.Context(), id, patch, u.Username)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"climate_plan": cp,
	})
}

// routeOrEmpty sikrer at klienterne altid får en liste ([]) og aldrig null.
func routeOrEmpty(route [][]float64) [][]float64 {
	if route == nil {
		return [][]float64{}
	}
	return route
}

// flatTelemetry lægger også bilens detaljer (dæktryk, ladefart m.m.) yderst, for dér leder Home Assistant-integrationen efter dem.
func flatTelemetry(t *domain.VehicleTelemetry) any {
	if t == nil {
		return nil
	}
	raw, err := json.Marshal(t)
	if err != nil {
		return t
	}
	var flat map[string]any
	if json.Unmarshal(raw, &flat) != nil {
		return t
	}
	if d, ok := flat["details"].(map[string]any); ok {
		for k, v := range d {
			if _, taken := flat[k]; !taken {
				flat[k] = v
			}
		}
	}
	return flat
}
