package core

import (
	"encoding/json"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
)

const (
	FreshDataHold   = 60 * time.Second
	SettleWindow    = 90 * time.Second
	DeadlineMargin  = 30 * time.Minute
	DeadlineIdleMin = 15 * time.Minute

	// UnplugConfirm: kablet regnes først for taget ud, når to forskellige aflæsninger siger det.
	UnplugConfirm = 45 * time.Second
	// StartRetryAfter: så længe får bilen lov at komme i gang (eller i gang igen), før det ene ekstra forsøg.
	StartRetryAfter = 10 * time.Minute
	// StopRepeatAfter: et stop på Pause gentages højst én gang, og tidligst efter så længe.
	StopRepeatAfter = 5 * time.Minute
	// OutsideGrace: så længe skal bilen lade uden for planen, før den stoppes.
	OutsideGrace = 2 * time.Minute
	// AlertAfter: så længe ventes der på virkning af sidste kommando, før brugeren får besked.
	AlertAfter = 5 * time.Minute
	// OfflineAlertAfter: så længe skal ladeboksen være væk tæt på planen, før brugeren får besked.
	OfflineAlertAfter = 15 * time.Minute

	maxStartsPerPeriod = 2
	// ReplugGap: har boksen været væk så længe, og har den bagefter et nyt nummer på tilslutningen, er kablet taget ud og sat i igen.
	ReplugGap = 10 * time.Minute
)

// ControlInput er øjebliksbilledet til den deterministiske lade-tilstandsmaskine.
type ControlInput struct {
	Now           time.Time
	ChargerOnline bool
	DataAge       time.Duration
	DataAt        time.Time // Hvornår ladeboksen sidst blev aflæst (skelner nye aflæsninger fra gemte)
	SessionID     string    // Ladeboksens eget nummer på tilslutningen, hvis den har et
	ChargerState  domain.ChargerState
	Mode          domain.ChargeMode
	WantChargeNow bool // Planen siger, at bilen skal lade nu
	TargetReached bool
	Soc           float64
	TargetSoc     float64
	CarLimitSoc   float64 // Bilens egen grænse (0 = ukendt)
	CarComplete   bool    // Bilen melder selv, at den er færdig
	EnergyKwh     float64 // Ladeboksens måler for denne tilslutning
	CapacityKwh   float64
	PlanPowerKw   float64
	Deadline      time.Time
	NextStart     time.Time // Næste planlagte start (nul = ingen)
	PlanRun       time.Time // Starten på den planlagte ladning, der er i gang (nul = ingen)
	PlanCovers    bool      // En kommende blok i planen dækker behovet inden afgang
	NoPrices      bool      // Der er slet ingen priser mellem nu og afgang
	SocUnknown    bool      // Bilen har ikke svaret, siden kablet blev sat i. Soc er et forsigtigt gæt
	DesiredAmps   int
}

// Alert er en besked til brugerens telefon. Samme slags sendes højst én gang pr. forløb.
type Alert struct {
	Code  string
	Title string
	Text  string
}

// ControlOutput er den præcise styrebeslutning + dansk forklaring.
type ControlOutput struct {
	Action      domain.Action
	TargetAmps  int
	Priority    bool
	StatusCode  string
	Explanation string
	Alerts      []Alert
}

// CommandResult fortæller styringen, hvad der faktisk skete med dens forslag.
type CommandResult int

const (
	CommandSent     CommandResult = iota // Sendt og taget imod
	CommandNoop                          // Intet at sende: ladeboksen tilbyder allerede strøm
	CommandFailed                        // Forsøgt sendt, men gik galt
	CommandRejected                      // Holdt tilbage af kommandovagten – prøves igen, tæller ikke
)

// ControlState er alt, hvad styringen husker om én ladeboks. Gemmes, så en genstart ikke glemmer noget.
type ControlState struct {
	Plugged         bool              `json:"plugged"`
	PluggedAt       time.Time         `json:"plugged_at"`
	SessionID       string            `json:"session_id"`
	GoneSince       time.Time         `json:"gone_since"`
	Mode            domain.ChargeMode `json:"mode"`
	Want            bool              `json:"want"`
	WantSince       time.Time         `json:"want_since"`
	StartsSent      int               `json:"starts_sent"`
	StartErrors     int               `json:"start_errors"`
	LastStartAt     time.Time         `json:"last_start_at"`
	LastErrorAt     time.Time         `json:"last_error_at"`
	ChargedInPeriod bool              `json:"charged_in_period"`
	Refused         int               `json:"refused"` // Perioder i træk, hvor bilen ikke reagerede på nogen start
	ChargedInPlug   bool              `json:"charged_in_plug"`
	LastChargingAt  time.Time         `json:"last_charging_at"`
	StopReason      string            `json:"stop_reason"`
	StopsSent       int               `json:"stops_sent"`
	StopErrors      int               `json:"stop_errors"`
	LastStopAt      time.Time         `json:"last_stop_at"`
	OutsideSince    time.Time         `json:"outside_since"`
	UserStopped     bool              `json:"user_stopped"`
	UserStarted     bool              `json:"user_started"`
	GuestHold       bool              `json:"guest_hold"`   // Gæstens bil sidder stadig i
	LastSeenAt      time.Time         `json:"last_seen_at"` // Seneste rigtige svar fra boksen med bil i
	GuardUsed       bool              `json:"guard_used"`
	GuardErrors     int               `json:"guard_errors"`
	GuardUntil      time.Time         `json:"guard_until"`
	IdleSince       time.Time         `json:"idle_since"`
	LastCommand     domain.Action     `json:"last_command"`
	LastCommandAt   time.Time         `json:"last_command_at"`
	CheckDeadline   time.Time         `json:"check_deadline"`
	SocSeen         float64           `json:"soc_seen"`   // Seneste batteriprocent, der var ny
	SocEnergy       float64           `json:"soc_energy"` // Målerens tal på det tidspunkt
	OfflineSince    time.Time         `json:"offline_since"`
	OfflineToldAt   time.Time         `json:"offline_told_at"`
	DoneTold        float64           `json:"done_told"` // Det mål, brugeren har fået "færdigladet" for i denne tilslutning
	Alerts          map[string]bool   `json:"alerts"`
	ChoseAt         time.Time         `json:"chose_at"`      // Seneste tryk på en tilstand
	OutAt           time.Time         `json:"out_at"`        // Seneste gang kablet var ude
	PlanDeadline    time.Time         `json:"plan_deadline"` // Den klar-tid, startforsøgene hører til
	PlanRun         time.Time         `json:"plan_run"`      // Den planlagte ladning, de hører til
}

