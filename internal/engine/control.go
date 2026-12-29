package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/core"
	"github.com/MRDonnii/evledger-v2/internal/domain"
	"github.com/MRDonnii/evledger-v2/internal/drivers"
)

// goal er det ene mål og den ene afgang, som plan, styring, afgangssikring og visning alle bruger.
type goal struct {
	Target   float64
	Deadline time.Time
	Trip     bool // En engangstur bestemmer
}

const (
	// tripTakesOver: så længe før afgang overtager en engangstur mål og tid. Indtil da gælder den normale plan hver nat.
	tripTakesOver = 24 * time.Hour
	// tripAfterMorning: ligger en almindelig morgen mindst så længe før turen, gøres bilen klar til den først.
	tripAfterMorning = 12 * time.Hour
)

// goalFor finder bilens gældende mål og afgang. Rækkefølgen er: engangs-afgang, mål for denne gang, ugeplan, bilens faste valg.
func goalFor(v domain.Vehicle, now time.Time, loc *time.Location) goal {
	nowLocal := now.In(loc)
	g := goal{Target: v.TargetSoc}
	readyBy := v.ReadyBy
	if v.WeekPlanEnabled && v.WeekPlanJSON != "" && v.WeekPlanJSON != "{}" {
		if wpReady, wpTarget, ok := resolveWeekPlan(v.WeekPlanJSON, nowLocal); ok {
			if wpReady != "" {
				readyBy = wpReady
			}
			if wpTarget > 0 {
				g.Target = wpTarget
			}
		}
	}
	if v.SessionTargetSoc != nil {
		g.Target = *v.SessionTargetSoc
	}
	g.Deadline = core.NextDeadline(nowLocal, readyBy)
	if dt, err := time.Parse(time.RFC3339, v.OneTimeDeadline); v.OneTimeDeadline != "" && err == nil && dt.Sub(now) <= tripTakesOver &&
		!ordinaryReadyBefore(v, nowLocal, dt.Add(-tripAfterMorning)) { // Er der en almindelig morgen i god tid før turen, gøres den færdig først
		if dt.After(now) {
			g.Deadline, g.Trip = dt.In(loc), true
		}
		// Målet gælder lidt endnu efter afgangstiden, så en ladning, der er bagud, får lov at blive færdig.
		if v.OneTimeTargetSoc != nil && dt.Add(core.RunPastDeadline).After(now) {
			g.Target = *v.OneTimeTargetSoc
		}
	}
	return g
}

// ordinaryReadyBefore: er der en almindelig klar-tid tilbage inden latest? Hver dag slås op for sig, så svaret kun kan gå fra ja til nej.
// Ellers kunne en ugeplan med forskellige tider lade turen tage over, slippe igen og dermed starte bilen to gange.
func ordinaryReadyBefore(v domain.Vehicle, nowLocal, latest time.Time) bool {
	for d := 0; d <= 1; d++ {
		midnight := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day()+d, 0, 0, 0, 0, nowLocal.Location())
		readyBy := v.ReadyBy
		if v.WeekPlanEnabled && v.WeekPlanJSON != "" && v.WeekPlanJSON != "{}" {
			if wp, _, ok := resolveWeekPlan(v.WeekPlanJSON, midnight); ok && wp != "" {
				readyBy = wp
			}
		}
		ready := core.NextDeadline(midnight.Add(-11*time.Minute), readyBy) // NextDeadline springer over de næste 10 minutter
		if ready.After(nowLocal.Add(10*time.Minute)) && !ready.After(latest) {
			return true
		}
	}
	return false
}

func defaultMode(v domain.Vehicle) domain.ChargeMode {
	switch m := domain.ChargeMode(v.DefaultChargeMode); m {
	case domain.ModeSmart, domain.ModeSolarCheapest, domain.ModeSolar, domain.ModePriceCap, domain.ModeManual, domain.ModeOff:
		return m
	}
	return domain.ModeSmart
}

// endOneTime sætter engangsvalg tilbage. Når kablet tages ud, gælder det "Lad nu", "Pause", "Manuel" og mål for denne gang.
// Når målet er nået, gælder det kun "Lad nu".
func (e *Engine) endOneTime(v *domain.Vehicle, unplugged, keepChoice bool, now time.Time) {
	why := "målet er nået"
	oneTime := v.ChargeMode == domain.ModeNow
	if unplugged {
		why = "kablet er taget ud"
		oneTime = oneTime || v.ChargeMode == domain.ModePause || v.ChargeMode == domain.ModeOff || v.ChargeMode == domain.ModeManual
	}
	if to := defaultMode(*v); oneTime && !keepChoice && to != v.ChargeMode {
		if ok, err := e.db.EndOneTimeMode(v.ID, string(v.ChargeMode), string(to)); err == nil && ok {
			e.db.AppendEvent("vehicle", "info", v.ID, fmt.Sprintf("%s: %s – tilbage til den normale tilstand (%s → %s)", v.Name, why, v.ChargeMode, to), "engangsvalg", "ok")
			v.ChargeMode = to
		}
	}
	if !unplugged {
		return
	}
	if v.SessionTargetSoc != nil {
		if err := e.db.ClearSessionTarget(v.ID); err == nil {
			e.db.AppendEvent("vehicle", "info", v.ID, fmt.Sprintf("%s: %s – målet er igen %.0f %%", v.Name, why, v.TargetSoc), "engangsvalg", "ok")
			v.SessionTargetSoc = nil
		}
	}
	if dt, err := time.Parse(time.RFC3339, v.OneTimeDeadline); v.OneTimeDeadline != "" && (err != nil || !dt.After(now)) {
		if e.db.ClearOneTimePlan(v.ID, v.OneTimeDeadline) == nil {
			v.OneTimeDeadline = ""
			v.OneTimeTargetSoc = nil
		}
	}
}

