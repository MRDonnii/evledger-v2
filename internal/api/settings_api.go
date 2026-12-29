package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/auth"
	"github.com/MRDonnii/evledger-v2/internal/domain"
)

// Alle globale indstillingsnøgler med fuld paritet fra EV Ledger v1 + v2.
var allowedSettingsKeys = map[string]bool{
	// Elpriser & Strømligning
	"price_source":              true,
	"price_area":                true,
	"currency":                  true,
	"vat_rate":                  true,
	"tariff_dkk":                true,
	"stromligning_postal":       true,
	"stromligning_lat":          true,
	"stromligning_lon":          true,
	"stromligning_supplier":     true,
	"stromligning_company_id":   true,
	"stromligning_company_name": true,
	"stromligning_forecasts":    true,
	"stromligning_api_key":      true,
	// Ladeplan, stabilitet & billig opfyldning
	"plan_merge_gap_min": true,
	"plan_merge_max_kr":  true,
	"plan_keep_min_kr":   true,
	"plan_keep_min_pct":  true,
	"cheap_fill_min_kr":  true,
	"cheap_fill_min_pct": true,
	// Styring, sikringer, sol & OCPP
	"dry_run":                    true,
	"site_name":                  true,
	"phase_switch_enabled":       true,
	"phase_switch_delay_s":       true,
	"fuse_protection_enabled":    true,
	"auto_restart_charger_fault": true,
	"battery_grid_lock":          true,
	"solar_cloud_buffer_s":       true,
	"ocpp_port":                  true,
	"ocpp_upstream_url":          true,
	// Økonomi: dansk elrefusion & firmakørsel
	"refund_enabled":      true,
	"refund_rate_kr":      true,
	"business_rate_kr":    true,
	"business_cutoff_day": true,
	// Home Assistant, notifikationer, 2FA & fjernadgang
	"ha_url":                   true,
	"ha_token":                 true,
	"notify_targets":           true,
	"public_base_url":          true,
	"require_2fa_external":     true,
	"remote_access_enabled":    true,
	"remote_access_hostname":   true,
	"remote_access_public_url": true,
}

var priceSettingsKeys = map[string]bool{
	"price_source": true, "price_area": true, "vat_rate": true, "tariff_dkk": true,
	"stromligning_postal": true, "stromligning_lat": true, "stromligning_lon": true,
	"stromligning_supplier": true, "stromligning_company_id": true, "stromligning_company_name": true,
	"stromligning_forecasts": true, "stromligning_api_key": true,
}

func (s *Server) handleGetFullSettings(w http.ResponseWriter, _ *http.Request, _ *domain.User) {
	m, err := s.db.GetSettings()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	safe := make(map[string]string, len(m)+4)
	for k, v := range m {
		low := strings.ToLower(k)
		if strings.Contains(low, "secret") || strings.Contains(low, "token") || strings.Contains(low, "password") || k == "stromligning_api_key" {
			continue
		}
		safe[k] = v
	}
	// Eksponér om hemmelige nøgler er sat (aldrig selve værdien)
	haURL, haTok := "", ""
	if sec := s.eng.Secrets(); sec != nil {
		haURL, haTok = sec.HA()
	}
	if safe["ha_url"] == "" && haURL != "" {
		safe["ha_url"] = haURL
	}
	if haTok != "" {
		safe["ha_token_set"] = "true"
	} else {
		safe["ha_token_set"] = "false"
	}
	if strings.TrimSpace(m["stromligning_api_key"]) != "" {
		safe["stromligning_api_key_set"] = "true"
	} else {
		safe["stromligning_api_key_set"] = "false"
	}
	writeJSON(w, http.StatusOK, safe)
}