// Controller styrer én ladeboks. Reglerne i korte træk:
//   - Hver planlagt periode giver én start og højst ét roligt ekstra forsøg. Derefter får brugeren besked.
//   - Uden for planen stoppes en ladning højst én gang.
//   - Mangler der svar, eller er tilstanden ukendt, holdes alt i ro. Intet glemmes, og intet sendes.
//   - Der reguleres aldrig på strømmen efter, hvad bilen trækker.
//
// Decide foreslår en handling, og Commit fortæller, hvad der skete. Kun det, der faktisk blev sendt, tæller.
type Controller struct {
	mu sync.Mutex
	s  ControlState
}

func NewController() *Controller {
	return &Controller{s: ControlState{Alerts: map[string]bool{}}}
}

// Export giver hukommelsen som JSON, så den kan gemmes.
func (c *Controller) Export() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return json.Marshal(c.s)
}

// Import henter gemt hukommelse efter en genstart.
func (c *Controller) Import(raw []byte) error {
	var s ControlState
	if err := json.Unmarshal(raw, &s); err != nil {
		return err
	}
	if s.Alerts == nil {
		s.Alerts = map[string]bool{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.s = s
	return nil
}

// Plugged er sand, så længe kablet sidder i (bekræftet).
func (c *Controller) Plugged() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.s.Plugged
}

// PluggedAt er, hvornår kablet blev sat i. Nul, når det sad i, allerede første gang boksen blev set.
func (c *Controller) PluggedAt() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.s.PluggedAt
}

// KeepsChoice: brugeren har trykket, efter at kablet blev taget ud. Lad nu gælder så den næste tilslutning. Et stop gælder kun,
// hvis kablet allerede sidder i igen, for ellers ville det hænge ved til natten, og bilen blev ikke ladet.
func (c *Controller) KeepsChoice(mode domain.ChargeMode) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.s.ChoseAt.After(c.s.OutAt) && (mode == domain.ModeNow || c.s.Plugged)
}

// Snapshot er en kopi af hukommelsen til visning. Den ændrer intet.
func (c *Controller) Snapshot() ControlState {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.s
	s.Alerts = nil
	return s
}

// MarkUserStop husker brugerens eget stop. Var bilen i gang efter planen (eller på "Lad nu"), holdes den stoppet,
// til kablet tages ud, brugeren starter den eller vælger en ny tilstand. Lå ladningen uden for planen, stoppes
// kun den, og den planlagte ladning står ved magt. chargeNow er sand, når "Lad nu" er valgt, også hvis styringen ikke
// har set det endnu. Returnerer true, når planen er sat på hold.
func (c *Controller) MarkUserStop(now time.Time, chargeNow bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.record(domain.ActionStop, now)
	c.s.UserStarted = false
	c.s.GuardUntil = time.Time{}
	c.s.LastStopAt = now
	if c.s.Want || c.s.UserStopped || chargeNow {
		c.endPeriod()
		if chargeNow {
			c.s.Mode = domain.ModeNow
		}
		c.s.UserStopped = true
		c.s.StopReason, c.s.StopsSent, c.s.StopErrors = "pause", 1, 0
		return true
	}
	c.s.StopReason = "outside"
	c.s.StopsSent = 1
	return false
}

// MarkUserStart husker, at brugeren selv har startet. Så stopper planen ikke ladningen igen.
func (c *Controller) MarkUserStart(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.record(domain.ActionStart, now)
	c.s.UserStopped = false
	c.s.UserStarted = true
	c.s.GuestHold = false
	c.s.LastStartAt = now
}

