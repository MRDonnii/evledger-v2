package core

import (
	"math"
	"time"
)

// FuseBudget beregner sikker maksimal ladestrøm (A) ud fra husets hovedsikring og fasebelastning.
// Returnerer 0 hvis belastningen er så tæt på hovedsikringen, at ladningen skal pauses.
func FuseBudget(mainFuseA, safetyMarginA float64, phaseLoadA [3]float64, chargerCurrentA float64, minAmps, maxAmps int) (allowedAmps int, throttled bool) {
	if mainFuseA <= 0 {
		return maxAmps, false
	}
	if safetyMarginA <= 0 {
		safetyMarginA = 2.0
	}
	// Find den hårdest belastede fase ekskl. laderens eget nuværende træk
	maxHousePhase := 0.0
	for _, a := range phaseLoadA {
		houseOnly := math.Max(0, a-chargerCurrentA)
		if houseOnly > maxHousePhase {
			maxHousePhase = houseOnly
		}
	}
	headroom := mainFuseA - safetyMarginA - maxHousePhase
	if headroom < float64(minAmps) {
		return 0, true
	}
	allowed := int(math.Floor(headroom))
	if allowed >= maxAmps {
		return maxAmps, false
	}
	return allowed, true
}

// SolarTracker styrer solcelleoverskud med sky-buffer (180s) og 1P↔3P faseskift-hysterese (180s).
type SolarTracker struct {
	CloudBuffer      time.Duration
	PhaseSwitchDelay time.Duration
	lowSurplusSince  time.Time
	phaseWantSince   time.Time
	currentPhases    int
}

func NewSolarTracker(initialPhases int) *SolarTracker {
	if initialPhases != 1 && initialPhases != 3 {
		initialPhases = 3
	}
	return &SolarTracker{
		CloudBuffer:      180 * time.Second,
		PhaseSwitchDelay: 180 * time.Second,
		currentPhases:    initialPhases,
	}
}

// Evaluate returnerer ønsket ladestrøm (A) og faser (1/3) ud fra soloverskud i Watt.
func (s *SolarTracker) Evaluate(now time.Time, surplusW float64, minAmps, maxAmps int, supportsPhaseSwitch bool) (amps int, phases int, wantCharge bool) {
	min1PW := float64(minAmps) * 230.0
	min3PW := float64(minAmps) * 230.0 * 3.0

	targetPhases := s.currentPhases
	if supportsPhaseSwitch {
		if s.currentPhases == 1 && surplusW >= min3PW+300 {
			if s.phaseWantSince.IsZero() {
				s.phaseWantSince = now
			} else if now.Sub(s.phaseWantSince) >= s.PhaseSwitchDelay {
				targetPhases = 3
				s.phaseWantSince = time.Time{}
			}
		} else if s.currentPhases == 3 && surplusW < min3PW-200 && surplusW >= min1PW {
			if s.phaseWantSince.IsZero() {
				s.phaseWantSince = now
			} else if now.Sub(s.phaseWantSince) >= s.PhaseSwitchDelay {
				targetPhases = 1
				s.phaseWantSince = time.Time{}
			}
		} else {
			s.phaseWantSince = time.Time{}
		}
	}
	s.currentPhases = targetPhases

	threshold := min3PW
	if s.currentPhases == 1 {
		threshold = min1PW
	}

	if surplusW >= threshold {
		s.lowSurplusSince = time.Time{}
		calc := int(math.Floor(surplusW / (230.0 * float64(s.currentPhases))))
		if calc < minAmps {
			calc = minAmps
		}
		if calc > maxAmps {
			calc = maxAmps
		}
		return calc, s.currentPhases, true
	}

	// Sky-buffer: hold minimumstrøm i op til 180s ved forbigående sky
	if s.lowSurplusSince.IsZero() {
		s.lowSurplusSince = now
		return minAmps, s.currentPhases, true
	}
	if now.Sub(s.lowSurplusSince) < s.CloudBuffer {
		return minAmps, s.currentPhases, true
	}
	return 0, s.currentPhases, false
}
