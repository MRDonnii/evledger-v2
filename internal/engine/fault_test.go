package engine

// Prøver fra en uafhængig gennemgang: hver af dem har engang fået styringen til at gøre noget forkert.

import (
	"context"
	"fmt"
	"math"
	"math/rand"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
)

func slotsFrom(start time.Time, n int, f func(i int, s time.Time) float64) []domain.PriceSlot {
	var out []domain.PriceSlot
	for i := 0; i < n; i++ {
		s := start.Add(time.Duration(i) * 15 * time.Minute)
		out = append(out, domain.PriceSlot{Start: s, End: s.Add(15 * time.Minute), Price: f(i, s)})
	}
	return out
}

func (n *night) planStart() time.Time {
	b := n.eng.State().Vehicles[0].Blocks
	if len(b) == 0 {
		return time.Time{}
	}
	return b[0].Start
}

// Prøvekørsel slås fra midt i den planlagte periode: bilen skal startes.
func TestFaultDryRunToLive(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 21, 0), fakeCar{soc: 40}, nightPrices(2), nil)
	_ = n.db.SetSetting("dry_run", "1")
	n.box.plugIn()
	n.until(at(28, 22, 0))
	n.until(n.planStart().Add(30 * time.Minute))
	_ = n.db.SetSetting("dry_run", "0")
	live := n.now
	n.until(live.Add(15 * time.Minute))
	if n.box.starts == 0 {
		t.Errorf("ingen start 15 min efter live")
	}
	n.until(at(29, 6, 15))
	n.want(1, 0, 98)
}

// Brugeren stopper, og vælger så Smart igen (tilstanden var allerede Smart).
func TestFaultSameModeAfterStop(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 21, 0), fakeCar{soc: 40}, nightPrices(2), nil)
	n.box.plugIn()
	n.until(at(29, 6, 0), func() {
		if n.box.stops == 0 && n.box.car.soc > 50 {
			_, _ = n.eng.SendZaptecCommand(context.Background(), "boks", "stop", nil, "t")
			for i := 0; i < 60; i++ {
				n.tick()
			}
			n.edit(func(v *domain.Vehicle) { v.ChargeMode = domain.ModeSmart })
			n.eng.UserChoseMode("bil")
		}
	})
	if n.box.car.soc < 90 {
		t.Fatalf("soc %.0f, vist: %s", n.box.car.soc, n.eng.State().Chargers[0].StatusExplain)
	}
}

// Prisloft med priser, der svinger om loftet.
func TestFaultPriceCapPingPong(t *testing.T) {
	t.Parallel()
	p := slotsFrom(at(28, 12, 0), 200, func(i int, _ time.Time) float64 { return 1.9 + 0.2*float64(i%2) })
	n := newNight(t, at(28, 20, 0), fakeCar{soc: 40}, p, func(v *domain.Vehicle) { v.ChargeMode = domain.ModePriceCap })
	n.box.plugIn()
	n.until(at(29, 6, 15))
	if n.box.starts+n.box.stops > 6 {
		t.Fatalf("starter=%d stop=%d soc=%.0f", n.box.starts, n.box.stops, n.box.car.soc)
	}
}

// Smart, priser der hopper: hvor mange start/stop?
func TestFaultSmartZigzag(t *testing.T) {
	t.Parallel()
	p := slotsFrom(at(28, 12, 0), 200, func(i int, _ time.Time) float64 { return 0.5 + 3*float64((i/6)%2) })
	n := newNight(t, at(28, 18, 0), fakeCar{soc: 20}, p, nil)
	n.box.plugIn()
	n.until(at(29, 6, 15))
	t.Logf("starter=%d stop=%d soc=%.0f", n.box.starts, n.box.stops, n.box.car.soc)
	if n.box.starts > 4 || n.box.car.soc < 97 {
		t.Fatalf("%s", n.dump())
	}
}

