package engine

import (
	"context"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/core"
	"github.com/MRDonnii/evledger-v2/internal/domain"
)

// guestsCar: ladeboksen er lånt ud, eller gæstens bil sidder der stadig.
func (e *Engine) guestsCar(chargerID string) bool {
	return e.guestOn(chargerID) || e.controllerFor(chargerID).Snapshot().GuestHold
}

func chargesAway(v domain.Vehicle, tel *domain.VehicleTelemetry) bool {
	return v.Charging && tel != nil && tel.IsHome != nil && !*tel.IsHome
}

// emptyBoxPoll: en tom ladeboks spørges kun hvert andet minut, så dens svar gælder lidt længere end de andre.
const emptyBoxPoll = 3 * time.Minute

func answering(tel domain.ChargerTelemetry, now time.Time) bool {
	age := now.Sub(tel.UpdatedAt)
	return tel.Online && (age <= core.FreshDataHold || (tel.State == domain.ChargerDisconnected && age <= emptyBoxPoll))
}

// CableOut er sand, når bilens ladeboks svarer, og husets egen bil med sikkerhed ikke sidder i.
func (e *Engine) CableOut(ctx context.Context, vehicleID string) bool {
	tels := map[string]domain.ChargerTelemetry{}
	for _, cv := range e.State().Chargers {
		tels[cv.Charger.ID] = cv.Telemetry
	}
	now := e.clock().UTC()
	found := false
	for _, ch := range e.linkedChargers() {
		if ch.ActiveVehicleID != vehicleID {
			continue
		}
		tel, ok := tels[ch.ID]
		if !ok || !answering(tel, now) {
			return false
		}
		if ch.Driver == "zaptec" && tel.State == domain.ChargerDisconnected {
			// Kablet kan være sat i siden sidste svar. Et nyt stop må ikke gå tabt, så boksen spørges igen.
			// Lukker telefonen forbindelsen imens, må det ikke tælle som en fejl fra ladeboksen
			cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			z := e.zaptecFor(ch)
			z.AskNow()
			tel = z.Poll(cctx)
			cancel()
			if !tel.Online {
				return false
			}
		}
		if !e.guestOn(ch.ID) && (tel.State != domain.ChargerDisconnected || e.controllerFor(ch.ID).Plugged()) {
			return false
		}
		found = true
	}
	return found
}

type statusInput struct{ core.StatusInput }

func (e *Engine) statusInput(now time.Time, ch domain.Charger, tel domain.ChargerTelemetry, code string, guest, dryRun bool) statusInput {
	return statusInput{core.StatusInput{
		Now: now, Loc: e.loc, DryRun: dryRun, Guest: guest, Enabled: ch.Enabled,
		Code: code, Snap: e.controllerFor(ch.ID).Snapshot(),
		Online: answering(tel, now), State: tel.State,
	}}
}

// addVehicle lægger bilens mål og plan til. energyKwh er ladeboksens måler for denne tilslutning.
func (in *statusInput) addVehicle(v domain.Vehicle, g goal, plan core.PlanResult, planIn core.PlanInput, reached bool, energyKwh float64) {
	in.Mode, in.Target, in.Deadline, in.Trip, in.Reached = v.ChargeMode, g.Target, g.Deadline, g.Trip, reached
	in.Blocks, in.ChargeNow, in.PlannedKwh, in.PlannedCost = plan.Blocks, plan.ChargeNow, plan.PlannedKwh, plan.PlannedCost
	in.CapacityKwh, in.PriceCap = v.CapacityKwh, v.PriceCap
	in.HasPrices, in.UnderCap = core.HasPrices(planIn), core.UnderCap(planIn)
	in.CapEnd = core.CapEnd(planIn)
	if v.Soc == nil {
		return
	}
	soc := *v.Soc
	// Sover bilen, er dens procent gammel. Så er ladeboksens måler tættere på det rigtige.
	if in.Snap.Plugged && in.Snap.SocSeen == soc && energyKwh > in.Snap.SocEnergy {
		if est := min(100, soc+core.KwhToSoc(energyKwh-in.Snap.SocEnergy, v.CapacityKwh)); est > soc+3 {
			soc = est
		}
	}
	in.Soc = &soc
}

// logStatus skriver sætningen i loggen, når den skifter til noget nyt. Korte mellemtilstande springes over.
func (e *Engine) logStatus(ch domain.Charger, st domain.Status) {
	switch st.Code {
	case "offline", "starting", "stopping", "outside_plan":
		return
	}
	if e.lastStatus[ch.ID] == st.Code {
		return
	}
	e.lastStatus[ch.ID] = st.Code
	e.db.AppendEvent("status", "info", ch.ID, ch.Name+": "+st.Text, "", "ok")
}
