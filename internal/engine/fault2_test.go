package engine

import (
	"context"
	"fmt"
	"math/rand"
	"testing"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
)

func cmdT(t *testing.T, n *night, c string) {
	t.Helper()
	if _, err := n.eng.SendZaptecCommand(context.Background(), "boks", c, nil, "t"); err != nil {
		t.Fatal(c, err)
	}
}

// A: gammel høj procent, mål 80, bruger trykker start
func TestFaultUserStartWithOldSoc(t *testing.T) {
	for _, m := range []domain.ChargeMode{domain.ModeSmart} {
		n := newNight(t, at(28, 18, 0), fakeCar{soc: 85, limit: 100}, nightPrices(2), func(v *domain.Vehicle) { v.TargetSoc, v.APIDriver, v.ChargeMode = 80, "tesla_owner", m })
		n.tick() // 85 % er kendt fra før
		n.every, n.seenAt = 1000*time.Hour, n.now
		n.until(at(28, 18, 30))
		n.box.car.soc = 40
		n.box.plugIn()
		n.until(at(28, 18, 32))
		cmdT(t, n, "start")
		n.until(at(28, 18, 40))
		if n.box.stops > 0 {
			t.Errorf("brugerens start stoppet\n%s", n.dump())
		}
	}
}

// B: stop, server væk inden 2 min, ny tilslutning næste dag
func TestFaultReplugSoonAfterCommand(t *testing.T) {
	for _, off := range []bool{true, false} {
		t.Run(fmt.Sprint(off), func(t *testing.T) {
			p := nightPrices(2)
			n := newNight(t, at(28, 0, 0), fakeCar{soc: 40}, p, nil)
			n.box.plugIn()
			n.until(at(28, 9, 0), func() {
				if n.box.stops == 0 && n.box.car.soc > 50 {
					cmdT(t, n, "stop")
					n.until(n.now.Add(time.Minute))
					n.box.offline = true
				}
			})
			if n.box.stops != 1 {
				t.Fatal("intet stop")
			}
			n.box.unplug()
			n.until(at(28, 17, 0))
			n.box.car.soc = 30
			n.box.plugIn()
			n.box.offline = false
			n.until(at(29, 6, 15))
			if n.box.car.soc < 97 {
				t.Errorf("soc=%.0f vist=%s", n.box.car.soc, n.eng.State().Chargers[0].StatusExplain)
			}
		})
	}
}

// C: ugeplan i dag 80, i morgen 100, bagud ved afgang
func TestFaultWeekTargetRises(t *testing.T) {
	n := newNight(t, at(29, 3, 0), fakeCar{soc: 25, kw: 9}, nightPrices(2), func(v *domain.Vehicle) {
		v.WeekPlanEnabled = true
		v.WeekPlanJSON = `{"1":{"enabled":true,"ready_by":"06:15","target_soc":80},"2":{"enabled":true,"ready_by":"06:15","target_soc":100}}`
	})
	n.box.plugIn()
	n.until(at(29, 6, 15))
	a := n.box.car.soc
	n.until(at(29, 12, 0))
	t.Logf("06:15 soc=%.0f, 12:00 soc=%.0f", a, n.box.car.soc)
	if n.box.car.soc > 82 {
		t.Errorf("ladede videre\n%s", n.dump())
	}
}