// Skyen afviser kommandoer i 45 min, status virker. Bilen skal stadig nå det.
func TestFaultCommandsFail(t *testing.T) {
	for _, mode := range []domain.ChargeMode{domain.ModeSmart, domain.ModeNow} {
		for _, mins := range []int{20, 45, 90} {
			t.Run(string(mode)+time.Duration(int(time.Minute)*mins).String(), func(t *testing.T) {
				t.Parallel()
				n := newNight(t, at(28, 20, 0), fakeCar{soc: 60}, nightPrices(2), func(v *domain.Vehicle) { v.ChargeMode = mode })
				n.box.plugIn()
				var first time.Time
				n.box.failCmds = 9999
				n.until(at(29, 6, 15), func() {
					if first.IsZero() && len(n.box.log) > 0 {
						first = n.now
					}
					if !first.IsZero() && n.now.Sub(first) > time.Duration(mins)*time.Minute {
						n.box.mu.Lock()
						n.box.failCmds = 0
						n.box.mu.Unlock()
					}
				})
				if n.box.car.soc < 95 {
					t.Fatalf("soc=%.0f starter=%d\n%s", n.box.car.soc, n.box.starts, n.dump())
				}
			})
		}
	}
}

// Stoppet af brugeren. Boksen er offline, mens bilen er på tur, og er på nettet igen, når bilen er sat i.
func TestFaultReplugWhileOffline(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 21, 0), fakeCar{soc: 40}, nightPrices(2), nil)
	n.box.plugIn()
	n.until(at(29, 7, 0), func() {
		if n.box.stops == 0 && n.box.car.soc > 50 {
			_, _ = n.eng.SendZaptecCommand(context.Background(), "boks", "stop", nil, "t")
		}
	})
	n.box.offline = true
	n.until(at(29, 7, 10))
	n.box.unplug()
	n.until(at(29, 15, 0))
	n.box.car.soc = 30
	n.box.plugIn()
	n.until(at(29, 15, 30))
	n.box.offline = false
	n.until(at(29, 16, 0))
	if n.eng.controllerFor("boks").Plugged() {
		raw, _ := n.eng.controllerFor("boks").Export()
		t.Logf("%s", raw)
	}
	if s := n.eng.State().Chargers[0].StatusExplain; len(s) > 2 && s[:2] == "Du" {
		t.Fatalf("brugerens gamle stop hænger ved efter ny tilslutning: %s", s)
	}
}

// Ladeboksen har ingen valgt bil, men der er kun én bil. Så styres den alligevel.
func TestFaultNoActiveVehicle(t *testing.T) {
	for i := 0; i < 8; i++ {
		t.Run("n"+string(rune(97+i)), func(t *testing.T) {
			t.Parallel()
			n := newNight(t, at(28, 20, 0), fakeCar{soc: 45}, nightPrices(int64(i)), nil)
			chs, _ := n.db.ListChargers()
			chs[0].ActiveVehicleID = ""
			_ = n.db.SaveCharger(chs[0])
			n.box.plugIn()
			n.until(at(29, 8, 0))
			n.want(1, 0, 98)
		})
	}
}

// Gæst med loft: når loftet er nået, skal der ikke startes igen.
func TestFaultGuestCapRestarts(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 21, 0), fakeCar{soc: 30}, nightPrices(2), nil)
	n.until(at(28, 21, 5))
	n.box.plugIn()
	n.until(at(28, 21, 7))
	max := 5.0
	if _, err := n.eng.StartGuestCharge(context.Background(), GuestStartRequest{ChargerID: "boks", MaxKwh: &max}, "t"); err != nil {
		t.Fatal(err)
	}
	t.Logf("kommandoer ved gæstestart: %v", n.box.log)
	n.until(at(28, 22, 0), func() { time.Sleep(200 * time.Microsecond) })
	n.until(at(29, 6, 15))
	if n.box.energy > 7 {
		t.Fatalf("gæsten fik %.1f kWh, loft 5\n%s", n.box.energy, n.dump())
	}
}