// UserChoseMode kaldes, når brugeren vælger en tilstand, også når det er den samme som før. Så gælder planen igen.
func (c *Controller) UserChoseMode(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	idle := !c.s.IdleSince.IsZero()
	gaveUp := c.s.Refused > 0 || c.s.StartsSent >= c.maxStarts()
	switch {
	case c.s.UserStopped || c.s.GuestHold || (idle && c.s.StartErrors > 0):
		c.endPeriod()
		c.s.Refused = 0
		c.clearAlerts("start_failed", "start_error")
	case idle && gaveUp: // Trykket giver ét nyt forsøg, også når der trykkes flere gange
		c.s.Refused = 0
		c.s.StartsSent = maxStartsPerPeriod - 1
		c.clearAlerts("start_failed")
	}
	c.s.ChoseAt = now
	c.s.UserStopped = false
	c.s.UserStarted = false
	c.s.GuestHold = false
}

// HoldForGuest holder planen tilbage, til gæstens bil er taget ud. Ellers ville husets egen plan lade gæstens bil.
func (c *Controller) HoldForGuest() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.s.Plugged {
		c.s.GuestHold = true
		c.s.UserStarted = false
	}
}

// TellDone er sand første gang, et mål er nået i denne tilslutning. Bruger bilen strøm bagefter, fx til varme, er det ikke nyt.
func (c *Controller) TellDone(target float64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.s.DoneTold == target {
		return false
	}
	c.s.DoneTold = target
	return true
}

// NoteCommand husker en kommando, der er sendt uden om planen, så ladeboksen får ro til at svare på den.
func (c *Controller) NoteCommand(a domain.Action, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.record(a, now)
}

// AfterDryRun er en ny styring, der kun husker brugerens egne valg. Resten er regnet ud, mens intet blev sendt.
func (c *Controller) AfterDryRun() *Controller {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := NewController()
	if c.s.UserStopped || c.s.GuestHold {
		n.s.Plugged, n.s.PluggedAt, n.s.LastSeenAt, n.s.SessionID = c.s.Plugged, c.s.PluggedAt, c.s.LastSeenAt, c.s.SessionID
		n.s.UserStopped, n.s.GuestHold = c.s.UserStopped, c.s.GuestHold
	}
	n.s.ChoseAt, n.s.OutAt = c.s.ChoseAt, c.s.OutAt
	return n
}

func (c *Controller) reset() {
	c.s = ControlState{
		Alerts: map[string]bool{},
		// Tid for seneste kommando overlever, så ladeboksen altid får ro til at svare.
		LastCommand: c.s.LastCommand, LastCommandAt: c.s.LastCommandAt, LastSeenAt: c.s.LastSeenAt, ChoseAt: c.s.ChoseAt,
	}
}

// Observe følger, om kablet sidder i. Returnerer true i det øjeblik, det er bekræftet taget ud
// (eller taget ud og sat i igen mellem to aflæsninger).
func (c *Controller) Observe(in ControlInput) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.observe(in)
}

func (c *Controller) observe(in ControlInput) bool {
	if !in.ChargerOnline || in.DataAge > FreshDataHold {
		if c.s.OfflineSince.IsZero() {
			c.s.OfflineSince = in.Now
		}
		return false
	}
	at := in.DataAt
	if at.IsZero() {
		at = in.Now
	}
	switch in.ChargerState {
	case domain.ChargerUnknown, domain.ChargerOffline, "":
		// Ét tomt svar fra skyen betyder ingenting. Behold alt.
		return false
	case domain.ChargerDisconnected:
		c.s.OfflineSince = time.Time{}
		if !c.s.Plugged {
			c.s.LastSeenAt = in.Now
			return false
		}
		if c.s.GoneSince.IsZero() {
			c.s.GoneSince = at
			return false
		}
		if at.Sub(c.s.GoneSince) < UnplugConfirm {
			return false
		}
		out := c.s.GoneSince
		c.reset()
		c.s.OutAt = out
		return true
	}

	c.s.OfflineSince = time.Time{}
	replugged := false
	if c.s.Plugged && in.SessionID != "" && c.s.SessionID != "" && in.SessionID != c.s.SessionID {
		// Et nyt nummer alene er ikke nok (egne kommandoer kan også give et). Der skal også være set en tom boks,
		// eller boksen (eller serveren) skal have været væk imens, uden at det var lige efter en kommando.
		gap := in.Now.Sub(c.s.LastSeenAt)
		away := !c.s.LastSeenAt.IsZero() && gap >= ReplugGap && (gap >= time.Hour || c.s.LastSeenAt.Sub(c.s.LastCommandAt) > 2*time.Minute)
		if !c.s.GoneSince.IsZero() || away {
			out := c.s.GoneSince
			if out.IsZero() { // Ingen ved, hvornår kablet var ude, så ingen valg fra imens gælder
				out = in.Now
			}
			c.reset()
			c.s.OutAt = out
			c.s.LastSeenAt = in.Now
			replugged = true
		}
	}
	c.s.GoneSince = time.Time{}
	if !c.s.Plugged {
		c.s.Plugged = true
		c.s.IdleSince = in.Now
		if !c.s.LastSeenAt.IsZero() {
			c.s.PluggedAt = in.Now
		}
	}
	c.s.LastSeenAt = in.Now
	if in.SessionID != "" {
		c.s.SessionID = in.SessionID
	}
	return replugged
}

