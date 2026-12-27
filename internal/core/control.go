package core

import (
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
)

const (
	FreshDataHold   = 60 * time.Second
	SettleWindow    = 90 * time.Second
	DeadlineMargin  = 30 * time.Minute
	DeadlineIdleMin = 15 * time.Minute
)

// ControlInput er øjebliksbilledet til den deterministiske lade-tilstandsmaskine.
type ControlInput struct {
	Now           time.Time
	ChargerOnline bool
	DataAge       time.Duration
	ChargerState  domain.ChargerState
	Mode          domain.ChargeMode
	WantChargeNow bool
	TargetReached bool
	Soc           float64
	TargetSoc     float64
	CapacityKwh   float64
	PlanPowerKw   float64
	Deadline      time.Time
	DesiredAmps   int
	CurrentAmps   int
}

// ControlOutput er den præcise styrebeslutning + dansk forklaring.
type ControlOutput struct {
	Action      domain.Action
	TargetAmps  int
	Priority    bool
	StatusCode  string
	Explanation string
}

// Controller styrer én ladeboks deterministisk efter v1's gennemtestede ladesikkerhedsregler.
// Aldrig reaktiv genstart når effekten er 0 — kun ved planens vindueskanter + én deadline-guard pr. tilslutning.
type Controller struct {
	plugged           bool
	prevWantCharge    bool
	lastCommand       domain.Action
	lastCommandAt     time.Time
	lastStartAttempt  time.Time
	startSentInWindow bool
	userStopped       bool
	deadlineGuardUsed bool
	idleSince         time.Time
}

func NewController() *Controller {
	return &Controller{}
}

func (c *Controller) MarkUserStop() {
	c.userStopped = true
}

func (c *Controller) ClearUserStop() {
	c.userStopped = false
}

