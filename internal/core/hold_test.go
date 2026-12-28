package core

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
)

var holdTZ = time.FixedZone("CET", 3600)

func holdAt(day, h, m int) time.Time { return time.Date(2026, 12, day, h, m, 0, 0, holdTZ) }

func flatSlots(price func(time.Time) float64) []domain.PriceSlot {
	var out []domain.PriceSlot
	for s := holdAt(28, 12, 0); s.Before(holdAt(30, 0, 0)); s = s.Add(15 * time.Minute) {
		out = append(out, domain.PriceSlot{Start: s, End: s.Add(15 * time.Minute), Price: price(s)})
	}
	return out
}

func cheapFrom(day, h1, h2 int, low, high float64) func(time.Time) float64 {
	return func(t time.Time) float64 {
		if t.Day() == day && t.Hour() >= h1 && t.Hour() < h2 {
			return low
		}
		return high
	}
}

func holdInput(now time.Time, slots []domain.PriceSlot) HoldInput {
	return HoldInput{Plugged: true, MinKr: 0.5, MinPct: 2, Plan: PlanInput{
		Now: now, Mode: domain.ModeSmart, Soc: 60, TargetSoc: 100, CapacityKwh: 57.5, NominalKw: 11.04, FullAmps: 16,
		Deadline: holdAt(29, 6, 15), PriceSlots: slots, MergeGapMin: 60, MergeMaxKr: 10,
	}}
}

func TestPlanCountsOnlyTheRestOfTheQuarter(t *testing.T) {
	in := holdInput(holdAt(28, 22, 14), flatSlots(func(time.Time) float64 { return 1 })).Plan
	in.Deadline = holdAt(28, 23, 0)
	for _, s := range eligibleSlots(in) {
		if s.Start.Before(in.Now) || s.End.After(in.Deadline) {
			t.Fatalf("kvarter uden for tiden: %v–%v", s.Start, s.End)
		}
	}
	plan := BuildPlan(in)
	if plan.PlannedKwh > 11.04*46/60+0.1 {
		t.Fatalf("planen lover mere strøm, end der er tid til: %.2f kWh", plan.PlannedKwh)
	}
}

func TestPlanNeverMergesAcrossMissingOrTooExpensivePrices(t *testing.T) {
	price := func(s time.Time) float64 {
		if s.Day() == 29 && (s.Hour() == 1 || s.Hour() == 3) {
			return 0.5
		}
		return 5
	}
	in := holdInput(holdAt(28, 22, 0), flatSlots(price)).Plan
	in.Mode, in.PriceCap, in.Soc = domain.ModePriceCap, 1, 60
	for _, b := range BuildPlan(in).Blocks {
		if b.Start.Hour() != b.End.Add(-time.Second).Hour() {
			t.Fatalf("blokken går hen over timer over loftet: %v–%v", b.Start, b.End)
		}
	}
	in.Mode = domain.ModeSmart
	var holes []domain.PriceSlot
	for _, s := range in.PriceSlots {
		if !(s.Start.Day() == 29 && s.Start.Hour() == 2) {
			holes = append(holes, s)
		}
	}
	in.PriceSlots = holes
	for _, b := range BuildPlan(in).Blocks {
		if b.Start.Hour() < 2 && b.End.After(holdAt(29, 2, 0)) && b.Start.Day() == 29 {
			t.Fatalf("blokken går hen over en ukendt pris: %v–%v", b.Start, b.End)
		}
	}
}

func TestHoldPlanKeepsPlanUnlessRealSaving(t *testing.T) {
	slots := flatSlots(cheapFrom(29, 1, 4, 0.50, 2))
	_, mem, why := HoldPlan(nil, holdInput(holdAt(28, 20, 0), slots))
	if mem == nil || why != "new" || mem.Blocks[0].Start.Hour() != 1 && mem.Blocks[0].Start.Day() != 29 {
		t.Fatalf("første plan: %+v %s", mem, why)
	}
	start := mem.Blocks[0].Start
	// 1 øre billigere et andet sted er ikke nok
	near := append([]domain.PriceSlot{}, slots...)
	for i := range near {
		if near[i].Start.Day() == 28 && near[i].Start.Hour() >= 21 {
			near[i].Price = 0.49
		}
	}
	res, mem2, why := HoldPlan(mem, holdInput(holdAt(28, 20, 10), near))
	if why != "" || !mem2.Blocks[0].Start.Equal(start) || res.ChargeNow {
		t.Fatalf("planen flyttede sig for en øre: %s %v", why, mem2.Blocks[0].Start)
	}
	for i := range near {
		if near[i].Price == 0.49 {
			near[i].Price = 0.20
		}
	}
	_, mem3, why := HoldPlan(mem2, holdInput(holdAt(28, 20, 20), near))
	if why != "switched" || mem3.Blocks[0].Start.Day() != 28 {
		t.Fatalf("en rigtig besparelse blev ikke brugt: %s %v", why, mem3.Blocks[0].Start)
	}
}

