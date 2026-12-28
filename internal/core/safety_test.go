package core

import (
	"testing"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
)

func TestGovernorPreventsRapidTogglingAndBackoff(t *testing.T) {
	now := time.Date(2026, 12, 27, 1, 0, 0, 0, time.UTC)
	gov := NewGovernor(func() time.Time { return now })

	if d := gov.Allow("ch1", domain.ActionStart, false); !d.Allowed {
		t.Fatalf("first start should be allowed: %+v", d)
	}
	gov.Record("ch1", domain.ActionStart, true)

	// Umiddelbart stop inden for 5 min skal blokeres af anti-toggle
	now = now.Add(2 * time.Minute)
	if d := gov.Allow("ch1", domain.ActionStop, false); d.Allowed {
		t.Fatalf("opposite toggle within 5m should be blocked")
	}
	// Men prioriteret bruger-/nødstop skal altid igennem
	if d := gov.Allow("ch1", domain.ActionStop, true); !d.Allowed {
		t.Fatalf("priority stop must be allowed: %+v", d)
	}
	gov.Record("ch1", domain.ActionStop, false) // fejl -> backoff

	now = now.Add(30 * time.Second)
	if d := gov.Allow("ch1", domain.ActionStart, false); d.Allowed {
		t.Fatalf("non-priority should be blocked during failure backoff")
	}

	// Genstart: maks 1 pr. 30 min
	now = now.Add(10 * time.Minute)
	if d := gov.Allow("ch1", domain.ActionRestart, true); !d.Allowed {
		t.Fatalf("first restart should be allowed")
	}
	gov.Record("ch1", domain.ActionRestart, true)
	now = now.Add(10 * time.Minute)
	if d := gov.Allow("ch1", domain.ActionRestart, true); d.Allowed {
		t.Fatalf("second restart within 30m must be blocked")
	}
}

func TestPreheatDoesNotPoisonChargeRateAndSelfHeals(t *testing.T) {
	nom := NominalPowerKw(16, 3) // 11.04 kW
	// Forvarmning i frost (2.1 kW ved 60% SoC) må aldrig indlæres
	if rb, ok := LearnRate(nil, 60, 2.1, nom, true, true); ok || rb != nil {
		t.Fatalf("climate preheat must never be learned")
	}
	if rb, ok := LearnRate(nil, 60, 2.1, nom, false, true); ok || rb != nil {
		t.Fatalf("sub-floor 2.1 kW at 60%% must be rejected")
	}
	// Allerede forgiftet DB-bånd skal ignoreres af BandPowers
	poisoned := map[int]domain.RateBand{1: {Band: 1, Kw: 2.3, Samples: 150}}
	kw, used := PlanPowerKw(40, 80, nom, poisoned)
	if kw < 9.5 || used {
		t.Fatalf("poisoned band should be ignored, got kw=%.2f used=%v", kw, used)
	}
	// Næste rigtige måling på 10.8 kW skal straks nulstille det forgiftede bånd
	p := poisoned[1]
	healed, ok := LearnRate(&p, 65, 10.8, nom, false, true)
	if !ok || healed.Samples != 1 || healed.Kw < 10.5 {
		t.Fatalf("expected immediate self-heal, got %+v", healed)
	}
}

