package core

import (
	"encoding/json"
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
	FailureBackoffMax  = 15 * time.Minute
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
	Code    string // Fast kode for grunden, så samme afvisning kun skrives i loggen én gang
}

type govSnapshot struct {
	Times       []time.Time     `json:"times"`
	Actions     []domain.Action `json:"actions"`
	LastToggle  time.Time       `json:"last_toggle"`
	LastAction  domain.Action   `json:"last_action"`
	LastRestart time.Time       `json:"last_restart"`
	FailCount   int             `json:"fail_count"`
	BackoffTil  time.Time       `json:"backoff_til"`
}

// Export giver kommandohistorikken for én ladeboks, så grænserne også gælder efter en genstart.
func (g *CommandGovernor) Export(chargerID string) ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.get(chargerID)
	snap := govSnapshot{LastToggle: st.lastToggle, LastAction: st.lastAction, LastRestart: st.lastRestart, FailCount: st.failCount, BackoffTil: st.backoffTil}
	for _, r := range st.history {
		snap.Times = append(snap.Times, r.at)
		snap.Actions = append(snap.Actions, r.action)
	}
	return json.Marshal(snap)
}

func (g *CommandGovernor) Import(chargerID string, raw []byte) error {
	var snap govSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return err
	}
	if len(snap.Times) != len(snap.Actions) {
		return fmt.Errorf("ugyldig kommandohistorik")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	st := &chargerGovState{lastToggle: snap.LastToggle, lastAction: snap.LastAction, lastRestart: snap.LastRestart, failCount: snap.FailCount, backoffTil: snap.BackoffTil}
	for i, at := range snap.Times {
		st.history = append(st.history, cmdRecord{at: at, action: snap.Actions[i]})
	}
	g.state[chargerID] = st
	return nil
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
		return Decision{Allowed: false, Reason: "ingen handling", Code: "none"}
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
		return Decision{Allowed: false, Reason: fmt.Sprintf("ladeboksen svarede med en fejl, næste forsøg om %d sekunder", rem), Code: "backoff"}
	}

	// Genstart: højst 1 pr. 30 min
	if action == domain.ActionRestart {
		if !st.lastRestart.IsZero() && now.Sub(st.lastRestart) < RestartCooldown {
			return Decision{Allowed: false, Reason: "boksen kan højst genstartes én gang hver halve time", Code: "restart"}
		}
	}

	// Timebudget (gælder alt undtagen akut bruger-stop)
	if len(st.history) >= MaxTotalPerHour && !(priority && action == domain.ActionStop) {
		return Decision{Allowed: false, Reason: fmt.Sprintf("der er allerede sendt %d beskeder til ladeboksen den sidste time", MaxTotalPerHour), Code: "hour"}
	}

	isToggle := action == domain.ActionStart || action == domain.ActionStop || action == domain.ActionRestart
	if isToggle {
		// Anti-toggle cooldown mellem modsat start <-> stop
		if !priority && !st.lastToggle.IsZero() && st.lastAction != action && now.Sub(st.lastToggle) < AntiToggleCooldown {
			return Decision{Allowed: false, Reason: "der skal gå 5 minutter mellem start og stop", Code: "toggle"}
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
			return Decision{Allowed: false, Reason: fmt.Sprintf("der er startet og stoppet %d gange på en halv time", cnt30), Code: "brake30"}
		}
		if cnt5 >= MaxStartStopPer5m && !priority {
			return Decision{Allowed: false, Reason: fmt.Sprintf("der er startet og stoppet %d gange på 5 minutter", cnt5), Code: "brake5"}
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
