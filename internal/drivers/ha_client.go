package drivers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
)

// HAClient forbinder direkte til brugerens Home Assistant (lokalt LAN) til:
//   - Supplerende/fallback bil-telemetri (ha_config: soc_entity, range_entity, charging_entity)
//   - Bilkommandoer gennem HA's eksisterende Tesla/bil-integration (nul ekstra betalt API!)
//   - Push-notifikationer til iPhone ("Bilen er færdigladet" / ladefejl)
type HAClient struct {
	baseURL string
	token   string
	client  *http.Client

	mu        sync.Mutex
	connected bool
	lastCheck time.Time
}

func NewHAClient(baseURL, token string) *HAClient {
	return &HAClient{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		token:   strings.TrimSpace(token),
		client:  SharedHTTPClient,
	}
}

func (h *HAClient) Configured() bool {
	return h != nil && h.baseURL != "" && h.token != ""
}

func (h *HAClient) TestConnection(ctx context.Context) error {
	if !h.Configured() {
		return fmt.Errorf("Home Assistant URL eller token mangler")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.baseURL+"/api/", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+h.token)
	resp, err := h.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("Home Assistant svarede HTTP %d", resp.StatusCode)
	}
	h.mu.Lock()
	h.connected = true
	h.lastCheck = time.Now()
	h.mu.Unlock()
	return nil
}

func (h *HAClient) NotifyWithError(ctx context.Context, targetsCSV, title, message string) (int, error) {
	if !h.Configured() {
		return 0, fmt.Errorf("Home Assistant er ikke forbundet")
	}
	sent := 0
	var lastErr error
	for _, raw := range strings.Split(targetsCSV, ",") {
		svc := strings.TrimSpace(strings.TrimPrefix(raw, "notify."))
		if svc == "" {
			continue
		}
		if err := h.CallService(ctx, "notify", svc, notifyPayload(title, message)); err != nil {
			lastErr = err
		} else {
			sent++
		}
	}
	if sent == 0 {
		if lastErr != nil {
			return 0, lastErr
		}
		return 0, fmt.Errorf("ingen gyldige notify-modtagere angivet")
	}
	return sent, nil
}

func (h *HAClient) Connected(ctx context.Context) bool {
	if !h.Configured() {
		return false
	}
	h.mu.Lock()
	if time.Since(h.lastCheck) < 60*time.Second {
		c := h.connected
		h.mu.Unlock()
		return c
	}
	h.mu.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.baseURL+"/api/", nil)
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+h.token)
	resp, err := h.client.Do(req)
	ok := err == nil && resp != nil && resp.StatusCode == http.StatusOK
	if resp != nil {
		resp.Body.Close()
	}
	h.mu.Lock()
	h.connected = ok
	h.lastCheck = time.Now()
	h.mu.Unlock()
	return ok
}

func (h *HAClient) GetEntityState(ctx context.Context, entityID string) (string, bool) {
	if !h.Configured() || strings.TrimSpace(entityID) == "" {
		return "", false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.baseURL+"/api/states/"+entityID, nil)
	if err != nil {
		return "", false
	}
	req.Header.Set("Authorization", "Bearer "+h.token)
	resp, err := h.client.Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", false
	}
	var out struct {
		State string `json:"state"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", false
	}
	low := strings.ToLower(strings.TrimSpace(out.State))
	if low == "" || low == "unknown" || low == "unavailable" {
		return "", false
	}
	return out.State, true
}

// GetRawEntityState returnerer (state, true) også når en input_text er tom (""),
// men returnerer ("", false) ved HTTP 404 eller unknown/unavailable.
func (h *HAClient) GetRawEntityState(ctx context.Context, entityID string) (string, bool) {
	if !h.Configured() || strings.TrimSpace(entityID) == "" {
		return "", false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.baseURL+"/api/states/"+entityID, nil)
	if err != nil {
		return "", false
	}
	req.Header.Set("Authorization", "Bearer "+h.token)
	resp, err := h.client.Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", false
	}
	var out struct {
		State string `json:"state"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", false
	}
	low := strings.ToLower(strings.TrimSpace(out.State))
	if low == "unknown" || low == "unavailable" {
		return "", false
	}
	return strings.TrimSpace(out.State), true
}