// endTrip fjerner en engangstur, når afgangen er vel overstået, også hvis bilen ikke var hjemme.
func (e *Engine) endTrip(v *domain.Vehicle, now time.Time) {
	if v.OneTimeDeadline == "" {
		return
	}
	if dt, err := time.Parse(time.RFC3339, v.OneTimeDeadline); err == nil && dt.Add(core.RunPastDeadline).After(now) {
		return
	}
	if e.db.ClearOneTimePlan(v.ID, v.OneTimeDeadline) == nil {
		v.OneTimeDeadline, v.OneTimeTargetSoc = "", nil
	}
}

// --- Hukommelse, der overlever en genstart ---

const (
	keyControl  = "control:"
	keyGovernor = "governor:"
	keyPlan     = "plan:"
	keyCharge   = "charge:"
	keyLimit    = "limit:"
	keyZaptec   = "zaptec_cmd:"
	keySoc      = "soc_at:"
	keyPending  = "pending:"
	keyMorning  = "morning:"
	keyOwnPlug  = "own_plug:"
	keyTrip     = "trip:"
)

// remember gemmer en værdi, hvis den er ændret. every sætter en bund for, hvor tit der skrives.
func (e *Engine) remember(key, value string, now time.Time, every time.Duration) {
	e.memMu.Lock()
	defer e.memMu.Unlock()
	last := e.saved[key]
	if last.value == value || (every > 0 && now.Sub(last.at) < every) {
		return
	}
	var err error
	if value == "" {
		err = e.db.DeleteRuntime(key)
	} else {
		err = e.db.SaveRuntime(key, value)
	}
	if err == nil {
		e.saved[key] = savedValue{value: value, at: now}
	}
}

func (e *Engine) recall(key string) string {
	v := e.db.LoadRuntime(key)
	e.memMu.Lock()
	e.saved[key] = savedValue{value: v}
	e.memMu.Unlock()
	return v
}

func (e *Engine) planMemory(vehicleID string) *core.PlanMemory {
	if m, ok := e.plans[vehicleID]; ok {
		return m
	}
	var m *core.PlanMemory
	if raw := e.recall(keyPlan + vehicleID); raw != "" {
		var got core.PlanMemory
		if json.Unmarshal([]byte(raw), &got) == nil {
			m = &got
		}
	}
	e.plans[vehicleID] = m
	return m
}

func (e *Engine) setPlanMemory(vehicleID string, m *core.PlanMemory, now time.Time) {
	e.planMemory(vehicleID) // Henter det gemte først, så det også kan slettes
	e.plans[vehicleID] = m
	raw := ""
	if m != nil {
		if b, err := json.Marshal(m); err == nil {
			raw = string(b)
		}
	}
	e.remember(keyPlan+vehicleID, raw, now, 0)
}

func (e *Engine) controllerFor(chargerID string) *core.Controller {
	e.mu.Lock()
	defer e.mu.Unlock()
	if c, ok := e.controllers[chargerID]; ok {
		return c
	}
	c := core.NewController()
	if raw := e.recall(keyControl + chargerID); raw != "" {
		_ = c.Import([]byte(raw))
	}
	if raw := e.recall(keyGovernor + chargerID); raw != "" {
		_ = e.governor.Import(chargerID, []byte(raw))
	}
	e.recallPending(chargerID, c)
	e.sessions.ImportCharge(chargerID, e.recall(keyCharge+chargerID))
	e.controllers[chargerID] = c
	return c
}

// pendingCommand er en kommando, der er ved at blive sendt. Den gemmes først, så en genstart midt i det ikke sender den igen.
type pendingCommand struct {
	Action  domain.Action   `json:"action"`
	Code    string          `json:"code"`
	At      time.Time       `json:"at"`
	Control json.RawMessage `json:"control"` // Styringens hukommelse i det øjeblik
}