// Batteriprocenten er gammel og for høj ved tilslutning, og bliver først frisk, når bilen lader.
func TestFaultStaleHighSoc(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 18, 0), fakeCar{soc: 80, limit: 80}, nightPrices(2), func(v *domain.Vehicle) { v.TargetSoc, v.APIDriver = 80, "tesla_owner" })
	n.every = 1000 * time.Hour
	n.seenAt = n.now
	n.box.car.soc = 35
	n.tick()
	n.box.plugIn()
	n.until(at(29, 6, 30))
	if n.box.car.soc < 78 {
		t.Fatalf("soc=%.0f starter=%d beskeder=%v vist=%s", n.box.car.soc, n.box.starts, n.alerts, n.eng.State().Chargers[0].StatusExplain)
	}
}

// Batteriprocenten er gammel og for lav. Bilen er reelt fuld efter kort tid.
func TestFaultStaleLowSoc(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 18, 0), fakeCar{soc: 40}, nightPrices(2), func(v *domain.Vehicle) { v.APIDriver = "tesla_owner" })
	n.every = 1000 * time.Hour
	n.seenAt = n.now
	n.box.car.soc = 85
	n.tick()
	n.box.plugIn()
	n.until(at(29, 6, 30))
	t.Logf("starter=%d stop=%d beskeder=%v", n.box.starts, n.box.stops, n.alerts)
	n.want(2, 0, 98)
	if len(n.alerts) != 1 || !strings.Contains(n.alerts[0], "svarer ikke") {
		t.Fatalf("beskeder: %v", n.alerts)
	}
}

// Start trykket, mens tilstanden er Pause.
func TestFaultStartInPause(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 21, 0), fakeCar{soc: 40}, nightPrices(2), func(v *domain.Vehicle) { v.ChargeMode = domain.ModePause })
	n.box.plugIn()
	n.until(at(28, 21, 10))
	_, _ = n.eng.SendZaptecCommand(context.Background(), "boks", "start", nil, "t")
	n.until(at(28, 21, 40))
	n.want(1, 0, 40)
}

// Opdatering midt i en ladning, uden gemt hukommelse (gammel database).
func TestFaultUpgradeMidCharge(t *testing.T) {
	bad := 0
	for i := 0; i < 12; i++ {
		p := nightPrices(int64(i))
		n := newNight(t, at(28, 21, 0), fakeCar{soc: 35}, p, nil)
		n.box.plugIn()
		n.until(at(29, 6, 15), func() {
			if n.box.car.soc > 60 && bad >= 0 && n.alerts == nil {
				n.alerts = []string{"færdigladet"}
				for _, k := range []string{"control:boks", "plan:bil", "governor:boks", "charge:boks", "zaptec_cmd:boks"} {
					_ = n.db.DeleteRuntime(k)
				}
				n.boot(p)
			}
		})
		if n.box.stops > 0 {
			bad++
		}
	}
	if bad > 0 {
		t.Fatalf("%d af 12 nætter: igangværende ladning blev stoppet efter opdateringen", bad)
	}
}

// Priser kun til midnat, resten kommer kl. 13 næste dag / slet ingen priser.
func TestFaultNoPrices(t *testing.T) {
	for _, m := range []domain.ChargeMode{domain.ModeSmart, domain.ModeSolarCheapest, domain.ModeSolar, domain.ModePriceCap} {
		t.Run(string(m), func(t *testing.T) {
			t.Parallel()
			n := newNight(t, at(28, 21, 0), fakeCar{soc: 50}, nil, func(v *domain.Vehicle) { v.ChargeMode = m })
			n.box.plugIn()
			n.until(at(29, 6, 15))
			n.want(1, 0, 97)
		})
	}
}

