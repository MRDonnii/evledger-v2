package engine

// Fejl fundet, da motoren blev kørt gennem tusindvis af tilfældige døgn. Prøverne holder dem rettet.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
)

func (n *night) told(words string) bool {
	for _, a := range n.alerts {
		if strings.Contains(a, words) {
			return true
		}
	}
	return false
}

// Bilen kom ikke i gang på Lad nu. Der står "tryk Lad nu", så et nyt tryk skal også give et nyt forsøg.
func TestFoundPressChargeNowAgain(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 13, 0), fakeCar{soc: 50, ignoreStarts: 2}, nightPrices(2), nil)
	n.box.plugIn()
	n.wait(3 * time.Minute)
	n.press(domain.ModeNow)
	n.wait(20 * time.Minute)
	n.says("start_failed", "now", "tryk Lad nu")
	n.press(domain.ModeNow)
	n.wait(10 * time.Minute)
	if !n.box.charging {
		t.Fatalf("starter=%d, bilen lader ikke efter et nyt tryk på Lad nu\n%s", n.box.starts, n.dump())
	}
}

// Kablet tages ud og sættes i igen, og der trykkes straks. Trykket gælder den nye tilslutning.
func TestFoundPressRightAfterReplug(t *testing.T) {
	for _, m := range []domain.ChargeMode{domain.ModeNow, domain.ModePause} {
		t.Run(string(m), func(t *testing.T) {
			t.Parallel()
			for ph := 0; ph < 6; ph++ {
				n := newNight(t, at(28, 13, 0), fakeCar{soc: 50}, nightPrices(2), nil)
				n.box.plugIn()
				n.wait(20*time.Minute + time.Duration(ph*10)*time.Second)
				n.box.unplug()
				n.wait(50 * time.Second)
				n.box.plugIn()
				n.wait(10 * time.Second)
				mode := m
				if m == domain.ModePause && n.eng.CableOut(context.Background(), "bil") {
					mode = domain.ModeSmart
				}
				n.press(mode)
				n.wait(5 * time.Minute)
				if got := n.vehicle().ChargeMode; got != m {
					t.Fatalf("trykket %s blev til %s\n%s", m, got, n.dump())
				}
			}
		})
	}
}

// Ladeboksen afviser stop: brugeren skal have besked på telefonen.
func TestFoundStopRejectedTellsUser(t *testing.T) {
	for _, own := range []bool{true, false} {
		t.Run(map[bool]string{true: "stop-knap", false: "uden for planen"}[own], func(t *testing.T) {
			t.Parallel()
			n := newNight(t, at(28, 17, 0), fakeCar{soc: 20}, nightPrices(2), nil)
			n.box.plugIn()
			n.wait(4 * time.Minute)
			if own {
				n.press(domain.ModeNow)
				n.untilCharging()
				n.wait(10 * time.Minute)
				n.box.failCmds = 999
				n.press(domain.ModePause)
			} else {
				n.box.failCmds = 999
				n.box.mode, n.box.openAt = "3", n.now
			}
			n.wait(time.Hour)
			if !n.told("lader stadig") {
				t.Fatalf("ingen besked, soc=%.0f\n%s", n.box.car.soc, n.dump())
			}
		})
	}
}

// Den første start virkede ikke (eller blev afbrudt), og derefter afviser ladeboksen alt: brugeren skal have besked.
func TestFoundLaterStartRejectedTellsUser(t *testing.T) {
	for _, cut := range []bool{true, false} {
		t.Run(map[bool]string{true: "afbrudt", false: "ikke i gang"}[cut], func(t *testing.T) {
			t.Parallel()
			n := newNight(t, at(28, 20, 0), fakeCar{soc: 40}, nightPrices(2), nil)
			if !cut {
				n.box.car.ignoreStarts = 1
			}
			n.box.plugIn()
			done := false
			n.until(at(29, 5, 0), func() {
				if !done && n.box.starts == 1 && (!cut || n.box.car.soc > 50) {
					done = true
					n.box.mu.Lock()
					n.box.failCmds = 9999
					if cut {
						n.box.mode, n.box.finalStop = "5", true
					}
					n.box.mu.Unlock()
				}
			})
			if len(n.alerts) == 0 {
				t.Fatalf("kl. 05:00 soc=%.0f og ingen besked\n%s", n.box.car.soc, n.dump())
			}
		})
	}
}

