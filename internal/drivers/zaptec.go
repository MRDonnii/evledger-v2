package drivers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
)

// zaptecBaseURL kan peges mod en efterligning i prøver.
var zaptecBaseURL = "https://api.zaptec.com"

// ErrNothingSent: ladeboksen er allerede åben og tilbyder strøm, så der var intet at sende.
var ErrNothingSent = errors.New("ladeboksen tilbyder allerede strøm – intet sendt")

// ZaptecClient er den direkte Zaptec Cloud-driver med alle indbyggede sikkerhedsregler:
//   - Respekterer StateId -2 (IsOnline) og sender aldrig kommandoer til en offline boks.
//   - Skånsom mod Zaptec Cloud (30s tilsluttet / 120s frakoblet / 10s efter kommando / 429 Retry-After).
//   - Start sender kun blide kommandoer (authorizecharge i mode 2, 507 i mode 5 eller mode 3 efter 506, no-op i mode 3).
//   - Stop bruger udelukkende 506 (StopChargingFinal) — aldrig 502 (forårsager stop/start-puls).
type ZaptecClient struct {
	localID   string
	chargerID string
	user      string
	password  string
	phases    int
	client    *http.Client

	mu              sync.Mutex
	token           string
	tokenExp        time.Time
	mode            string
	online          bool
	failCount       int
	nextPollAt      time.Time
	nextRegularPoll time.Time
	lastCmd         string
	setpointA       *float64
	finalStop       bool // Ladeboksen har fået et endeligt stop (StateId 718)
	lastSessionID   string
	lastError       string
	clock           func() time.Time
	cachedTel       *domain.ChargerTelemetry
}

func NewZaptecClient(localID string, cfg map[string]any, phases int) *ZaptecClient {
	if phases != 1 && phases != 3 {
		phases = 3
	}
	return &ZaptecClient{
		localID:   localID,
		chargerID: cfgString(cfg, "id", "charger_id"),
		user:      cfgString(cfg, "user", "username"),
		password:  cfgString(cfg, "password"),
		phases:    phases,
		client:    SharedHTTPClient,
		online:    true,
		clock:     time.Now,
	}
}

// SetClock bruges af prøver, der spoler en hel nat igennem.
func (z *ZaptecClient) SetClock(clock func() time.Time) {
	z.mu.Lock()
	z.clock = clock
	z.mu.Unlock()
}

// SetZaptecBaseURL peger alle Zaptec-kald mod en efterligning i prøver. Returnerer den gamle adresse.
func SetZaptecBaseURL(u string) string {
	old := zaptecBaseURL
	zaptecBaseURL = u
	return old
}

// LastCommand er den seneste kommando, der er sendt. Gemmes, så start efter en genstart stadig passer.
func (z *ZaptecClient) LastCommand() string {
	z.mu.Lock()
	defer z.mu.Unlock()
	return z.lastCmd
}

func (z *ZaptecClient) RestoreLastCommand(cmd string) {
	z.mu.Lock()
	defer z.mu.Unlock()
	if z.lastCmd == "" {
		z.lastCmd = cmd
	}
}

func (z *ZaptecClient) Configured() bool {
	return z != nil && z.chargerID != "" && z.user != "" && z.password != ""
}

func (z *ZaptecClient) SessionID() string {
	z.mu.Lock()
	defer z.mu.Unlock()
	return z.lastSessionID
}

func (z *ZaptecClient) LastError() string {
	z.mu.Lock()
	defer z.mu.Unlock()
	return z.lastError
}