// Step er Decide efterfulgt af Commit(sendt). Bruges hvor der ikke er noget imellem.
func (c *Controller) Step(in ControlInput) ControlOutput {
	out := c.Decide(in)
	if out.Action != domain.ActionNone {
		c.Commit(out, CommandSent, in.Now)
	}
	return out
}

// Decide foreslår højst én handling. Forslaget gentages, til Commit har fortalt, hvad der skete.
func (c *Controller) Decide(in ControlInput) ControlOutput {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.observe(in)
	if in.ChargerOnline && in.DataAge <= FreshDataHold && in.ChargerState != domain.ChargerUnknown {
		c.estimatedSoc(in)
	}
	out := c.decide(in)
	if out.Action == "" {
		out.Action = domain.ActionNone
	}
	out.Alerts = c.alerts(in)
	return out
}

func hold(code, text string) ControlOutput {
	return ControlOutput{Action: domain.ActionNone, StatusCode: code, Explanation: text}
}

func (c *Controller) decide(in ControlInput) ControlOutput {
	s := &c.s
	if !in.ChargerOnline || in.DataAge > FreshDataHold {
		return hold("offline", "Ladeboksen svarer ikke lige nu – afventer friske målinger.")
	}
	switch in.ChargerState {
	case domain.ChargerUnknown, domain.ChargerOffline, "":
		return hold("unknown", "Ladeboksen gav ikke et tydeligt svar – holder alt, som det er.")
	case domain.ChargerDisconnected:
		return hold("disconnected", "Ingen bil tilsluttet.")
	}

	charging := in.ChargerState == domain.ChargerCharging
	if charging {
		s.ChargedInPlug = true
		s.LastChargingAt = in.Now
		s.Refused = 0
		s.IdleSince = time.Time{}
	} else {
		s.OutsideSince = time.Time{}
		if s.IdleSince.IsZero() {
			s.IdleSince = in.Now
		}
	}

	if in.Mode != s.Mode {
		// Prisgrænsen til eller fra er en indstilling, ikke et tryk på en knap. Den må ikke ophæve et stop eller en start, brugeren selv har valgt.
		onlyPriceLimit := followsPlan(in.Mode) && followsPlan(s.Mode) && (s.UserStopped || s.UserStarted)
		if s.Mode != "" && !onlyPriceLimit {
			c.endPeriod()
			s.UserStopped = false
			s.UserStarted = false
			s.GuardUntil = time.Time{}
			c.clearAlerts("start_failed", "start_error", "stop_failed", "limit_low")
		}
		s.Mode = in.Mode
	}

	if in.Mode == domain.ModeManual {
		c.setWant(false, in.Now)
		return hold("manual", "Du styrer selv – EV Ledger gør ikke noget.")
	}

	if s.GuestHold && (s.LastCommandAt.IsZero() || in.Now.Sub(s.LastCommandAt) >= SettleWindow) {
		c.setWant(false, in.Now)
		if charging { // Stoppet nåede ikke igennem, da gæsteladningen sluttede
			return c.stop("guest", 2, true, in.Now, "guest_hold", "Gæsteladningen er slut – stopper gæstens bil.")
		}
		return hold("guest_hold", "Gæstens bil sidder stadig i. Planen begynder igen, når kablet har været ude, eller du trykker Smart.")
	}

	if (in.WantChargeNow || in.Mode == domain.ModeNow) && !in.TargetReached && in.Mode != domain.ModePause && in.Mode != domain.ModeOff && !s.UserStopped {
		c.planWants(in) // Skal huskes, også mens der er ro på, ellers tror et stop fra brugeren, at planen ikke var i gang
	}

	// Ro efter seneste kommando, så skyen og bilen kan nå at følge med
	if !s.LastCommandAt.IsZero() && in.Now.Sub(s.LastCommandAt) < SettleWindow {
		if charging && s.Want {
			s.ChargedInPeriod = true
		}
		return hold("settling", "Venter på, at seneste kommando slår igennem på ladeboksen.")
	}

	if in.Mode == domain.ModePause || in.Mode == domain.ModeOff {
		c.setWant(false, in.Now)
		if s.UserStarted {
			return hold("user_started", "Du har selv startet ladningen – den får lov at køre.")
		}
		if charging {
			return c.stop("pause", 2, true, in.Now, string(in.Mode), "Stopper ladningen, fordi du har trykket Stop.")
		}
		return hold(string(in.Mode), "Du har stoppet ladningen.")
	}

	if in.TargetReached {
		c.setWant(false, in.Now)
		s.GuardUntil = time.Time{}
		s.UserStarted = false
		if charging && !carStopsItself(in) {
			return c.stop("target", 1, false, in.Now, "target_reached", "Målet er nået – afslutter opladningen.")
		}
		return hold("target_reached", "Bilen er færdigladet og klar.")
	}

	want := in.WantChargeNow || in.Mode == domain.ModeNow
	if s.UserStopped {
		c.setWant(false, in.Now)
		if charging { // Bilen er selv gået i gang igen
			return c.stop("pause", 2, true, in.Now, "user_stopped", "Stopper ladningen, fordi du har stoppet den.")
		}
		return hold("user_stopped", "Du har stoppet ladningen. Tryk Smart eller Lad nu for at fortsætte.")
	}
	wasWanted := s.Want
	if want {
		c.planWants(in)
		return c.wanted(in, charging)
	}
	c.setWant(false, in.Now)
	return c.unwanted(in, charging, wasWanted)
}