func (s *Server) handlePatchFullSettings(w http.ResponseWriter, r *http.Request, u *domain.User) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Ugyldig JSON")
		return
	}

	if url, ok := body["ha_url"].(string); ok {
		url = strings.TrimRight(strings.TrimSpace(url), "/")
		token, _ := body["ha_token"].(string)
		if sec := s.eng.Secrets(); sec != nil && url != "" && strings.TrimSpace(token) == "" {
			saved, _ := s.db.GetSettings()
			curURL, curTok := sec.HA()
			if curTok != "" && strings.TrimRight(curURL, "/") != url && strings.TrimRight(saved["ha_url"], "/") != url {
				writeError(w, http.StatusBadRequest, "Skriv også nøglen til Home Assistant, når adressen er en ny")
				return
			}
		}
	}

	priceChanged := false
	haChanged := false
	newHAURL := ""
	hasHAURL := false
	newHAToken := ""
	clearHAToken := false

	for k, v := range body {
		if !allowedSettingsKeys[k] {
			continue
		}
		val := dotNumber(strings.TrimSpace(fmt.Sprint(v)))
		if v == nil {
			val = ""
		}
		if b, ok := v.(bool); ok {
			if b {
				val = "1"
			} else {
				val = "0"
			}
		}

		switch k {
		case "ha_url":
			hasHAURL = true
			newHAURL = strings.TrimRight(val, "/")
			haChanged = true
			_ = s.db.SetSetting("ha_url", newHAURL)
			if newHAURL == "" {
				clearHAToken = true
			}
		case "ha_token":
			if val != "" {
				newHAToken = val
				haChanged = true
			}
		case "stromligning_api_key":
			if val != "" {
				_ = s.db.SetSetting(k, val)
				priceChanged = true
			}
		default:
			_ = s.db.SetSetting(k, val)
			if priceSettingsKeys[k] {
				priceChanged = true
			}
		}
	}

	if haChanged {
		curURL, curTok := "", ""
		if sec := s.eng.Secrets(); sec != nil {
			curURL, curTok = sec.HA()
			finalURL := curURL
			if hasHAURL {
				finalURL = newHAURL
			}
			finalTok := curTok
			if clearHAToken {
				finalTok = ""
			} else if newHAToken != "" {
				finalTok = newHAToken
			}
			_ = sec.UpdateHA(finalURL, newHAToken, clearHAToken)
			s.eng.ReloadHA(finalURL, finalTok)
		}
	}

	s.db.AppendEvent("system", "info", "", "Indstillinger opdateret af "+u.Username, "bruger", "gemt")
	if priceChanged {
		go s.eng.RefreshPricesNow(context.Background())
	} else {
		s.eng.TriggerTick()
	}
	s.handleGetFullSettings(w, r, u)
}

// --- Strømligning live-opslag ---

func (s *Server) handleStromligningDiscover(w http.ResponseWriter, r *http.Request, _ *domain.User) {
	var body struct {
		Postal string `json:"postal"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Ugyldig JSON")
		return
	}
	settings, _ := s.db.GetSettings()
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	res, err := s.eng.PriceFetcher().DiscoverStromligning(ctx, body.Postal, settings["stromligning_api_key"])
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// --- Home Assistant Test, Testbesked, Selvtjek & Fjernadgang ---

var commaNumber = regexp.MustCompile(`^-?\d+,\d+$`)

// dotNumber laver et dansk tal som "1,25" om til "1.25", så det ikke bliver sprunget over i beregningerne.
func dotNumber(v string) string {
	if commaNumber.MatchString(v) {
		return strings.Replace(v, ",", ".", 1)
	}
	return v
}

func (s *Server) handleHATest(w http.ResponseWriter, r *http.Request, _ *domain.User) {
	var body struct {
		URL   string `json:"ha_url"`
		Token string `json:"ha_token"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	if err := s.eng.TestHA(ctx, body.URL, body.Token); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "Forbindelse til Home Assistant virker!"})
}

