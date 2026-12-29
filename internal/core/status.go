package core

import (
	"fmt"
	"strings"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
)

// DryRunPrefix står forrest i statussætningen, så længe prøvekørsel er slået til.
const DryRunPrefix = "Prøvekørsel – intet bliver sendt. "

// StatusInput er det, statussætningen bygger på. Alt er aflæst, efter styringen har taget sin beslutning.
type StatusInput struct {
	Now    time.Time
	Loc    *time.Location
	DryRun bool

	Guest     bool // En gæst er slået til på ladeboksen
	Enabled   bool
	NoVehicle bool // Ingen bil er valgt på ladeboksen
	NoCharger bool // Bilen hører ikke til nogen ladeboks
	Away      bool // Bilen lader et andet sted end hjemme

	Resting bool // En start venter, til ladeboksen har haft ro efter det sidste stop

	Code   string       // Styringens eget svar (ControlOutput.StatusCode)
	Snap   ControlState // Styringens hukommelse, se Controller.Snapshot
	Online bool         // Ladeboksen har svaret for nylig
	State  domain.ChargerState
	Mode   domain.ChargeMode

	Soc         *float64
	Target      float64 // Det mål, der gælder lige nu
	Reached     bool
	Deadline    time.Time
	Trip        bool // En engangstur bestemmer mål og tid
	Blocks      []domain.PlanBlock
	ChargeNow   bool
	PlannedKwh  float64
	PlannedCost float64
	CapacityKwh float64
	PriceCap    float64
	HasPrices   bool
	CapEnd      time.Time
	UnderCap    bool // Der er timer under prisgrænsen inden afgang
}

// BuildStatus er det eneste sted, hvor en ladning bliver til ord. Den første beskrivelse, der passer, gælder.
func BuildStatus(in StatusInput) domain.Status {
	code, text := in.describe()
	if in.DryRun {
		text = DryRunPrefix + text
	}
	return domain.Status{Code: code, Text: text, Button: in.button(code)}
}

func (in StatusInput) button(code string) string {
	switch {
	case in.Guest, in.Snap.GuestHold, in.NoVehicle, in.NoCharger, !in.Enabled:
		return ""
	case in.Mode == domain.ModeManual:
		return "manual"
	case in.stopMode(), in.Snap.UserStopped:
		return "stop"
	case in.Mode == domain.ModeNow:
		return "now"
	}
	return "smart"
}

func (in StatusInput) stopMode() bool {
	return in.Mode == domain.ModePause || in.Mode == domain.ModeOff
}