// D: prisloft med langsom ladning
func TestFaultPriceCapSlowCar(t *testing.T) {
	for i := 0; i < 40; i++ {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			r := rand.New(rand.NewSource(int64(i)))
			kw := []float64{3.6, 5, 7, 10.9}[r.Intn(4)]
			lim := 0.5 + r.Float64()*0.9
			var p []domain.PriceSlot
			on, left := true, 0
			for s := at(28, 12, 0); s.Before(at(30, 0, 0)); s = s.Add(15 * time.Minute) {
				if left == 0 {
					on = !on
					left = 2 + r.Intn(10)
				}
				left--
				pr := lim + 0.1 + r.Float64()
				if on {
					pr = lim - 0.4*r.Float64()
				}
				p = append(p, domain.PriceSlot{Start: s, End: s.Add(15 * time.Minute), Price: pr})
			}
			n := newNight(t, at(28, 18, 0), fakeCar{soc: 15, kw: kw}, p, func(v *domain.Vehicle) {
				v.ChargeMode, v.DefaultChargeMode, v.PriceCap = domain.ModePriceCap, "price_cap", lim
			})
			n.box.plugIn()
			idle := 0
			n.until(at(29, 6, 0), func() {
				if !n.box.charging && n.box.car.soc < 97 {
					for _, s := range p {
						if !n.now.Before(s.Start) && n.now.Before(s.End) && s.Price <= lim {
							idle++
						}
					}
				}
			})
			if idle > 6*140 {
				str := ""
				for k, x := range p {
					if x.Start.Before(at(28, 18, 0)) || x.Start.After(at(29, 6, 0)) {
						continue
					}
					u := x.Price <= lim
					if k == 0 || (p[k-1].Price <= lim) != u {
						str += fmt.Sprintf(" %s=%v", x.Start.In(cph).Format("15:04"), u)
					}
				}
				t.Log(str, n.dump())
			}
			t.Logf("kw=%.1f starter=%d stop=%d soc=%.0f ledig under loft %d min alerts=%v", kw, n.box.starts, n.box.stops, n.box.car.soc, idle/6, n.alerts)
		})
	}
}

// K: stop, vælg Smart, stop igen inden for halvandet minut
func TestFaultStopTwice(t *testing.T) {
	n := newNight(t, at(28, 21, 0), fakeCar{soc: 40}, nightPrices(2), nil)
	n.box.plugIn()
	n.until(at(29, 5, 0), func() {
		if n.box.stops == 0 && n.box.car.soc > 50 {
			cmdT(t, n, "stop")
			n.until(n.now.Add(30 * time.Second))
			n.eng.UserChoseMode("bil")
			n.until(n.now.Add(30 * time.Second))
			cmdT(t, n, "stop")
		}
	})
	if n.box.car.soc > 55 {
		t.Errorf("stop tabt\n%s", n.dump())
	}
}

// K2: Lad nu -> Smart -> stop
func TestFaultStopAfterModeSwitch(t *testing.T) {
	n := newNight(t, at(29, 3, 0), fakeCar{soc: 40}, nightPrices(2), func(v *domain.Vehicle) { v.ChargeMode = domain.ModePause })
	n.box.plugIn()
	n.until(at(29, 3, 10))
	n.edit(func(v *domain.Vehicle) { v.ChargeMode = domain.ModeNow })
	n.eng.UserChoseMode("bil")
	n.until(n.now.Add(40 * time.Second))
	n.edit(func(v *domain.Vehicle) { v.ChargeMode = domain.ModeSmart })
	n.eng.UserChoseMode("bil")
	n.until(n.now.Add(20 * time.Second))
	cmdT(t, n, "stop")
	n.until(at(29, 5, 0))
	if n.box.car.soc > 50 {
		t.Errorf("stop tabt soc=%.0f\n%s", n.box.car.soc, n.dump())
	}
}

// E: prisloft med for lidt billig strøm: skriver planen en linje hvert 10. sekund?
func TestFaultPriceCapQuietLog(t *testing.T) {
	var p []domain.PriceSlot
	for s := at(28, 12, 0); s.Before(at(30, 0, 0)); s = s.Add(15 * time.Minute) {
		pr := 2.0
		if s.In(cph).Hour() >= 1 && s.In(cph).Hour() < 3 {
			pr = 0.5
		}
		p = append(p, domain.PriceSlot{Start: s, End: s.Add(15 * time.Minute), Price: pr})
	}
	n := newNight(t, at(28, 20, 0), fakeCar{soc: 20}, p, func(v *domain.Vehicle) {
		v.ChargeMode, v.DefaultChargeMode, v.PriceCap = domain.ModePriceCap, "price_cap", 0.6
	})
	n.box.plugIn()
	n.until(at(28, 22, 0))
	ev, _ := n.db.ListEvents(5000)
	c := 0
	for _, e := range ev {
		if e.Category == "plan" {
			c++
		}
	}
	if c > 5 {
		t.Errorf("%d planlinjer på 2 timer", c)
	}
}
