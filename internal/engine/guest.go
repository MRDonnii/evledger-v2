package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/core"
	"github.com/MRDonnii/evledger-v2/internal/domain"
)

const guestSettingKey = "guest_charge_json"

// GuestStartRequest beskriver parametrene for at starte en gæsteladning.
type GuestStartRequest struct {
	ChargerID        string   `json:"charger_id"`
	GuestName        string   `json:"guest_name"`
	Amps             int      `json:"amps"`
	MaxKwh           *float64 `json:"max_kwh,omitempty"`
	PriceOverride    *float64 `json:"price_override,omitempty"`
	AutoStopOnUnplug *bool    `json:"auto_stop_on_unplug,omitempty"`
}

func (e *Engine) loadGuestState() *domain.GuestChargeState {
	settings, err := e.db.GetSettings()
	if err != nil {
		return nil
	}
	raw := settings[guestSettingKey]
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var gs domain.GuestChargeState
	if json.Unmarshal([]byte(raw), &gs) != nil || !gs.Active {
		return nil
	}
	return &gs
}

func (e *Engine) persistGuestLocked(gs *domain.GuestChargeState) {
	if gs == nil || !gs.Active {
		_ = e.db.SetSetting(guestSettingKey, "")
		return
	}
	if b, err := json.Marshal(gs); err == nil {
		_ = e.db.SetSetting(guestSettingKey, string(b))
	}
}

// GuestState returnerer en kopi af evt. aktiv gæsteladning.
func (e *Engine) GuestState() *domain.GuestChargeState {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.guest == nil || !e.guest.Active {
		return nil
	}
	cp := *e.guest
	return &cp
}

// StartGuestCharge aktiverer Gæstemode på den valgte ladeboks og starter ladning med det samme (uden at røre ejerens biler).
func (e *Engine) StartGuestCharge(ctx context.Context, req GuestStartRequest, actor string) (*domain.GuestChargeState, error) {
	chargers, err := e.db.ListChargers()
	if err != nil {
		return nil, err
	}
	var target *domain.Charger
	for i := range chargers {
		if req.ChargerID != "" && chargers[i].ID == req.ChargerID {
			target = &chargers[i]
			break
		}
		if req.ChargerID == "" && chargers[i].Enabled && target == nil {
			target = &chargers[i]
		}
	}
	if target == nil && len(chargers) > 0 {
		target = &chargers[0]
	}
	if target == nil {
		return nil, fmt.Errorf("ingen ladeboks opsat")
	}

	gName := strings.TrimSpace(req.GuestName)
	if gName == "" {
		gName = "Gæst"
	}
	amps := req.Amps
	minA := int(math.Round(target.MinCurrentA))
	if minA < 6 {
		minA = 6
	}
	maxA := int(math.Round(target.MaxCurrentA))
	if maxA < minA {
		maxA = 16
	}
	if amps <= 0 {
		amps = maxA
	}
	if amps < minA {
		amps = minA
	}
	if amps > maxA {
		amps = maxA
	}

	var maxKwh *float64
	if req.MaxKwh != nil && *req.MaxKwh > 0 {
		v := math.Round(*req.MaxKwh*10) / 10
		maxKwh = &v
	}
	var priceOv *float64
	if req.PriceOverride != nil && *req.PriceOverride >= 0 {
		v := math.Round(*req.PriceOverride*100) / 100
		priceOv = &v
	}
	autoStop := true
	if req.AutoStopOnUnplug != nil {
		autoStop = *req.AutoStopOnUnplug
	}

	settings, _ := e.db.GetSettings()
	currency := settings["currency"]
	if currency == "" {
		currency = "DKK"
	}

	gs := &domain.GuestChargeState{
		Active:           true,
		ChargerID:        target.ID,
		ChargerName:      target.Name,
		GuestName:        gName,
		StartedAt:        time.Now().UTC().Format(time.RFC3339),
		StartedBy:        actor,
		Amps:             amps,
		MaxKwh:           maxKwh,
		PriceOverride:    priceOv,
		AutoStopOnUnplug: autoStop,
		Currency:         currency,
	}

	e.mu.Lock()
	e.guest = gs
	e.persistGuestLocked(gs)
	e.mu.Unlock()

	dryRun := e.State().DryRun
	if dryRun {
		e.db.AppendEvent("dry_run", "info", target.ID,
			fmt.Sprintf("Gæsteladning for %s på %s (%d A) aktiveret i Prøvekørsel", gName, target.Name, amps),
			actor, "simuleret")
		e.TriggerTick()
		return e.GuestState(), nil
	}

	// Kun strømstyrken sendes herfra, og kun når gæsten skal have mindre end fuld strøm.
	// Selve starten sender styringen én gang, når kablet sidder i.
	e.controllerFor(target.ID).UserChoseMode()
	if amps != maxA {
		_ = e.executeChargerCommand(ctx, *target, domain.ActionSetCurrent, amps)
	}

	e.db.AppendEvent("charge", "info", target.ID,
		fmt.Sprintf("Gæsteladning startet for %s på %s (%d A)", gName, target.Name, amps),
		"gæstemode · "+actor, "startet")
	e.TriggerTick()
	return e.GuestState(), nil
}