func TestHoldPlanRunsUntilTargetAcrossRestart(t *testing.T) {
	slots := flatSlots(cheapFrom(29, 1, 4, 0.50, 2))
	_, mem, _ := HoldPlan(nil, holdInput(holdAt(28, 20, 0), slots))
	in := holdInput(mem.Blocks[0].Start, slots)
	res, mem, why := HoldPlan(mem, in)
	if !res.ChargeNow || why != "started" {
		t.Fatalf("startede ikke: %s", why)
	}
	raw, _ := json.Marshal(mem)
	var back PlanMemory
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	mem = &back
	// Bilen lader langsommere end ventet. Den skal have lov at blive færdig, også forbi planens slut og afgangen.
	for now := in.Plan.Now; now.Before(holdAt(29, 7, 0)); now = now.Add(time.Minute) {
		in = holdInput(now, slots)
		in.Plan.Deadline = NextDeadline(now, "06:15")
		in.Plan.Soc = 90
		if res, mem, why = HoldPlan(mem, in); !res.ChargeNow {
			t.Fatalf("stoppede kl. %s (%s)", now.Format("15:04"), why)
		}
	}
	in.Reached = true
	if res, mem, why = HoldPlan(mem, in); res.ChargeNow || why != "done" {
		t.Fatalf("stoppede ikke ved målet")
	}
	// 1–2 % fald må ikke starte en ny ladning
	in.Reached, in.Plan.Soc = false, 98
	if res, _, _ = HoldPlan(mem, in); len(res.Blocks) != 0 {
		t.Fatalf("ny ladning for 2 %%")
	}
}

func TestControllerBlankAnswerForgetsNothing(t *testing.T) {
	now := holdAt(29, 2, 0)
	base := ControlInput{ChargerOnline: true, ChargerState: domain.ChargerReady, Mode: domain.ModeSmart, WantChargeNow: true,
		Soc: 50, TargetSoc: 100, CapacityKwh: 57.5, PlanPowerKw: 10, Deadline: holdAt(29, 6, 15), DesiredAmps: 16}
	c := NewController()
	step := func(after time.Duration, st domain.ChargerState) ControlOutput {
		now = now.Add(after)
		in := base
		in.Now, in.DataAt, in.ChargerState = now, now, st
		return c.Step(in)
	}
	if out := step(0, domain.ChargerReady); out.Action != domain.ActionStart {
		t.Fatalf("ingen start: %+v", out)
	}
	step(2*time.Minute, domain.ChargerCharging)
	for i := 0; i < 6; i++ {
		if out := step(30*time.Second, domain.ChargerUnknown); out.Action != domain.ActionNone {
			t.Fatalf("sendte noget på et tomt svar: %+v", out)
		}
	}
	// Én aflæsning af "ingen bil" er heller ikke nok
	step(30*time.Second, domain.ChargerDisconnected)
	if out := step(30*time.Second, domain.ChargerCharging); out.Action != domain.ActionNone || !c.Plugged() {
		t.Fatalf("glemte tilslutningen: %+v", out)
	}
	step(30*time.Second, domain.ChargerDisconnected)
	step(60*time.Second, domain.ChargerDisconnected)
	if c.Plugged() {
		t.Fatalf("kablet er taget ud, men huskes som siddende i")
	}
}

func TestControllerNeverRegulatesCurrent(t *testing.T) {
	now := holdAt(29, 2, 0)
	c := NewController()
	for i := 0; i < 400; i++ {
		now = now.Add(30 * time.Second)
		st := domain.ChargerCharging
		if i < 4 {
			st = domain.ChargerReady
		}
		out := c.Step(ControlInput{Now: now, DataAt: now, ChargerOnline: true, ChargerState: st, Mode: domain.ModeSmart, WantChargeNow: true,
			Soc: 50, TargetSoc: 100, CapacityKwh: 57.5, PlanPowerKw: 10, Deadline: holdAt(29, 6, 15), DesiredAmps: 16})
		if out.Action == domain.ActionSetCurrent || out.Action == domain.ActionStop {
			t.Fatalf("uventet kommando: %+v", out)
		}
	}
}