func (e *Engine) markPending(chargerID string, ctrl *core.Controller, out core.ControlOutput, now time.Time) {
	mem, err := ctrl.Export()
	if err != nil {
		return
	}
	if raw, err := json.Marshal(pendingCommand{Action: out.Action, Code: out.StatusCode, At: now, Control: mem}); err == nil {
		e.remember(keyPending+chargerID, string(raw), now, 0)
	}
}

// recallPending: stoppede serveren midt i en kommando, regnes den for sendt.
func (e *Engine) recallPending(chargerID string, c *core.Controller) {
	var p pendingCommand
	raw := e.recall(keyPending + chargerID)
	if raw == "" || json.Unmarshal([]byte(raw), &p) != nil || !p.At.After(c.Snapshot().LastCommandAt) {
		return
	}
	if len(p.Control) > 0 && c.Import(p.Control) != nil {
		return
	}
	c.Commit(core.ControlOutput{Action: p.Action, StatusCode: p.Code}, core.CommandSent, p.At)
	e.governor.Record(chargerID, p.Action, true)
}

// learnRate husker, hvor hurtigt bilen faktisk lader. Der læres én gang pr. svar fra ladeboksen, og ikke mens varmen i bilen
// er tændt, for så går noget af strømmen til kabinen.
func (e *Engine) learnRate(ch domain.Charger, tel domain.ChargerTelemetry, v domain.Vehicle, vt *domain.VehicleTelemetry) {
	if !tel.Online || tel.State != domain.ChargerCharging || tel.PowerW < 2000 || v.Soc == nil || tel.UpdatedAt.Equal(e.learnedAt[ch.ID]) {
		return
	}
	e.learnedAt[ch.ID] = tel.UpdatedAt
	learned, err := e.db.GetLearnedRates(v.ID)
	if err != nil {
		return
	}
	var existing *domain.RateBand
	if rb, ok := learned[core.RateBandIndex(*v.Soc)]; ok {
		existing = &rb
	}
	climate := vt != nil && vt.ClimateOn != nil && *vt.ClimateOn
	if updated, ok := core.LearnRate(existing, *v.Soc, tel.PowerW/1000, core.NominalPowerKw(ch.MaxCurrentA, ch.Phases), climate, true); ok && updated != nil {
		_ = e.db.SaveLearnedRate(v.ID, *updated)
	}
}

// controlInput samler det, styringen skal vide om boks, bil og mål.
func (e *Engine) controlInput(now time.Time, ch domain.Charger, tel domain.ChargerTelemetry, sid string, v domain.Vehicle, vt *domain.VehicleTelemetry, g goal) core.ControlInput {
	in := core.ControlInput{
		Now:           now,
		ChargerOnline: tel.Online,
		DataAge:       now.Sub(tel.UpdatedAt),
		DataAt:        tel.UpdatedAt,
		SessionID:     sid,
		ChargerState:  tel.State,
		Mode:          v.ChargeMode,
		Soc:           50,
		TargetSoc:     g.Target,
		CapacityKwh:   v.CapacityKwh,
		Deadline:      g.Deadline,
		DesiredAmps:   int(math.Round(ch.MaxCurrentA)),
		EnergyKwh:     tel.EnergyKwh,
	}
	in.Soc, in.SocUnknown = e.socNow(v, e.controllerFor(ch.ID), now)
	if vt != nil {
		if vt.ChargeLimitSoc != nil {
			in.CarLimitSoc = *vt.ChargeLimitSoc
		}
		in.CarComplete = vt.Details != nil && strings.EqualFold(vt.Details.ChargingState, "Complete")
	}
	return in
}

const (
	socGrace     = 5 * time.Minute  // Målt så kort før kablet blev sat i, er procenten stadig god
	socWakeAfter = 10 * time.Minute // Har bilen ikke svaret så længe efter, vækkes den én gang
	socGiveUp    = 30 * time.Minute // Derefter regnes batteriet for lavt, så bilen ikke står uden strøm
	socAssumed   = 30.0
)

func followsTesla(v domain.Vehicle) bool {
	return v.APIDriver == "tesla_owner" || v.APIDriver == "tesla_fleet"
}

// noteSoc husker, hvornår batteriprocenten sidst blev målt på en vågen bil.
func (e *Engine) noteSoc(vehicleID string, at time.Time) {
	e.memMu.Lock()
	defer e.memMu.Unlock()
	if at.After(e.socAt[vehicleID]) {
		e.socAt[vehicleID] = at
	}
}

// seeSoc: når procenten ændrer sig, er den lige blevet målt, uanset hvor den kommer fra.
func (e *Engine) seeSoc(v domain.Vehicle, now time.Time) {
	if v.Soc == nil {
		return
	}
	last, known := e.lastSoc[v.ID]
	e.lastSoc[v.ID] = *v.Soc
	if known && last != *v.Soc {
		e.noteSoc(v.ID, now)
	}
}