// StopGuestCharge stopper aktiv gæsteladning, gemmer kvitteringen under kind="guest" i regnskabet og giver ladeboksen tilbage.
func (e *Engine) StopGuestCharge(ctx context.Context, actor, reason string) (*domain.ChargeSession, error) {
	e.mu.Lock()
	gs := e.guest
	if gs == nil || !gs.Active {
		e.mu.Unlock()
		return nil, fmt.Errorf("ingen aktiv gæsteladning")
	}
	cp := *gs
	e.guest = nil
	e.persistGuestLocked(nil)
	e.mu.Unlock()

	dryRun := e.State().DryRun
	ctrl := e.controllerFor(cp.ChargerID)
	if !dryRun {
		if chargers, err := e.db.ListChargers(); err == nil {
			for i := range chargers {
				if chargers[i].ID == cp.ChargerID {
					ch := chargers[i]
					if ctrl.Plugged() { // Er kablet ude, er der intet at stoppe
						err := e.executeChargerCommand(ctx, ch, domain.ActionStop, 0)
						ctrl.NoteCommand(domain.ActionStop, e.clock())
						if err != nil {
							e.db.AppendEvent("charge", "error", ch.ID, ch.Name+" → stop", "gæsteladning slut", err.Error())
						}
					}
					if max := int(math.Round(ch.MaxCurrentA)); cp.Amps > 0 && cp.Amps != max {
						e.SetMaxCurrent(ctx, ch, "gæsteladning slut") // Tilbage til fuld strøm til husets egen bil
					}
					break
				}
			}
		}
	}

	if !dryRun {
		// Sidder gæstens bil stadig i, må husets egen plan ikke begynde at lade den.
		for _, ch := range e.linkedChargers() {
			if ch.ID == cp.ChargerID && !e.ownCarPlugged(ch.ActiveVehicleID) {
				e.controllerFor(ch.ID).HoldForGuest()
			}
		}
	}

	finished := e.sessions.ForceFinalizeCharger(e.db, cp.ChargerID, e.clock())
	if reason == "" {
		reason = "stoppet af " + actor
	}
	msg := fmt.Sprintf("Gæsteladning afsluttet (%s)", cp.GuestName)
	if finished != nil {
		msg = fmt.Sprintf("Gæsteladning afsluttet (%s): %.2f kWh · %.2f %s", cp.GuestName, finished.Kwh, finished.Cost, finished.Currency)
	}
	e.db.AppendEvent("charge", "info", cp.ChargerID, msg, reason, "ok")

	if finished != nil && e.ha.Load() != nil && e.ha.Load().Configured() {
		settings, _ := e.db.GetSettings()
		if targets := settings["notify_targets"]; targets != "" {
			go e.ha.Load().Notify(context.Background(), targets, "Gæsteladning afsluttet",
				fmt.Sprintf("%s · %.1f kWh · %.2f %s", cp.GuestName, finished.Kwh, finished.Cost, finished.Currency))
		}
	}

	e.TriggerTick()
	return finished, nil
}