func (z *ZaptecClient) ensureTokenLocked(ctx context.Context) (string, error) {
	if z.token != "" && z.clock().Before(z.tokenExp.Add(-60*time.Second)) {
		return z.token, nil
	}
	form := url.Values{}
	form.Set("grant_type", "password")
	form.Set("username", z.user)
	form.Set("password", z.password)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, zaptecBaseURL+"/oauth/token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := z.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
		return "", fmt.Errorf("Zaptec OAuth HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var tok struct {
		AccessToken string  `json:"access_token"`
		ExpiresIn   float64 `json:"expires_in"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tok); err != nil {
		return "", err
	}
	if tok.AccessToken == "" {
		return "", fmt.Errorf("tomt Zaptec access_token")
	}
	if tok.ExpiresIn <= 0 {
		tok.ExpiresIn = 3600
	}
	z.token = tok.AccessToken
	z.tokenExp = z.clock().Add(time.Duration(tok.ExpiresIn) * time.Second)
	return z.token, nil
}

// AskNow får næste Poll til at spørge skyen i stedet for at genbruge det sidste svar. Pausen efter fejl gælder stadig.
func (z *ZaptecClient) AskNow() {
	z.mu.Lock()
	z.nextRegularPoll = time.Time{}
	z.mu.Unlock()
}

func (z *ZaptecClient) Poll(ctx context.Context) domain.ChargerTelemetry {
	now := z.clock().UTC()
	if !z.Configured() {
		return domain.ChargerTelemetry{ChargerID: z.localID, State: domain.ChargerUnknown, Online: false, ActivePhases: z.phases, UpdatedAt: now}
	}

	z.mu.Lock()
	if z.failCount > 0 && z.clock().Before(z.nextPollAt) {
		z.mu.Unlock()
		return domain.ChargerTelemetry{ChargerID: z.localID, State: domain.ChargerOffline, Online: false, ActivePhases: z.phases, UpdatedAt: now}
	}
	if !z.online && z.clock().Before(z.nextRegularPoll) {
		z.mu.Unlock() // Boksen er væk fra skyen. Spørg roligt, ellers svarer Zaptec "for mange kald"
		return domain.ChargerTelemetry{ChargerID: z.localID, State: domain.ChargerOffline, Online: false, ActivePhases: z.phases, UpdatedAt: now}
	}
	if z.cachedTel != nil && z.clock().Before(z.nextRegularPoll) {
		cp := *z.cachedTel
		z.mu.Unlock()
		return cp
	}
	tok, err := z.ensureTokenLocked(ctx)
	z.mu.Unlock()

	if err != nil {
		return z.noteFailure(err, now)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, zaptecBaseURL+"/api/chargers/"+z.chargerID+"/state", nil)
	if err != nil {
		return z.noteFailure(err, now)
	}
	req.Header.Set("Authorization", "Bearer "+tok)

	resp, err := z.client.Do(req)
	if err != nil {
		return z.noteFailure(err, now)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized {
		z.mu.Lock()
		z.token = ""
		z.mu.Unlock()
		return z.noteFailure(fmt.Errorf("Zaptec 401 – fornyer login"), now)
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		waitS := 120.0
		if ra := resp.Header.Get("Retry-After"); ra != "" {
			if v, err := strconv.ParseFloat(ra, 64); err == nil {
				waitS = math.Max(60, math.Min(v, 900))
			}
		}
		z.mu.Lock()
		z.failCount++
		z.nextPollAt = z.clock().Add(time.Duration(waitS) * time.Second)
		z.cachedTel = nil
		z.lastError = fmt.Sprintf("Zaptec 429 rate-limit (venter %.0fs)", waitS)
		z.mu.Unlock()
		return domain.ChargerTelemetry{ChargerID: z.localID, State: domain.ChargerOffline, Online: false, ActivePhases: z.phases, UpdatedAt: now}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return z.noteFailure(fmt.Errorf("Zaptec state HTTP %d", resp.StatusCode), now)
	}

	var rows []struct {
		StateId       int    `json:"StateId"`
		Timestamp     string `json:"Timestamp"`
		ValueAsString string `json:"ValueAsString"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rows); err != nil {
		return z.noteFailure(err, now)
	}

	obs := make(map[int]string, len(rows))
	var newestData time.Time
	for _, r := range rows {
		obs[r.StateId] = r.ValueAsString
		switch r.StateId {
		case 513, 553, 507, 508, 509, 710:
			if t := parseZaptecTS(r.Timestamp); !t.IsZero() && t.After(newestData) {
				newestData = t
			}
		}
	}

	z.mu.Lock()
	defer z.mu.Unlock()

	z.failCount = 0
	z.nextPollAt = time.Time{}

	if sp, err := strconv.ParseFloat(strings.TrimSpace(obs[510]), 64); err == nil && sp > 0 {
		z.setpointA = &sp
	}

	onlineStr := strings.ToLower(strings.TrimSpace(obs[-2]))
	if onlineStr == "" {
		onlineStr = "1"
	}
	z.online = onlineStr != "0" && onlineStr != "false"
	if !z.online {
		z.cachedTel = nil
		z.nextRegularPoll = z.clock().Add(60 * time.Second)
		z.lastError = "Laderen er offline i Zaptec-skyen; data er gamle"
		return domain.ChargerTelemetry{ChargerID: z.localID, State: domain.ChargerOffline, Online: false, ActivePhases: z.phases, UpdatedAt: now}
	}

	mode := strings.TrimSpace(obs[710])
	prevMode := z.mode
	z.mode = mode
	fs := strings.ToLower(strings.TrimSpace(obs[718]))
	z.finalStop = fs == "1" || fs == "true"
	z.lastError = ""
	z.lastSessionID = strings.TrimSpace(obs[721])

	st := ParseZaptecMode(mode)
	powerW := parseFloatOr(obs[513], 0)
	energyKwh := parseFloatOr(obs[553], 0)
	c1 := parseFloatOr(obs[507], 0)
	c2 := parseFloatOr(obs[508], 0)
	c3 := parseFloatOr(obs[509], 0)
	maxPhaseA := math.Max(c1, math.Max(c2, c3))

	// Zero-power mode=3 efter StopChargingFinal (506) eller når bilen venter -> PAUSED så styringen genstarter rent.
	if st == domain.ChargerCharging && powerW < 50.0 && maxPhaseA < 0.5 {
		st = domain.ChargerPaused
	}

	curA := 0.0
	if maxPhaseA >= 0.5 {
		curA = maxPhaseA
	} else if st == domain.ChargerCharging {
		curA = parseFloatOr(obs[510], 16)
	}

	activePhases := z.phases
	if c1 >= 0.5 || c2 >= 0.5 || c3 >= 0.5 {
		n := 0
		if c1 >= 0.5 {
			n++
		}
		if c2 >= 0.5 {
			n++
		}
		if c3 >= 0.5 {
			n++
		}
		if n > 0 {
			activePhases = n
		}
	}

	faultCode := ""
	faultMsg := ""
	if warn := strings.TrimSpace(obs[804]); warn != "" && warn != "0" {
		faultCode = "zaptec_warn_" + warn
		faultMsg = "Zaptec advarsel #" + warn
	}

	if st == domain.ChargerDisconnected {
		z.lastCmd = "" // Et stop gælder kun den tilslutning, det blev sendt i
	}
	if st == domain.ChargerDisconnected && prevMode != "" && prevMode != mode {
		z.nextRegularPoll = z.clock().Add(60 * time.Second) // Kablet er lige taget ud: bekræft det med én aflæsning til
	} else if st == domain.ChargerDisconnected {
		z.nextRegularPoll = z.clock().Add(120 * time.Second)
	} else {
		z.nextRegularPoll = z.clock().Add(30 * time.Second)
	}

	updatedAt := now
	if !newestData.IsZero() && now.Sub(newestData) < 24*time.Hour {
		updatedAt = now // Frisk cloud-poll bekræfter online status; newestData kan være ældre når bilen holder stille
	}

	tel := domain.ChargerTelemetry{
		ChargerID:    z.localID,
		State:        st,
		Online:       true,
		PowerW:       math.Round(powerW*10) / 10,
		CurrentA:     math.Round(curA*10) / 10,
		ActivePhases: activePhases,
		EnergyKwh:    math.Round(energyKwh*1000) / 1000,
		FaultCode:    faultCode,
		FaultMessage: faultMsg,
		UpdatedAt:    updatedAt,
	}
	z.cachedTel = &tel
	return tel
}