func (e *Engine) socMeasured(vehicleID string) time.Time {
	e.memMu.Lock()
	at, ok := e.socAt[vehicleID]
	e.memMu.Unlock()
	if ok {
		return at
	}
	at, _ = time.Parse(time.RFC3339, e.recall(keySoc+vehicleID))
	e.memMu.Lock()
	defer e.memMu.Unlock()
	if at.After(e.socAt[vehicleID]) {
		e.socAt[vehicleID] = at
	}
	return e.socAt[vehicleID]
}

// socStale: batteriprocenten er fra før kablet blev sat i, så den kan være helt forkert.
func (e *Engine) socStale(v domain.Vehicle, ctrl *core.Controller) bool {
	at := ctrl.PluggedAt()
	return followsTesla(v) && !at.IsZero() && e.socMeasured(v.ID).Before(at.Add(-socGrace))
}

// socNow er den batteriprocent, der styres efter. unknown er sand, når bilen ikke har svaret, og der må gættes lavt.
func (e *Engine) socNow(v domain.Vehicle, ctrl *core.Controller, now time.Time) (soc float64, unknown bool) {
	soc = 50
	if v.Soc != nil {
		soc = *v.Soc
	}
	if !e.socStale(v, ctrl) {
		return soc, false
	}
	unknown = now.Sub(ctrl.PluggedAt()) >= socGiveUp
	if unknown || v.ChargeMode == domain.ModeNow {
		soc = math.Min(soc, socAssumed)
	}
	return soc, unknown
}

// askCar spørger bilen, når kablet er sat i, og vækker den én gang, hvis den ikke svarer.
func (e *Engine) askCar(ctx context.Context, v domain.Vehicle, ctrl *core.Controller, now time.Time, dryRun bool) {
	if !e.socStale(v, ctrl) {
		return
	}
	at := ctrl.PluggedAt()
	if now.Sub(e.askedCar) > 5*time.Minute {
		e.askedCar = now
		if tc := e.teslaFor(v); tc != nil && tc.Configured() {
			tc.PollFast(10 * time.Minute)
		}
	}
	if dryRun || now.Sub(at) < socWakeAfter || e.wokenFor[v.ID].Equal(at) {
		return
	}
	e.wokenFor[v.ID] = at
	go func() {
		c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 60*time.Second)
		defer cancel()
		_ = e.SyncVehicle(c, v.ID, true, "EV Ledger (batteriprocenten mangler)")
	}()
}

// linkSingle: er der kun én bil og én ladeboks, hører de sammen, også selv om det ikke er valgt.
func linkSingle(chargers []domain.Charger, vehicles []domain.Vehicle) {
	if len(chargers) == 1 && len(vehicles) == 1 && chargers[0].ActiveVehicleID == "" {
		chargers[0].ActiveVehicleID = vehicles[0].ID
	}
}

func (e *Engine) linkedChargers() []domain.Charger {
	chargers, err := e.db.ListChargers()
	if err != nil {
		return nil
	}
	vehicles, _ := e.db.ListVehicles()
	linkSingle(chargers, vehicles)
	return chargers
}

// UserChoseMode kaldes, når brugeren selv vælger en ladetilstand. Så gælder planen igen efter et stop.
func (e *Engine) UserChoseMode(vehicleID string) {
	for _, ch := range e.linkedChargers() {
		if ch.ActiveVehicleID == vehicleID {
			now := e.clock().UTC()
			e.controllerFor(ch.ID).UserChoseMode(now)
			e.saveMemory(ch.ID, now)
		}
	}
}

// leaveDryRun: under prøvekørsel tæller styringen det, den ville have sendt. Det må ikke tælle med i rigtig drift.
func (e *Engine) leaveDryRun() {
	e.mu.Lock()
	defer e.mu.Unlock()
	for id := range e.controllers {
		e.controllers[id] = e.controllers[id].AfterDryRun()
	}
}

func (e *Engine) noteOwnPlug(vehicleID string, in bool, at time.Time) {
	if at.IsZero() {
		at = e.clock()
	}
	at = at.UTC()
	e.memMu.Lock()
	last, known := e.ownPlug[vehicleID]
	if known && at.Before(last.at) {
		e.memMu.Unlock()
		return
	}
	e.ownPlug[vehicleID] = ownPlug{in: in, at: at}
	e.memMu.Unlock()
	value := ""
	if in {
		value = at.Format(time.RFC3339)
	}
	every := 10 * time.Minute
	if !known {
		e.recall(keyOwnPlug + vehicleID) // Ellers bliver en gammel melding fra før en genstart liggende
	}
	if !known || last.in != in {
		every = 0
	}
	e.remember(keyOwnPlug+vehicleID, value, at, every)
}