func TestNightPlanMergesWindowsAndAvoidsPeak(t *testing.T) {
	tz := time.FixedZone("CET", 3600)
	now := time.Date(2026, 12, 26, 19, 30, 0, 0, tz)
	deadline := NextDeadline(now, "06:15")

	// Dyrt om aftenen (2.50 kr), billigt 03:00-05:30 (0.26 kr), let dyrere 00:00-03:00 (0.29 kr)
	var slots []domain.PriceSlot
	base := time.Date(2026, 12, 26, 19, 0, 0, 0, tz)
	for i := 0; i < 60; i++ {
		s := base.Add(time.Duration(i) * 15 * time.Minute)
		e := s.Add(15 * time.Minute)
		p := 2.50
		h := s.Hour()
		if h >= 3 && (h < 5 || (h == 5 && s.Minute() < 30)) {
			p = 0.265
		} else if h >= 0 && h < 6 {
			p = 0.290
		}
		// Indsæt ét enkelt "00:30 outlier"-kvarter på 0.285
		if h == 0 && s.Minute() == 30 {
			p = 0.285
		}
		slots = append(slots, domain.PriceSlot{Start: s, End: e, Price: p})
	}

	plan := BuildPlan(PlanInput{
		Now: now, Mode: domain.ModeSmart, Soc: 60, TargetSoc: 100, CapacityKwh: 57.5,
		NominalKw: 11.04, FullAmps: 16, Deadline: deadline, PriceSlots: slots,
	})
	if plan.ChargeNow {
		t.Fatalf("must NOT start charging at 19:30 during 2.50 kr peak")
	}
	if len(plan.Blocks) != 1 {
		t.Fatalf("expected 1 merged night block, got %d: %+v", len(plan.Blocks), plan.Blocks)
	}
	if plan.Blocks[0].Start.Hour() != 3 {
		t.Fatalf("expected charging to start at 03:00, got %s", plan.Blocks[0].Start.Format("15:04"))
	}

	// Verificér at sammenhængende 3t "Billigst"-vindue også rammer 02:45-03:00 (IKKE 00:30!)
	var nextDay []domain.PriceSlot
	for _, s := range slots {
		if s.Start.Day() == 27 {
			nextDay = append(nextDay, s)
		}
	}
	st, _, _, ok := CheapestContiguousWindow(nextDay, 3*time.Hour)
	if !ok || st.Hour() < 2 || (st.Hour() == 2 && st.Minute() < 30) {
		t.Fatalf("contiguous cheapest window anchored too early: %s", st.Format("15:04"))
	}
}

func TestControllerNightRehearsalEdgeOnlyAndDeadlineGuard(t *testing.T) {
	now := time.Date(2026, 12, 26, 22, 0, 0, 0, time.UTC)
	deadline := time.Date(2026, 12, 27, 5, 15, 0, 0, time.UTC)
	ctrl := NewController()

	// 1. Offline må aldrig sende kommando
	out := ctrl.Step(ControlInput{Now: now, ChargerOnline: false, ChargerState: domain.ChargerReady, Mode: domain.ModeSmart, WantChargeNow: true})
	if out.Action != domain.ActionNone {
		t.Fatalf("offline must yield ActionNone, got %s", out.Action)
	}

	// 2. Ind i planlagt vindue kl. 01:00 -> præcis ÉN start
	now = time.Date(2026, 12, 27, 1, 0, 0, 0, time.UTC)
	out = ctrl.Step(ControlInput{
		Now: now, ChargerOnline: true, ChargerState: domain.ChargerReady,
		Mode: domain.ModeSmart, WantChargeNow: true, Soc: 50, TargetSoc: 80, CapacityKwh: 60, PlanPowerKw: 10.5, Deadline: deadline, DesiredAmps: 16,
	})
	if out.Action != domain.ActionStart {
		t.Fatalf("expected ActionStart at window edge, got %s", out.Action)
	}

	// 3. 3 min senere: laderen startede ikke (stadig Ready) -> MÅ IKKE hamre med ny start!
	now = now.Add(3 * time.Minute)
	out = ctrl.Step(ControlInput{
		Now: now, ChargerOnline: true, ChargerState: domain.ChargerReady,
		Mode: domain.ModeSmart, WantChargeNow: true, Soc: 50, TargetSoc: 80, CapacityKwh: 60, PlanPowerKw: 10.5, Deadline: deadline, DesiredAmps: 16,
	})
	if out.Action != domain.ActionNone {
		t.Fatalf("must NOT retry start reactively when still ready, got %s", out.Action)
	}

	// 4. Kl. 02:45 (deadline 05:15, brug for ~2t + 30m margin): deadline-guard skyder ÉN gang
	now = time.Date(2026, 12, 27, 2, 45, 0, 0, time.UTC)
	out = ctrl.Step(ControlInput{
		Now: now, ChargerOnline: true, ChargerState: domain.ChargerReady,
		Mode: domain.ModeSmart, WantChargeNow: false, Soc: 50, TargetSoc: 80, CapacityKwh: 60, PlanPowerKw: 10.5, Deadline: deadline, DesiredAmps: 16,
	})
	if out.Action != domain.ActionStart || out.StatusCode != "deadline_guard" {
		t.Fatalf("expected deadline_guard start, got %+v", out)
	}

	// 5. 20 min senere stadig Ready -> deadline-guard må IKKE skyde en gang til!
	now = now.Add(20 * time.Minute)
	out = ctrl.Step(ControlInput{
		Now: now, ChargerOnline: true, ChargerState: domain.ChargerReady,
		Mode: domain.ModeSmart, WantChargeNow: false, Soc: 50, TargetSoc: 80, CapacityKwh: 60, PlanPowerKw: 10.5, Deadline: deadline, DesiredAmps: 16,
	})
	if out.Action != domain.ActionNone {
		t.Fatalf("deadline_guard must only fire once per plug-in, got %+v", out)
	}
}

