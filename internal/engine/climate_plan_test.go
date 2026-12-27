package engine

import (
	"testing"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
)

func TestComputeNextClimateGoalOnceOverridesWeekly(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Copenhagen")
	if err != nil {
		loc = time.UTC
	}
	now := time.Date(2026, 12, 27, 22, 30, 0, 0, loc)
	tomorrowMorning := time.Date(2026, 12, 28, 7, 15, 0, 0, loc)

	cp := domain.ClimatePlan{
		OnceUnix:      tomorrowMorning.Unix(),
		WeeklyEnabled: true,
		WeeklyTime:    "08:00",
		WeeklyDays:    []int{1, 2, 3, 4, 5},
		TempC:         21.5,
		LeadMinutes:   20,
		StopAfterMin:  15,
		MinBatteryPct: 30,
	}

	out := ComputeNextClimateGoal(cp, now, loc)
	if out.ActiveKind != "once" {
		t.Fatalf("forventede active_kind=once, fik %q", out.ActiveKind)
	}
	wantStart := tomorrowMorning.Add(-20 * time.Minute).Format(time.RFC3339)
	if out.ActiveStartAt != wantStart {
		t.Fatalf("forventede start %s, fik %s", wantStart, out.ActiveStartAt)
	}
}