// ownCarPlugged: husets egen bil har selv meldt, at den sidder i hjemme, og kablet har ikke været ude siden.
func (e *Engine) ownCarPlugged(vehicleID, chargerID string) bool {
	v := e.vehicleByID(vehicleID)
	if v == nil || !followsTesla(*v) {
		return false
	}
	e.memMu.Lock()
	own, known := e.ownPlug[vehicleID]
	e.memMu.Unlock()
	if !known { // Efter en genstart
		at, err := time.Parse(time.RFC3339, e.recall(keyOwnPlug+vehicleID))
		own = ownPlug{in: err == nil, at: at}
	}
	box := e.controllerFor(chargerID).Snapshot()
	if !own.in || !own.at.After(box.OutAt) || own.at.Before(box.PluggedAt.Add(-2*time.Minute)) {
		return false
	}
	tel, err := e.db.GetVehicleTelemetry(vehicleID)
	return err == nil && tel != nil && tel.IsHome != nil && *tel.IsHome
}

// pluggedCharger er den ladeboks, bilen sidder i lige nu (tom tekst, hvis den ikke gør).
func (e *Engine) pluggedCharger(vehicleID string) string {
	chargers := e.linkedChargers()
	if tel, err := e.db.GetVehicleTelemetry(vehicleID); err == nil && tel != nil && tel.IsHome != nil && !*tel.IsHome {
		return ""
	}
	for _, ch := range chargers {
		if ch.ActiveVehicleID == vehicleID && !e.guestOn(ch.ID) && e.controllerFor(ch.ID).Plugged() {
			return ch.ID
		}
	}
	return ""
}

func (e *Engine) vehicleByID(id string) *domain.Vehicle {
	vehicles, err := e.db.ListVehicles()
	if err != nil {
		return nil
	}
	for i := range vehicles {
		if vehicles[i].ID == id {
			return &vehicles[i]
		}
	}
	return nil
}

// markUser husker, hvad brugeren selv har gjort, så planen ikke straks gør det om.
func (e *Engine) markUser(chargerID string, action domain.Action) {
	ctrl := e.controllerFor(chargerID)
	now := e.clock().UTC()
	defer e.saveMemory(chargerID, now)
	if action == domain.ActionStart {
		ctrl.MarkUserStart(now)
		return
	}
	chargeNow := false
	for _, ch := range e.linkedChargers() {
		if ch.ID == chargerID {
			v := e.vehicleByID(ch.ActiveVehicleID)
			chargeNow = v != nil && v.ChargeMode == domain.ModeNow
		}
	}
	if ctrl.MarkUserStop(now, chargeNow) {
		e.db.AppendEvent("charge", "info", chargerID, "Ladningen er stoppet, til du trykker Smart eller Lad nu, eller kablet tages ud", "stoppet af dig", "ok")
	}
}

func (e *Engine) guestOn(chargerID string) bool {
	gs := e.GuestState()
	return gs != nil && gs.Active && gs.ChargerID == chargerID
}

func settingFloat(settings map[string]string, key string, def float64) float64 {
	if f, err := strconv.ParseFloat(strings.TrimSpace(settings[key]), 64); err == nil && f >= 0 {
		return f
	}
	return def
}

var planChangeText = map[string]string{
	"new":      "ny plan",
	"switched": "planen er lavet om",
	"started":  "den planlagte ladning begynder",
	"ended":    "den planlagte ladning er slut",
	"done":     "målet er nået",
}

func (e *Engine) logPlan(v domain.Vehicle, change string, g goal, plan core.PlanResult, price *float64) {
	msg := fmt.Sprintf("%s: %s", v.Name, planChangeText[change])
	if len(plan.Blocks) > 0 && change != "done" {
		msg += fmt.Sprintf(" · %s kWh, ca. %s kr.", dk(plan.PlannedKwh, 1), dk(plan.PlannedCost, 2))
	}
	e.db.AppendEvent("plan", "info", v.ID, msg, decisionDetail(v.Soc, g, plan, price, e.loc), "ok")
	if len(plan.Blocks) > 0 {
		_ = e.db.SaveActivePlan(v.ID, string(v.ChargeMode), g.Target, g.Deadline.Format(time.RFC3339), plan.Blocks)
	} else {
		_ = e.db.ClearActivePlan(v.ID)
	}
}

// notifyFinished siger kun "færdigladet", når målet faktisk er nået. En pause midt i natten giver ingen besked.
// Bliver bilen færdig om natten, venter beskeden til kl. 6, så telefonen er stille.
func (e *Engine) notifyFinished(targets string, s domain.ChargeSession, reached bool, target float64, state domain.ChargerState, now time.Time) {
	if s.StartSoc != nil && *s.StartSoc >= target-1.5 {
		return // Bilen var allerede færdig og har kun brugt strøm til varme
	}
	title := s.VehicleName + " er færdigladet"
	if !reached {
		if state != domain.ChargerDisconnected {
			return
		}
		title = s.VehicleName + ": kablet er taget ud"
	}
	msg := fmt.Sprintf("%s kWh · %s %s", dk(s.Kwh, 1), dk(s.Cost, 2), currencyWord(s.Currency))
	if s.StartSoc != nil && s.EndSoc != nil {
		msg = fmt.Sprintf("%.0f %% → %.0f %% · %s", *s.StartSoc, *s.EndSoc, msg)
	}
	if reached && e.quietNow(now) {
		if raw, err := json.Marshal(morningMessage{Title: title, Text: msg}); err == nil {
			e.remember(keyMorning+s.VehicleID, string(raw), now, 0)
			return
		}
	}
	e.notify(targets, title, msg)
}