// wanted: planen siger lad nu.
func (c *Controller) wanted(in ControlInput, charging bool) ControlOutput {
	s := &c.s
	if charging {
		s.ChargedInPeriod = true
		return hold("scheduled_charging", "Lader planmæssigt.")
	}
	if c.carDone(in) {
		return hold("target_reached", "Bilen er selv stoppet og er færdig.")
	}

	attempts := s.StartsSent
	ref := s.LastStartAt
	if s.ChargedInPeriod {
		// Ladningen var i gang og er stoppet udefra. Bilen kan selv være ved at komme i gang igen.
		if attempts == 0 {
			attempts = 1
		}
		if s.LastChargingAt.After(ref) {
			ref = s.LastChargingAt
		}
	}

	switch {
	case attempts < c.maxStarts() && !c.errorPauseOver(in.Now, s.StartErrors):
		return hold("start_error", "Ladeboksen tog ikke imod startbeskeden – prøver igen om lidt.")
	case attempts == 0 && c.maxStarts() > 0:
		return ControlOutput{
			Action: domain.ActionStart, TargetAmps: in.DesiredAmps, StatusCode: "scheduled_charging",
			Explanation: "Den planlagte ladning begynder nu – sender én start.",
		}
	case attempts < c.maxStarts():
		if in.Now.Sub(ref) >= StartRetryAfter {
			text := "Bilen kom ikke i gang – sender det ene ekstra forsøg."
			if s.ChargedInPeriod {
				text = "Ladningen er stoppet udefra – sender én ny start."
			}
			return ControlOutput{
				Action: domain.ActionStart, TargetAmps: in.DesiredAmps, StatusCode: "start_retry", Explanation: text,
			}
		}
		if s.ChargedInPeriod {
			return hold("start_pending", "Ladningen er holdt op – giver bilen lidt tid til selv at fortsætte.")
		}
		return hold("start_pending", "Start er sendt – venter på, at bilen går i gang.")
	}

	if out, ok := c.guard(in, true); ok {
		return out
	}
	return hold("start_failed", "Bilen lader ikke, selv om den er bedt om det. Der sendes ikke flere forsøg lige nu.")
}

// unwanted: planen siger vent.
func (c *Controller) unwanted(in ControlInput, charging, wasWanted bool) ControlOutput {
	s := &c.s
	if !charging {
		if out, ok := c.guard(in, false); ok {
			return out
		}
		if in.NextStart.IsZero() {
			return hold("waiting_cheap", "Venter – der er ingen planlagt ladning lige nu.")
		}
		return hold("waiting_cheap", "Venter på billigere strøm i den planlagte periode.")
	}
	if in.Mode == domain.ModePriceCap && !in.NoPrices {
		s.GuardUntil = time.Time{} // Priserne er tilbage, så prisgrænsen gælder igen
	}
	if !s.GuardUntil.IsZero() && in.Now.Before(s.GuardUntil) {
		return hold("deadline_guard", "Lader for at blive klar til tiden.")
	}
	if s.UserStarted {
		return hold("user_started", "Du har selv startet ladningen – den får lov at køre.")
	}
	if s.OutsideSince.IsZero() {
		s.OutsideSince = in.Now
		if wasWanted {
			s.OutsideSince = in.Now.Add(-OutsideGrace)
		}
	}
	if in.Now.Sub(s.OutsideSince) < OutsideGrace {
		return hold("outside_plan", "Bilen lader uden for planen – ser lige, om det fortsætter.")
	}
	return c.stop("outside", 1, false, in.Now, "waiting_cheap",
		"Bilen lader uden for den planlagte periode – stopper én gang og venter på planen.")
}

// guard er afgangssikringen: én start pr. tilslutning, når bilen ellers ikke bliver klar til tiden.
func (c *Controller) guard(in ControlInput, startsExhausted bool) (ControlOutput, bool) {
	s := &c.s
	if s.GuardUsed || s.UserStopped || in.TargetReached || in.Deadline.IsZero() ||
		(in.Mode != domain.ModeSmart && in.Mode != domain.ModeSolarCheapest && !(in.NoPrices && in.Mode != domain.ModeNow)) ||
		in.PlanPowerKw <= 0.5 || in.TargetSoc <= in.Soc+1.0 {
		return ControlOutput{}, false
	}
	if in.PlanCovers && !startsExhausted {
		return ControlOutput{}, false
	}
	if in.SocUnknown && s.ChargedInPlug { // Uden batteriprocent kan den lige så godt være fuld – der startes ikke igen og igen
		return ControlOutput{}, false
	}
	if s.IdleSince.IsZero() || in.Now.Sub(s.IdleSince) < DeadlineIdleMin ||
		(!s.LastStartAt.IsZero() && in.Now.Sub(s.LastStartAt) < DeadlineIdleMin) ||
		!c.errorPauseOver(in.Now, s.GuardErrors) {
		return ControlOutput{}, false
	}
	needKwh := ((in.TargetSoc - in.Soc) / 100.0) * math.Max(in.CapacityKwh, 10.0) / ChargeEff
	needHours := (needKwh / in.PlanPowerKw) * 1.10 // +10 % luft
	latestStart := in.Deadline.Add(-time.Duration(needHours*float64(time.Hour)) - DeadlineMargin)
	if in.Now.Before(latestStart) || !in.Now.Before(in.Deadline) {
		return ControlOutput{}, false
	}
	return ControlOutput{
		Action: domain.ActionStart, TargetAmps: in.DesiredAmps, Priority: true, StatusCode: "deadline_guard",
		Explanation: "Bilen var ikke i gang, og tiden er ved at være knap – starter nu, så den kan blive klar.",
	}, true
}