// Stoppet ved målet bliver taget imod, men bilen lader videre: brugeren skal have besked.
func TestFoundTargetStopIgnoredTellsUser(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 20, 0), fakeCar{soc: 50}, nightPrices(5), func(v *domain.Vehicle) { v.TargetSoc = 80 })
	n.every = time.Minute
	n.box.plugIn()
	n.until(at(29, 8, 0), func() {
		n.box.mu.Lock()
		if n.box.stops > 0 && n.box.car.soc < 99.9 {
			n.box.mode, n.box.finalStop = "3", false
		}
		n.box.mu.Unlock()
	})
	if !n.told("lader stadig") {
		t.Fatalf("mål 80, soc=%.0f, beskeder=%v", n.box.car.soc, n.alerts)
	}
}

// Når bilen er færdig, må der ikke stå, at den er ved at starte.
func TestFoundFinishText(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 20, 0), fakeCar{soc: 60}, nightPrices(2), nil)
	n.every = 10 * time.Minute
	n.box.plugIn()
	n.untilCharging()
	wrong := time.Duration(0)
	n.until(at(29, 6, 0), func() {
		if c := n.eng.State().Vehicles[0].Status.Text; n.box.car.soc >= 100 && (strings.HasPrefix(c, "Starter") || strings.Contains(c, "vil ikke lade")) {
			wrong += 10 * time.Second
		}
	})
	if wrong > 0 {
		t.Fatalf("der stod \"Starter\" i %s, efter bilen var fuld", wrong)
	}
}

// Stoppet med en kommando (ikke knappen, så tilstanden er stadig Smart). Går bilen selv i gang igen, skal den stoppes, ligesom efter knappen.
func TestFoundCarRestartsAfterStopCommand(t *testing.T) {
	for _, button := range []bool{true, false} {
		t.Run(map[bool]string{true: "knap", false: "kommando"}[button], func(t *testing.T) {
			t.Parallel()
			n := newNight(t, at(28, 21, 0), fakeCar{soc: 30}, nightPrices(2), nil)
			n.box.plugIn()
			n.untilCharging()
			n.wait(10 * time.Minute)
			if button {
				n.press(domain.ModePause)
			} else {
				cmdT(t, n, "stop")
			}
			n.wait(30 * time.Minute)
			n.box.mu.Lock()
			n.box.mode, n.box.finalStop, n.box.openAt = "3", false, n.box.now
			n.box.mu.Unlock()
			from := n.box.car.soc
			n.wait(90 * time.Minute)
			if n.box.car.soc > from+5 {
				t.Fatalf("bilen ladede fra %.0f til %.0f %% efter brugerens stop. stop sendt=%d beskeder=%v står: %s", from, n.box.car.soc, n.box.stops, n.alerts, n.eng.State().Vehicles[0].Status.Text)
			}
		})
	}
}

// Gæsten stoppes, men ladeboksen afviser det: der må ikke bare stå, at der ventes på kablet, og brugeren skal have besked.
func TestFoundGuestStopRejectedTellsUser(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 18, 0), fakeCar{soc: 20}, nightPrices(2), nil)
	n.box.plugIn()
	n.wait(4 * time.Minute)
	if _, err := n.eng.StartGuestCharge(context.Background(), GuestStartRequest{}, "t"); err != nil {
		t.Fatal(err)
	}
	n.wait(20 * time.Minute)
	n.box.failCmds = 999
	_, _ = n.eng.StopGuestCharge(context.Background(), "t", "")
	n.wait(time.Hour)
	if st := n.eng.State().Chargers[0].Status; !n.told("lader stadig") || !strings.Contains(st.Text, "lader stadig") {
		t.Fatalf("gæstens bil lader stadig (soc=%.0f), men der står %q, beskeder=%v", n.box.car.soc, st.Text, n.alerts)
	}
}

// Priserne mangler et stykke tid, og bilen startes for at nå klar-tiden. Når priserne er tilbage,
// skal prisgrænsen gælde igen (42 minutter over grænsen, selv om teksten sagde "Det varer til kl. 22:45").
func TestFoundPriceLimitAfterOutage(t *testing.T) {
	w := rndRun(t, rndMake(21066))
	for _, v := range w.viol {
		t.Error(v)
	}
	if strings.Contains(strings.Join(w.trace, "\n"), "bilen lader stadig") {
		t.Error("besked om, at bilen lader stadig, selv om motoren selv havde startet den")
	}
}