// morningMessage er en besked, der venter på, at natten er slut. Den gemmes, så en genstart ikke taber den.
type morningMessage struct {
	Title string `json:"title"`
	Text  string `json:"text"`
}

func (e *Engine) quietNow(now time.Time) bool {
	h := now.In(e.loc).Hour()
	return h >= 22 || h < 6
}

// tellMorning sender nattens "færdigladet", når klokken er 6.
func (e *Engine) tellMorning(targets string, vehicles []domain.Vehicle, now time.Time) {
	if e.quietNow(now) {
		return
	}
	for _, v := range vehicles {
		var m morningMessage
		key := keyMorning + v.ID
		e.memMu.Lock()
		known, seen := e.saved[key]
		e.memMu.Unlock()
		raw := known.value
		if !seen {
			raw = e.recall(key)
		}
		if raw == "" {
			continue
		}
		e.remember(key, "", now, 0)
		if json.Unmarshal([]byte(raw), &m) == nil {
			e.notify(targets, m.Title, m.Text)
		}
	}
}

// saveMemory gemmer brugerens valg med det samme, så en genstart i samme øjeblik ikke glemmer det.
func (e *Engine) saveMemory(chargerID string, now time.Time) {
	e.controlSave.Lock()
	defer e.controlSave.Unlock()
	if raw, err := e.controllerFor(chargerID).Export(); err == nil {
		e.remember(keyControl+chargerID, string(raw), now, 0)
	}
}

func (e *Engine) saveControl(ch domain.Charger, now time.Time) {
	e.controlSave.Lock()
	if raw, err := e.controllerFor(ch.ID).Export(); err == nil {
		e.remember(keyControl+ch.ID, string(raw), now, e.controlSaveEvery(ch.ID, raw))
	}
	e.controlSave.Unlock()
	if raw, err := e.governor.Export(ch.ID); err == nil {
		e.remember(keyGovernor+ch.ID, string(raw), now, 0)
	}
	if ch.Driver == "zaptec" {
		e.remember(keyZaptec+ch.ID, e.zaptecFor(ch).LastCommand(), now, 0)
	}
	e.remember(keyPending+ch.ID, "", now, 0) // Kommandoen står nu i styringens egen hukommelse
	e.remember(keyCharge+ch.ID, e.sessions.ExportCharge(ch.ID), now, chargeSaveEvery(e.sessions.HasCharge(ch.ID)))
}

func chargeSaveEvery(active bool) time.Duration {
	if active {
		return time.Minute
	}
	return 0
}

// controlSaveEvery: under ladning ændrer kun klokkeslættet for "sidst set lade" sig, og det behøver kun gemmes hvert minut.
func (e *Engine) controlSaveEvery(chargerID string, raw []byte) time.Duration {
	var now, before core.ControlState
	e.memMu.Lock()
	last := e.saved[keyControl+chargerID].value
	e.memMu.Unlock()
	if last == "" || json.Unmarshal(raw, &now) != nil || json.Unmarshal([]byte(last), &before) != nil {
		return 0
	}
	now.LastChargingAt, before.LastChargingAt = time.Time{}, time.Time{}
	now.LastSeenAt, before.LastSeenAt = time.Time{}, time.Time{}
	a, _ := json.Marshal(now)
	b, _ := json.Marshal(before)
	if string(a) == string(b) {
		return time.Minute
	}
	return 0
}

// --- Hjem ---

// homePosition er husets rigtige sted. Det hentes fra Home Assistant og huskes. Uden Home Assistant bruges stedet fra
// prisopsætningen, som kan ligge flere kilometer væk.
func (e *Engine) homePosition(ctx context.Context, settings map[string]string, now time.Time) (float64, float64) {
	lat, _ := strconv.ParseFloat(settings["home_lat"], 64)
	lon, _ := strconv.ParseFloat(settings["home_lon"], 64)
	e.mu.RLock()
	ha := e.ha.Load()
	e.mu.RUnlock()
	if ha != nil && ha.Configured() && now.Sub(e.homeAsked) >= homeRefresh(lat, lon) {
		e.homeAsked = now
		if _, attrs, ok := ha.GetEntityWithAttrs(ctx, "zone.home"); ok {
			la, ok1 := attrs["latitude"].(float64)
			lo, ok2 := attrs["longitude"].(float64)
			if ok1 && ok2 && la != 0 && lo != 0 && (math.Abs(la-lat) > 1e-6 || math.Abs(lo-lon) > 1e-6) {
				lat, lon = la, lo
				_ = e.db.SetSetting("home_lat", strconv.FormatFloat(la, 'f', 6, 64))
				_ = e.db.SetSetting("home_lon", strconv.FormatFloat(lo, 'f', 6, 64))
			}
		}
	}
	if lat != 0 && lon != 0 {
		return lat, lon
	}
	lat, _ = strconv.ParseFloat(settings["stromligning_lat"], 64)
	lon, _ = strconv.ParseFloat(settings["stromligning_lon"], 64)
	return lat, lon
}