// evaluateGuestCharger styrer en ladeboks der er i Gæstemode (uafhængigt af brugerens biler og smart-planer).
func (e *Engine) evaluateGuestCharger(
	ctx context.Context,
	now time.Time,
	ch domain.Charger,
	tel domain.ChargerTelemetry,
	zaptecSID string,
	priceNow *float64,
	currency string,
	dryRun bool,
) (core.ControlOutput, string) {
	e.mu.Lock()
	gs := e.guest
	if gs == nil || !gs.Active || gs.ChargerID != ch.ID {
		e.mu.Unlock()
		return core.ControlOutput{}, ""
	}
	// Brug evt. fast gæstepris, ellers aktuel elpris
	effPrice := priceNow
	if gs.PriceOverride != nil {
		p := *gs.PriceOverride
		effPrice = &p
	}
	guestName := gs.GuestName
	amps := gs.Amps
	if amps <= 0 {
		amps = int(math.Round(ch.MaxCurrentA))
	}
	maxKwh := gs.MaxKwh
	autoStop := gs.AutoStopOnUnplug
	if tel.State != domain.ChargerDisconnected && tel.State != domain.ChargerOffline && tel.State != domain.ChargerUnknown {
		gs.SeenPlugged = true
	}
	seenPlugged := gs.SeenPlugged
	e.mu.Unlock()

	ctrl := e.controllerFor(ch.ID)
	if tel.State == domain.ChargerDisconnected && seenPlugged {
		label := "Gæst · " + guestName
		if ctrl.Plugged() { // Ét tomt svar fra skyen er ikke nok. Vent på det næste.
			return core.ControlOutput{Action: domain.ActionNone, Explanation: fmt.Sprintf("Gæst (%s): tjekker, om kablet er taget ud.", guestName)}, label
		}
		if autoStop { // StopGuestCharge afslutter ladningen, så kvitteringen kommer med
			go func() {
				_, _ = e.StopGuestCharge(context.Background(), "system", "kabel frakoblet")
			}()
			return core.ControlOutput{Action: domain.ActionNone, Explanation: fmt.Sprintf("Gæst (%s): Kabel frakoblet – afslutter gæsteladning.", guestName)}, label
		}
	}

	// Registrér session i regnskabet som ren "guest"-session (vehPtr = nil -> rører aldrig ejerens bil!)
	_ = e.sessions.ObserveCharger(e.db, now, ch, tel, zaptecSID, nil, effPrice, currency, dryRun, guestName)
	kwh, cost, _ := e.sessions.ActiveStats(ch.ID)

	e.mu.Lock()
	if e.guest != nil && e.guest.ChargerID == ch.ID {
		e.guest.KwhDelivered = kwh
		e.guest.CostAccrued = cost
		e.guest.PowerKw = math.Round((tel.PowerW/1000.0)*100) / 100
		e.guest.Currency = currency
	}
	e.mu.Unlock()

	// 1. Automatisk kWh-loft nået?
	if maxKwh != nil && *maxKwh > 0 && kwh >= *maxKwh {
		go func() {
			_, _ = e.StopGuestCharge(context.Background(), "system", fmt.Sprintf("kWh-loft nået (%.1f kWh)", *maxKwh))
		}()
		return core.ControlOutput{
			Action:      domain.ActionNone, // StopGuestCharge sender selv stoppet
			Explanation: fmt.Sprintf("Gæst (%s): Loft på %.1f kWh nået – stopper ladning.", guestName, *maxKwh),
		}, "Gæst · " + guestName
	}

	// 2. Styr ladeboksen til at lade direkte med valgte ampere
	out := ctrl.Decide(core.ControlInput{
		Now:           now,
		ChargerOnline: tel.Online,
		DataAge:       now.Sub(tel.UpdatedAt),
		ChargerState:  tel.State,
		Mode:          domain.ModeNow,
		WantChargeNow: true,
		TargetReached: false,
		DataAt:        tel.UpdatedAt,
		SessionID:     zaptecSID,
		DesiredAmps:   amps,
	})
	if out.Explanation == "" {
		if tel.State == domain.ChargerDisconnected {
			out.Explanation = fmt.Sprintf("Gæstemode klar til %s (%d A) – tilslut ladekabel.", guestName, amps)
		} else {
			out.Explanation = fmt.Sprintf("Gæsteladning aktiv for %s (%d A · %.1f kWh).", guestName, amps, kwh)
		}
	}
	return out, "Gæst · " + guestName
}
