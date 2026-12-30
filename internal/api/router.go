package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/auth"
	"github.com/MRDonnii/evledger-v2/internal/domain"
	"github.com/MRDonnii/evledger-v2/internal/engine"
	"github.com/MRDonnii/evledger-v2/internal/store"
)

type Server struct {
	db                *store.DB
	auth              *auth.Manager
	eng               *engine.Engine
	afirMap           *AfirMapService
	uploadsDir        string
	backupsDir        string
	bundledModel3DDir string
	webFS             fs.FS
	saving            sync.Mutex // Holdes, mens et valg læses, ændres og gemmes
}

func defaultBundledModel3DDir() string {
	for _, cand := range []string{"/app/assets/default_model3d", "assets/default_model3d"} {
		if st, err := os.Stat(filepath.Join(cand, "model.glb")); err == nil && !st.IsDir() {
			return cand
		}
	}
	return ""
}

func New(db *store.DB, authMgr *auth.Manager, eng *engine.Engine, dataDir string, webFS fs.FS) *Server {
	return &Server{
		db:                db,
		auth:              authMgr,
		eng:               eng,
		afirMap:           newAfirMapService(dataDir),
		uploadsDir:        filepath.Join(dataDir, "uploads"),
		backupsDir:        filepath.Join(dataDir, "backups"),
		bundledModel3DDir: defaultBundledModel3DDir(),
		webFS:             webFS,
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Offentlige endpoints (health, auth, openapi)
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/v2/health", s.handleHealth)
	mux.HandleFunc("GET /openapi.json", s.handleOpenAPI)
	mux.HandleFunc("GET /api/v2/auth/me", s.handleAuthMe)
	mux.HandleFunc("POST /api/v2/auth/setup", s.handleAuthSetup)
	mux.HandleFunc("POST /api/v2/auth/login", s.handleAuthLogin)
	mux.HandleFunc("POST /api/v2/auth/logout", s.handleAuthLogout)

	// Autentificerede læse-endpoints
	mux.HandleFunc("GET /api/v2/state", s.requireAuth(s.handleState))
	mux.HandleFunc("GET /api/v2/events", s.requireAuth(s.handleSSE))
	mux.HandleFunc("GET /api/v2/prices", s.requireAuth(s.handlePrices))
	mux.HandleFunc("GET /api/v2/sessions", s.requireAuth(s.handleSessions))
	mux.HandleFunc("GET /api/v2/trips", s.requireAuth(s.handleTrips))
	mux.HandleFunc("GET /api/v2/history", s.requireAuth(s.handleHistory))
	mux.HandleFunc("GET /api/v2/logs", s.requireAuth(s.handleLogs))
	mux.HandleFunc("GET /api/v2/map/chargers", s.requireAuth(s.handleMapChargers))
	mux.HandleFunc("POST /api/v2/map/chargers/refresh", s.requireWriter(s.handleMapChargersRefresh))
	mux.HandleFunc("GET /api/v2/map/trips", s.requireAuth(s.handleMapTrips))
	mux.HandleFunc("GET /api/v2/export/sessions.csv", s.requireAuth(s.handleExportSessionsCSV))
	mux.HandleFunc("GET /api/v2/export/trips.csv", s.requireAuth(s.handleExportTripsCSV))
	mux.HandleFunc("GET /api/uploads/{file}", s.handleUploadFile)
	mux.HandleFunc("GET /api/v2/assets/default_model3d/{file}", s.handleBundledModel3DFile)

	// Skrive-endpoints (admin / family)
	mux.HandleFunc("GET /api/v2/vehicles", s.requireAuth(s.handleListVehicles))
	mux.HandleFunc("POST /api/v2/vehicles", s.requireAdmin(s.handleCreateVehicle))
	mux.HandleFunc("PATCH /api/v2/vehicles/{id}", s.requireWriter(s.handlePatchVehicle))
	mux.HandleFunc("DELETE /api/v2/vehicles/{id}", s.requireAdmin(s.handleDeleteVehicle))
	mux.HandleFunc("POST /api/v2/vehicles/{id}/command", s.requireWriter(s.handleVehicleCommand))
	mux.HandleFunc("POST /api/v2/vehicles/{id}/sync", s.requireWriter(s.handleV1VehicleSync))
	mux.HandleFunc("GET /api/v2/vehicles/{id}/climate-plan", s.requireAuth(s.handleGetClimatePlan))
	mux.HandleFunc("POST /api/v2/vehicles/{id}/climate-plan", s.requireWriter(s.handleUpdateClimatePlan))
	mux.HandleFunc("PATCH /api/v2/vehicles/{id}/climate-plan", s.requireWriter(s.handleUpdateClimatePlan))
	mux.HandleFunc("GET /api/v2/vehicles/{id}/model3d", s.requireAuth(s.handleGetVehicleModel3D))
	mux.HandleFunc("POST /api/v2/vehicles/{id}/model3d", s.requireAdmin(s.handleUploadVehicleModel3D))
	mux.HandleFunc("DELETE /api/v2/vehicles/{id}/model3d", s.requireAdmin(s.handleDeleteVehicleModel3D))
	mux.HandleFunc("PATCH /api/v2/trips/{id}", s.requireWriter(s.handlePatchTrip))

	// Ladebokse, sikringsgrupper & solceller/målere
	mux.HandleFunc("GET /api/v2/chargers", s.requireAuth(s.handleListChargers))
	mux.HandleFunc("POST /api/v2/chargers", s.requireAdmin(s.handleCreateCharger))
	mux.HandleFunc("PATCH /api/v2/chargers/{id}", s.requireWriter(s.handlePatchChargerFull))
	mux.HandleFunc("DELETE /api/v2/chargers/{id}", s.requireAdmin(s.handleDeleteCharger))
	mux.HandleFunc("POST /api/v2/chargers/{id}/zaptec/command", s.requireWriter(s.handleV1ZaptecCommand))
	mux.HandleFunc("POST /api/v2/guest/start", s.requireWriter(s.handleGuestStart))
	mux.HandleFunc("POST /api/v2/guest/stop", s.requireWriter(s.handleGuestStop))

	mux.HandleFunc("GET /api/v2/circuits", s.requireAuth(s.handleListCircuits))
	mux.HandleFunc("POST /api/v2/circuits", s.requireAdmin(s.handleCreateCircuit))
	mux.HandleFunc("DELETE /api/v2/circuits/{id}", s.requireAdmin(s.handleDeleteCircuit))

	mux.HandleFunc("GET /api/v2/solar", s.requireAuth(s.handleListSolar))
	mux.HandleFunc("POST /api/v2/solar", s.requireAdmin(s.handleCreateSolar))
	mux.HandleFunc("PATCH /api/v2/solar/{id}", s.requireAdmin(s.handlePatchSolar))
	mux.HandleFunc("DELETE /api/v2/solar/{id}", s.requireAdmin(s.handleDeleteSolar))

	// Admin-endpoints (indstillinger, priser, HA, brugere, API-nøgler, backup, selvtjek)
	mux.HandleFunc("GET /api/v2/settings", s.requireAdmin(s.handleGetFullSettings))
	mux.HandleFunc("PATCH /api/v2/settings", s.requireAdmin(s.handlePatchFullSettings))
	mux.HandleFunc("POST /api/v2/prices/stromligning/discover", s.requireAdmin(s.handleStromligningDiscover))
	mux.HandleFunc("POST /api/v2/ha/test", s.requireAdmin(s.handleHATest))
	mux.HandleFunc("POST /api/v2/notify/test", s.requireAdmin(s.handleNotifyTest))
	mux.HandleFunc("POST /api/v2/selftest", s.requireAdmin(s.handleSelftest))
	mux.HandleFunc("GET /api/v2/remote-access/status", s.requireAdmin(s.handleRemoteAccessStatus))

	mux.HandleFunc("GET /api/v2/users", s.requireAdmin(s.handleListUsers))
	mux.HandleFunc("POST /api/v2/users", s.requireAdmin(s.handleCreateUser))
	mux.HandleFunc("PATCH /api/v2/users/{id}", s.requireAdmin(s.handlePatchUser))
	mux.HandleFunc("DELETE /api/v2/users/{id}", s.requireAdmin(s.handleDeleteUser))

	mux.HandleFunc("GET /api/v2/api-keys", s.requireAdmin(s.handleListAPIKeys))
	mux.HandleFunc("POST /api/v2/api-keys", s.requireAdmin(s.handleCreateAPIKey))
	mux.HandleFunc("DELETE /api/v2/api-keys/{id}", s.requireAdmin(s.handleDeleteAPIKey))
	mux.HandleFunc("GET /api/v2/backup/list", s.requireAdmin(s.handleBackupList))
	mux.HandleFunc("POST /api/v2/backup/now", s.requireAdmin(s.handleBackupNow))
	mux.HandleFunc("GET /api/v2/backup/download", s.requireAdmin(s.handleBackupDownload))

	// v1-kompatible endpoints (til native iOS-app & Home Assistant integration)
	s.registerV1Compat(mux)

	// Indlejret React SPA (alle andre stier)
	mux.HandleFunc("/", s.handleSPA)

	return securityHeaders(mux)
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

type authedHandler func(w http.ResponseWriter, r *http.Request, u *domain.User)

func (s *Server) requireAuth(fn authedHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := s.auth.ResolveRequest(r)
		if u == nil {
			writeError(w, http.StatusUnauthorized, "Login påkrævet")
			return
		}
		fn(w, r, u)
	}
}

func (s *Server) requireWriter(fn authedHandler) http.HandlerFunc {
	return s.requireAuth(func(w http.ResponseWriter, r *http.Request, u *domain.User) {
		if u.Role != "admin" && u.Role != "family" {
			writeError(w, http.StatusForbidden, "Din bruger har kun læseadgang")
			return
		}
		fn(w, r, u)
	})
}

func (s *Server) requireAdmin(fn authedHandler) http.HandlerFunc {
	return s.requireAuth(func(w http.ResponseWriter, r *http.Request, u *domain.User) {
		if u.Role != "admin" {
			writeError(w, http.StatusForbidden, "Kun administrator")
			return
		}
		fn(w, r, u)
	})
}

// --- Health & Auth ---

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	hasUsers, _ := s.db.HasUsers()
	st := s.eng.State()
	writeJSON(w, http.StatusOK, map[string]any{
		"status":         "ok",
		"version":        engine.AppVersion,
		"architecture":   "go-v2",
		"dry_run":        st.DryRun,
		"setup_required": !hasUsers,
		"ocpp_port":      st.OCPPPort,
		"ocpp_connected": len(st.OCPPConnected),
		"ha_connected":   st.HAConnected,
		"price_source":   strings.TrimSpace(strings.SplitN(st.PriceSource, "(", 2)[0]), // Uden login vises netselskabet ikke
	})
}