func (c *Controller) Step(in ControlInput) ControlOutput {
	isPlugged := in.ChargerState != domain.ChargerDisconnected &&
		in.ChargerState != domain.ChargerUnknown &&
		in.ChargerState != domain.ChargerOffline

	// 1. Offline eller forældede data: aldrig send kommandoer (AGENTS.md punkt 7)
	if !in.ChargerOnline || in.DataAge > FreshDataHold {
		return ControlOutput{
			Action:      domain.ActionNone,
			StatusCode:  "offline",
			Explanation: "Ladeboksen er offline eller data er forældede – afventer friske målinger.",
		}
	}

	// 2. Frakoblet: nulstil tilslutnings-tilstand
	if !isPlugged {
		if c.plugged {
			c.plugged = false
			c.prevWantCharge = false
			c.startSentInWindow = false
			c.userStopped = false
			c.deadlineGuardUsed = false
			c.idleSince = time.Time{}
		}
		return ControlOutput{
			Action:      domain.ActionNone,
			StatusCode:  "disconnected",
			Explanation: "Ingen bil tilsluttet.",
		}
	}

	if !c.plugged {
		c.plugged = true
		c.startSentInWindow = false
		c.deadlineGuardUsed = false
		c.userStopped = false
		c.idleSince = in.Now
	}

	// 3. Manuel tilstand: EV Ledger blander sig ikke
	if in.Mode == domain.ModeManual {
		return ControlOutput{
			Action:      domain.ActionNone,
			StatusCode:  "manual",
			Explanation: "Manuel tilstand – EV Ledger styrer ikke laderen.",
		}
	}

	// 4. Pause / Fra: stop hvis den lader
	if in.Mode == domain.ModePause || in.Mode == domain.ModeOff {
		c.prevWantCharge = false
		c.startSentInWindow = false
		if in.ChargerState == domain.ChargerCharging {
			c.record(domain.ActionStop, in.Now)
			return ControlOutput{
				Action:      domain.ActionStop,
				Priority:    true,
				StatusCode:  string(in.Mode),
				Explanation: "Stopper ladning fordi tilstanden er sat til " + string(in.Mode) + ".",
			}
		}
		return ControlOutput{
			Action:      domain.ActionNone,
			StatusCode:  string(in.Mode),
			Explanation: "Opladning sat på hold.",
		}
	}

	// 5. Mål nået: lad bilen stoppe selv (eller stop roligt hvis stadig i gang og ikke i 'now')
	if in.TargetReached && in.Mode != domain.ModeNow {
		c.prevWantCharge = false
		c.startSentInWindow = false
		if in.ChargerState == domain.ChargerCharging {
			c.record(domain.ActionStop, in.Now)
			return ControlOutput{
				Action:      domain.ActionStop,
				StatusCode:  "target_reached",
				Explanation: "Batterimålet er nået – afslutter opladning.",
			}
		}
		return ControlOutput{
			Action:      domain.ActionNone,
			StatusCode:  "target_reached",
			Explanation: "Bilen er færdigladet og klar.",
		}
	}

	// 6. Settle-vindue efter seneste kommando (beskyt mod cloud-forsinkelse)
	if !c.lastCommandAt.IsZero() && in.Now.Sub(c.lastCommandAt) < SettleWindow {
		return ControlOutput{
			Action:      domain.ActionNone,
			StatusCode:  "settling",
			Explanation: "Afventer at seneste kommando slår igennem på ladeboksen.",
		}
	}

	// Spor hvor længe bilen har stået stille uden at lade
	if in.ChargerState == domain.ChargerCharging {
		c.idleSince = time.Time{}
	} else if c.idleSince.IsZero() {
		c.idleSince = in.Now
	}

	// 7. Edge-only start/stop ved planens vindueskanter (AGENTS.md punkt 4)
	want := in.WantChargeNow || in.Mode == domain.ModeNow
	enteringWindow := want && !c.prevWantCharge
	leavingWindow := !want && c.prevWantCharge
	c.prevWantCharge = want

	if enteringWindow && !c.userStopped {
		c.startSentInWindow = true
		c.lastStartAttempt = in.Now
		if in.ChargerState != domain.ChargerCharging {
			c.record(domain.ActionStart, in.Now)
			return ControlOutput{
				Action:      domain.ActionStart,
				TargetAmps:  in.DesiredAmps,
				StatusCode:  "scheduled_charging",
				Explanation: "Planlagt ladevindue starter nu – sender én startkommando.",
			}
		}
	}

	if leavingWindow {
		c.startSentInWindow = false
		if in.ChargerState == domain.ChargerCharging {
			c.record(domain.ActionStop, in.Now)
			return ControlOutput{
				Action:      domain.ActionStop,
				StatusCode:  "waiting_cheap",
				Explanation: "Planlagt ladevindue slutter – sætter ladning på pause til næste billige vindue.",
			}
		}
	}

	// 8. Deadline-guard (AGENTS.md punkt 11): kun 1 gang pr. tilslutning i smart/solar_cheapest
	if !c.deadlineGuardUsed && !c.userStopped && !in.TargetReached &&
		(in.Mode == domain.ModeSmart || in.Mode == domain.ModeSolarCheapest) &&
		in.ChargerState != domain.ChargerCharging && !in.Deadline.IsZero() &&
		in.PlanPowerKw > 0.5 && in.TargetSoc > in.Soc+1.0 {

		idleLongEnough := !c.idleSince.IsZero() && in.Now.Sub(c.idleSince) >= DeadlineIdleMin
		noRecentStart := c.lastStartAttempt.IsZero() || in.Now.Sub(c.lastStartAttempt) >= DeadlineIdleMin
		if idleLongEnough && noRecentStart {
			needKwh := ((in.TargetSoc - in.Soc) / 100.0) * maxFloat(in.CapacityKwh, 10.0) / 0.90
			needHours := (needKwh / in.PlanPowerKw) * 1.10 // +10% luft
			latestStart := in.Deadline.Add(-time.Duration(needHours*float64(time.Hour)) - DeadlineMargin)
			if !in.Now.Before(latestStart) && in.Now.Before(in.Deadline) {
				c.deadlineGuardUsed = true
				c.lastStartAttempt = in.Now
				c.record(domain.ActionStart, in.Now)
				return ControlOutput{
					Action:      domain.ActionStart,
					TargetAmps:  in.DesiredAmps,
					Priority:    true,
					StatusCode:  "deadline_guard",
					Explanation: "Afgangssikring: bilen var ikke i gang – starter nu for at nå målet til tiden.",
				}
			}
		}
	}

	// 9. Strømjustering kun når plan/hovedsikring kræver ændring under aktiv ladning
	if in.ChargerState == domain.ChargerCharging && in.DesiredAmps >= 6 && in.CurrentAmps > 0 && absInt(in.DesiredAmps-in.CurrentAmps) >= 2 {
		c.record(domain.ActionSetCurrent, in.Now)
		return ControlOutput{
			Action:      domain.ActionSetCurrent,
			TargetAmps:  in.DesiredAmps,
			StatusCode:  "scheduled_charging",
			Explanation: "Justerer ladestrøm efter plan/hovedsikringsbudget.",
		}
	}

	if in.ChargerState == domain.ChargerCharging {
		return ControlOutput{
			Action:      domain.ActionNone,
			StatusCode:  "scheduled_charging",
			Explanation: "Lader planmæssigt.",
		}
	}
	if want && c.startSentInWindow {
		return ControlOutput{
			Action:      domain.ActionNone,
			StatusCode:  "start_pending",
			Explanation: "Startkommando er allerede sendt – hamrer ikke med gentagne forsøg.",
		}
	}
	return ControlOutput{
		Action:      domain.ActionNone,
		StatusCode:  "waiting_cheap",
		Explanation: "Venter på billigere strøm i det planlagte ladevindue.",
	}
}

func (c *Controller) record(a domain.Action, at time.Time) {
	c.lastCommand = a
	c.lastCommandAt = at
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}