func (z *ZaptecClient) noteFailure(err error, now time.Time) domain.ChargerTelemetry {
	z.mu.Lock()
	defer z.mu.Unlock()
	z.cachedTel = nil
	z.failCount++
	exp := z.failCount - 1
	if exp > 4 {
		exp = 4
	}
	delay := math.Min(120.0, 10.0*math.Pow(2, float64(exp)))
	z.nextPollAt = z.clock().Add(time.Duration(delay) * time.Second)
	z.lastError = err.Error()
	return domain.ChargerTelemetry{ChargerID: z.localID, State: domain.ChargerOffline, Online: false, ActivePhases: z.phases, UpdatedAt: now}
}

func ParseZaptecMode(mode string) domain.ChargerState {
	switch strings.TrimSpace(mode) {
	case "1":
		return domain.ChargerDisconnected
	case "2":
		return domain.ChargerReady
	case "3":
		return domain.ChargerCharging
	case "5":
		return domain.ChargerPaused
	default:
		return domain.ChargerUnknown
	}
}

func parseZaptecTS(raw string) time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05.9999999", "2006-01-02T15:04:05"} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

func (z *ZaptecClient) checkOnlineLocked(cmd string) error {
	if !z.online || z.failCount > 0 {
		return fmt.Errorf("Zaptec %s nægtet: laderen er offline (%s)", cmd, z.lastError)
	}
	return nil
}

func (z *ZaptecClient) pollSoonLocked() {
	soon := z.clock().Add(10 * time.Second)
	if z.nextRegularPoll.IsZero() || z.nextRegularPoll.After(soon) {
		z.nextRegularPoll = soon
	}
}