func (s *Server) handleAuthMe(w http.ResponseWriter, r *http.Request) {
	hasUsers, _ := s.db.HasUsers()
	u := s.auth.ResolveRequest(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"setup_required": !hasUsers,
		"user":           u,
	})
}

func (s *Server) handleAuthSetup(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username    string `json:"username"`
		Password    string `json:"password"`
		DisplayName string `json:"display_name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Ugyldig JSON")
		return
	}
	u, tok, err := s.auth.SetupFirstAdmin(body.Username, body.Password, body.DisplayName)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	setSessionCookie(w, r, tok)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "user": u})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Ugyldig JSON")
		return
	}
	u, tok, err := s.auth.Login(body.Username, body.Password, clientIP(r))
	if err != nil {
		writeError(w, http.StatusUnauthorized, err.Error())
		return
	}
	setSessionCookie(w, r, tok)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "user": u})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	s.auth.Logout(r)
	for _, name := range []string{auth.SessionCookieName, auth.LegacySessionCookieName} {
		http.SetCookie(w, &http.Cookie{
			Name:     name,
			Value:    "",
			Path:     "/",
			MaxAge:   -1,
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	isHTTPS := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	for _, name := range []string{auth.SessionCookieName, auth.LegacySessionCookieName} {
		http.SetCookie(w, &http.Cookie{
			Name:     name,
			Value:    token,
			Path:     "/",
			MaxAge:   int(auth.SessionTTL.Seconds()),
			HttpOnly: true,
			Secure:   isHTTPS,
			SameSite: http.SameSiteLaxMode,
		})
	}
}

// --- Live State, SSE & Prices ---

func (s *Server) handleState(w http.ResponseWriter, _ *http.Request, _ *domain.User) {
	writeJSON(w, http.StatusOK, s.eng.State())
}

func (s *Server) handleSSE(w http.ResponseWriter, r *http.Request, _ *domain.User) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "SSE ikke understøttet")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ch := s.eng.Subscribe()
	defer s.eng.Unsubscribe(ch)

	// Send øjeblikkeligt snapshot ved tilslutning
	if initData, err := json.Marshal(s.eng.State()); err == nil {
		fmt.Fprintf(w, "event: state\ndata: %s\n\n", initData)
		flusher.Flush()
	}

	keepalive := time.NewTicker(25 * time.Second)
	defer keepalive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case data := <-ch:
			fmt.Fprintf(w, "event: state\ndata: %s\n\n", data)
			flusher.Flush()
		case <-keepalive.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

func (s *Server) handlePrices(w http.ResponseWriter, _ *http.Request, _ *domain.User) {
	slots, src := s.eng.Prices()
	writeJSON(w, http.StatusOK, map[string]any{
		"source":   src,
		"currency": "DKK",
		"slots":    slots,
	})
}

// --- Vehicles ---

// cleanMode oversætter det, app, kort og Home Assistant sender, til de tilstande, styringen kender.
func cleanMode(raw string) (domain.ChargeMode, bool) {
	switch m := domain.ChargeMode(strings.ToLower(strings.TrimSpace(raw))); m {
	case domain.ModeSmart, domain.ModePriceCap, domain.ModeNow, domain.ModePause, domain.ModeManual:
		return m, true
	case domain.ModeSolar, domain.ModeSolarCheapest:
		return domain.ModeSmart, true
	case domain.ModeOff: // Home Assistants ord for Stop
		return domain.ModePause, true
	}
	return "", false
}

// cleanDeparture tjekker tidspunktet for en engangstur. Den tur, der allerede er gemt, må gerne sendes igen uændret.
func cleanDeparture(raw, saved string) (deadline, problem string) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == saved {
		return raw, ""
	}
	dt, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return "", "Tidspunktet kunne ikke læses"
	}
	if !dt.After(time.Now()) {
		return "", "Tidspunktet er allerede passeret"
	}
	return raw, ""
}

// patchProblem finder tal og tider, der ikke giver mening. De må ikke gemmes, for så lader bilen forkert eller slet ikke.
func patchProblem(target, session, trip *float64, readyBy *string, week json.RawMessage) string {
	for _, t := range []*float64{target, session, trip} {
		if t != nil && !validTarget(*t) {
			return "Målet skal være mellem 20 og 100 %"
		}
	}
	if readyBy != nil && strings.TrimSpace(*readyBy) != "" && !validClock(*readyBy) {
		return "Klar senest skal være et klokkeslæt, fx 07:00"
	}
	if len(week) > 0 && string(week) != "null" {
		var days map[string]struct {
			ReadyBy   string  `json:"ready_by"`
			TargetSoc float64 `json:"target_soc"`
		}
		if json.Unmarshal(week, &days) != nil {
			return "Ugeplanen kunne ikke læses"
		}
		for _, d := range days {
			if d.TargetSoc != 0 && !validTarget(d.TargetSoc) {
				return "Målet i ugeplanen skal være mellem 20 og 100 %"
			}
			if d.ReadyBy != "" && !validClock(d.ReadyBy) {
				return "Klar senest i ugeplanen skal være et klokkeslæt, fx 07:00"
			}
		}
	}
	return ""
}

func validTarget(t float64) bool { return t >= 20 && t <= 100 }

func validClock(raw string) bool {
	raw = strings.TrimSpace(raw)
	for _, layout := range []string{"15:04", "15:04:05"} {
		if _, err := time.Parse(layout, raw); err == nil {
			return true
		}
	}
	return false
}

// clientIP er adressen på den, der spørger. Kommer det gennem husets egen tunnel eller proxy, står den i en header.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	if ip == nil || !(ip.IsPrivate() || ip.IsLoopback()) {
		return host
	}
	if cf := net.ParseIP(strings.TrimSpace(r.Header.Get("CF-Connecting-IP"))); cf != nil {
		return cf.String()
	}
	hops := strings.Split(r.Header.Get("X-Forwarded-For"), ",") // Den sidste er sat af vores egen proxy
	if fwd := net.ParseIP(strings.TrimSpace(hops[len(hops)-1])); fwd != nil {
		return fwd.String()
	}
	return host
}

func (s *Server) handlePatchVehicle(w http.ResponseWriter, r *http.Request, u *domain.User) {
	id := r.PathValue("id")
	var patch struct {
		Name                 *string         `json:"name"`
		ModelKey             *string         `json:"model_key"`
		ModelName            *string         `json:"model_name"`
		CapacityKwh          *float64        `json:"capacity_kwh"`
		Chemistry            *string         `json:"chemistry"`
		VIN                  *string         `json:"vin"`
		RFIDTag              *string         `json:"rfid_tag"`
		Priority             *int            `json:"priority"`
		ChargeMode           *string         `json:"charge_mode"`
		DefaultChargeMode    *string         `json:"default_charge_mode"`
		PriceLimit           *bool           `json:"price_limit"`
		PlanStrategy         *string         `json:"plan_strategy"`
		TargetSoc            *float64        `json:"target_soc"`
		MinSoc               *float64        `json:"min_soc"`
		SessionTargetSoc     *float64        `json:"session_target_soc"`
		ClearSessionTgt      bool            `json:"clear_session_target"`
		ReadyBy              *string         `json:"ready_by"`
		PriceCap             *float64        `json:"price_cap"`
		CheapPriceLimit      *float64        `json:"cheap_price_limit"`
		ClearCheapPriceLimit bool            `json:"clear_cheap_price_limit"`
		BonusSoc             *float64        `json:"bonus_soc"`
		LFPCalibrationDays   *int            `json:"lfp_calibration_days"`
		WeekPlanEnabled      *bool           `json:"week_plan_enabled"`
		WeekPlan             json.RawMessage `json:"week_plan"`
		SmartDays            json.RawMessage `json:"smart_days"`
		OneTimeDeadline      json.RawMessage `json:"one_time_deadline"` // null rydder turen. Sådan annullerer telefonen den
		OneTimeTargetSoc     *float64        `json:"one_time_target_soc"`
		ClearOneTime         bool            `json:"clear_one_time"`
		APIDriver            *string         `json:"api_driver"`
		HAConfig             json.RawMessage `json:"ha_config"`
		CommuteConfig        json.RawMessage `json:"commute_config"`
		NotifyMorningReceipt *bool           `json:"notify_morning_receipt"`
		NotifyEveningWarning *bool           `json:"notify_evening_warning"`
		NotifyCheapFill      *bool           `json:"notify_cheap_fill"`
		ImageURL             *string         `json:"image_url"`
		Color                *string         `json:"color"`
	}
	if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
		writeError(w, http.StatusBadRequest, "Ugyldig JSON")
		return
	}
	stop := false
	if patch.ChargeMode != nil {
		mode, _ := cleanMode(*patch.ChargeMode)
		stop = mode == domain.ModePause
	}
	if msg := patchProblem(patch.TargetSoc, patch.SessionTargetSoc, patch.OneTimeTargetSoc, patch.ReadyBy, patch.WeekPlan); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}

	// Ét valg ad gangen, i den rækkefølge de kommer. Ellers kan et gammelt valg blive skrevet oven i et nyere.
	defer s.eng.BeginChoice()()
	s.saving.Lock()
	defer s.saving.Unlock()
	cableOut := stop && s.eng.CableOut(r.Context(), id) // Kan vente på ladeboksen, så bilen læses først bagefter

	vehicles, err := s.db.ListVehicles()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var target *domain.Vehicle
	for i := range vehicles {
		if vehicles[i].ID == id {
			target = &vehicles[i]
			break
		}
	}
	if target == nil {
		writeError(w, http.StatusNotFound, "Bil ikke fundet")
		return
	}

	if patch.Name != nil && strings.TrimSpace(*patch.Name) != "" {
		target.Name = strings.TrimSpace(*patch.Name)
	}
	if patch.ModelKey != nil {
		target.ModelKey = strings.TrimSpace(*patch.ModelKey)
	}
	if patch.ModelName != nil {
		target.ModelName = strings.TrimSpace(*patch.ModelName)
	}
	if patch.CapacityKwh != nil && *patch.CapacityKwh >= 5 && *patch.CapacityKwh <= 250 {
		target.CapacityKwh = *patch.CapacityKwh
	}
	if patch.Chemistry != nil {
		c := strings.ToLower(strings.TrimSpace(*patch.Chemistry))
		if c == "lfp" || c == "nmc" || c == "nca" {
			target.Chemistry = c
		}
	}
	if patch.VIN != nil {
		target.VIN = strings.TrimSpace(*patch.VIN)
	}
	if patch.RFIDTag != nil {
		target.RFIDTag = strings.TrimSpace(*patch.RFIDTag)
	}
	if patch.Priority != nil && *patch.Priority >= 1 && *patch.Priority <= 10 {
		target.Priority = *patch.Priority
	}
	if patch.DefaultChargeMode != nil {
		mode, ok := cleanMode(*patch.DefaultChargeMode)
		if strings.TrimSpace(*patch.DefaultChargeMode) == "" {
			mode, ok = domain.ModeSmart, true
		}
		if !ok || mode == domain.ModeNow || mode == domain.ModePause {
			writeError(w, http.StatusBadRequest, "Bilens normale ladning kan kun være Smart, Lad kun under pris eller Styr selv")
			return
		}
		target.DefaultChargeMode = string(mode)
	}
	if patch.ChargeMode != nil {
		mode, ok := cleanMode(*patch.ChargeMode)
		if !ok {
			writeError(w, http.StatusBadRequest, "Den måde at lade på findes ikke. Vælg Smart, Lad kun under pris, Lad nu, Stop eller Styr selv")
			return
		}
		switch mode {
		case domain.ModeSmart, domain.ModePriceCap:
			if patch.DefaultChargeMode == nil { // Lad nu og Stop går tilbage til den plan, der sidst er valgt
				target.DefaultChargeMode = string(mode)
			}
		case domain.ModePause:
			if cableOut { // Der er intet at stoppe, og et gammelt stop må ikke koste næste nat
				if mode, ok = cleanMode(target.DefaultChargeMode); !ok || mode == domain.ModePause || mode == domain.ModeNow {
					mode = domain.ModeSmart
				}
			}
		}
		target.ChargeMode = mode
	}
	if patch.PriceLimit != nil { // Prisgrænsen er en indstilling i ladeplanen: et stop, Lad nu, Styr selv eller en gæst gælder stadig
		mode := domain.ModeSmart
		if *patch.PriceLimit {
			mode = domain.ModePriceCap
		}
		target.DefaultChargeMode = string(mode)
		if target.ChargeMode == domain.ModeSmart || target.ChargeMode == domain.ModePriceCap {
			target.ChargeMode = mode
		}
	}
	if patch.PlanStrategy != nil && (*patch.PlanStrategy == "daily" || *patch.PlanStrategy == "week_safe" || *patch.PlanStrategy == "week_cheapest") {
		target.PlanStrategy = *patch.PlanStrategy
	}
	if patch.TargetSoc != nil && *patch.TargetSoc >= 20 && *patch.TargetSoc <= 100 {
		if math.Round(*patch.TargetSoc) != math.Round(target.TargetSoc) {
			target.SessionTargetSoc = nil // Et nyt mål afløser målet for denne gang. Telefonen sender også målet med, når det er uændret
		}
		target.TargetSoc = *patch.TargetSoc
	}
	if patch.MinSoc != nil && *patch.MinSoc >= 5 && *patch.MinSoc <= 80 {
		target.MinSoc = *patch.MinSoc
	}
	if patch.ClearSessionTgt {
		target.SessionTargetSoc = nil
	} else if patch.SessionTargetSoc != nil {
		target.SessionTargetSoc = patch.SessionTargetSoc
	}
	if patch.ReadyBy != nil && strings.Contains(*patch.ReadyBy, ":") {
		target.ReadyBy = strings.TrimSpace(*patch.ReadyBy)
	}
	if patch.PriceCap != nil && *patch.PriceCap >= 0 {
		target.PriceCap = *patch.PriceCap
	}
	if patch.ClearCheapPriceLimit {
		target.CheapPriceLimit = nil
	} else if patch.CheapPriceLimit != nil {
		target.CheapPriceLimit = patch.CheapPriceLimit
	}
	if patch.BonusSoc != nil && *patch.BonusSoc >= 50 && *patch.BonusSoc <= 100 {
		target.BonusSoc = *patch.BonusSoc
	}
	if patch.LFPCalibrationDays != nil && *patch.LFPCalibrationDays >= 0 && *patch.LFPCalibrationDays <= 90 {
		target.LFPCalibrationDays = *patch.LFPCalibrationDays
	}
	if patch.WeekPlanEnabled != nil {
		target.WeekPlanEnabled = *patch.WeekPlanEnabled
	}
	if len(patch.WeekPlan) > 0 && string(patch.WeekPlan) != "null" {
		target.WeekPlanJSON = string(patch.WeekPlan)
	}
	if len(patch.SmartDays) > 0 && string(patch.SmartDays) != "null" {
		target.SmartDaysJSON = string(patch.SmartDays)
	}
	if patch.ClearOneTime || string(patch.OneTimeDeadline) == "null" {
		target.OneTimeDeadline = ""
		target.OneTimeTargetSoc = nil
	} else {
		if len(patch.OneTimeDeadline) > 0 {
			var raw string
			if json.Unmarshal(patch.OneTimeDeadline, &raw) != nil {
				writeError(w, http.StatusBadRequest, "Tidspunktet kunne ikke læses")
				return
			}
			deadline, msg := cleanDeparture(raw, target.OneTimeDeadline)
			if msg != "" {
				writeError(w, http.StatusBadRequest, msg)
				return
			}
			target.OneTimeDeadline = deadline
		}
		if patch.OneTimeTargetSoc != nil {
			target.OneTimeTargetSoc = patch.OneTimeTargetSoc
		}
	}
	if patch.APIDriver != nil && strings.TrimSpace(*patch.APIDriver) != "" {
		target.APIDriver = strings.TrimSpace(*patch.APIDriver)
	}
	if len(patch.HAConfig) > 0 && string(patch.HAConfig) != "null" {
		target.HAConfigJSON = string(patch.HAConfig)
	}
	if len(patch.CommuteConfig) > 0 && string(patch.CommuteConfig) != "null" {
		target.CommuteConfigJSON = string(patch.CommuteConfig)
	}
	if patch.NotifyMorningReceipt != nil {
		target.NotifyMorningReceipt = *patch.NotifyMorningReceipt
	}
	if patch.NotifyEveningWarning != nil {
		target.NotifyEveningWarning = *patch.NotifyEveningWarning
	}
	if patch.NotifyCheapFill != nil {
		target.NotifyCheapFill = *patch.NotifyCheapFill
	}
	if patch.ImageURL != nil {
		target.ImageURL = strings.TrimSpace(*patch.ImageURL)
	}
	if patch.Color != nil && strings.TrimSpace(*patch.Color) != "" {
		target.Color = strings.TrimSpace(*patch.Color)
	}

	if err := s.db.SaveVehicle(*target); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if patch.ChargeMode != nil && patch.Name == nil { // Et tryk på en tilstand, ikke bare gemte indstillinger
		s.eng.UserChoseMode(target.ID)
	}
	s.db.AppendEvent("vehicle", "info", target.ID,
		fmt.Sprintf("%s opdateret af %s: %s, mål %.0f %%, klar kl. %s", target.Name, u.Username, engine.Word(string(target.ChargeMode)), target.TargetSoc, target.ReadyBy),
		"bruger", "gemt")
	s.eng.TriggerTick()
	writeJSON(w, http.StatusOK, target)
}

func (s *Server) handleVehicleCommand(w http.ResponseWriter, r *http.Request, u *domain.User) {
	id := r.PathValue("id")
	var body struct {
		Command string         `json:"command"`
		Params  map[string]any `json:"params"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Command == "" {
		writeError(w, http.StatusBadRequest, "Mangler command")
		return
	}
	msg, err := s.eng.SendVehicleCommand(r.Context(), id, body.Command, body.Params, u.Username)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": msg})
}