func (in StatusInput) describe() (code, text string) {
	s := in.Snap
	charging := in.Online && in.State == domain.ChargerCharging
	// "settling" dækker over alle andre svar i 90 sekunder efter en kommando. Så er det selve kommandoen, der fortæller mest.
	justSent := func(a domain.Action) bool {
		return s.LastCommand == a && !s.LastCommandAt.IsZero() && in.Now.Sub(s.LastCommandAt) < SettleWindow
	}
	unclear := !in.Online || in.State == domain.ChargerUnknown || in.State == domain.ChargerOffline || in.State == ""
	unplugged := in.State == domain.ChargerDisconnected

	switch {
	case in.NoCharger:
		if in.Away {
			return "away_charging", "Lader ude."
		}
		return "idle", "Bilen er ikke valgt på nogen ladeboks. Vælg den under Ladere, hvis den skal lade hjemme."
	case in.Guest && !unclear:
		return in.guest(charging, unplugged, justSent(domain.ActionStart))
	case s.GuestHold && charging && s.StopErrors >= 2:
		return "stop_failed", "Gæstens bil lader stadig, selv om den er bedt om at stoppe. Tag kablet ud."
	case s.GuestHold:
		return "guest_hold", "Venter på, at gæstens kabel tages ud. Er det din egen bil, så tryk Smart."
	case !in.Enabled:
		return "disabled", "EV Ledger styrer ikke laderen, fordi den er slået fra under Ladere."
	case unclear:
		return "offline", "Ladeboksen svarer ikke. Jeg fortsætter, så snart den er tilbage."
	case in.Away:
		return "away_charging", "Lader ude."
	case in.NoVehicle:
		return "no_vehicle", "Vælg under Ladere, hvilken bil der bruger ladeboksen. Indtil da styres den ikke."
	case unplugged:
		return "not_plugged", in.unplugged()
	case in.Mode == domain.ModeManual:
		return "manual", "Du styrer selv. EV Ledger gør ikke noget, før kablet har været ude, eller du trykker Smart."
	}

	userStop := s.UserStopped || (in.stopMode() && !s.UserStarted)
	if charging {
		// Et gammelt stop tæller ikke, hvis ladningen bagefter er startet af dig eller for at nå afgangen
		stopSent := s.UserStopped || (s.StopsSent > 0 && !s.UserStarted && !in.Now.Before(s.GuardUntil))
		late := s.StopErrors >= 2 || (stopSent && in.Now.Sub(s.LastStopAt) >= AlertAfter)
		switch {
		case (userStop || stopSent) && late && !in.DryRun:
			return "stop_failed", "Bilen lader stadig, selv om den er bedt om at stoppe. Stop den i bilen, eller tag kablet ud."
		case userStop || stopSent || justSent(domain.ActionStop):
			return "stopping", "Stopper – det kan tage et par minutter."
		}
	} else if userStop {
		if justSent(domain.ActionStart) { // En start er lige sendt, så bilen kan nå at gå i gang, før den bliver stoppet
			return "stopping", "Stopper – det kan tage et par minutter."
		}
		return "stopped", "Du har stoppet ladningen. Den begynder igen, når kablet har været ude, eller når du trykker Smart eller Lad nu."
	}

	if in.Reached || in.Code == "target_reached" {
		if in.Soc == nil {
			return "target_reached", "Færdig. Bilen er ladet op."
		}
		return "target_reached", fmt.Sprintf("Færdig. Bilen er på %.0f %%.", *in.Soc)
	}

	if charging {
		switch {
		case in.Mode == domain.ModeNow:
			return "charging_now", fmt.Sprintf("Lader nu til %.0f %%, fordi du trykkede Lad nu. Bagefter gælder Smart igen.", in.Target)
		case s.UserStarted:
			return "user_started", fmt.Sprintf("Lader nu til %.0f %%, fordi du selv startede.", in.Target)
		case s.Want:
			return "scheduled_charging", "Lader nu, fordi strømmen er billig." + in.finish()
		case in.Now.Before(s.GuardUntil):
			if in.tooLate() {
				return "deadline_guard", "Lader nu" + in.goal() + "." + in.finish()
			}
			return "deadline_guard", "Lader nu for at være klar " + in.ready() + "."
		case len(in.Blocks) > 0:
			return "outside_plan", "Bilen er begyndt for tidligt. Jeg stopper den om lidt og lader kl. " + in.periods() + "."
		}
		return "outside_plan", "Bilen er begyndt for tidligt. Jeg stopper den om lidt."
	}

	switch {
	case in.DryRun && s.Want: // Der er ikke sendt noget, så bilen kan ikke have svigtet
		return "starting", "Nu skulle bilen begynde at lade."
	case s.Want && s.ChargedInPeriod && !justSent(domain.ActionStart) && in.Now.Sub(s.LastChargingAt) < 3*time.Minute:
		return "starting", "Ladningen er lige holdt op. Jeg ser, om bilen er færdig."
	case in.Code == "start_failed":
		return "start_failed", "Bilen vil ikke lade, selv om den er bedt om det. Tjek kablet, og tryk Lad nu."
	case s.Want && s.StartErrors > 0:
		return "start_error", "Ladeboksen tog ikke imod starten. Jeg prøver igen om lidt."
	case in.Resting:
		return "starting", "Starter om et par minutter. Ladeboksen skal have lidt ro, før den kan starte igen."
	case s.Want, justSent(domain.ActionStart):
		return "starting", "Starter – venter på bilen."
	case len(in.Blocks) > 0:
		text := fmt.Sprintf("Lader kl. %s%s.", in.periods(), in.goal())
		if in.PlannedCost >= 0.5 {
			text += fmt.Sprintf(" Ca. %.0f kr.", in.PlannedCost)
		}
		if in.Trip {
			return "waiting_trip", "Venter på billig strøm til din tur. " + text
		}
		return "waiting_cheap", "Venter på billig strøm. " + text
	case in.tooDear():
		return "price_too_high", fmt.Sprintf("Lader ikke: strømmen er over %s kr helt frem til %s. Hæv prisen i Ladeplan, eller tryk Lad nu.", kr(in.PriceCap), in.ready())
	case !in.HasPrices:
		return "no_prices", "Mangler elpriser. Bilen lader alligevel i tide til " + in.ready() + "."
	}
	return "idle", "Venter. Der er ikke planlagt mere ladning før " + in.ready() + "."
}