// Klar-tid ved midnat: nægter bilen den ene nat, prøves der igen næste døgn.
func TestFoundMidnightDeadlineTriesAgain(t *testing.T) {
	for _, ready := range []string{"00:00", "01:00", "06:15"} {
		t.Run(ready, func(t *testing.T) {
			t.Parallel()
			n := newNight(t, at(27, 17, 0), fakeCar{soc: 40, ignoreStarts: 4}, nightPrices(2), func(v *domain.Vehicle) { v.ReadyBy = ready })
			n.box.plugIn()
			n.until(at(28, 2, 0))
			first := n.box.starts
			n.until(at(29, 7, 0))
			if first == 0 || first > 3 || n.box.starts == first || n.box.starts > first+3 || n.box.car.soc < 98 {
				t.Fatalf("starter første døgn=%d, i alt=%d, soc=%.0f\n%s", first, n.box.starts, n.box.car.soc, n.dump())
			}
		})
	}
}

// Bilen bliver ved med at lade efter brugerens stop, mens planen også vil lade: højst to stop i alt, og en besked.
func TestFoundStopIgnoredIsNotRepeated(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 21, 0), fakeCar{soc: 10}, nightPrices(2), nil)
	n.box.plugIn()
	n.untilCharging()
	n.wait(10 * time.Minute)
	cmdT(t, n, "stop")
	n.until(at(29, 5, 0), func() {
		n.box.mu.Lock()
		n.box.mode, n.box.finalStop = "3", false
		n.box.mu.Unlock()
	})
	if n.box.stops > 2 || !n.told("lader stadig") {
		t.Fatalf("stop=%d beskeder=%v\n%s", n.box.stops, n.alerts, n.dump())
	}
}

// Et stop huskes, også når serveren genstarter i samme øjeblik, eller prøvekørsel slås til og fra.
func TestFoundStopIsRemembered(t *testing.T) {
	prices := nightPrices(2)
	for name, after := range map[string]func(n *night){
		"genstart": func(n *night) { n.boot(prices) },
		"prøvekørsel": func(n *night) {
			_ = n.db.SetSetting("dry_run", "1")
			n.wait(5 * time.Minute)
			_ = n.db.SetSetting("dry_run", "0")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			n := newNight(t, at(28, 21, 0), fakeCar{soc: 30}, prices, nil)
			n.box.plugIn()
			n.untilCharging()
			n.wait(10 * time.Minute)
			starts := n.box.starts
			cmdT(t, n, "stop")
			after(n)
			n.wait(3 * time.Hour)
			if n.box.starts != starts || n.box.charging {
				t.Fatalf("stoppet blev glemt: starter=%d (før %d)\n%s", n.box.starts, starts, n.dump())
			}
		})
	}
}

// Lad nu og stop lige efter hinanden, før motoren har set det første tryk: det sidste gælder.
func TestFoundStopRightAfterChargeNow(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 13, 0), fakeCar{soc: 40}, nightPrices(2), nil)
	n.box.plugIn()
	n.wait(5 * time.Minute)
	v := n.vehicle()
	v.ChargeMode = domain.ModeNow
	if err := n.db.SaveVehicle(v); err != nil {
		t.Fatal(err)
	}
	n.eng.UserChoseMode(v.ID)
	cmdT(t, n, "stop")
	n.wait(time.Hour)
	if n.box.charging {
		t.Fatalf("bilen lader efter brugerens stop\n%s", n.dump())
	}
}

// Slutter en gæst under prøvekørsel, må husets plan ikke lade gæstens bil bagefter.
func TestFoundGuestEndsDuringDryRun(t *testing.T) {
	t.Parallel()
	prices := nightPrices(2)
	n := newNight(t, at(28, 18, 0), fakeCar{soc: 20}, prices, nil)
	n.box.plugIn()
	n.wait(4 * time.Minute)
	if _, err := n.eng.StartGuestCharge(context.Background(), GuestStartRequest{}, "t"); err != nil {
		t.Fatal(err)
	}
	n.wait(20 * time.Minute)
	starts := n.box.starts
	_ = n.db.SetSetting("dry_run", "1")
	n.wait(time.Minute)
	_, _ = n.eng.StopGuestCharge(context.Background(), "t", "")
	n.box.mu.Lock()
	n.box.mode, n.box.finalStop = "5", true // Gæsten har selv stoppet bilen
	n.box.mu.Unlock()
	n.wait(2 * time.Minute)
	_ = n.db.SetSetting("dry_run", "0")
	n.until(at(29, 7, 0))
	if n.box.starts != starts {
		t.Fatalf("gæstens bil blev startet af husets plan: %d → %d\n%s", starts, n.box.starts, n.dump())
	}
}

