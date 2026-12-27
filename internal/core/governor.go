package core

import (
	"fmt"
	"sync"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
)

const (
	MaxStartStopPer30m = 6
	MaxStartStopPer5m  = 2
	MaxTotalPerHour    = 12
	AntiToggleCooldown = 5 * time.Minute
	RestartCooldown    = 30 * time.Minute
	FailureBackoffBase = 2 * time.Minute
	FailureBackoffMax  = 30 * time.Minute
)

type cmdRecord struct {
	at     time.Time
	action domain.Action
}

type chargerGovState struct {
	history     []cmdRecord
	lastToggle  time.Time
	lastAction  domain.Action
	lastRestart time.Time
	failCount   int
	backoffTil  time.Time
}

// CommandGovernor er den ufravigelige kommandoport mellem motoren og enhver ladeboks.
// Forhindrer Tesla-kabelfejl fra for mange start/stop, strømændringer eller fejl-spam.
type CommandGovernor struct {
	mu    sync.Mutex
	clock func() time.Time
	state map[string]*chargerGovState
}

func NewGovernor(clock func() time.Time) *CommandGovernor {
	if clock == nil {
		clock = time.Now
	}
	return &CommandGovernor{
		clock: clock,
		state: make(map[string]*chargerGovState),
	}
}

type Decision struct {
	Allowed bool
	Reason  string
}

func (g *CommandGovernor) get(chargerID string) *chargerGovState {
	st, ok := g.state[chargerID]
	if !ok {
		st = &chargerGovState{}
		g.state[chargerID] = st
	}
	return st
}

// Allow tjekker om en kommando må sendes nu. priority=true er kun til nødstop/bruger/deadline-guard.
func (g *CommandGovernor) Allow(chargerID string, action domain.Action, priority bool) Decision {
	if action == domain.ActionNone {
		return Decision{Allowed: false, Reason: "ingen handling"}
	}
	g.mu.Lock()
	defer g.mu.Unlock()

	now := g.clock()
	st := g.get(chargerID)

	// Rens historik ældre end 1 time
	cutoff1h := now.Add(-1 * time.Hour)
	kept := st.history[:0]
	for _, r := range st.history {
		if r.at.After(cutoff1h) {
			kept = append(kept, r)
		}
	}
	st.history = kept

	// Fejl-backoff (priority må dog altid stoppe i nødsituation)
	if !priority && now.Before(st.backoffTil) {
		rem := int(st.backoffTil.Sub(now).Seconds())
		return Decision{Allowed: false, Reason: fmt.Sprintf("fejl-backoff aktiv (%ds tilbage)", rem)}
	}

	// Genstart: højst 1 pr. 30 min
	if action == domain.ActionRestart {
		if !st.lastRestart.IsZero() && now.Sub(st.lastRestart) < RestartCooldown {
			return Decision{Allowed: false, Reason: "genstart spærret (maks 1 pr. 30 min)"}
		}
	}

	// Timebudget (gælder alt undtagen akut bruger-stop)
	if len(st.history) >= MaxTotalPerHour && !(priority && action == domain.ActionStop) {
		return Decision{Allowed: false, Reason: fmt.Sprintf("timebudget nået (%d/t)", MaxTotalPerHour)}
	}

	isToggle := action == domain.ActionStart || action == domain.ActionStop || action == domain.ActionRestart
	if isToggle {
		// Anti-toggle cooldown mellem modsat start <-> stop
		if !priority && !st.lastToggle.IsZero() && st.lastAction != action && now.Sub(st.lastToggle) < AntiToggleCooldown {
			return Decision{Allowed: false, Reason: "anti-toggle pause (5 min mellem start og stop)"}
		}
		cnt30, cnt5 := 0, 0
		c30 := now.Add(-30 * time.Minute)
		c5 := now.Add(-5 * time.Minute)
		for _, r := range st.history {
			if r.action == domain.ActionStart || r.action == domain.ActionStop || r.action == domain.ActionRestart {
				if r.at.After(c30) {
					cnt30++
				}
				if r.at.After(c5) {
					cnt5++
				}
			}
		}
		if cnt30 >= MaxStartStopPer30m && !(priority && action == domain.ActionStop) {
			return Decision{Allowed: false, Reason: fmt.Sprintf("nødbremse: %d start/stop på 30 min", cnt30)}
		}
		if cnt5 >= MaxStartStopPer5m && !priority {
			return Decision{Allowed: false, Reason: fmt.Sprintf("nødbremse: %d start/stop på 5 min", cnt5)}
		}
	}

	return Decision{Allowed: true, Reason: "ok"}
}

// Record registrerer en udført kommando (og evt. fejl til eksponentiel backoff).
func (g *CommandGovernor) Record(chargerID string, action domain.Action, success bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	now := g.clock()
	st := g.get(chargerID)
	st.history = append(st.history, cmdRecord{at: now, action: action})

	if action == domain.ActionStart || action == domain.ActionStop || action == domain.ActionRestart {
		st.lastToggle = now
		st.lastAction = action
	}
	if action == domain.ActionRestart {
		st.lastRestart = now
	}
	if success {
		st.failCount = 0
		st.backoffTil = time.Time{}
	} else {
		st.failCount++
		delay := FailureBackoffBase * time.Duration(1<<min(st.failCount-1, 4))
		if delay > FailureBackoffMax {
			delay = FailureBackoffMax
		}
		st.backoffTil = now.Add(delay)
	}
}