func (in StatusInput) guest(charging, unplugged, starting bool) (code, text string) {
	const wait = "Din egen plan venter, til gæstens kabel er taget ud."
	switch {
	case unplugged:
		return "guest_ready", "Klar til gæst. Ladningen begynder, når gæstens kabel sættes i. Din egen plan venter så længe."
	case charging:
		return "guest_charging", "Gæst lader. " + wait
	case in.Snap.ChargedInPlug && (in.Code == "start_failed" || in.Code == "start_pending"): // Har ladet og er holdt op: som regel fuld
		return "guest_ready", "Gæstens bil lader ikke mere – den er nok fyldt op. " + wait
	case in.Code == "start_failed" && !in.DryRun:
		return "start_failed", "Gæstens bil vil ikke lade, selv om den er bedt om det. Tjek kablet. " + wait
	case in.Snap.StartErrors > 0:
		return "start_error", "Ladeboksen tog ikke imod starten. Jeg prøver igen om lidt."
	case starting, in.Code == "scheduled_charging", in.Code == "start_retry", in.Code == "start_pending":
		return "starting", "Starter – venter på gæstens bil."
	}
	return "guest_ready", "Gæstens bil er sat til, men lader ikke. " + wait
}

func (in StatusInput) unplugged() string {
	const plugIn = "Ikke sat til. Sæt kablet i, så "
	picked := map[domain.ChargeMode]string{
		domain.ModeNow: "Lad nu", domain.ModePause: "Stop", domain.ModeOff: "Stop", domain.ModeManual: "Styr selv",
	}[in.Mode]
	switch {
	case in.Reached && in.Soc != nil:
		return fmt.Sprintf("Ikke sat til. Bilen er på %.0f %%, og målet er %.0f %%, så den behøver ikke lade.", *in.Soc, in.Target)
	case picked != "" && in.Snap.Plugged: // Kablet er lige taget ud. Om et øjeblik gælder det normale igen.
		return "Ikke sat til."
	case picked != "":
		return "Ikke sat til. Du har valgt " + picked + " til næste gang. Tryk Smart for at følge planen."
	case in.ChargeNow:
		return plugIn + "lader bilen med det samme" + in.goal() + "."
	case len(in.Blocks) > 0:
		return fmt.Sprintf(plugIn+"lader bilen kl. %s%s.", in.periods(), in.goal())
	case in.tooDear():
		return fmt.Sprintf("Ikke sat til. Strømmen er over %s kr helt frem til %s, så bilen lader ikke før da.", kr(in.PriceCap), in.ready())
	}
	return plugIn + "lader bilen i tide til " + in.ready() + "."
}

func (in StatusInput) tooDear() bool {
	return in.Mode == domain.ModePriceCap && in.HasPrices && !in.UnderCap
}

// finish: hvornår den ladning, der er i gang, er færdig.
func (in StatusInput) finish() string {
	if len(in.Blocks) == 0 {
		return ""
	}
	if end := in.Blocks[len(in.Blocks)-1].End; !in.CapEnd.IsZero() && in.CapEnd.Before(end) && len(in.Blocks) == 1 {
		return fmt.Sprintf(" Det varer til kl. %s, hvor prisen går over %s kr.", in.clock(in.CapEnd), kr(in.PriceCap))
	}
	return fmt.Sprintf(" Færdig ca. kl. %s på %s.", in.clock(in.Blocks[len(in.Blocks)-1].End), in.reach())
}