// markHome retter hjemme/ude efter husets rigtige sted, også mens bilen sover og kun har sin gamle placering.
func (e *Engine) markHome(tel *domain.VehicleTelemetry, homeLat, homeLon float64) {
	if tel == nil || tel.Latitude == nil || tel.Longitude == nil || homeLat == 0 || homeLon == 0 {
		return
	}
	home := distanceMeters(*tel.Latitude, *tel.Longitude, homeLat, homeLon) <= 180
	if tel.IsHome != nil && *tel.IsHome == home {
		return
	}
	tel.IsHome = &home
	if home {
		tel.LocationName = "Hjemme"
	} else if tel.LocationName == "Hjemme" {
		tel.LocationName = ""
	}
	_ = e.db.SaveVehicleTelemetry(*tel)
}

func homeRefresh(lat, lon float64) time.Duration {
	if lat == 0 || lon == 0 {
		return 5 * time.Minute
	}
	return 6 * time.Hour
}

// --- Bilens egen grænse ---

type limitMemory struct {
	Target float64   `json:"target"`
	Seen   bool      `json:"seen"` // Grænsen har passet med målet. Ændrer brugeren den derefter i bilen, får den lov at stå.
	Tries  int       `json:"tries"`
	At     time.Time `json:"at"`
}

// syncCarLimit lader bilens egen grænse følge målet, op og ned: én gang pr. nyt mål, og højst to forsøg.
func (e *Engine) syncCarLimit(ctx context.Context, now time.Time, v domain.Vehicle, tel *domain.VehicleTelemetry, target float64, connected, dryRun bool) {
	key := keyLimit + v.ID
	if !connected {
		if _, known := e.limits[v.ID]; !known {
			e.recall(key) // Så noget gammelt fra før en genstart også bliver slettet
		}
		e.limits[v.ID] = nil
		e.remember(key, "", now, 0)
		return
	}
	if dryRun || !v.SupportsCommands || tel == nil || !tel.Awake || tel.ChargeLimitSoc == nil || v.ChargeMode == domain.ModeManual {
		return
	}
	m := e.limits[v.ID]
	if m == nil {
		m = &limitMemory{}
		if raw := e.recall(key); raw != "" {
			_ = json.Unmarshal([]byte(raw), m)
		}
		e.limits[v.ID] = m
	}
	want := math.Max(50, math.Min(100, math.Round(target)))
	if m.Target != want {
		*m = limitMemory{Target: want}
	}
	switch {
	case math.Abs(*tel.ChargeLimitSoc-want) < 1:
		m.Seen = true
	case !m.Seen && m.Tries < 2 && now.Sub(m.At) >= 10*time.Minute:
		m.Tries++
		m.At = now
		go func() {
			c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 45*time.Second)
			defer cancel()
			_, _ = e.SendVehicleCommand(c, v.ID, "set_charge_limit", map[string]any{"percent": want}, "EV Ledger (følger målet)")
		}()
	}
	if raw, err := json.Marshal(m); err == nil {
		e.remember(key, string(raw), now, 0)
	}
}

// --- Kommandoer og beskeder ---

// runCommand sender styringens forslag gennem kommandovagten og fortæller styringen, hvad der skete.
// Har brugeren trykket på noget, siden runden begyndte, sendes der ikke noget. Næste runde bruger det nye valg.
func (e *Engine) runCommand(ctx context.Context, now time.Time, round int64, ch domain.Charger, v *domain.Vehicle, ctrl *core.Controller, out core.ControlOutput, detail string) {
	dec := e.governor.Allow(ch.ID, out.Action, out.Priority)
	if !dec.Allowed {
		ctrl.Commit(out, core.CommandRejected, now)
		note := string(out.Action) + ":" + dec.Code
		if e.lastRejected[ch.ID] != note {
			e.lastRejected[ch.ID] = note
			e.db.AppendEvent("governor", "warn", ch.ID, fmt.Sprintf("%s venter med: %s", ch.Name, Word(string(out.Action))), dec.Reason, "prøves igen")
		}
		return
	}
	delete(e.lastRejected, ch.ID)
	if e.choiceSince(round) {
		ctrl.Commit(out, core.CommandRejected, now)
		return
	}
	e.markPending(ch.ID, ctrl, out, now)

	// Ladeboksen svarer med det samme eller slet ikke. En langsom sky må ikke holde resten af runden tilbage.
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	err := e.executeChargerCommand(cctx, ch, out.Action, out.TargetAmps)
	result, resStr, sev := core.CommandSent, "ok", "info"
	if errors.Is(err, drivers.ErrNothingSent) {
		// Boksen er åben, men bilen trækker ikke strøm. Så kan kun bilen selv sættes i gang.
		result, resStr = core.CommandNoop, "ladeboksen tilbyder allerede strøm"
		err = nil
		if v != nil {
			if tc := e.teslaFor(*v); tc != nil && tc.SupportsCommands() {
				if err = tc.SendFleetCommand(cctx, "charge_start", nil); err == nil {
					result, resStr = core.CommandSent, "bilen er bedt om at begynde"
				}
			}
		}
	}
	if err != nil {
		result, resStr, sev = core.CommandFailed, err.Error(), "error"
	}
	if result != core.CommandNoop {
		e.governor.Record(ch.ID, out.Action, err == nil)
	}
	ctrl.Commit(out, result, now)
	if err == nil && v != nil {
		if tc := e.teslaFor(*v); tc != nil && tc.Configured() {
			tc.PollFast(10 * time.Minute)
		}
	}
	reason := out.Explanation
	if detail != "" {
		reason += " · " + detail
	}
	e.db.AppendEvent("charge", sev, ch.ID, fmt.Sprintf("%s → %s", ch.Name, Word(string(out.Action))), reason, resStr)
}