// HAClimatePlanSnapshot repræsenterer bilens klar_kl-hjælpere i Home Assistant.
type HAClimatePlanSnapshot struct {
	Slug          string
	OnceUnix      int64
	WeeklyEnabled bool
	WeeklyTime    string
	WeeklyDays    []int
	TempC         float64
	LeadMinutes   int
	StopAfterMin  int
	MinBatteryPct int
	AllowAway     bool
	HoldBattery   bool
	StatusText    string
	LastGoalUnix  int64
	StopAtUnix    int64
}

// ReadClimatePlanHA finder og læser input_*.*_klar_kl_*-hjælpere i Home Assistant for bilen.
func (h *HAClient) ReadClimatePlanHA(ctx context.Context, slugCandidates []string) (*HAClimatePlanSnapshot, bool) {
	if !h.Configured() {
		return nil, false
	}
	seen := map[string]bool{}
	var slug string
	var onceRaw string
	for _, cand := range slugCandidates {
		c := strings.ToLower(strings.TrimSpace(cand))
		if c == "" || seen[c] {
			continue
		}
		seen[c] = true
		if val, ok := h.GetRawEntityState(ctx, "input_text."+c+"_klar_kl_engang"); ok {
			slug = c
			onceRaw = val
			break
		}
	}
	if slug == "" {
		return nil, false
	}

	snap := &HAClimatePlanSnapshot{
		Slug:          slug,
		WeeklyTime:    "07:00",
		WeeklyDays:    []int{1, 2, 3, 4, 5},
		TempC:         21.0,
		LeadMinutes:   20,
		StopAfterMin:  15,
		MinBatteryPct: 30,
	}
	if ts, err := strconv.ParseInt(strings.TrimSpace(onceRaw), 10, 64); err == nil && ts > 0 {
		snap.OnceUnix = ts
	}
	if s, ok := h.GetRawEntityState(ctx, "input_boolean."+slug+"_klar_kl_aktiv"); ok {
		snap.WeeklyEnabled = strings.EqualFold(s, "on")
	}
	if s, ok := h.GetRawEntityState(ctx, "input_datetime."+slug+"_klar_kl_tid"); ok && len(s) >= 5 {
		snap.WeeklyTime = s[:5]
	}
	if s, ok := h.GetRawEntityState(ctx, "input_text."+slug+"_klar_kl_dage"); ok && s != "" {
		days := []int{}
		for _, p := range strings.Split(s, ",") {
			if d, err := strconv.Atoi(strings.TrimSpace(p)); err == nil && d >= 1 && d <= 7 {
				days = append(days, d)
			}
		}
		if len(days) > 0 {
			snap.WeeklyDays = days
		}
	}
	if s, ok := h.GetRawEntityState(ctx, "input_number."+slug+"_klar_kl_temperatur"); ok {
		if v, err := strconv.ParseFloat(s, 64); err == nil && v >= 15 && v <= 28 {
			snap.TempC = v
		}
	}
	if s, ok := h.GetRawEntityState(ctx, "input_number."+slug+"_klar_kl_forvarmning"); ok {
		if v, err := strconv.ParseFloat(s, 64); err == nil && v >= 5 && v <= 90 {
			snap.LeadMinutes = int(v)
		}
	}
	if s, ok := h.GetRawEntityState(ctx, "input_number."+slug+"_klar_kl_stop_efter"); ok {
		if v, err := strconv.ParseFloat(s, 64); err == nil && v >= 5 && v <= 90 {
			snap.StopAfterMin = int(v)
		}
	}
	if s, ok := h.GetRawEntityState(ctx, "input_number."+slug+"_klar_kl_min_batteri"); ok {
		if v, err := strconv.ParseFloat(s, 64); err == nil && v >= 5 && v <= 90 {
			snap.MinBatteryPct = int(v)
		}
	}
	if s, ok := h.GetRawEntityState(ctx, "input_boolean."+slug+"_klar_kl_ude"); ok {
		snap.AllowAway = strings.EqualFold(s, "on")
	}
	if s, ok := h.GetRawEntityState(ctx, "input_boolean."+slug+"_klar_kl_hold_batteri"); ok {
		snap.HoldBattery = strings.EqualFold(s, "on")
	}
	if s, ok := h.GetRawEntityState(ctx, "input_text."+slug+"_klar_kl_status"); ok {
		snap.StatusText = s
	}
	if s, ok := h.GetRawEntityState(ctx, "input_text."+slug+"_klar_kl_sidste_maal"); ok {
		if ts, err := strconv.ParseInt(s, 10, 64); err == nil && ts > 0 {
			snap.LastGoalUnix = ts
		}
	}
	if s, ok := h.GetRawEntityState(ctx, "input_text."+slug+"_klar_kl_stop_ved"); ok {
		if ts, err := strconv.ParseInt(s, 10, 64); err == nil && ts > 0 {
			snap.StopAtUnix = ts
		}
	}
	return snap, true
}