// --- Sessions, Trips, History & Logs ---

func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request, _ *domain.User) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	list, err := s.db.ListSessions(limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if list == nil {
		list = []domain.ChargeSession{}
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleTrips(w http.ResponseWriter, r *http.Request, _ *domain.User) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	list, err := s.db.ListTrips(limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if list == nil {
		list = []domain.Trip{}
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handlePatchTrip(w http.ResponseWriter, r *http.Request, _ *domain.User) {
	id := r.PathValue("id")
	var body struct {
		Business bool   `json:"business"`
		Purpose  string `json:"purpose"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Ugyldig JSON")
		return
	}
	if err := s.db.UpdateTripBusiness(id, body.Business, body.Purpose); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleHistory(w http.ResponseWriter, _ *http.Request, _ *domain.User) {
	ov, err := s.db.HistoryOverview()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	settings, _ := s.db.GetSettings()
	ov.RefundEnabled = settings["refund_enabled"] == "1" || settings["refund_enabled"] == "true"
	if v, err := strconv.ParseFloat(settings["refund_rate_kr"], 64); err == nil {
		ov.RefundRateKr = v
	}
	writeJSON(w, http.StatusOK, ov)
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request, _ *domain.User) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	list, err := s.db.ListEvents(limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if list == nil {
		list = []domain.EventLogEntry{}
	}
	writeJSON(w, http.StatusOK, list)
}

// csvTime er dansk tid i en form, regneark forstår.
func csvTime(raw string) string {
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return raw
	}
	return t.In(copenhagenNow().Location()).Format("2006-01-02 15:04")
}

func (s *Server) handleExportSessionsCSV(w http.ResponseWriter, _ *http.Request, _ *domain.User) {
	list, err := s.db.ListSessions(2000)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="evledger-v2-sessions.csv"`)
	fmt.Fprintln(w, "Dato;Bil;Sted;Start %;Slut %;kWh;Pris;Valuta")
	for _, item := range list {
		s0, s1 := "", ""
		if item.StartSoc != nil {
			s0 = fmt.Sprintf("%.0f", *item.StartSoc)
		}
		if item.EndSoc != nil {
			s1 = fmt.Sprintf("%.0f", *item.EndSoc)
		}
		loc := item.LocationName
		if loc == "" {
			switch item.Kind {
			case "home":
				loc = "Hjemme"
			case "guest":
				loc = "Gæst"
			default:
				loc = item.Kind
			}
		}
		fmt.Fprintf(w, "%s;%s;%s;%s;%s;%.2f;%.2f;%s\n",
			csvTime(item.StartedAt), item.VehicleName, loc, s0, s1, item.Kwh, item.Cost, item.Currency)
	}
}

// --- Settings, API Keys & Backup ---

func (s *Server) handleGetSettings(w http.ResponseWriter, _ *http.Request, _ *domain.User) {
	m, err := s.db.GetSettings()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// Skjul evt. følsomme værdier
	safe := make(map[string]string, len(m))
	for k, v := range m {
		low := strings.ToLower(k)
		if strings.Contains(low, "secret") || strings.Contains(low, "token") || strings.Contains(low, "password") {
			continue
		}
		safe[k] = v
	}
	writeJSON(w, http.StatusOK, safe)
}

func (s *Server) handlePatchSettings(w http.ResponseWriter, r *http.Request, u *domain.User) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Ugyldig JSON")
		return
	}
	allowed := map[string]bool{
		"dry_run": true, "currency": true, "price_area": true, "tariff_dkk": true, "vat_rate": true,
		"refund_enabled": true, "refund_rate_kr": true, "plan_merge_gap_min": true, "plan_merge_max_kr": true,
		"site_name": true,
	}
	for k, v := range body {
		if !allowed[k] {
			continue
		}
		val := dotNumber(strings.TrimSpace(fmt.Sprint(v)))
		if b, ok := v.(bool); ok {
			if b {
				val = "1"
			} else {
				val = "0"
			}
		}
		_ = s.db.SetSetting(k, val)
	}
	s.db.AppendEvent("system", "info", "", "Indstillinger opdateret af "+u.Username, "bruger", "gemt")
	s.eng.TriggerTick()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListAPIKeys(w http.ResponseWriter, _ *http.Request, _ *domain.User) {
	list, err := s.db.ListAPIKeys()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if list == nil {
		list = []domain.APIKey{}
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreateAPIKey(w http.ResponseWriter, r *http.Request, _ *domain.User) {
	var body struct {
		Name string `json:"name"`
		Role string `json:"role"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Ugyldig JSON")
		return
	}
	if body.Role == "" {
		body.Role = "admin"
	}
	ak, raw, err := s.auth.CreateAPIKey(body.Name, body.Role)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":      ak.ID,
		"name":    ak.Name,
		"prefix":  ak.Prefix,
		"role":    ak.Role,
		"api_key": raw,
	})
}

func (s *Server) handleDeleteAPIKey(w http.ResponseWriter, r *http.Request, _ *domain.User) {
	if err := s.db.DeleteAPIKey(r.PathValue("id")); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleBackupNow(w http.ResponseWriter, r *http.Request, u *domain.User) {
	name := fmt.Sprintf("evledger-v2-%s.db", time.Now().Format("2006-01-02_150405"))
	dst := filepath.Join(s.backupsDir, name)
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if err := s.db.Backup(ctx, dst); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.db.AppendEvent("system", "info", "", "Backup oprettet af "+u.Username, "bruger", name)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "file": name})
}

func (s *Server) handleUploadFile(w http.ResponseWriter, r *http.Request) {
	name := filepath.Base(r.PathValue("file"))
	if name == "" || name == "." || strings.Contains(name, "..") {
		http.NotFound(w, r)
		return
	}
	full := filepath.Join(s.uploadsDir, name)
	if _, err := os.Stat(full); err != nil {
		http.NotFound(w, r)
		return
	}
	lower := strings.ToLower(name)
	if strings.HasSuffix(lower, ".glb") {
		w.Header().Set("Content-Type", "model/gltf-binary")
		w.Header().Set("Cache-Control", "no-cache")
	} else if strings.HasSuffix(lower, "_meta.json") || strings.HasSuffix(lower, "_studio.png") {
		w.Header().Set("Cache-Control", "no-cache")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=86400")
	}
	http.ServeFile(w, r, full)
}

func (s *Server) handleBundledModel3DFile(w http.ResponseWriter, r *http.Request) {
	if s.bundledModel3DDir == "" {
		http.NotFound(w, r)
		return
	}
	file := filepath.Base(strings.TrimSpace(r.PathValue("file")))
	switch file {
	case "model.glb":
		w.Header().Set("Content-Type", "model/gltf-binary")
	case "meta.json":
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
	case "studio.png":
		w.Header().Set("Content-Type", "image/png")
	default:
		http.NotFound(w, r)
		return
	}
	full := filepath.Join(s.bundledModel3DDir, file)
	if _, err := os.Stat(full); err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=86400")
	http.ServeFile(w, r, full)
}

func (s *Server) handleGetVehicleModel3D(w http.ResponseWriter, r *http.Request, _ *domain.User) {
	id := filepath.Base(strings.TrimSpace(r.PathValue("id")))
	if id == "" || id == "." || strings.Contains(id, "..") {
		writeError(w, http.StatusBadRequest, "ugyldigt bil-id")
		return
	}
	glbPath := filepath.Join(s.uploadsDir, "veh_"+id+".glb")
	st, err := os.Stat(glbPath)
	if err != nil {
		// Falder tilbage til pakkens indbyggede 3D-standardmodel, hvis bilen ikke har sin egen upload.
		if s.bundledModel3DDir != "" {
			if bst, berr := os.Stat(filepath.Join(s.bundledModel3DDir, "model.glb")); berr == nil && !bst.IsDir() {
				_, hasMeta := os.Stat(filepath.Join(s.bundledModel3DDir, "meta.json"))
				_, hasStudio := os.Stat(filepath.Join(s.bundledModel3DDir, "studio.png"))
				ver := bst.ModTime().Unix()
				resp := map[string]any{
					"exists":     true,
					"bundled":    true,
					"size":       bst.Size(),
					"updated_at": bst.ModTime().UTC().Format(time.RFC3339),
					"model_url":  fmt.Sprintf("/api/v2/assets/default_model3d/model.glb?v=%d", ver),
					"has_meta":   hasMeta == nil,
					"has_studio": hasStudio == nil,
				}
				if hasMeta == nil {
					resp["meta_url"] = fmt.Sprintf("/api/v2/assets/default_model3d/meta.json?v=%d", ver)
				}
				if hasStudio == nil {
					resp["studio_url"] = fmt.Sprintf("/api/v2/assets/default_model3d/studio.png?v=%d", ver)
				}
				writeJSON(w, http.StatusOK, resp)
				return
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"exists": false})
		return
	}
	metaPath := filepath.Join(s.uploadsDir, "veh_"+id+"_meta.json")
	studioPath := filepath.Join(s.uploadsDir, "veh_"+id+"_studio.png")
	_, hasMeta := os.Stat(metaPath)
	_, hasStudio := os.Stat(studioPath)
	ver := st.ModTime().Unix()
	resp := map[string]any{
		"exists":     true,
		"size":       st.Size(),
		"updated_at": st.ModTime().UTC().Format(time.RFC3339),
		"model_url":  fmt.Sprintf("/api/uploads/veh_%s.glb?v=%d", id, ver),
		"has_meta":   hasMeta == nil,
		"has_studio": hasStudio == nil,
	}
	if hasMeta == nil {
		resp["meta_url"] = fmt.Sprintf("/api/uploads/veh_%s_meta.json?v=%d", id, ver)
	}
	if hasStudio == nil {
		resp["studio_url"] = fmt.Sprintf("/api/uploads/veh_%s_studio.png?v=%d", id, ver)
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleUploadVehicleModel3D(w http.ResponseWriter, r *http.Request, u *domain.User) {
	id := filepath.Base(strings.TrimSpace(r.PathValue("id")))
	if id == "" || id == "." || strings.Contains(id, "..") {
		writeError(w, http.StatusBadRequest, "ugyldigt bil-id")
		return
	}
	const maxUpload = 150 << 20 // maks 150 MB (.glb eller .zip fra tesla-model-extractor)
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload)
	var data []byte
	var err error
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
		if err = r.ParseMultipartForm(32 << 20); err != nil {
			writeError(w, http.StatusBadRequest, "kunne ikke læse filupload (maks 150 MB)")
			return
		}
		f, _, ferr := r.FormFile("file")
		if ferr != nil {
			writeError(w, http.StatusBadRequest, "mangler filfeltet 'file'")
			return
		}
		defer f.Close()
		data, err = io.ReadAll(io.LimitReader(f, maxUpload+1))
	} else {
		data, err = io.ReadAll(io.LimitReader(r.Body, maxUpload+1))
	}
	if err != nil || len(data) < 12 || int64(len(data)) > maxUpload {
		writeError(w, http.StatusBadRequest, "ugyldig, tom eller for stor fil (maks 150 MB)")
		return
	}
	if err := os.MkdirAll(s.uploadsDir, 0o755); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	glbDst := filepath.Join(s.uploadsDir, "veh_"+id+".glb")
	metaDst := filepath.Join(s.uploadsDir, "veh_"+id+"_meta.json")
	studioDst := filepath.Join(s.uploadsDir, "veh_"+id+"_studio.png")

	var glbData, metaData, studioData []byte

	switch {
	case string(data[:4]) == "glTF":
		glbData = data
	case len(data) >= 4 && data[0] == 'P' && data[1] == 'K' && data[2] == 3 && data[3] == 4:
		// ZIP-eksport fra tesla-model-extractor (indeholder fx Model3.glb + unreal.json + studio_panorama.png)
		zr, zerr := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if zerr != nil {
			writeError(w, http.StatusBadRequest, "kunne ikke åbne .zip-filen")
			return
		}
		var bestGlb *zip.File
		for _, zf := range zr.File {
			if zf.FileInfo().IsDir() {
				continue
			}
			ln := strings.ToLower(zf.Name)
			base := strings.ToLower(filepath.Base(zf.Name))
			if strings.HasSuffix(base, ".glb") && !strings.Contains(ln, "/wheels/") && !strings.Contains(ln, "/cables/") {
				if bestGlb == nil || zf.UncompressedSize64 > bestGlb.UncompressedSize64 {
					bestGlb = zf
				}
			} else if base == "unreal.json" && metaData == nil {
				if rc, err := zf.Open(); err == nil {
					metaData, _ = io.ReadAll(io.LimitReader(rc, 10<<20))
					_ = rc.Close()
				}
			} else if (base == "studio_panorama.png" || strings.HasSuffix(base, "panorama.png")) && studioData == nil {
				if rc, err := zf.Open(); err == nil {
					studioData, _ = io.ReadAll(io.LimitReader(rc, 25<<20))
					_ = rc.Close()
				}
			}
		}
		if bestGlb == nil {
			writeError(w, http.StatusBadRequest, "fandt ingen bil-.glb inde i .zip-filen (eksportér med tesla-model-extractor i GLB-tilstand)")
			return
		}
		rc, oerr := bestGlb.Open()
		if oerr != nil {
			writeError(w, http.StatusBadRequest, "kunne ikke læse .glb fra .zip")
			return
		}
		glbData, err = io.ReadAll(io.LimitReader(rc, maxUpload))
		_ = rc.Close()
		if err != nil || len(glbData) < 12 || string(glbData[:4]) != "glTF" {
			writeError(w, http.StatusBadRequest, ".glb-filen i .zip er ikke en gyldig binær glTF-model")
			return
		}
	default:
		writeError(w, http.StatusBadRequest, "filen skal være en Tesla-app .glb eller en .zip fra tesla-model-extractor")
		return
	}

	if err := os.WriteFile(glbDst, glbData, 0o644); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(metaData) > 0 {
		_ = os.WriteFile(metaDst, metaData, 0o644)
	} else {
		_ = os.Remove(metaDst)
	}
	if len(studioData) > 0 {
		_ = os.WriteFile(studioDst, studioData, 0o644)
	} else {
		_ = os.Remove(studioDst)
	}

	ver := time.Now().Unix()
	resp := map[string]any{
		"ok":         true,
		"model_url":  fmt.Sprintf("/api/uploads/veh_%s.glb?v=%d", id, ver),
		"size":       len(glbData),
		"has_meta":   len(metaData) > 0,
		"has_studio": len(studioData) > 0,
	}
	if len(metaData) > 0 {
		resp["meta_url"] = fmt.Sprintf("/api/uploads/veh_%s_meta.json?v=%d", id, ver)
	}
	if len(studioData) > 0 {
		resp["studio_url"] = fmt.Sprintf("/api/uploads/veh_%s_studio.png?v=%d", id, ver)
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDeleteVehicleModel3D(w http.ResponseWriter, r *http.Request, u *domain.User) {
	id := filepath.Base(strings.TrimSpace(r.PathValue("id")))
	if id == "" || id == "." || strings.Contains(id, "..") {
		writeError(w, http.StatusBadRequest, "ugyldigt bil-id")
		return
	}
	_ = os.Remove(filepath.Join(s.uploadsDir, "veh_"+id+".glb"))
	_ = os.Remove(filepath.Join(s.uploadsDir, "veh_"+id+"_meta.json"))
	_ = os.Remove(filepath.Join(s.uploadsDir, "veh_"+id+"_studio.png"))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGuestStart(w http.ResponseWriter, r *http.Request, u *domain.User) {
	var body engine.GuestStartRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "ugyldigt JSON-format")
		return
	}
	gs, err := s.eng.StartGuestCharge(r.Context(), body, u.Username)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "guest": gs})
}

func (s *Server) handleGuestStop(w http.ResponseWriter, r *http.Request, u *domain.User) {
	sess, err := s.eng.StopGuestCharge(r.Context(), u.Username, "stoppet af "+u.Username)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "session": sess})
}

func (s *Server) handleSPA(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeError(w, http.StatusNotFound, "Ukendt API-rute")
		return
	}
	p := strings.TrimPrefix(filepath.Clean(r.URL.Path), "/")
	if p == "" || p == "." {
		p = "index.html"
	}
	if f, err := s.webFS.Open(p); err == nil {
		_ = f.Close()
		http.FileServer(http.FS(s.webFS)).ServeHTTP(w, r)
		return
	}
	// SPA fallback til index.html
	data, err := fs.ReadFile(s.webFS, "index.html")
	if err != nil {
		http.Error(w, "Frontend mangler", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(data)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"detail": msg, "error": msg})
}