// Bilen bliver siddende i flere dage efter en mislykket nat: næste nat skal virke.
func TestFaultSecondNight(t *testing.T) {
	for _, flat := range []bool{false, true} {
		t.Run(map[bool]string{true: "fald", false: "nat"}[flat], func(t *testing.T) {
			t.Parallel()
			p := nightPrices(1)
			if flat {
				p = slotsFrom(at(28, 12, 0), 200, func(i int, s time.Time) float64 { return 3 - float64(i)*0.001 })
			}
			n := newNight(t, at(28, 21, 0), fakeCar{soc: 60, ignoreStarts: 3}, p, nil)
			n.box.plugIn()
			n.until(at(29, 6, 15))
			n.until(at(29, 23, 0))
			n.until(at(30, 0, 0))
			t.Logf("starter=%d soc=%.0f", n.box.starts, n.box.car.soc)
			n.until(at(30, 6, 15))
			if n.box.car.soc < 97 {
				t.Fatalf("starter=%d soc=%.0f\n%s", n.box.starts, n.box.car.soc, n.dump())
			}
		})
	}
}

// Som CommandsFail, men planen ligger sidst på natten, så afgangssikringens tre forsøg også brændes af.
func TestFaultCommandsFailLate(t *testing.T) {
	for _, mins := range []int{25, 45} {
		t.Run(fmt.Sprint(mins), func(t *testing.T) {
			t.Parallel()
			p := slotsFrom(at(28, 12, 0), 200, func(i int, _ time.Time) float64 { return 3 - float64(i)*0.01 })
			n := newNight(t, at(28, 20, 0), fakeCar{soc: 40}, p, nil)
			n.box.plugIn()
			n.box.failCmds = 9999
			var first time.Time
			n.until(at(29, 6, 15), func() {
				if first.IsZero() && len(n.box.log) > 0 {
					first = n.now
				}
				if !first.IsZero() && n.now.Sub(first) > time.Duration(mins)*time.Minute {
					n.box.mu.Lock()
					n.box.failCmds = 0
					n.box.mu.Unlock()
				}
			})
			if n.box.starts == 0 || n.box.car.soc < 80 {
				t.Fatalf("soc=%.0f starter=%d\n%s", n.box.car.soc, n.box.starts, n.dump())
			}
		})
	}
}

// Gammel, for høj batteriprocent: heller ikke "Lad nu" virker.
func TestFaultStaleHighNow(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 18, 0), fakeCar{soc: 80, limit: 80}, nightPrices(2), func(v *domain.Vehicle) { v.TargetSoc, v.APIDriver = 80, "tesla_owner" })
	n.every, n.seenAt = 1000*time.Hour, n.now
	n.box.car.soc = 35
	n.tick()
	n.box.plugIn()
	n.until(at(28, 18, 10))
	n.edit(func(v *domain.Vehicle) { v.ChargeMode = domain.ModeNow })
	n.until(at(28, 18, 40))
	if n.box.starts == 0 {
		t.Fatalf("tilstand=%s vist=%s", n.vehicle().ChargeMode, n.eng.State().Chargers[0].StatusExplain)
	}
}

// Ugeplan: i dag 100 %, i morgen 50 %. Bilen er bagud ved afgang.
func TestFaultWeekTargetFlip(t *testing.T) {
	t.Parallel()
	// 29/12-2026 er tirsdag (1), onsdag (2)
	n := newNight(t, at(29, 3, 0), fakeCar{soc: 40}, nightPrices(2), func(v *domain.Vehicle) {
		v.WeekPlanEnabled = true
		v.WeekPlanJSON = `{"1":{"enabled":true,"ready_by":"06:15","target_soc":100},"2":{"enabled":true,"ready_by":"06:15","target_soc":50}}`
	})
	n.box.plugIn()
	n.until(at(29, 7, 0))
	t.Logf("soc=%.0f beskeder=%v", n.box.car.soc, n.alerts)
	n.want(1, 0, 90)
}