var stopText = map[string]string{
	"pause":   "Du har stoppet ladningen, men bilen lader stadig.",
	"outside": "Bilen er bedt om at stoppe, men lader uden for planen.",
	"target":  "Bilen har nået målet og er bedt om at stoppe, men lader stadig.",
}

// stop foreslår et stop, højst max gange af samme grund.
func (c *Controller) stop(reason string, max int, priority bool, now time.Time, code, text string) ControlOutput {
	s := &c.s
	if s.StopReason != reason {
		s.StopReason = reason
		s.StopsSent = 0
		s.StopErrors = 0
	}
	if s.StopsSent >= max {
		return hold(code, "Stop er sendt, men bilen lader stadig. Der sendes ikke flere.")
	}
	if s.StopsSent > 0 && now.Sub(s.LastStopAt) < StopRepeatAfter {
		return hold(code, "Stop er sendt – venter på, at bilen stopper.")
	}
	if !c.errorPauseOver(now, s.StopErrors) {
		return hold(code, "Ladeboksen tog ikke imod stopbeskeden – prøver igen om lidt.")
	}
	return ControlOutput{Action: domain.ActionStop, Priority: priority, StatusCode: code, Explanation: text}
}

// Commit fortæller styringen, hvad der skete med forslaget fra Decide.
func (c *Controller) Commit(out ControlOutput, res CommandResult, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := &c.s
	if res == CommandRejected || out.Action == domain.ActionNone || out.Action == "" {
		return
	}
	c.record(out.Action, now)
	guard := out.StatusCode == "deadline_guard"
	if res == CommandFailed {
		s.LastErrorAt = now
		switch {
		case guard:
			s.GuardErrors++
		case out.Action == domain.ActionStart:
			s.StartErrors++
		case out.Action == domain.ActionStop:
			s.StopErrors++
		}
		return
	}
	switch out.Action {
	case domain.ActionStart:
		s.LastStartAt = now
		s.StartErrors = 0
		if guard {
			s.GuardUsed = true
			s.StopReason, s.StopsSent, s.StopErrors = "", 0, 0 // Nu skal bilen lade; det gamle stop tæller ikke mere
			s.GuardUntil = now.Add(12 * time.Hour)
			if !s.CheckDeadline.IsZero() && s.CheckDeadline.After(now) {
				s.GuardUntil = s.CheckDeadline.Add(time.Hour)
			}
			return
		}
		s.StartsSent++
	case domain.ActionStop:
		s.LastStopAt = now
		s.StopErrors = 0
		s.StopsSent++
		s.OutsideSince = time.Time{}
	}
}

// planWants: bilen skal lade nu. Går næste døgns ladning i gang lige efter den forrige, tæller startforsøgene fra i går ikke med.
func (c *Controller) planWants(in ControlInput) {
	s := &c.s
	if s.Want && !in.PlanRun.Equal(s.PlanRun) {
		if !s.PlanDeadline.IsZero() && in.Deadline.Sub(s.PlanDeadline) > 12*time.Hour {
			c.endPeriod()
			s.Refused = 0
		}
		s.PlanRun = in.PlanRun
	}
	if !s.Want {
		if !s.PlanDeadline.IsZero() && in.Deadline.Sub(s.PlanDeadline) > 12*time.Hour {
			s.Refused = 0
		}
		s.PlanDeadline, s.PlanRun = in.Deadline, in.PlanRun
	}
	c.setWant(true, in.Now)
}

func (c *Controller) setWant(want bool, now time.Time) {
	if c.s.Want == want {
		return
	}
	c.endPeriod()
	c.s.Want = want
	if want {
		c.s.WantSince = now
		c.clearAlerts("start_error")
		if c.s.Refused == 0 { // Ellers er brugeren allerede advaret
			c.clearAlerts("start_failed")
		}
	} else {
		c.clearAlerts("stop_failed")
	}
}

func followsPlan(m domain.ChargeMode) bool { return m == domain.ModeSmart || m == domain.ModePriceCap }

// maxStarts er, hvor mange starter en periode må give. Reagerer bilen ikke, bliver det færre: to, så én og så ingen,
// til bilen har ladet, kablet har været ude, brugeren trykker, eller næste døgns plan begynder.
func (c *Controller) maxStarts() int {
	return max(0, maxStartsPerPeriod-c.s.Refused)
}

