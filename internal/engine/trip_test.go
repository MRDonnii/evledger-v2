package engine

import (
	"testing"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
)

// En tur tidligt om morgenen må ikke tage natten før fra den almindelige plan.
func TestTripWaitsForOrdinaryMorning(t *testing.T) {
	soc := 100.0
	for _, c := range []struct {
		trip, now, deadline string
		target              float64
	}{
		{"2026-12-31T05:00", "2026-12-30T05:30", "2026-12-30T06:15", 80}, // onsdag morgen først
		{"2026-12-31T05:00", "2026-12-30T06:30", "2026-12-31T05:00", 100},
		{"2026-12-31T00:30", "2026-12-30T01:00", "2026-12-30T06:15", 80},
		{"2026-12-31T09:00", "2026-12-30T10:00", "2026-12-31T09:00", 100}, // næste morgen ligger tæt på turen: turen bestemmer
		{"2026-12-31T09:00", "2026-12-30T05:00", "2026-12-30T06:15", 80},
		{"2026-12-30T18:00", "2026-12-29T22:00", "2026-12-30T18:00", 100},
		{"2026-12-30T20:00", "2026-12-29T22:00", "2026-12-30T06:15", 80},
	} {
		p := func(s string) time.Time {
			x, err := time.ParseInLocation("2006-01-02T15:04", s, cph)
			if err != nil {
				t.Fatal(err)
			}
			return x
		}
		v := domain.Vehicle{TargetSoc: 80, ReadyBy: "06:15", OneTimeDeadline: p(c.trip).Format(time.RFC3339), OneTimeTargetSoc: &soc}
		g := goalFor(v, p(c.now), cph)
		if !g.Deadline.Equal(p(c.deadline)) || g.Target != c.target {
			t.Errorf("tur %s set %s: klar %s mål %.0f, skulle være %s mål %.0f", c.trip, c.now, g.Deadline.Format("02/01 15:04"), g.Target, c.deadline, c.target)
		}
	}
}