func TestFaultDST(t *testing.T) {
	for _, d := range []time.Time{time.Date(2027, 3, 27, 20, 0, 0, 0, cph), time.Date(2027, 10, 30, 20, 0, 0, 0, cph)} {
		for seed := 0; seed < 4; seed++ {
			t.Run(fmt.Sprintf("%s-%d", d.Format("0102"), seed), func(t *testing.T) {
				t.Parallel()
				r := rand.New(rand.NewSource(int64(seed)))
				low := 1 + r.Intn(3)
				p := slotsFrom(d.Add(-8*time.Hour), 160, func(_ int, s time.Time) float64 {
					return 0.4 + 0.3*math.Abs(float64((s.In(cph).Hour()+12)%24-12-low)) + r.Float64()*0.1
				})
				n := newNight(t, d, fakeCar{soc: 20 + float64(seed)*20}, p, nil)
				n.box.plugIn()
				dl := time.Date(d.Year(), d.Month(), d.Day()+1, 6, 15, 0, 0, cph)
				n.until(dl)
				n.want(1, 0, 97)
				n.until(dl.Add(2 * time.Hour))
				n.want(1, 0, 97)
			})
		}
	}
}

// Slukket ladeboks (Enabled=false) må ikke styres.
func TestFaultDisabled(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 21, 0), fakeCar{soc: 40}, nightPrices(2), nil)
	chs, _ := n.db.ListChargers()
	chs[0].Enabled = false
	_ = n.db.SaveCharger(chs[0])
	n.box.plugIn()
	n.until(at(29, 6, 0))
	if n.box.starts > 0 {
		t.Fatal("en slået fra-ladeboks blev startet")
	}
}

// Bil sat i kort før afgang giver besked om et mål, den aldrig kunne nå.
func TestFaultPlugJustBeforeDeadline(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(29, 5, 0), fakeCar{soc: 40}, nightPrices(2), nil)
	n.until(at(29, 6, 8))
	n.box.plugIn()
	n.until(at(29, 6, 30))
	n.noAlerts()
}

// Tilfældige nætter med uro: udfald, tomme svar, nye priser hvert kvarter, genstarter, forsinket batteriprocent, ændret mål/afgang.
func TestFaultFuzz(t *testing.T) {
	for i := 0; i < 12; i++ {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			r := rand.New(rand.NewSource(int64(5000 + i)))
			p := nightPrices(int64(100 + i))
			ready := []string{"06:15", "07:00", "05:20", "06:05", "08:40"}[r.Intn(5)]
			target := []float64{80, 90, 100}[r.Intn(3)]
			n := newNight(t, at(28, 16+r.Intn(6), r.Intn(60)), fakeCar{soc: 15 + r.Float64()*50, limit: target, startLag: time.Duration(r.Intn(240)) * time.Second}, p,
				func(v *domain.Vehicle) { v.ReadyBy, v.TargetSoc = ready, target })
			n.every = time.Duration(1+r.Intn(20)) * time.Minute
			n.box.plugIn()
			var offTil, blankTil time.Time
			edits := 0
			var h, m int
			fmt.Sscanf(ready, "%d:%d", &h, &m)
			n.until(at(29, h, m), func() {
				if r.Intn(500) == 0 {
					offTil = n.now.Add(time.Duration(r.Intn(20)) * time.Minute)
				}
				if r.Intn(400) == 0 {
					blankTil = n.now.Add(time.Duration(r.Intn(90)) * time.Second)
				}
				n.box.mu.Lock()
				n.box.offline, n.box.blank = n.now.Before(offTil), n.now.Before(blankTil)
				n.box.mu.Unlock()
				if n.now.Minute()%15 == 0 && n.now.Second() < 10 {
					q := append([]domain.PriceSlot{}, p...)
					for k := range q {
						q[k].Price += r.Float64()*0.2 - 0.1
					}
					n.eng.mu.Lock()
					n.eng.priceSlots = q
					n.eng.mu.Unlock()
				}
				if r.Intn(900) == 0 {
					n.boot(p)
				}
				if edits < 1 && i%3 == 0 && n.box.charging {
					edits++
					n.edit(func(v *domain.Vehicle) { v.ReadyBy = "05:45" })
				}
			})
			if n.box.starts > 2 || n.box.stops > 1 || n.box.car.soc < target-2 {
				t.Errorf("ready=%s mål=%.0f starter=%d stop=%d soc=%.1f skift=%d\n%s", ready, target, n.box.starts, n.box.stops, n.box.car.soc, n.box.toggles, n.dump())
			}
			n.until(at(29, h, m).Add(2 * time.Hour))
			for _, a := range n.alerts {
				if !strings.Contains(a, "færdigladet") && !strings.Contains(a, "svarer ikke") {
					t.Errorf("besked: %s", a)
				}
			}
		})
	}
}