// Ladeboksens kabel er ikke bilens egen melding. Kun bilen selv kan sige, at det er dens kabel, der sidder i efter en gæst.
func TestFoundGuestCableIsNotTheHouseCar(t *testing.T) {
	t.Parallel()
	home := true
	for _, c := range []struct {
		name   string
		before func(n *night) // Før gæsten er slut
		hold   bool
	}{
		{"kun ladeboksen siger det", func(n *night) {}, true},
		{"bilen siger det selv", func(n *night) { n.eng.noteOwnPlug("bil", true, n.eng.clock()) }, false},
		{"bilen sagde det, og serveren er startet igen", func(n *night) {
			n.eng.noteOwnPlug("bil", true, n.eng.clock())
			n.boot(nightPrices(2))
			n.wait(2 * time.Minute)
		}, false},
		{"kablet har været ude siden", func(n *night) { n.eng.noteOwnPlug("bil", true, at(28, 17, 0)) }, true},
		{"bilen siger nej", func(n *night) {
			n.eng.noteOwnPlug("bil", true, n.eng.clock())
			n.eng.noteOwnPlug("bil", false, n.eng.clock())
		}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			n := newNight(t, at(28, 18, 0), fakeCar{soc: 20}, nightPrices(2), func(v *domain.Vehicle) { v.APIDriver = "tesla_owner" })
			_ = n.db.SaveVehicleTelemetry(domain.VehicleTelemetry{VehicleID: "bil", IsHome: &home, Awake: true})
			n.wait(4 * time.Minute)
			n.box.plugIn()
			n.wait(4 * time.Minute)
			if _, err := n.eng.StartGuestCharge(context.Background(), GuestStartRequest{}, "t"); err != nil {
				t.Fatal(err)
			}
			n.wait(10 * time.Minute)
			v := n.vehicle()
			v.Plugged = true
			_ = n.db.UpdateVehicleLive(v)
			c.before(n)
			if _, err := n.eng.StopGuestCharge(context.Background(), "t", ""); err != nil {
				t.Fatal(err)
			}
			box := n.eng.linkedChargers()[0].ID
			if got := n.eng.controllerFor(box).Snapshot().GuestHold; got != c.hold {
				t.Fatalf("på hold: %v, ventede %v", got, c.hold)
			}
		})
	}
}

// Vil bilen slet ikke lade, må hvert billigt tidsrum ikke give to nye starter. Kablet ud og ind giver nye forsøg.
func TestFoundRefusingCarGetsFewStarts(t *testing.T) {
	t.Parallel()
	var prices []domain.PriceSlot
	for s := at(28, 12, 0); s.Before(at(30, 0, 0)); s = s.Add(15 * time.Minute) {
		price := 2.0
		if s.Hour()%2 == 0 && s.Minute() < 30 { // En billig halv time hver anden time
			price = 0.5
		}
		prices = append(prices, domain.PriceSlot{Start: s, End: s.Add(15 * time.Minute), Price: price})
	}
	n := newNight(t, at(28, 17, 0), fakeCar{soc: 20}, prices, func(v *domain.Vehicle) {
		v.ChargeMode, v.DefaultChargeMode, v.PriceCap = domain.ModePriceCap, "price_cap", 1
	})
	n.box.mu.Lock()
	n.box.stalled = true
	n.box.mu.Unlock()
	n.box.plugIn()
	n.until(at(29, 5, 0))
	if n.box.starts > 3 {
		t.Fatalf("%d starter til en bil, der ikke vil lade\n%s", n.box.starts, n.dump())
	}
	n.box.unplug()
	n.wait(5 * time.Minute)
	n.box.mu.Lock()
	n.box.stalled = false
	n.box.mu.Unlock()
	n.box.plugIn()
	n.until(at(29, 6, 20))
	if !n.box.charging {
		t.Fatalf("bilen lader ikke, efter at kablet har været ude\n%s", n.dump())
	}
}

// Trykkes der Stop, lige efter at kablet er taget ud, må det ikke hænge ved, når bilen sættes til om aftenen.
func TestFoundStopAfterUnplugDoesNotStick(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 15, 0), fakeCar{soc: 40}, nightPrices(2), nil)
	n.box.plugIn()
	n.wait(5 * time.Minute)
	n.box.unplug()
	n.wait(30 * time.Second)
	n.press(domain.ModePause)
	n.wait(2 * time.Hour)
	n.box.plugIn()
	n.until(at(29, 7, 0))
	if n.box.car.soc < 79 {
		t.Fatalf("bilen er kun på %.0f %%\n%s", n.box.car.soc, n.dump())
	}
}