// endPeriod nulstiller tællerne, så næste periode begynder forfra.
func (c *Controller) endPeriod() {
	s := &c.s
	if s.Want && s.StartsSent > 0 && s.StartsSent >= c.maxStarts() && !s.ChargedInPeriod {
		s.Refused++
	}
	s.Want = false
	s.WantSince = time.Time{}
	s.StartsSent, s.StartErrors = 0, 0
	s.StopReason, s.StopsSent, s.StopErrors = "", 0, 0
	s.ChargedInPeriod = false
	s.OutsideSince = time.Time{}
}

// errorPauseOver giver længere og længere pause mellem forsøg, som ladeboksen ikke tog imod: 2, 4, 8 og derefter 15 minutter.
// Der gives aldrig helt op: en afvist besked når ikke bilen og slider ikke på noget, men en bil uden strøm er den værste fejl.
func (c *Controller) errorPauseOver(now time.Time, errs int) bool {
	if errs <= 0 {
		return true
	}
	return now.Sub(c.s.LastErrorAt) >= min(FailureBackoffBase*time.Duration(1<<min(errs-1, 4)), FailureBackoffMax)
}

// carStopsItself: bilens egen grænse passer med målet, så den afslutter selv pænere, end et stop udefra kan.
func carStopsItself(in ControlInput) bool {
	if in.CarLimitSoc > 0 {
		return in.CarLimitSoc <= in.TargetSoc+0.5
	}
	return in.TargetSoc >= 99.5
}

// CarDone: bilen har ladet i denne tilslutning og er selv holdt op, tæt på målet eller ved sin egen grænse.
func (c *Controller) CarDone(in ControlInput) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.carDone(in)
}

func (c *Controller) carDone(in ControlInput) bool {
	if !c.s.Plugged || !c.s.ChargedInPlug || in.Soc <= 0 || !in.ChargerOnline || in.DataAge > FreshDataHold {
		return false
	}
	switch in.ChargerState {
	case domain.ChargerCharging, domain.ChargerDisconnected, domain.ChargerUnknown, domain.ChargerOffline, "":
		return false
	}
	est := c.estimatedSoc(in)
	end := in.TargetSoc
	if in.CarLimitSoc > 0 && in.CarLimitSoc < end {
		end = in.CarLimitSoc
	}
	if in.CarComplete && est >= end-3 {
		return true
	}
	return (in.Soc >= end-1.5 || est >= end-2.5) && in.Now.Sub(c.s.LastChargingAt) >= 2*time.Minute
}

// estimatedSoc lægger det, måleren har talt siden bilens seneste melding, oven i batteriprocenten.
// Bilen melder kun hvert femte minut, og slet ikke når den sover, så ellers ligner en færdig bil en, der er gået i stå.
func (c *Controller) estimatedSoc(in ControlInput) float64 {
	s := &c.s
	if in.Soc != s.SocSeen || in.EnergyKwh < s.SocEnergy {
		s.SocSeen, s.SocEnergy = in.Soc, in.EnergyKwh
	}
	return math.Min(100, in.Soc+(in.EnergyKwh-s.SocEnergy)*ChargeEff/math.Max(in.CapacityKwh, 10)*100)
}

// couldHaveMade: sad bilen i længe nok til, at det, der mangler, kunne være nået?
func (c *Controller) couldHaveMade(in ControlInput) bool {
	if c.s.PluggedAt.IsZero() {
		return true
	}
	hours := NeedKwh(in.Soc, in.TargetSoc, in.CapacityKwh) / math.Max(in.PlanPowerKw, 1)
	return c.s.CheckDeadline.Sub(c.s.PluggedAt) >= time.Duration(hours*float64(time.Hour))+15*time.Minute
}

func (c *Controller) clearAlerts(codes ...string) {
	for _, code := range codes {
		delete(c.s.Alerts, code)
	}
}