// WriteClimatePlanHA synkroniserer en opdateret klimaplan direkte over i Home Assistants klar_kl-hjælpere.
func (h *HAClient) WriteClimatePlanHA(ctx context.Context, slugCandidates []string, cp domain.ClimatePlan) bool {
	if !h.Configured() {
		return false
	}
	snap, ok := h.ReadClimatePlanHA(ctx, slugCandidates)
	if !ok || snap == nil {
		return false
	}
	slug := snap.Slug

	onceStr := ""
	if cp.OnceUnix > 0 {
		onceStr = strconv.FormatInt(cp.OnceUnix, 10)
	}
	_ = h.CallService(ctx, "input_text", "set_value", map[string]any{
		"entity_id": "input_text." + slug + "_klar_kl_engang",
		"value":     onceStr,
	})
	_ = h.CallService(ctx, "input_number", "set_value", map[string]any{
		"entity_id": "input_number." + slug + "_klar_kl_temperatur",
		"value":     cp.TempC,
	})
	_ = h.CallService(ctx, "input_number", "set_value", map[string]any{
		"entity_id": "input_number." + slug + "_klar_kl_forvarmning",
		"value":     cp.LeadMinutes,
	})
	_ = h.CallService(ctx, "input_number", "set_value", map[string]any{
		"entity_id": "input_number." + slug + "_klar_kl_stop_efter",
		"value":     cp.StopAfterMin,
	})
	_ = h.CallService(ctx, "input_number", "set_value", map[string]any{
		"entity_id": "input_number." + slug + "_klar_kl_min_batteri",
		"value":     cp.MinBatteryPct,
	})
	if cp.WeeklyEnabled {
		_ = h.CallService(ctx, "input_boolean", "turn_on", map[string]any{"entity_id": "input_boolean." + slug + "_klar_kl_aktiv"})
	} else {
		_ = h.CallService(ctx, "input_boolean", "turn_off", map[string]any{"entity_id": "input_boolean." + slug + "_klar_kl_aktiv"})
	}
	if len(cp.WeeklyTime) >= 5 {
		_ = h.CallService(ctx, "input_datetime", "set_datetime", map[string]any{
			"entity_id": "input_datetime." + slug + "_klar_kl_tid",
			"time":      cp.WeeklyTime[:5] + ":00",
		})
	}
	if len(cp.WeeklyDays) > 0 {
		parts := make([]string, 0, len(cp.WeeklyDays))
		for _, d := range cp.WeeklyDays {
			if d >= 1 && d <= 7 {
				parts = append(parts, strconv.Itoa(d))
			}
		}
		if len(parts) > 0 {
			_ = h.CallService(ctx, "input_text", "set_value", map[string]any{
				"entity_id": "input_text." + slug + "_klar_kl_dage",
				"value":     strings.Join(parts, ","),
			})
		}
	}
	if cp.AllowAway {
		_ = h.CallService(ctx, "input_boolean", "turn_on", map[string]any{"entity_id": "input_boolean." + slug + "_klar_kl_ude"})
	} else {
		_ = h.CallService(ctx, "input_boolean", "turn_off", map[string]any{"entity_id": "input_boolean." + slug + "_klar_kl_ude"})
	}
	if cp.HoldBattery {
		_ = h.CallService(ctx, "input_boolean", "turn_on", map[string]any{"entity_id": "input_boolean." + slug + "_klar_kl_hold_batteri"})
	} else {
		_ = h.CallService(ctx, "input_boolean", "turn_off", map[string]any{"entity_id": "input_boolean." + slug + "_klar_kl_hold_batteri"})
	}
	if cp.StatusText != "" {
		_ = h.CallService(ctx, "input_text", "set_value", map[string]any{
			"entity_id": "input_text." + slug + "_klar_kl_status",
			"value":     cp.StatusText,
		})
	}
	return true
}

