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

// Ugeplan med forskellige klar-tider: når turen først bestemmer, bliver den ved. Ellers ville bilen starte, stoppe og starte igen.
func TestTripKeepsTheCarOnceItDecides(t *testing.T) {
	soc := 100.0
	v := domain.Vehicle{TargetSoc: 80, ReadyBy: "06:15", OneTimeDeadline: at(29, 22, 0).Format(time.RFC3339), OneTimeTargetSoc: &soc, WeekPlanEnabled: true}
	for _, plan := range []string{
		`{"1":{"enabled":true,"ready_by":"06:00","target_soc":80},"2":{"enabled":true,"ready_by":"09:00","target_soc":80}}`,
		`{"1":{"enabled":true,"ready_by":"09:00","target_soc":80},"2":{"enabled":true,"ready_by":"06:00","target_soc":80}}`,
		`{"1":{"enabled":false,"ready_by":"06:00","target_soc":80},"2":{"enabled":true,"ready_by":"09:30","target_soc":80}}`,
		`{"1":{"enabled":true,"ready_by":"00:05","target_soc":80},"2":{"enabled":true,"ready_by":"23:55","target_soc":80}}`,
		`{"4":{"enabled":true,"ready_by":"","target_soc":80}}`,
	} {
		v.WeekPlanJSON = plan
		began := time.Time{}
		for now := at(28, 18, 0); now.Before(at(29, 22, 0)); now = now.Add(time.Minute) {
			g := goalFor(v, now, cph)
			if g.Trip && began.IsZero() {
				began = now
			}
			if !g.Trip && !began.IsZero() {
				t.Fatalf("%s: turen tog over %s og slap igen %s", plan, began.Format("02/01 15:04"), now.Format("02/01 15:04"))
			}
		}
		if began.IsZero() {
			t.Fatalf("%s: turen kom aldrig til at bestemme", plan)
		}
	}
}

func TestNightTripWithWeekPlanStartsOnce(t *testing.T) {
	t.Parallel()
	var prices []domain.PriceSlot
	for s := at(28, 0, 0); s.Before(at(31, 0, 0)); s = s.Add(15 * time.Minute) {
		p := 1.5
		if h := s.Hour(); h == 5 || h == 6 {
			p = 0.5
		} else if h == 12 || h == 13 {
			p = 1
		}
		prices = append(prices, domain.PriceSlot{Start: s, End: s.Add(15 * time.Minute), Price: p})
	}
	full := 100.0
	n := newNight(t, at(28, 22, 30), fakeCar{soc: 80}, prices, func(v *domain.Vehicle) {
		v.TargetSoc, v.WeekPlanEnabled = 80, true
		v.WeekPlanJSON = `{"1":{"enabled":true,"ready_by":"06:00","target_soc":80},"2":{"enabled":true,"ready_by":"09:00","target_soc":80}}`
		v.OneTimeDeadline, v.OneTimeTargetSoc = at(29, 22, 0).Format(time.RFC3339), &full
	})
	n.box.plugIn()
	n.until(at(29, 22, 0))
	n.want(1, 0, 99)
}