// alerts finder det, brugeren skal have at vide på telefonen.
func (c *Controller) alerts(in ControlInput) []Alert {
	s := &c.s
	var out []Alert
	tell := func(code, title, text string) {
		if s.Alerts == nil {
			s.Alerts = map[string]bool{}
		}
		if !s.Alerts[code] {
			s.Alerts[code] = true
			out = append(out, Alert{Code: code, Title: title, Text: text})
		}
	}
	auto := in.Mode != domain.ModeManual && in.Mode != domain.ModeOff && in.Mode != domain.ModePause
	need := !in.TargetReached && in.TargetSoc > in.Soc+1

	if s.Plugged && auto && need && !s.UserStopped && !s.OfflineSince.IsZero() &&
		in.Now.Sub(s.OfflineSince) >= OfflineAlertAfter {
		soon := !in.NextStart.IsZero() && in.NextStart.Sub(in.Now) <= time.Hour
		if s.Want || in.WantChargeNow || soon {
			if !s.Alerts["offline"] {
				s.OfflineToldAt = in.Now
			}
			tell("offline", "Ladeboksen svarer ikke",
				"Der er ingen forbindelse til ladeboksen, og bilen skal lade nu eller om lidt. Den går i gang, så snart der er forbindelse igen.")
		}
	}
	if s.OfflineSince.IsZero() && in.ChargerOnline && in.Now.Sub(s.OfflineToldAt) > 12*time.Hour {
		c.clearAlerts("offline") // Kommer og går forbindelsen, er én besked pr. nat nok
	}

	if in.ChargerOnline && in.DataAge <= FreshDataHold && in.ChargerState == domain.ChargerCharging && s.StopErrors >= 2 {
		tell("stop_failed", "Bilen lader stadig",
			"Ladeboksen tager ikke imod stopbeskeden. Stop ladningen i bilen, eller tag kablet ud. Der prøves igen lidt endnu.")
	}
	if s.GuestHold {
		if in.WantChargeNow {
			tell("guest_hold", "Venter på gæstens bil",
				"Planen skulle lade nu, men gæstens bil sidder stadig i laderen. Er det din egen bil, så tryk Smart.")
		}
		return out
	}
	if s.Plugged && in.SocUnknown && auto {
		tell("soc_unknown", "Bilen svarer ikke",
			"Batteriprocenten er ikke målt, siden kablet blev sat i. Bilen lader for en sikkerheds skyld, som om batteriet er lavt.")
	}

	// Blev bilen klar til tiden? (Afgangen flytter til næste dag 10 min før, derfor huskes den her.)
	if !in.Deadline.IsZero() {
		flip := !s.CheckDeadline.IsZero() && in.Now.Before(s.CheckDeadline) &&
			s.CheckDeadline.Sub(in.Now) <= 11*time.Minute && in.Deadline.Sub(s.CheckDeadline) > 12*time.Hour
		due := !s.CheckDeadline.IsZero() && !in.Now.Before(s.CheckDeadline)
		if due {
			late := in.Now.Sub(s.CheckDeadline)
			if s.Plugged && auto && !s.UserStopped && late < 30*time.Minute && !in.TargetReached && !c.carDone(in) &&
				!s.GuestHold && !in.SocUnknown && in.Soc > 0 && in.Soc < in.TargetSoc-3 && c.couldHaveMade(in) {
				delete(s.Alerts, "deadline_missed")
				tell("deadline_missed", "Bilen nåede ikke målet",
					fmt.Sprintf("Bilen er på %.0f %%, og målet var %.0f %% nu.", in.Soc, in.TargetSoc))
			}
			s.CheckDeadline = in.Deadline
			if !in.Deadline.After(in.Now) {
				s.CheckDeadline = time.Time{}
			}
		} else if !flip && in.Deadline.After(in.Now) {
			s.CheckDeadline = in.Deadline
		}
	}

	fresh := in.ChargerOnline && in.DataAge <= FreshDataHold
	if !s.Plugged || !fresh || !s.GoneSince.IsZero() {
		return out
	}
	charging := in.ChargerState == domain.ChargerCharging
	switch in.ChargerState {
	case domain.ChargerUnknown, domain.ChargerOffline, domain.ChargerDisconnected, "":
		return out
	}

	guardFailed := s.GuardUsed && !s.GuardUntil.IsZero() && in.Now.Before(s.GuardUntil)
	maybeFull := in.SocUnknown && s.ChargedInPlug // Uden batteriprocent kan en bil, der er holdt op, lige så godt være fuld
	if !charging && !s.UserStopped && auto && !in.TargetReached && !c.carDone(in) && !maybeFull {
		waited := in.Now.Sub(s.LastStartAt) >= AlertAfter && in.Now.Sub(s.LastChargingAt) >= AlertAfter
		if waited && ((s.Want && s.StartsSent >= c.maxStarts()) || (guardFailed && need)) {
			tell("start_failed", "Bilen lader ikke",
				"Bilen skulle lade nu, men er ikke gået i gang, selv om den er bedt om det. Tjek kablet, bilen og ladeboksen.")
		} else if s.Want && s.StartErrors >= 2 {
			tell("start_error", "Ladningen kan ikke startes",
				"Ladeboksen tager ikke imod startbeskeden. Der prøves igen lidt endnu.")
		}
	}
	if charging && !s.Want && s.StopsSent > 0 && (s.StopReason == "pause" || s.StopReason == "outside" || s.StopReason == "target") &&
		!s.UserStarted && !in.Now.Before(s.LastStopAt.Add(AlertAfter)) &&
		(s.StopReason != "pause" || s.StopsSent >= 2) {
		tell("stop_failed", "Bilen lader stadig",
			stopText[s.StopReason]+" Stop den i bilen, eller tag kablet ud. Der sendes ikke flere stop, så bilen ikke går i fejl.")
	}
	if in.CarLimitSoc > 0 && in.CarLimitSoc < in.TargetSoc-2 && !charging && auto && s.ChargedInPlug &&
		in.Soc >= in.CarLimitSoc-1.5 {
		tell("limit_low", "Bilen stoppede før målet",
			fmt.Sprintf("Bilens egen grænse er %.0f %%, men målet er %.0f %%. Hæv grænsen i bilen for at lade videre.", in.CarLimitSoc, in.TargetSoc))
	}
	return out
}

func (c *Controller) record(a domain.Action, at time.Time) {
	c.s.LastCommand = a
	c.s.LastCommandAt = at
}