// WriteClimateRuntimeHA opdaterer runtime-markører (sidste_maal, stop_ved, engang, status) i HA.
func (h *HAClient) WriteClimateRuntimeHA(ctx context.Context, slug string, lastGoalUnix, stopAtUnix, onceUnix int64, status string) {
	if !h.Configured() || slug == "" {
		return
	}
	if lastGoalUnix > 0 {
		_ = h.CallService(ctx, "input_text", "set_value", map[string]any{
			"entity_id": "input_text." + slug + "_klar_kl_sidste_maal",
			"value":     strconv.FormatInt(lastGoalUnix, 10),
		})
	}
	stopStr := ""
	if stopAtUnix > 0 {
		stopStr = strconv.FormatInt(stopAtUnix, 10)
	}
	_ = h.CallService(ctx, "input_text", "set_value", map[string]any{
		"entity_id": "input_text." + slug + "_klar_kl_stop_ved",
		"value":     stopStr,
	})
	onceStr := ""
	if onceUnix > 0 {
		onceStr = strconv.FormatInt(onceUnix, 10)
	}
	_ = h.CallService(ctx, "input_text", "set_value", map[string]any{
		"entity_id": "input_text." + slug + "_klar_kl_engang",
		"value":     onceStr,
	})
	if status != "" {
		_ = h.CallService(ctx, "input_text", "set_value", map[string]any{
			"entity_id": "input_text." + slug + "_klar_kl_status",
			"value":     status,
		})
	}
}

