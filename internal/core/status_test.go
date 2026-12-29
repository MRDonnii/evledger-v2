package core

import (
	"testing"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
)

// Én række pr. situation: sådan ser den ud, og sådan lyder sætningen.
func TestStatusSentences(t *testing.T) {
	day := func(d, h, m int) time.Time { return time.Date(2026, 12, d, h, m, 0, 0, time.UTC) }
	now := day(28, 22, 0)
	soc := func(v float64) *float64 { return &v }
	block := []domain.PlanBlock{{Start: day(29, 1, 0), End: day(29, 3, 15)}}
	stop := func(ago time.Duration, sent int) func(*StatusInput) {
		return func(in *StatusInput) {
			in.State = domain.ChargerCharging
			in.Snap.LastCommand, in.Snap.LastCommandAt = domain.ActionStop, now.Add(-ago)
			in.Snap.LastStopAt, in.Snap.StopsSent = now.Add(-ago), sent
		}
	}
	charging := func(in *StatusInput) { in.State = domain.ChargerCharging }
	out := func(in *StatusInput) { in.State, in.Snap.Plugged = domain.ChargerDisconnected, false }
	empty := func(in *StatusInput) { in.Blocks, in.PlannedKwh, in.PlannedCost = nil, 0, 0 }
	mode := func(m domain.ChargeMode) func(*StatusInput) { return func(in *StatusInput) { in.Mode = m } }
	const (
		stopped  = "Du har stoppet ladningen. Den begynder igen, når kablet har været ude, eller når du trykker Smart eller Lad nu."
		stopping = "Stopper – det kan tage et par minutter."
		waiting  = "Venter på billig strøm. Lader kl. 01:00–03:15 og er på 80 % kl. 07:00. Ca. 18 kr."
	)
	rows := []struct {
		name, code, button, text string
		change                   []func(*StatusInput)
	}{
		{"klar til gæst", "guest_ready", "", "Klar til gæst. Ladningen begynder, når gæstens kabel sættes i. Din egen plan venter så længe.",
			[]func(*StatusInput){out, func(in *StatusInput) { in.Guest = true }}},
		{"gæst lader", "guest_charging", "", "Gæst lader. Din egen plan venter, til gæstens kabel er taget ud.",
			[]func(*StatusInput){charging, func(in *StatusInput) { in.Guest = true }}},
		{"gæstens bil sidder i endnu", "guest_hold", "", "Venter på, at gæstens kabel tages ud. Er det din egen bil, så tryk Smart.",
			[]func(*StatusInput){func(in *StatusInput) { in.Snap.GuestHold = true }}},
		{"slået fra", "disabled", "", "EV Ledger styrer ikke laderen, fordi den er slået fra under Ladere.",
			[]func(*StatusInput){func(in *StatusInput) { in.Enabled = false }}},
		{"svarer ikke", "offline", "smart", "Ladeboksen svarer ikke. Jeg fortsætter, så snart den er tilbage.",
			[]func(*StatusInput){func(in *StatusInput) { in.Online = false }}},
		{"uklart svar", "offline", "smart", "Ladeboksen svarer ikke. Jeg fortsætter, så snart den er tilbage.",
			[]func(*StatusInput){func(in *StatusInput) { in.State = domain.ChargerUnknown }}},
		{"lader ude", "away_charging", "smart", "Lader ude.",
			[]func(*StatusInput){out, func(in *StatusInput) { in.Away = true }}},
		{"ikke sat til", "not_plugged", "smart", "Ikke sat til. Sæt kablet i, så lader bilen kl. 01:00–03:15 og er på 80 % kl. 07:00.",
			[]func(*StatusInput){out}},
		{"ikke sat til, ville lade nu", "not_plugged", "smart", "Ikke sat til. Sæt kablet i, så lader bilen med det samme og er på 80 % kl. 07:00.",
			[]func(*StatusInput){out, func(in *StatusInput) { in.ChargeNow = true }}},
		{"ikke sat til, målet er nået", "not_plugged", "smart", "Ikke sat til. Bilen er på 82 %, og målet er 80 %, så den behøver ikke lade.",
			[]func(*StatusInput){out, empty, func(in *StatusInput) { in.Soc, in.Reached = soc(82), true }}},
		{"ikke sat til, Lad nu", "not_plugged", "now", "Ikke sat til. Du har valgt Lad nu til næste gang. Tryk Smart for at følge planen.",
			[]func(*StatusInput){out, mode(domain.ModeNow)}},
		{"ikke sat til, gammelt off", "not_plugged", "stop", "Ikke sat til. Du har valgt Stop til næste gang. Tryk Smart for at følge planen.",
			[]func(*StatusInput){out, empty, mode(domain.ModeOff)}},
		{"ikke sat til, Styr selv", "not_plugged", "manual", "Ikke sat til. Du har valgt Styr selv til næste gang. Tryk Smart for at følge planen.",
			[]func(*StatusInput){out, empty, mode(domain.ModeManual)}},
		{"ikke sat til, for dyrt", "not_plugged", "smart", "Ikke sat til. Strømmen er over 2,00 kr helt frem til kl. 07:00, så bilen lader ikke før da.",
			[]func(*StatusInput){out, empty, mode(domain.ModePriceCap), func(in *StatusInput) { in.UnderCap = false }}},
		{"ikke sat til, ingen priser", "not_plugged", "smart", "Ikke sat til. Sæt kablet i, så lader bilen i tide til kl. 07:00.",
			[]func(*StatusInput){out, empty, func(in *StatusInput) { in.HasPrices, in.UnderCap = false, false }}},
		{"kablet lige taget ud på Stop", "not_plugged", "stop", "Ikke sat til.",
			[]func(*StatusInput){empty, mode(domain.ModePause), func(in *StatusInput) { in.State = domain.ChargerDisconnected }}},
		{"styr selv", "manual", "manual", "Du styrer selv. EV Ledger gør ikke noget, før kablet har været ude, eller du trykker Smart.",
			[]func(*StatusInput){charging, empty, mode(domain.ModeManual)}},
		{"Stop lige trykket", "stopping", "stop", stopping,
			[]func(*StatusInput){stop(10*time.Second, 1), empty, mode(domain.ModePause), func(in *StatusInput) { in.Code = "settling" }}},
		{"Stop holdt tilbage af vagten", "stopping", "stop", stopping, []func(*StatusInput){charging, empty, mode(domain.ModePause)}},
		{"planen stopper en ladning", "stopping", "smart", stopping, []func(*StatusInput){stop(10*time.Second, 1)}},
		{"stoppet med knappen", "stopped", "stop", stopped, []func(*StatusInput){empty, mode(domain.ModePause)}},
		{"stop lige efter en start", "stopping", "stop", stopping, []func(*StatusInput){empty, mode(domain.ModePause), func(in *StatusInput) {
			in.Snap.LastCommand, in.Snap.LastCommandAt = domain.ActionStart, now.Add(-20*time.Second)
		}}},
		{"stoppet med gammelt off", "stopped", "stop", stopped, []func(*StatusInput){empty, mode(domain.ModeOff)}},
		{"stoppet med kommando", "stopped", "stop", stopped,
			[]func(*StatusInput){func(in *StatusInput) { in.Snap.UserStopped, in.Snap.Want, in.ChargeNow = true, true, true }}},
		{"lader stadig efter stop", "stop_failed", "stop", "Bilen lader stadig, selv om den er bedt om at stoppe. Stop den i bilen, eller tag kablet ud.",
			[]func(*StatusInput){stop(6*time.Minute, 2), empty, mode(domain.ModePause)}},
		{"stop afvist af boksen to gange", "stop_failed", "stop", "Bilen lader stadig, selv om den er bedt om at stoppe. Stop den i bilen, eller tag kablet ud.",
			[]func(*StatusInput){charging, empty, mode(domain.ModePause), func(in *StatusInput) { in.Snap.StopErrors = 2 }}},
		{"færdig", "target_reached", "smart", "Færdig. Bilen er på 80 %.",
			[]func(*StatusInput){empty, func(in *StatusInput) { in.Reached, in.Soc = true, soc(80) }}},
		{"starter efter ro", "starting", "smart", "Starter om et par minutter. Ladeboksen skal have lidt ro, før den kan starte igen.",
			[]func(*StatusInput){func(in *StatusInput) { in.Resting, in.Snap.Want = true, true }}},
		{"starter", "starting", "smart", "Starter – venter på bilen.",
			[]func(*StatusInput){func(in *StatusInput) {
				in.Code, in.Snap.Want, in.Snap.LastCommand, in.Snap.LastCommandAt = "settling", true, domain.ActionStart, now
			}}},
		{"Lad nu lader", "charging_now", "now", "Lader nu til 80 %, fordi du trykkede Lad nu. Bagefter gælder Smart igen.",
			[]func(*StatusInput){charging, mode(domain.ModeNow), func(in *StatusInput) { in.Snap.Want = true }}},
		{"startet med kommando", "user_started", "smart", "Lader nu til 80 %, fordi du selv startede.",
			[]func(*StatusInput){charging, func(in *StatusInput) { in.Snap.UserStarted = true }}},
		{"startet med kommando efter et stop", "user_started", "smart", "Lader nu til 80 %, fordi du selv startede.",
			[]func(*StatusInput){stop(time.Hour, 1), func(in *StatusInput) { in.Snap.UserStarted = true }}},
		{"lader efter planen", "scheduled_charging", "smart", "Lader nu, fordi strømmen er billig. Færdig ca. kl. 03:15 på 80 %.",
			[]func(*StatusInput){charging, func(in *StatusInput) { in.Snap.Want, in.ChargeNow = true, true }}},
		{"lader, til prisen bliver for høj", "scheduled_charging", "smart", "Lader nu, fordi strømmen er billig. Det varer til kl. 02:00, hvor prisen går over 2,00 kr.",
			[]func(*StatusInput){charging, func(in *StatusInput) { in.Snap.Want, in.CapEnd = true, day(29, 2, 0) }}},
		{"lader for at nå det", "deadline_guard", "smart", "Lader nu for at være klar kl. 07:00.",
			[]func(*StatusInput){charging, empty, func(in *StatusInput) { in.Snap.GuardUntil = now.Add(time.Hour) }}},
		{"bilen vil ikke starte", "start_failed", "smart", "Bilen vil ikke lade, selv om den er bedt om det. Tjek kablet, og tryk Lad nu.",
			[]func(*StatusInput){func(in *StatusInput) { in.Code, in.Snap.Want = "start_failed", true }}},
		{"boksen afviste starten", "start_error", "smart", "Ladeboksen tog ikke imod starten. Jeg prøver igen om lidt.",
			[]func(*StatusInput){func(in *StatusInput) { in.Code, in.Snap.Want, in.Snap.StartErrors = "start_error", true, 1 }}},
		{"begyndt for tidligt", "outside_plan", "smart", "Bilen er begyndt for tidligt. Jeg stopper den om lidt og lader kl. 01:00–03:15.",
			[]func(*StatusInput){charging}},
		{"venter", "waiting_cheap", "smart", waiting, nil},
		{"venter på to tidsrum", "waiting_cheap", "smart", "Venter på billig strøm. Lader kl. 01:00–03:15 og 04:00–05:00 og er på 80 % kl. 07:00. Ca. 18 kr.",
			[]func(*StatusInput){func(in *StatusInput) {
				in.Blocks = append(in.Blocks[:1:1], domain.PlanBlock{Start: day(29, 4, 0), End: day(29, 5, 0)})
			}}},
		{"prisgrænsen giver kun lidt", "waiting_cheap", "smart", "Venter på billig strøm. Lader kl. 01:00–03:15 og er på ca. 46 % kl. 07:00. Ca. 7 kr.",
			[]func(*StatusInput){mode(domain.ModePriceCap), func(in *StatusInput) { in.PlannedKwh, in.PlannedCost = 10, 7 }}},
		{"når det ikke", "waiting_cheap", "smart", "Venter på billig strøm. Lader kl. 01:00–03:15, men når ikke 80 % til kl. 02:30. Ca. 18 kr.",
			[]func(*StatusInput){func(in *StatusInput) { in.Deadline = day(29, 2, 30) }}},
		{"ikke sat til og når det ikke", "not_plugged", "smart", "Ikke sat til. Sæt kablet i, så lader bilen med det samme, men når ikke 80 % til kl. 02:30.",
			[]func(*StatusInput){out, func(in *StatusInput) { in.ChargeNow, in.Deadline = true, day(29, 2, 30) }}},
		{"lader for afgangen, men når det ikke", "deadline_guard", "smart", "Lader nu, men når ikke 80 % til kl. 02:30. Færdig ca. kl. 03:15 på 80 %.",
			[]func(*StatusInput){charging, func(in *StatusInput) { in.Deadline, in.Snap.GuardUntil = day(29, 2, 30), day(29, 2, 30) }}},
		{"venter på en tur", "waiting_trip", "smart", "Venter på billig strøm til din tur. Lader kl. 01:00–03:15 og er på 100 % tirsdag kl. 09:00. Ca. 31 kr.",
			[]func(*StatusInput){func(in *StatusInput) {
				in.Trip, in.Target, in.Deadline, in.PlannedKwh, in.PlannedCost = true, 100, day(29, 9, 0), 45, 31
			}}},
		{"for dyrt", "price_too_high", "smart", "Lader ikke: strømmen er over 2,00 kr helt frem til kl. 07:00. Hæv prisen i Ladeplan, eller tryk Lad nu.",
			[]func(*StatusInput){empty, mode(domain.ModePriceCap), func(in *StatusInput) { in.UnderCap = false }}},
		{"ingen priser", "no_prices", "smart", "Mangler elpriser. Bilen lader alligevel i tide til kl. 07:00.",
			[]func(*StatusInput){empty, func(in *StatusInput) { in.HasPrices, in.UnderCap = false, false }}},
		{"ingen bil valgt", "no_vehicle", "", "Vælg under Ladere, hvilken bil der bruger ladeboksen. Indtil da styres den ikke.",
			[]func(*StatusInput){func(in *StatusInput) { in.NoVehicle = true }}},
		{"bilen har ingen ladeboks", "idle", "", "Bilen er ikke valgt på nogen ladeboks. Vælg den under Ladere, hvis den skal lade hjemme.",
			[]func(*StatusInput){func(in *StatusInput) { in.NoCharger = true }}},
		{"prøvekørsel", "waiting_cheap", "smart", "Prøvekørsel – intet bliver sendt. " + waiting,
			[]func(*StatusInput){func(in *StatusInput) { in.DryRun = true }}},
		{"prøvekørsel, ville starte", "starting", "smart", "Prøvekørsel – intet bliver sendt. Nu skulle bilen begynde at lade.",
			[]func(*StatusInput){func(in *StatusInput) { in.DryRun, in.Snap.Want, in.Code = true, true, "start_failed" }}},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			in := StatusInput{
				Now: now, Loc: time.UTC, Enabled: true, Online: true, State: domain.ChargerReady, Mode: domain.ModeSmart,
				Snap: ControlState{Plugged: true}, Soc: soc(30), Target: 80, CapacityKwh: 57.5, Deadline: day(29, 7, 0),
				Blocks: block, PlannedKwh: 31.3, PlannedCost: 18.2, PriceCap: 2, HasPrices: true, UnderCap: true,
			}
			for _, c := range r.change {
				c(&in)
			}
			if got := BuildStatus(in); got.Code != r.code || got.Button != r.button || got.Text != r.text {
				t.Fatalf("fik    %+v\nventet {%s %s %s}", got, r.code, r.text, r.button)
			}
		})
	}
}

// Melder bilen selv, at den lader, må aktiviteten ikke sige, at den ikke er sat til.
func TestApplyStatusKeepsChargingLabel(t *testing.T) {
	a := domain.ActivityView{Code: "charging", Label: "Lader nu · 2.3 kW"}
	for _, code := range []string{"idle", "no_vehicle", "not_plugged"} {
		if got := ApplyStatus(a, domain.Status{Code: code, Text: "x"}); got.Label != a.Label {
			t.Fatalf("%s: %q", code, got.Label)
		}
	}
	if got := ApplyStatus(a, domain.Status{Code: "stopping", Text: "Stopper"}); got.Label != "Stopper" {
		t.Fatalf("%q", got.Label)
	}
}