// tooLate: planen slutter først efter klar-tiden, så bilen når det ikke, selv om den lader med det samme.
func (in StatusInput) tooLate() bool {
	n := len(in.Blocks)
	return n > 0 && !in.Deadline.IsZero() && in.Blocks[n-1].End.After(in.Deadline.Add(5*time.Minute))
}

// goal er slutningen på sætningen om planen: hvad bilen når, og hvornår.
func (in StatusInput) goal() string {
	if in.tooLate() {
		return fmt.Sprintf(", men når ikke %.0f %% til %s", in.Target, in.ready())
	}
	return " og er på " + in.reach() + " " + in.ready()
}

// periods er de planlagte tidsrum, fx "01:00–02:15 og 04:00–05:00".
func (in StatusInput) periods() string {
	parts := make([]string, 0, len(in.Blocks))
	for _, b := range in.Blocks {
		parts = append(parts, in.clock(b.Start)+"–"+in.clock(b.End))
	}
	if n := len(parts); n > 1 {
		return strings.Join(parts[:n-1], ", ") + " og " + parts[n-1]
	}
	return strings.Join(parts, "")
}

// reach er den procent, planen når. Dækker den ikke hele behovet (prisgrænsen), siges det, som det er.
func (in StatusInput) reach() string {
	if in.Soc != nil && in.PlannedKwh > 0 {
		if got := *in.Soc + KwhToSoc(in.PlannedKwh, in.CapacityKwh); got < in.Target-3 {
			return fmt.Sprintf("ca. %.0f %%", got)
		}
	}
	return fmt.Sprintf("%.0f %%", in.Target)
}

var weekdays = [...]string{"søndag", "mandag", "tirsdag", "onsdag", "torsdag", "fredag", "lørdag"}

func (in StatusInput) ready() string {
	if in.Trip {
		return weekdays[in.Deadline.In(in.loc()).Weekday()] + " kl. " + in.clock(in.Deadline)
	}
	return "kl. " + in.clock(in.Deadline)
}

func (in StatusInput) loc() *time.Location {
	if in.Loc == nil {
		return time.Local
	}
	return in.Loc
}

func (in StatusInput) clock(t time.Time) string {
	return t.In(in.loc()).Format("15:04")
}

func kr(v float64) string {
	return strings.Replace(fmt.Sprintf("%.2f", v), ".", ",", 1)
}

// ApplyStatus giver bilens aktivitet samme ord som statussætningen. Koderne er dem, iPhone-appen kender i forvejen,
// og kørsel og parkering beholder deres egne ord.
func ApplyStatus(a domain.ActivityView, st domain.Status) domain.ActivityView {
	switch a.Code {
	case "charging":
		switch st.Code {
		case "idle", "no_vehicle", "not_plugged": // Bilen melder selv, at den lader. Så må teksten ikke sige noget andet
		default:
			a.Label = st.Text // Den korte tekst viser fortsat antal kW
		}
		return a
	case "waiting_cheap", "finished", "plugged_idle":
	default:
		return a
	}
	a.Label = st.Text
	a.Code, a.Tone, a.ShortLabel = "plugged_idle", "cyan", "Tilsluttet"
	if s, ok := shortStatus[st.Code]; ok {
		a.ShortLabel = s
	}
	switch st.Code {
	case "target_reached":
		a.Code, a.Tone = "finished", "emerald"
	case "waiting_cheap", "waiting_trip":
		a.Code, a.Tone = "waiting_cheap", "amber"
	case "stop_failed", "start_failed", "start_error", "offline", "price_too_high", "no_prices":
		a.Tone = "amber"
	}
	return a
}

var shortStatus = map[string]string{
	"target_reached": "Færdig", "waiting_cheap": "Venter", "waiting_trip": "Venter", "starting": "Starter",
	"stopping": "Stopper", "stopped": "Stoppet", "manual": "Styr selv", "guest_hold": "Venter på gæst",
	"guest_ready": "Gæst", "guest_charging": "Gæst", "offline": "Svarer ikke", "disabled": "Slået fra",
	"start_failed": "Lader ikke", "start_error": "Lader ikke", "stop_failed": "Lader stadig",
	"price_too_high": "For dyrt", "no_prices": "Mangler priser", "no_vehicle": "Vælg bil",
}