// GetEntityWithAttrs henter både state og attributes fra en HA-entitet.
func (h *HAClient) GetEntityWithAttrs(ctx context.Context, entityID string) (string, map[string]any, bool) {
	if !h.Configured() || strings.TrimSpace(entityID) == "" {
		return "", nil, false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.baseURL+"/api/states/"+entityID, nil)
	if err != nil {
		return "", nil, false
	}
	req.Header.Set("Authorization", "Bearer "+h.token)
	resp, err := h.client.Do(req)
	if err != nil {
		return "", nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", nil, false
	}
	var out struct {
		State      string         `json:"state"`
		Attributes map[string]any `json:"attributes"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", nil, false
	}
	low := strings.ToLower(strings.TrimSpace(out.State))
	if low == "" || low == "unknown" || low == "unavailable" {
		return "", nil, false
	}
	return out.State, out.Attributes, true
}

func haVehiclePrefix(haConfigJSON string) string {
	var cfg map[string]string
	if json.Unmarshal([]byte(haConfigJSON), &cfg) != nil {
		return ""
	}
	if ent := cfg["soc_entity"]; ent != "" {
		parts := strings.SplitN(ent, ".", 2)
		if len(parts) == 2 {
			p := strings.TrimSuffix(parts[1], "_battery")
			p = strings.TrimSuffix(p, "_soc")
			return p
		}
	}
	return ""
}

// VehicleControlSnapshot indeholder live status på lås, klima, afrimning, sentry, temperaturer og ladeloft fra HA.
type VehicleControlSnapshot struct {
	Locked         *bool
	ClimateOn      *bool
	DefrostOn      *bool
	SentryMode     *bool
	InsideTempC    *float64
	OutsideTempC   *float64
	DriverTempC    *float64
	ChargeLimitSoc *float64
}

// PollVehicleControlsHA læser bilens aktuelle kontrol-tilstande direkte fra Home Assistant.
func (h *HAClient) PollVehicleControlsHA(ctx context.Context, haConfigJSON string) *VehicleControlSnapshot {
	if !h.Configured() {
		return nil
	}
	prefix := haVehiclePrefix(haConfigJSON)
	if prefix == "" {
		return nil
	}
	snap := &VehicleControlSnapshot{}
	found := false

	if st, ok := h.GetEntityState(ctx, "lock."+prefix+"_lock"); ok {
		b := strings.EqualFold(st, "locked")
		snap.Locked = &b
		found = true
	}
	if st, attrs, ok := h.GetEntityWithAttrs(ctx, "climate."+prefix+"_climate"); ok {
		b := !strings.EqualFold(st, "off")
		snap.ClimateOn = &b
		if v := cfgFloat(attrs, "current_temperature"); v != 0 {
			snap.InsideTempC = &v
		}
		if v := cfgFloat(attrs, "temperature"); v != 0 {
			snap.DriverTempC = &v
		}
		found = true
	}
	if st, ok := h.GetEntityState(ctx, "switch."+prefix+"_defrost"); ok {
		b := strings.EqualFold(st, "on")
		snap.DefrostOn = &b
		found = true
	}
	if st, ok := h.GetEntityState(ctx, "switch."+prefix+"_sentry_mode"); ok {
		b := strings.EqualFold(st, "on")
		snap.SentryMode = &b
		found = true
	}
	if st, ok := h.GetEntityState(ctx, "number."+prefix+"_charge_limit"); ok {
		if v, err := strconv.ParseFloat(st, 64); err == nil && v >= 50 && v <= 100 {
			snap.ChargeLimitSoc = &v
			found = true
		}
	}
	if st, ok := h.GetEntityState(ctx, "sensor."+prefix+"_outside_temperature"); ok {
		if v, err := strconv.ParseFloat(st, 64); err == nil {
			snap.OutsideTempC = &v
			found = true
		}
	}
	if !found {
		return nil
	}
	return snap
}

// PollVehicleHA læser SoC, rækkevidde og ladestatus fra bilens konfigurerede HA-entiteter.
func (h *HAClient) PollVehicleHA(ctx context.Context, haConfigJSON string) (soc, rangeKm *float64, plugged, charging *bool) {
	if !h.Configured() || strings.TrimSpace(haConfigJSON) == "" || haConfigJSON == "{}" {
		return nil, nil, nil, nil
	}
	var cfg map[string]string
	if json.Unmarshal([]byte(haConfigJSON), &cfg) != nil {
		return nil, nil, nil, nil
	}
	if s, ok := h.GetEntityState(ctx, cfg["soc_entity"]); ok {
		if v, err := strconv.ParseFloat(s, 64); err == nil {
			soc = &v
		}
	}
	if s, ok := h.GetEntityState(ctx, cfg["range_entity"]); ok {
		if v, err := strconv.ParseFloat(s, 64); err == nil {
			rangeKm = &v
		}
	}
	if s, ok := h.GetEntityState(ctx, cfg["plugged_entity"]); ok {
		l := strings.ToLower(s)
		b := l == "on" || l == "true" || l == "connected" || l == "charging"
		plugged = &b
	}
	if s, ok := h.GetEntityState(ctx, cfg["charging_entity"]); ok {
		l := strings.ToLower(s)
		b := l == "on" || l == "true" || l == "charging"
		charging = &b
	}
	return soc, rangeKm, plugged, charging
}

func (h *HAClient) CallService(ctx context.Context, domain, service string, payload map[string]any) error {
	if !h.Configured() {
		return fmt.Errorf("Home Assistant ikke konfigureret")
	}
	b, _ := json.Marshal(payload)
	u := fmt.Sprintf("%s/api/services/%s/%s", h.baseURL, domain, service)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+h.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := h.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HA %s.%s HTTP %d", domain, service, resp.StatusCode)
	}
	return nil
}

// SendVehicleCommand udfører almindelige Tesla/bil-kommandoer via Home Assistant-entiteter afledt af ha_config.
func (h *HAClient) SendVehicleCommand(ctx context.Context, haConfigJSON, command string, params map[string]any) error {
	if !h.Configured() {
		return fmt.Errorf("Home Assistant ikke forbundet")
	}
	var cfg map[string]string
	_ = json.Unmarshal([]byte(haConfigJSON), &cfg)
	// Udled bilens HA-præfiks (fx "sensor.my_ev_battery" -> "my_ev")
	prefix := ""
	if ent := cfg["soc_entity"]; ent != "" {
		parts := strings.SplitN(ent, ".", 2)
		if len(parts) == 2 {
			prefix = strings.TrimSuffix(parts[1], "_battery")
			prefix = strings.TrimSuffix(prefix, "_soc")
		}
	}
	if prefix == "" {
		return fmt.Errorf("ingen HA-entitetspræfiks konfigureret for bilen")
	}

	switch command {
	case "lock", "door_lock":
		return h.CallService(ctx, "lock", "lock", map[string]any{"entity_id": "lock." + prefix + "_lock"})
	case "unlock", "door_unlock":
		return h.CallService(ctx, "lock", "unlock", map[string]any{"entity_id": "lock." + prefix + "_lock"})
	case "climate_on":
		return h.CallService(ctx, "climate", "turn_on", map[string]any{"entity_id": "climate." + prefix + "_climate"})
	case "climate_off":
		return h.CallService(ctx, "climate", "turn_off", map[string]any{"entity_id": "climate." + prefix + "_climate"})
	case "defrost_on":
		return h.CallService(ctx, "switch", "turn_on", map[string]any{"entity_id": "switch." + prefix + "_defrost"})
	case "defrost_off":
		return h.CallService(ctx, "switch", "turn_off", map[string]any{"entity_id": "switch." + prefix + "_defrost"})
	case "sentry_on":
		return h.CallService(ctx, "switch", "turn_on", map[string]any{"entity_id": "switch." + prefix + "_sentry_mode"})
	case "sentry_off":
		return h.CallService(ctx, "switch", "turn_off", map[string]any{"entity_id": "switch." + prefix + "_sentry_mode"})
	case "wake":
		return h.CallService(ctx, "button", "press", map[string]any{"entity_id": "button." + prefix + "_wake"})
	case "honk":
		return h.CallService(ctx, "button", "press", map[string]any{"entity_id": "button." + prefix + "_horn"})
	case "flash", "flash_lights":
		return h.CallService(ctx, "button", "press", map[string]any{"entity_id": "button." + prefix + "_flash_lights"})
	case "set_temperature":
		temp := cfgFloat(params, "temp", "temperature", "value")
		if temp < 15 || temp > 28 {
			return fmt.Errorf("ugyldig temperatur: %.1f", temp)
		}
		return h.CallService(ctx, "climate", "set_temperature", map[string]any{
			"entity_id":   "climate." + prefix + "_climate",
			"temperature": temp,
		})
	case "open_charge_port":
		return h.CallService(ctx, "cover", "open_cover", map[string]any{
			"entity_id": "cover." + prefix + "_charge_port_door",
		})
	case "set_charge_limit":
		pct := cfgFloat(params, "percent", "value")
		if pct < 50 || pct > 100 {
			return fmt.Errorf("ugyldig ladegrænse: %.0f", pct)
		}
		return h.CallService(ctx, "number", "set_value", map[string]any{
			"entity_id": "number." + prefix + "_charge_limit",
			"value":     int(pct),
		})
	default:
		return fmt.Errorf("ukendt bilkommando: %s", command)
	}
}

// notifyPayload giver alle beskeder samme ikon, så de er til at kende på telefonen.
func notifyPayload(title, message string) map[string]any {
	return map[string]any{
		"title":   title,
		"message": message,
		"data": map[string]any{
			"notification_icon":       "mdi:ev-station",
			"notification_icon_color": "white",
			"color":                   "#16a34a",
		},
	}
}

func (h *HAClient) Notify(ctx context.Context, targetsCSV, title, message string) {
	if !h.Configured() || strings.TrimSpace(targetsCSV) == "" {
		return
	}
	for _, raw := range strings.Split(targetsCSV, ",") {
		svc := strings.TrimSpace(strings.TrimPrefix(raw, "notify."))
		if svc == "" {
			continue
		}
		_ = h.CallService(ctx, "notify", svc, notifyPayload(title, message))
	}
}