// sendAlerts lægger beskeder i loggen og på telefonen. Hver sendes kun én gang, så den prøves igen, hvis den ikke kommer af sted.
func (e *Engine) sendAlerts(ch domain.Charger, vehName, targets string, alerts []core.Alert) {
	for _, a := range alerts {
		title := a.Title
		if vehName != "" {
			title = vehName + ": " + strings.ToLower(a.Title[:1]) + a.Title[1:]
		}
		e.db.AppendEvent("alert", "warn", ch.ID, title, a.Text, "besked")
		e.notify(targets, title, a.Text)
	}
}

func (e *Engine) notify(targets, title, text string) {
	if e.notifyHook != nil {
		e.notifyHook(title, text)
		return
	}
	e.mu.RLock()
	ha := e.ha.Load()
	e.mu.RUnlock()
	if ha == nil || !ha.Configured() || strings.TrimSpace(targets) == "" {
		return
	}
	go func() {
		for _, wait := range []time.Duration{0, 30 * time.Second, 5 * time.Minute} {
			time.Sleep(wait)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			_, err := ha.NotifyWithError(ctx, targets, title, text)
			cancel()
			if err == nil {
				return
			}
		}
		e.db.AppendEvent("alert", "error", "", "Besked kom ikke frem til telefonen: "+title, "", "fejl")
	}()
}

// decisionDetail er de tal, beslutningen bygger på. De står i loggen, så den kan efterprøves.
func decisionDetail(soc *float64, g goal, plan core.PlanResult, price *float64, loc *time.Location) string {
	parts := []string{}
	if soc != nil {
		parts = append(parts, fmt.Sprintf("bil %.0f %% af %.0f %%", *soc, g.Target))
	}
	if len(plan.Blocks) > 0 {
		b := plan.Blocks[0]
		parts = append(parts, fmt.Sprintf("plan %s–%s", b.Start.In(loc).Format("15:04"), b.End.In(loc).Format("15:04")))
	}
	parts = append(parts, "klar "+g.Deadline.In(loc).Format("02/01 15:04"))
	if price != nil {
		parts = append(parts, fmt.Sprintf("pris %s kr.", dk(*price, 2)))
	}
	return strings.Join(parts, ", ")
}

// SetMaxCurrent sender en ny største strøm til ladeboksen, når brugeren ændrer den. Motoren regulerer aldrig selv på strømmen.
func (e *Engine) SetMaxCurrent(ctx context.Context, ch domain.Charger, actor string) {
	if e.State().DryRun || (ch.Driver != "zaptec" && ch.Driver != "goe") {
		return
	}
	e.sendGuarded(ctx, ch, domain.ActionSetCurrent, int(math.Round(ch.MaxCurrentA)), fmt.Sprintf("%s → største strøm %.0f A", ch.Name, ch.MaxCurrentA), actor)
}

// sendGuarded sender en kommando uden om planen, men gennem samme kommandovagt. Den er sand, når der er sendt noget.
func (e *Engine) sendGuarded(ctx context.Context, ch domain.Charger, action domain.Action, amps int, title, actor string) bool {
	dec := e.governor.Allow(ch.ID, action, true)
	res, sev := "ok", "info"
	if !dec.Allowed {
		res, sev = dec.Reason, "warn"
	} else {
		err := e.executeChargerCommand(ctx, ch, action, amps)
		e.governor.Record(ch.ID, action, err == nil)
		if err != nil {
			res, sev = err.Error(), "error"
		}
	}
	e.db.AppendEvent("charge", sev, ch.ID, title, actor, res)
	return dec.Allowed
}