// Start sender præcis én skånsom start-kommando passende til Zaptec-tilstanden (aldrig 10001).
func (z *ZaptecClient) Start(ctx context.Context) error {
	z.mu.Lock()
	if err := z.checkOnlineLocked("start"); err != nil {
		z.mu.Unlock()
		return err
	}
	mode := z.mode
	stopped := z.finalStop || z.lastCmd == "506"
	z.mu.Unlock()

	switch {
	case mode == "2":
		return z.Authorize(ctx)
	case mode == "5":
		return z.sendCommand(ctx, 507)
	case mode == "3" && stopped:
		return z.sendCommand(ctx, 507)
	case mode == "3":
		return ErrNothingSent // Allerede autoriseret og tilbyder strøm
	default:
		return fmt.Errorf("Zaptec start ikke sendt i tilstand %q", mode)
	}
}

// Stop bruger udelukkende 506 (StopChargingFinal), aldrig 502.
func (z *ZaptecClient) Stop(ctx context.Context) error {
	return z.sendCommand(ctx, 506)
}

func (z *ZaptecClient) Resume(ctx context.Context) error {
	return z.sendCommand(ctx, 507)
}

func (z *ZaptecClient) Restart(ctx context.Context) error {
	z.mu.Lock()
	z.cachedTel = nil
	z.mu.Unlock()
	return z.sendCommand(ctx, 102)
}

func (z *ZaptecClient) Deauthorize(ctx context.Context) error {
	return z.sendCommand(ctx, 10001)
}

func (z *ZaptecClient) Authorize(ctx context.Context) error {
	z.mu.Lock()
	if err := z.checkOnlineLocked("authorize"); err != nil {
		z.mu.Unlock()
		return err
	}
	tok, err := z.ensureTokenLocked(ctx)
	z.lastCmd = "authorize"
	z.pollSoonLocked()
	z.mu.Unlock()
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, zaptecBaseURL+"/api/chargers/"+z.chargerID+"/authorizecharge", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := z.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		z.mu.Lock()
		z.token = ""
		z.mu.Unlock()
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
		return fmt.Errorf("Zaptec authorize HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

func (z *ZaptecClient) sendCommand(ctx context.Context, cmdID int) error {
	z.mu.Lock()
	if err := z.checkOnlineLocked(strconv.Itoa(cmdID)); err != nil {
		z.mu.Unlock()
		return err
	}
	tok, err := z.ensureTokenLocked(ctx)
	z.lastCmd = strconv.Itoa(cmdID)
	z.pollSoonLocked()
	z.mu.Unlock()
	if err != nil {
		return err
	}

	u := fmt.Sprintf("%s/api/chargers/%s/sendCommand/%d", zaptecBaseURL, z.chargerID, cmdID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := z.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		z.mu.Lock()
		z.token = ""
		z.mu.Unlock()
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
		return fmt.Errorf("Zaptec cmd %d HTTP %d: %s", cmdID, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

func (z *ZaptecClient) SetCurrent(ctx context.Context, amps float64) error {
	amps = math.Round(amps*10) / 10
	z.mu.Lock()
	if z.setpointA != nil && math.Abs(*z.setpointA-amps) < 0.5 {
		z.mu.Unlock()
		return nil // Allerede sat — skriv ikke unødvendigt til Zaptecs flash
	}
	if err := z.checkOnlineLocked("set_current"); err != nil {
		z.mu.Unlock()
		return err
	}
	tok, err := z.ensureTokenLocked(ctx)
	z.mu.Unlock()
	if err != nil {
		return err
	}

	payload, _ := json.Marshal(map[string]any{"maxChargeCurrent": amps})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, zaptecBaseURL+"/api/chargers/"+z.chargerID+"/update", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	resp, err := z.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		z.mu.Lock()
		z.token = ""
		z.mu.Unlock()
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
		return fmt.Errorf("Zaptec set_current HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	z.mu.Lock()
	z.setpointA = &amps
	z.pollSoonLocked()
	z.mu.Unlock()
	return nil
}

func (z *ZaptecClient) SetPhases(ctx context.Context, phases int) error {
	if phases != 1 && phases != 3 {
		return fmt.Errorf("ugyldigt antal faser: %d", phases)
	}
	z.mu.Lock()
	if phases == z.phases {
		z.mu.Unlock()
		return nil
	}
	if err := z.checkOnlineLocked("set_phases"); err != nil {
		z.mu.Unlock()
		return err
	}
	tok, err := z.ensureTokenLocked(ctx)
	z.mu.Unlock()
	if err != nil {
		return err
	}

	payload, _ := json.Marshal(map[string]any{"maxChargePhases": phases})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, zaptecBaseURL+"/api/chargers/"+z.chargerID+"/update", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	resp, err := z.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Zaptec set_phases HTTP %d", resp.StatusCode)
	}
	z.mu.Lock()
	z.phases = phases
	z.pollSoonLocked()
	z.mu.Unlock()
	return nil
}