func TestFuseProtectionAndSolarCloudBuffer(t *testing.T) {
	// Hovedsikring 25A, hus bruger 18A på L2 (ekskl. lader), margin 2A -> kun 5A tilbage (< 6A min) -> stop/pause (0A)
	amps, throttled := FuseBudget(25, 2, [3]float64{20, 34, 18}, 16, 6, 16)
	if !throttled || amps != 0 {
		t.Fatalf("expected fuse pause (0A), got %dA throttled=%v", amps, throttled)
	}
	// Hus bruger 10A på L2 -> 13A tilbage -> drosles til 13A
	amps, throttled = FuseBudget(25, 2, [3]float64{20, 26, 18}, 16, 6, 16)
	if !throttled || amps != 13 {
		t.Fatalf("expected 13A throttle, got %dA", amps)
	}

	// Solcelle sky-buffer: hold ladning ved forbigående sky i 120s, stop efter 185s
	st := NewSolarTracker(3)
	t0 := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	a, ph, want := st.Evaluate(t0, 6000, 6, 16, true)
	if !want || ph != 3 || a < 8 {
		t.Fatalf("expected 3P solar charging, got %dA %dP want=%v", a, ph, want)
	}
	_, _, wantCloud := st.Evaluate(t0.Add(120*time.Second), 500, 6, 16, false)
	if !wantCloud {
		t.Fatalf("expected cloud buffer to hold charging during brief cloud")
	}
	_, _, wantAfter := st.Evaluate(t0.Add(305*time.Second), 500, 6, 16, false)
	if wantAfter {
		t.Fatalf("expected solar charging to pause after cloud buffer expires")
	}
}

func TestDeriveActivityAwayIgnoresHomeCharger(t *testing.T) {
	soc := 95.0
	isHome := false
	v := domain.Vehicle{ID: "v1", Plugged: false, Charging: false, Soc: &soc, TargetSoc: 100}
	tel := &domain.VehicleTelemetry{Awake: true, IsHome: &isHome, LocationName: "Hovedgaden 12"}
	ch := &domain.ChargerTelemetry{State: domain.ChargerReady}
	blocks := []domain.PlanBlock{{Start: time.Now().Add(time.Hour), End: time.Now().Add(2 * time.Hour)}}

	got := DeriveActivity(v, tel, ch, blocks, time.UTC)
	if got.Code != "parked_away" {
		t.Fatalf("expected parked_away when away from home, got %+v", got)
	}
	if got.Label != "Parkeret · Hovedgaden 12" {
		t.Fatalf("expected location in label, got %q", got.Label)
	}
}