func (s *Server) handleNotifyTest(w http.ResponseWriter, r *http.Request, u *domain.User) {
	var body struct {
		Targets string `json:"notify_targets"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	n, err := s.eng.SendTestNotification(ctx, body.Targets)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	s.db.AppendEvent("system", "info", "", fmt.Sprintf("Testbesked sendt til %d modtager(e) af %s", n, u.Username), "notify_test", "ok")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sent": n, "message": fmt.Sprintf("Testbesked sendt til %d modtager(e)", n)})
}

func (s *Server) handleSelftest(w http.ResponseWriter, r *http.Request, _ *domain.User) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, s.eng.RunSelftest(ctx))
}

func (s *Server) handleRemoteAccessStatus(w http.ResponseWriter, _ *http.Request, _ *domain.User) {
	settings, _ := s.db.GetSettings()
	dataDir := filepath.Dir(s.backupsDir)
	_, err := os.Stat(filepath.Join(dataDir, "tailscale", "tailscaled.state"))
	writeJSON(w, http.StatusOK, map[string]any{
		"tailscale_state_present": err == nil,
		"enabled":                 settings["remote_access_enabled"] == "1" || err == nil,
		"hostname":                settings["remote_access_hostname"],
		"public_url":              settings["public_base_url"],
		"remote_public_url":       settings["remote_access_public_url"],
	})
}

// --- Biler CRUD (udover PATCH som ligger i router.go, her fuld CRUD + udvidet PATCH) ---

func (s *Server) handleListVehicles(w http.ResponseWriter, _ *http.Request, _ *domain.User) {
	list, err := s.db.ListVehicles()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if list == nil {
		list = []domain.Vehicle{}
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreateVehicle(w http.ResponseWriter, r *http.Request, u *domain.User) {
	var body struct {
		Name        string  `json:"name"`
		ModelKey    string  `json:"model_key"`
		ModelName   string  `json:"model_name"`
		CapacityKwh float64 `json:"capacity_kwh"`
		Chemistry   string  `json:"chemistry"`
		RFIDTag     string  `json:"rfid_tag"`
		VIN         string  `json:"vin"`
		APIDriver   string  `json:"api_driver"`
		ReadyBy     string  `json:"ready_by"`
		TargetSoc   float64 `json:"target_soc"`
		MinSoc      float64 `json:"min_soc"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Ugyldig JSON")
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "Bilnavn kræves")
		return
	}
	idTok, _ := auth.RandomToken(6)
	capKwh := body.CapacityKwh
	if capKwh <= 0 {
		capKwh = 60
	}
	chem := strings.ToLower(strings.TrimSpace(body.Chemistry))
	if chem != "lfp" && chem != "nmc" && chem != "nca" {
		chem = "nmc"
	}
	readyBy := strings.TrimSpace(body.ReadyBy)
	if readyBy == "" {
		readyBy = "07:00"
	}
	tgt := body.TargetSoc
	if tgt < 20 || tgt > 100 {
		tgt = 80
	}
	minSoc := body.MinSoc
	if minSoc < 5 || minSoc > 80 {
		minSoc = 20
	}
	driver := strings.TrimSpace(body.APIDriver)
	if driver == "" {
		driver = "manual"
	}
	modelKey := strings.TrimSpace(body.ModelKey)
	if modelKey == "" {
		modelKey = "custom"
	}
	modelName := strings.TrimSpace(body.ModelName)
	if modelName == "" {
		modelName = name
	}

	v := domain.Vehicle{
		ID:                   "veh_" + strings.ToLower(idTok),
		Name:                 name,
		ModelKey:             modelKey,
		ModelName:            modelName,
		BodyStyle:            "sedan",
		CapacityKwh:          capKwh,
		Chemistry:            chem,
		VIN:                  strings.TrimSpace(body.VIN),
		RFIDTag:              strings.TrimSpace(body.RFIDTag),
		Priority:             1,
		ChargeMode:           domain.ModeSmart,
		DefaultChargeMode:    string(domain.ModeSmart),
		PlanStrategy:         "daily",
		TargetSoc:            tgt,
		MinSoc:               minSoc,
		ReadyBy:              readyBy,
		PriceCap:             2.0,
		BonusSoc:             90,
		LFPCalibrationDays:   14,
		APIDriver:            driver,
		NotifyMorningReceipt: true,
		NotifyEveningWarning: true,
		NotifyCheapFill:      true,
		Color:                "#38bdf8",
	}
	if err := s.db.SaveVehicle(v); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.db.AppendEvent("vehicle", "info", v.ID, fmt.Sprintf("Bil '%s' oprettet af %s", v.Name, u.Username), "bruger", "ok")
	s.eng.TriggerTick()
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handleDeleteVehicle(w http.ResponseWriter, r *http.Request, u *domain.User) {
	id := r.PathValue("id")
	if err := s.db.DeleteVehicle(id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if sec := s.eng.Secrets(); sec != nil {
		_ = sec.DeleteVehicleConfig(id)
	}
	s.db.AppendEvent("vehicle", "info", id, fmt.Sprintf("Bil '%s' slettet af %s", id, u.Username), "bruger", "ok")
	s.eng.TriggerTick()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- Ladebokse CRUD ---

func (s *Server) handleListChargers(w http.ResponseWriter, _ *http.Request, _ *domain.User) {
	list, err := s.db.ListChargers()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if list == nil {
		list = []domain.Charger{}
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreateCharger(w http.ResponseWriter, r *http.Request, u *domain.User) {
	var body struct {
		ID                  string         `json:"id"`
		Name                string         `json:"name"`
		Driver              string         `json:"driver"`
		MaxCurrentA         float64        `json:"max_current"`
		MinCurrentA         float64        `json:"min_current"`
		Phases              int            `json:"phases"`
		SupportsPhaseSwitch bool           `json:"supports_phase_switch"`
		MainFuseA           float64        `json:"main_fuse_a"`
		ActiveVehicleID     string         `json:"active_vehicle_id"`
		CircuitID           string         `json:"circuit_id"`
		Enabled             *bool          `json:"enabled"`
		Config              map[string]any `json:"config"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Ugyldig JSON")
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "Ladeboksnavn kræves")
		return
	}
	id := strings.TrimSpace(body.ID)
	if id == "" {
		tok, _ := auth.RandomToken(6)
		id = "chg_" + strings.ToLower(tok)
	}
	driver := strings.ToLower(strings.TrimSpace(body.Driver))
	if driver == "" {
		driver = "ocpp"
	}
	maxA := body.MaxCurrentA
	if maxA < 6 || maxA > 32 {
		maxA = 16
	}
	minA := body.MinCurrentA
	if minA < 6 || minA > maxA {
		minA = 6
	}
	ph := body.Phases
	if ph != 1 && ph != 3 {
		ph = 3
	}
	fuseA := body.MainFuseA
	if fuseA < 10 {
		fuseA = 25
	}
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}

	nonSecretCfg := map[string]any{}
	secretCfg := map[string]any{}
	for k, v := range body.Config {
		lk := strings.ToLower(k)
		if lk == "password" || lk == "token" || lk == "user" || lk == "username" || lk == "id" || lk == "charger_id" {
			secretCfg[k] = v
		} else {
			nonSecretCfg[k] = v
		}
	}
	cfgBytes, _ := json.Marshal(nonSecretCfg)

	ch := domain.Charger{
		ID:                  id,
		Name:                name,
		Driver:              driver,
		ConfigJSON:          string(cfgBytes),
		MaxCurrentA:         maxA,
		MinCurrentA:         minA,
		Phases:              ph,
		SupportsPhaseSwitch: body.SupportsPhaseSwitch,
		MainFuseA:           fuseA,
		ActiveVehicleID:     strings.TrimSpace(body.ActiveVehicleID),
		CircuitID:           strings.TrimSpace(body.CircuitID),
		Enabled:             enabled,
	}
	if err := s.db.SaveCharger(ch); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(secretCfg) > 0 {
		if sec := s.eng.Secrets(); sec != nil {
			_ = sec.UpdateChargerConfig(ch.ID, secretCfg)
		}
	}
	s.db.AppendEvent("charge", "info", ch.ID, fmt.Sprintf("Ladeboks '%s' (%s) oprettet af %s", ch.Name, ch.Driver, u.Username), "bruger", "ok")
	s.eng.ReloadCharger(ch.ID)
	writeJSON(w, http.StatusOK, ch)
}

func (s *Server) handlePatchChargerFull(w http.ResponseWriter, r *http.Request, u *domain.User) {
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

	var body struct {
		Name                *string        `json:"name"`
		Driver              *string        `json:"driver"`
		MaxCurrentA         *float64       `json:"max_current"`
		MinCurrentA         *float64       `json:"min_current"`
		Phases              *int           `json:"phases"`
		SupportsPhaseSwitch *bool          `json:"supports_phase_switch"`
		MainFuseA           *float64       `json:"main_fuse_a"`
		ActiveVehicleID     *string        `json:"active_vehicle_id"`
		CircuitID           *string        `json:"circuit_id"`
		Enabled             *bool          `json:"enabled"`
		Config              map[string]any `json:"config"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Ugyldig JSON")
		return
	}
	if body.Name != nil && strings.TrimSpace(*body.Name) != "" {
		target.Name = strings.TrimSpace(*body.Name)
	}
	if body.Driver != nil && strings.TrimSpace(*body.Driver) != "" {
		target.Driver = strings.ToLower(strings.TrimSpace(*body.Driver))
	}
	oldMax := target.MaxCurrentA
	if body.MaxCurrentA != nil && *body.MaxCurrentA >= 6 && *body.MaxCurrentA <= 32 {
		target.MaxCurrentA = *body.MaxCurrentA
	}
	if body.MinCurrentA != nil && *body.MinCurrentA >= 6 && *body.MinCurrentA <= 32 {
		target.MinCurrentA = *body.MinCurrentA
	}
	if body.Phases != nil && (*body.Phases == 1 || *body.Phases == 3) {
		target.Phases = *body.Phases
	}
	if body.SupportsPhaseSwitch != nil {
		target.SupportsPhaseSwitch = *body.SupportsPhaseSwitch
	}
	if body.MainFuseA != nil && *body.MainFuseA >= 10 && *body.MainFuseA <= 200 {
		target.MainFuseA = *body.MainFuseA
	}
	if body.ActiveVehicleID != nil {
		target.ActiveVehicleID = strings.TrimSpace(*body.ActiveVehicleID)
	}
	if body.CircuitID != nil {
		target.CircuitID = strings.TrimSpace(*body.CircuitID)
	}
	if body.Enabled != nil {
		target.Enabled = *body.Enabled
	}
	if len(body.Config) > 0 {
		curNonSecret := map[string]any{}
		_ = json.Unmarshal([]byte(target.ConfigJSON), &curNonSecret)
		secretCfg := map[string]any{}
		for k, v := range body.Config {
			lk := strings.ToLower(k)
			if lk == "password" || lk == "token" || lk == "user" || lk == "username" || lk == "id" || lk == "charger_id" {
				secretCfg[k] = v
			} else {
				curNonSecret[k] = v
			}
		}
		if b, err := json.Marshal(curNonSecret); err == nil {
			target.ConfigJSON = string(b)
		}
		if len(secretCfg) > 0 {
			if sec := s.eng.Secrets(); sec != nil {
				_ = sec.UpdateChargerConfig(target.ID, secretCfg)
			}
		}
	}

	if err := s.db.SaveCharger(*target); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.db.AppendEvent("charge", "info", target.ID, fmt.Sprintf("Ladeboks '%s' opdateret af %s", target.Name, u.Username), "bruger", "ok")
	if target.MaxCurrentA != oldMax {
		s.eng.SetMaxCurrent(r.Context(), *target, u.Username)
	}
	s.eng.ReloadCharger(target.ID)
	writeJSON(w, http.StatusOK, target)
}

func (s *Server) handleDeleteCharger(w http.ResponseWriter, r *http.Request, u *domain.User) {
	id := r.PathValue("id")
	if err := s.db.DeleteCharger(id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if sec := s.eng.Secrets(); sec != nil {
		_ = sec.DeleteChargerConfig(id)
	}
	s.db.AppendEvent("charge", "info", id, fmt.Sprintf("Ladeboks '%s' slettet af %s", id, u.Username), "bruger", "ok")
	s.eng.ReloadCharger(id)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- Sikringsgrupper (Circuits) ---

func (s *Server) handleListCircuits(w http.ResponseWriter, _ *http.Request, _ *domain.User) {
	list, err := s.db.ListCircuits()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreateCircuit(w http.ResponseWriter, r *http.Request, u *domain.User) {
	var body struct {
		Name        string  `json:"name"`
		MaxCurrentA float64 `json:"max_current_a"`
		MaxPowerW   float64 `json:"max_power_w"`
		ParentID    string  `json:"parent_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Ugyldig JSON")
		return
	}
	if strings.TrimSpace(body.Name) == "" {
		writeError(w, http.StatusBadRequest, "Navn kræves")
		return
	}
	if body.MaxCurrentA < 6 || body.MaxCurrentA > 200 {
		body.MaxCurrentA = 25
	}
	tok, _ := auth.RandomToken(6)
	c := domain.Circuit{
		ID:          "cir_" + strings.ToLower(tok),
		Name:        strings.TrimSpace(body.Name),
		MaxCurrentA: body.MaxCurrentA,
		MaxPowerW:   body.MaxPowerW,
		ParentID:    strings.TrimSpace(body.ParentID),
		CreatedAt:   time.Now().UTC().Format(time.RFC3339),
	}
	if err := s.db.SaveCircuit(c); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.db.AppendEvent("system", "info", c.ID, fmt.Sprintf("Sikringsgruppe '%s' (%.0f A) oprettet af %s", c.Name, c.MaxCurrentA, u.Username), "bruger", "ok")
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) handleDeleteCircuit(w http.ResponseWriter, r *http.Request, u *domain.User) {
	id := r.PathValue("id")
	if err := s.db.DeleteCircuit(id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.db.AppendEvent("system", "info", id, fmt.Sprintf("Sikringsgruppe '%s' slettet af %s", id, u.Username), "bruger", "ok")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- Solceller & Målere (Solar Sites) ---

func (s *Server) handleListSolar(w http.ResponseWriter, _ *http.Request, _ *domain.User) {
	list, err := s.db.ListSolarSites()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreateSolar(w http.ResponseWriter, r *http.Request, u *domain.User) {
	var body struct {
		Name            string         `json:"name"`
		Driver          string         `json:"driver"`
		TemplateID      string         `json:"template_id"`
		Config          map[string]any `json:"config"`
		BatteryPriority string         `json:"battery_priority"`
		BatteryGridLock *bool          `json:"battery_grid_lock"`
		CloudBufferS    int            `json:"cloud_buffer_s"`
		ExportPrice     float64        `json:"export_price"`
		Enabled         *bool          `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Ugyldig JSON")
		return
	}
	if strings.TrimSpace(body.Name) == "" {
		writeError(w, http.StatusBadRequest, "Anlægsnavn kræves")
		return
	}
	tok, _ := auth.RandomToken(6)
	cfgBytes, _ := json.Marshal(body.Config)
	if len(body.Config) == 0 {
		cfgBytes = []byte("{}")
	}
	gl := true
	if body.BatteryGridLock != nil {
		gl = *body.BatteryGridLock
	}
	en := true
	if body.Enabled != nil {
		en = *body.Enabled
	}
	buf := body.CloudBufferS
	if buf <= 0 {
		buf = 180
	}
	site := domain.SolarSite{
		ID:              "sol_" + strings.ToLower(tok),
		Name:            strings.TrimSpace(body.Name),
		Driver:          strings.TrimSpace(body.Driver),
		TemplateID:      strings.TrimSpace(body.TemplateID),
		ConfigJSON:      string(cfgBytes),
		BatteryPriority: body.BatteryPriority,
		BatteryGridLock: gl,
		CloudBufferS:    buf,
		ExportPrice:     body.ExportPrice,
		Enabled:         en,
		CreatedAt:       time.Now().UTC().Format(time.RFC3339),
	}
	if site.Driver == "" {
		site.Driver = "ha_bridge"
	}
	if err := s.db.SaveSolarSite(site); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.db.AppendEvent("system", "info", site.ID, fmt.Sprintf("Måler/solanlæg '%s' oprettet af %s", site.Name, u.Username), "bruger", "ok")
	writeJSON(w, http.StatusOK, site)
}

func (s *Server) handlePatchSolar(w http.ResponseWriter, r *http.Request, u *domain.User) {
	id := r.PathValue("id")
	list, err := s.db.ListSolarSites()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var target *domain.SolarSite
	for i := range list {
		if list[i].ID == id {
			target = &list[i]
			break
		}
	}
	if target == nil {
		writeError(w, http.StatusNotFound, "Måler/solanlæg ikke fundet")
		return
	}
	var body struct {
		Name            *string        `json:"name"`
		Driver          *string        `json:"driver"`
		Config          map[string]any `json:"config"`
		BatteryPriority *string        `json:"battery_priority"`
		BatteryGridLock *bool          `json:"battery_grid_lock"`
		CloudBufferS    *int           `json:"cloud_buffer_s"`
		ExportPrice     *float64       `json:"export_price"`
		Enabled         *bool          `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Ugyldig JSON")
		return
	}
	if body.Name != nil && strings.TrimSpace(*body.Name) != "" {
		target.Name = strings.TrimSpace(*body.Name)
	}
	if body.Driver != nil && strings.TrimSpace(*body.Driver) != "" {
		target.Driver = strings.TrimSpace(*body.Driver)
	}
	if body.Config != nil {
		if b, err := json.Marshal(body.Config); err == nil {
			target.ConfigJSON = string(b)
		}
	}
	if body.BatteryPriority != nil {
		target.BatteryPriority = *body.BatteryPriority
	}
	if body.BatteryGridLock != nil {
		target.BatteryGridLock = *body.BatteryGridLock
	}
	if body.CloudBufferS != nil && *body.CloudBufferS >= 0 {
		target.CloudBufferS = *body.CloudBufferS
	}
	if body.ExportPrice != nil {
		target.ExportPrice = *body.ExportPrice
	}
	if body.Enabled != nil {
		target.Enabled = *body.Enabled
	}
	if err := s.db.SaveSolarSite(*target); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.db.AppendEvent("system", "info", target.ID, fmt.Sprintf("Måler/solanlæg '%s' opdateret af %s", target.Name, u.Username), "bruger", "ok")
	writeJSON(w, http.StatusOK, target)
}

func (s *Server) handleDeleteSolar(w http.ResponseWriter, r *http.Request, u *domain.User) {
	id := r.PathValue("id")
	if err := s.db.DeleteSolarSite(id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.db.AppendEvent("system", "info", id, fmt.Sprintf("Måler/solanlæg '%s' slettet af %s", id, u.Username), "bruger", "ok")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- Brugere CRUD ---

func (s *Server) handleListUsers(w http.ResponseWriter, _ *http.Request, _ *domain.User) {
	list, err := s.db.ListUsers()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if list == nil {
		list = []domain.User{}
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request, actor *domain.User) {
	var body struct {
		Username    string `json:"username"`
		Password    string `json:"password"`
		Role        string `json:"role"`
		DisplayName string `json:"display_name"`
		RFIDTag     string `json:"rfid_tag"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Ugyldig JSON")
		return
	}
	created, err := s.auth.CreateUser(body.Username, body.Password, body.Role, body.DisplayName, body.RFIDTag)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.db.AppendEvent("system", "info", created.ID, fmt.Sprintf("Bruger '%s' (%s) oprettet af %s", created.Username, created.Role, actor.Username), "bruger", "ok")
	writeJSON(w, http.StatusOK, created)
}

func (s *Server) handlePatchUser(w http.ResponseWriter, r *http.Request, actor *domain.User) {
	id := r.PathValue("id")
	users, err := s.db.ListUsers()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var target *domain.User
	for i := range users {
		if users[i].ID == id {
			target = &users[i]
			break
		}
	}
	if target == nil {
		writeError(w, http.StatusNotFound, "Bruger ikke fundet")
		return
	}
	var body struct {
		DisplayName *string `json:"display_name"`
		Role        *string `json:"role"`
		RFIDTag     *string `json:"rfid_tag"`
		Password    *string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Ugyldig JSON")
		return
	}
	dn := target.DisplayName
	if body.DisplayName != nil {
		dn = strings.TrimSpace(*body.DisplayName)
	}
	role := target.Role
	if body.Role != nil && (*body.Role == "admin" || *body.Role == "family" || *body.Role == "guest") {
		role = *body.Role
	}
	rfid := target.RFIDTag
	if body.RFIDTag != nil {
		rfid = strings.TrimSpace(*body.RFIDTag)
	}
	newHash := ""
	if body.Password != nil && *body.Password != "" {
		if len(*body.Password) < 6 {
			writeError(w, http.StatusBadRequest, "Adgangskode skal være mindst 6 tegn")
			return
		}
		h, err := auth.HashPassword(*body.Password)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		newHash = h
	}
	if err := s.db.UpdateUser(id, dn, role, rfid, newHash); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.db.AppendEvent("system", "info", id, fmt.Sprintf("Bruger '%s' opdateret af %s", target.Username, actor.Username), "bruger", "ok")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request, actor *domain.User) {
	id := r.PathValue("id")
	if id == actor.ID {
		writeError(w, http.StatusBadRequest, "Du kan ikke slette din egen bruger")
		return
	}
	users, _ := s.db.ListUsers()
	admins := 0
	targetIsAdmin := false
	for _, u := range users {
		if u.Role == "admin" {
			admins++
		}
		if u.ID == id && u.Role == "admin" {
			targetIsAdmin = true
		}
	}
	if targetIsAdmin && admins <= 1 {
		writeError(w, http.StatusBadRequest, "Kan ikke slette den sidste administrator")
		return
	}
	if err := s.db.DeleteUser(id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.db.AppendEvent("system", "info", id, fmt.Sprintf("Bruger '%s' slettet af %s", id, actor.Username), "bruger", "ok")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- Backup-liste, Download & Kørebog CSV ---

func (s *Server) handleBackupList(w http.ResponseWriter, _ *http.Request, _ *domain.User) {
	type item struct {
		Name    string `json:"name"`
		Size    int64  `json:"size"`
		ModTime string `json:"mod_time"`
	}
	entries, err := os.ReadDir(s.backupsDir)
	if err != nil {
		writeJSON(w, http.StatusOK, []item{})
		return
	}
	out := make([]item, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, item{
			Name:    e.Name(),
			Size:    info.Size(),
			ModTime: info.ModTime().UTC().Format(time.RFC3339),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ModTime > out[j].ModTime })
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleBackupDownload(w http.ResponseWriter, r *http.Request, _ *domain.User) {
	file := filepath.Base(strings.TrimSpace(r.URL.Query().Get("file")))
	if file == "" || file == "." || strings.Contains(file, "..") {
		writeError(w, http.StatusBadRequest, "Mangler filnavn")
		return
	}
	full := filepath.Join(s.backupsDir, file)
	if _, err := os.Stat(full); err != nil {
		writeError(w, http.StatusNotFound, "Backup ikke fundet")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, file))
	http.ServeFile(w, r, full)
}

func (s *Server) handleExportTripsCSV(w http.ResponseWriter, _ *http.Request, _ *domain.User) {
	list, err := s.db.ListTrips(2000)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="evledger-v2-trips.csv"`)
	fmt.Fprintln(w, "Start;Slut;Bil;Distance km;Start %;Slut %;Temp C;Erhverv;Formål")
	for _, t := range list {
		s0, s1, tmp := "", "", ""
		if t.StartSoc != nil {
			s0 = fmt.Sprintf("%.0f", *t.StartSoc)
		}
		if t.EndSoc != nil {
			s1 = fmt.Sprintf("%.0f", *t.EndSoc)
		}
		if t.OutsideTempC != nil {
			tmp = fmt.Sprintf("%.1f", *t.OutsideTempC)
		}
		biz := "Privat"
		if t.Business {
			biz = "Erhverv"
		}
		fmt.Fprintf(w, "%s;%s;%s;%.1f;%s;%s;%s;%s;%s\n",
			csvTime(t.StartedAt), csvTime(t.EndedAt), t.VehicleName, t.DistanceKm, s0, s1, tmp, biz, strings.ReplaceAll(t.Purpose, ";", ","))
	}
}