// Runden og kald fra telefonen samtidig. Køres med -race.
func TestFaultRace(t *testing.T) {
	n := newNight(t, at(28, 23, 50), fakeCar{soc: 40}, nightPrices(2), nil)
	fixed := time.Now()
	n.eng.clock = func() time.Time { return fixed }
	n.box.now = fixed
	n.box.plugIn()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	run := func(f func(i int)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; ctx.Err() == nil; i++ {
				f(i)
			}
		}()
	}
	ch, _ := n.db.ListChargers()
	run(func(int) { n.eng.Tick(ctx) })
	run(func(i int) {
		_, _ = n.eng.SendZaptecCommand(ctx, "boks", []string{"start", "stop"}[i%2], nil, "t")
		_, _ = n.eng.SendVehicleCommand(ctx, "bil", []string{"charge_start", "charge_stop"}[i%2], nil, "t")
	})
	run(func(i int) {
		v, err := n.db.ListVehicles()
		if err == nil && len(v) > 0 {
			v[0].ChargeMode = []domain.ChargeMode{domain.ModeNow, domain.ModePause, domain.ModeSmart}[i%3]
			_ = n.db.SaveVehicle(v[0])
		}
		time.Sleep(time.Millisecond)
	})
	run(func(i int) {
		n.eng.ReloadCharger("boks")
		n.eng.SetMaxCurrent(ctx, ch[0], "t")
		time.Sleep(3 * time.Millisecond)
	})
	run(func(i int) {
		max := 1.0
		_, _ = n.eng.StartGuestCharge(ctx, GuestStartRequest{ChargerID: "boks", MaxKwh: &max}, "t")
		_, _ = n.eng.StopGuestCharge(ctx, "t", "")
		time.Sleep(5 * time.Millisecond)
	})
	run(func(i int) {
		_ = n.eng.State()
		_ = n.eng.GuestState()
		n.eng.ReloadHA("", "")
		time.Sleep(time.Millisecond)
	})
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(40 * time.Second):
		t.Fatal("deadlock")
	}
}

// Som DryRunToLive: hvornår går bilen i gang, og hvad med "Lad nu"?
func TestFaultDryRunWhen(t *testing.T) {
	for _, m := range []domain.ChargeMode{domain.ModeSmart, domain.ModeNow} {
		t.Run(string(m), func(t *testing.T) {
			n := newNight(t, at(28, 21, 0), fakeCar{soc: 40}, nightPrices(2), func(v *domain.Vehicle) { v.ChargeMode = m })
			_ = n.db.SetSetting("dry_run", "1")
			n.box.plugIn()
			n.until(at(28, 22, 0))
			if m == domain.ModeSmart {
				n.until(n.planStart().Add(30 * time.Minute))
			}
			_ = n.db.SetSetting("dry_run", "0")
			live := n.now
			var on time.Time
			n.until(at(29, 6, 15), func() {
				if on.IsZero() && n.box.charging {
					on = n.now
				}
			})
			if on.IsZero() || on.Sub(live) > 15*time.Minute {
				t.Fatalf("live %s, bilen i gang %s, soc=%.0f beskeder=%v", live.In(cph).Format("15:04"), on.In(cph).Format("15:04"), n.box.car.soc, n.alerts)
			}
		})
	}
}
