package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/auth"
	"github.com/MRDonnii/evledger-v2/internal/domain"
	"github.com/MRDonnii/evledger-v2/internal/engine"
	"github.com/MRDonnii/evledger-v2/internal/store"
)

type Server struct {
	db         *store.DB
	auth       *auth.Manager
	eng        *engine.Engine
	uploadsDir string
	backupsDir string
	webFS      fs.FS
}

func New(db *store.DB, authMgr *auth.Manager, eng *engine.Engine, dataDir string, webFS fs.FS) *Server {
	return &Server{
		db:         db,
		auth:       authMgr,
		eng:        eng,
		uploadsDir: filepath.Join(dataDir, "uploads"),
		backupsDir: filepath.Join(dataDir, "backups"),
		webFS:      webFS,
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
	mux.HandleFunc("GET /api/v2/export/sessions.csv", s.requireAuth(s.handleExportSessionsCSV))
	mux.HandleFunc("GET /api/uploads/{file}", s.handleUploadFile)

	// Skrive-endpoints (admin / family)
	mux.HandleFunc("PATCH /api/v2/vehicles/{id}", s.requireWriter(s.handlePatchVehicle))
	mux.HandleFunc("POST /api/v2/vehicles/{id}/command", s.requireWriter(s.handleVehicleCommand))
	mux.HandleFunc("PATCH /api/v2/trips/{id}", s.requireWriter(s.handlePatchTrip))

	// Admin-endpoints
	mux.HandleFunc("GET /api/v2/settings", s.requireAdmin(s.handleGetSettings))
	mux.HandleFunc("PATCH /api/v2/settings", s.requireAdmin(s.handlePatchSettings))
	mux.HandleFunc("GET /api/v2/api-keys", s.requireAdmin(s.handleListAPIKeys))
	mux.HandleFunc("POST /api/v2/api-keys", s.requireAdmin(s.handleCreateAPIKey))
	mux.HandleFunc("DELETE /api/v2/api-keys/{id}", s.requireAdmin(s.handleDeleteAPIKey))
	mux.HandleFunc("POST /api/v2/backup/now", s.requireAdmin(s.handleBackupNow))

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
		"price_source":   st.PriceSource,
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
	u, tok, err := s.auth.Login(body.Username, body.Password, r.RemoteAddr)
	if err != nil {
		writeError(w, http.StatusUnauthorized, err.Error())
		return
	}
	setSessionCookie(w, r, tok)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "user": u})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	s.auth.Logout(r)
	http.SetCookie(w, &http.Cookie{
		Name:     auth.SessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	isHTTPS := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	http.SetCookie(w, &http.Cookie{
		Name:     auth.SessionCookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   int(auth.SessionTTL.Seconds()),
		HttpOnly: true,
		Secure:   isHTTPS,
		SameSite: http.SameSiteLaxMode,
	})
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

func (s *Server) handlePatchVehicle(w http.ResponseWriter, r *http.Request, u *domain.User) {
	id := r.PathValue("id")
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

	var patch struct {
		ChargeMode       *string  `json:"charge_mode"`
		TargetSoc        *float64 `json:"target_soc"`
		MinSoc           *float64 `json:"min_soc"`
		SessionTargetSoc *float64 `json:"session_target_soc"`
		ClearSessionTgt  bool     `json:"clear_session_target"`
		ReadyBy          *string  `json:"ready_by"`
		PriceCap         *float64 `json:"price_cap"`
		WeekPlanEnabled  *bool    `json:"week_plan_enabled"`
		OneTimeDeadline  *string  `json:"one_time_deadline"`
		OneTimeTargetSoc *float64 `json:"one_time_target_soc"`
		ClearOneTime     bool     `json:"clear_one_time"`
	}
	if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
		writeError(w, http.StatusBadRequest, "Ugyldig JSON")
		return
	}
	if patch.ChargeMode != nil {
		target.ChargeMode = domain.ChargeMode(*patch.ChargeMode)
	}
	if patch.TargetSoc != nil && *patch.TargetSoc >= 20 && *patch.TargetSoc <= 100 {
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
	if patch.WeekPlanEnabled != nil {
		target.WeekPlanEnabled = *patch.WeekPlanEnabled
	}
	if patch.ClearOneTime {
		target.OneTimeDeadline = ""
		target.OneTimeTargetSoc = nil
	} else {
		if patch.OneTimeDeadline != nil {
			target.OneTimeDeadline = *patch.OneTimeDeadline
		}
		if patch.OneTimeTargetSoc != nil {
			target.OneTimeTargetSoc = patch.OneTimeTargetSoc
		}
	}

	if err := s.db.SaveVehicle(*target); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.db.AppendEvent("vehicle", "info", target.ID,
		fmt.Sprintf("%s opdateret af %s (tilstand=%s, mål=%.0f%%, klar=%s)", target.Name, u.Username, target.ChargeMode, target.TargetSoc, target.ReadyBy),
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
	st := s.eng.State()
	if st.DryRun {
		s.db.AppendEvent("dry_run", "info", id,
			fmt.Sprintf("Bilkommando '%s' (af %s) simuleret i Dry-Run", body.Command, u.Username),
			"dry_run", "ikke sendt til bilen")
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      true,
			"dry_run": true,
			"message": fmt.Sprintf("Prøvekørsel: kommandoen '%s' blev logget men ikke sendt til bilen.", body.Command),
		})
		return
	}
	s.db.AppendEvent("vehicle", "info", id, fmt.Sprintf("Kommando '%s' anmodet af %s", body.Command, u.Username), "bruger", "queued")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "Kommando modtaget"})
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
			if item.Kind == "home" {
				loc = "Hjemme"
			} else {
				loc = item.Kind
			}
		}
		fmt.Fprintf(w, "%s;%s;%s;%s;%s;%.2f;%.2f;%s\n",
			item.StartedAt, item.VehicleName, loc, s0, s1, item.Kwh, item.Cost, item.Currency)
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
		val := fmt.Sprint(v)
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
	s.db.AppendEvent("system", "info", "", "Backup oprettet af "+u.Username, "manual_backup", name)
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
	w.Header().Set("Cache-Control", "public, max-age=86400")
	http.ServeFile(w, r, full)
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
