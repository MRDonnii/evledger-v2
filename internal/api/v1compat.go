package api

import (
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
)

// registerV1Compat monterer 100% v1-kompatible REST/SSE-endpoints under /api/*,
// så både den native iPhone-app (evledger-ios) og Home Assistant-integrationen
// kan tale direkte med EV Ledger v2 uden omskrivning!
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

	// Bil- og ladeboks-styring
	mux.HandleFunc("PATCH /api/vehicles/{id}", s.requireWriter(s.handlePatchVehicle))
	mux.HandleFunc("POST /api/vehicles/{id}/command", s.requireWriter(s.handleVehicleCommand))
	mux.HandleFunc("POST /api/vehicles/{id}/sync", s.requireWriter(s.handleV1VehicleSync))
	mux.HandleFunc("POST /api/chargers/{id}/zaptec/command", s.requireWriter(s.handleV1ZaptecCommand))
	mux.HandleFunc("POST /api/checks/{id}/fix", s.requireWriter(s.handleV1FixCheck))
}

func (s *Server) handleV1State(w http.ResponseWriter, _ *http.Request, _ *domain.User) {
	st := s.eng.State()
	settings, _ := s.db.GetSettings()
	refundEnabled := settings["refund_enabled"] == "1" || strings.EqualFold(settings["refund_enabled"], "true")
	refundRate, _ := strconv.ParseFloat(settings["refund_rate_kr"], 64)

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
			commuteAdvice = map[string]any{
				"can_wait_days":  vv.Assistant.CanWaitDays,
				"summary":        vv.Assistant.Headline,
				"recommendation": vv.Assistant.Detail,
				"lfp_tip":        vv.Assistant.LFPTip,
				"best_day_label": vv.Assistant.BestWindowText,
				"best_price":     vv.Assistant.BestPrice,
				"savings_kr":     vv.Assistant.SavingsKr,
			}
		}

		var chargeReport any
		if vv.ChargeReport != nil {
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

		vehMap[v.ID] = map[string]any{
			"id":                   v.ID,
			"name":                 v.Name,
			"model_key":            v.ModelKey,
			"model_name":           v.ModelName,
			"capacity_kwh":         v.CapacityKwh,
			"chemistry":            v.Chemistry,
			"charge_mode":          string(v.ChargeMode),
			"target_soc":           v.TargetSoc,
			"effective_target_soc": vv.EffectiveTarget,
			"session_target_soc":   v.SessionTargetSoc,
			"min_soc":              v.MinSoc,
			"ready_by":             v.ReadyBy,
			"price_cap":            v.PriceCap,
			"soc":                  v.Soc,
			"range_km":             v.RangeKm,
			"plugged":              v.Plugged,
			"charging":             v.Charging,
			"last_api_sync":        v.LastAPISync,
			"resolved_image_url":   v.ImageURL,
			"default_image_url":    v.ImageURL,
			"supports_commands":    v.SupportsCommands,
			"telemetry":            vv.Telemetry,
			"active_trip_route":    [][]float64{},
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
			"blocks":               blocks,
			"charge_report":        chargeReport,
			"commute_advice":       commuteAdvice,
			"week_plan_enabled":    v.WeekPlanEnabled,
			"status_text":          vv.Activity.Label,
		}
	}

	chgMap := make(map[string]any, len(st.Chargers))
	for _, cv := range st.Chargers {
		c := cv.Charger
		t := cv.Telemetry
		statusCode := string(t.State)
		if t.State == domain.ChargerPaused && len(st.Vehicles) > 0 {
			statusCode = "waiting_cheap"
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
			"active_vehicle_id":   c.ActiveVehicleID,
			"active_vehicle_name": cv.ActiveVehicleName,
			"enabled":             c.Enabled,
			"state":               string(t.State),
			"power_w":             t.PowerW,
			"energy_kwh":          t.EnergyKwh,
			"current_a":           t.CurrentA,
			"online":              t.Online,
			"status":              statusCode,
			"status_explain":      cv.StatusExplain,
			"dry_run":             cv.DryRun,
			"fuse_throttled":      false,
			"solar_power_w":       0.0,
			"grid_power_w":        t.PowerW,
			"fault":               fault,
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"version":        st.Version,
		"updated_at":     st.UpdatedAt,
		"price_now":      st.PriceNow,
		"co2_now":        s.eng.CO2Now(),
		"price_source":   st.PriceSource,
		"currency":       st.Currency,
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
		"chargers":       chgMap,
		"vehicles":       vehMap,
		"circuits":       []any{},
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
	ov, err := s.db.HistoryOverview()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// Beregn dagens kørte km
	todayPrefix := time.Now().Format("2006-01-02")
	trips, _ := s.db.ListTrips(50)
	todayKm := 0.0
	for _, t := range trips {
		if strings.HasPrefix(t.StartedAt, todayPrefix) {
			todayKm += t.DistanceKm
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sessions_count":    ov.SessionsCount,
		"total_kwh":         math.Round(ov.TotalKwh*100) / 100,
		"total_cost":        math.Round(ov.TotalCost*100) / 100,
		"avg_price_per_kwh": math.Round(ov.AvgPricePerKwh*100) / 100,
		"trips_count":       ov.TripsCount,
		"total_km":          math.Round(ov.TotalKm*10) / 10,
		"distance_today_km": math.Round(todayKm*10) / 10,
		"months":            ov.Months,
	})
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
