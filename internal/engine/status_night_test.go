package engine

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
)

// says læser statussætningen, som den vises, og tjekker, at bil og ladeboks siger det samme.
func (n *night) says(code, button string, words ...string) {
	n.t.Helper()
	st := n.eng.State()
	got := st.Vehicles[0].Status
	if got.Code != code || got.Button != button {
		n.t.Fatalf("kl. %s: fik %+v, ventet %s/%s\n%s", n.now.In(cph).Format("15:04"), got, code, button, n.dump())
	}
	for _, w := range words {
		if !strings.Contains(got.Text, w) {
			n.t.Fatalf("kl. %s: %q mangler %q", n.now.In(cph).Format("15:04"), got.Text, w)
		}
	}
	if st.Chargers[0].Status != got || st.Chargers[0].StatusExplain != got.Text {
		n.t.Fatalf("bil og ladeboks er ikke enige: %+v / %+v", got, st.Chargers[0])
	}
}

func (n *night) press(m domain.ChargeMode) {
	n.edit(func(v *domain.Vehicle) { v.ChargeMode = m })
	n.eng.UserChoseMode("bil")
	n.tick()
}

func (n *night) untilCharging() {
	n.t.Helper()
	for i := 0; !n.box.charging; i++ {
		if i > 5000 {
			n.t.Fatalf("bilen kom ikke i gang\n%s", n.dump())
		}
		n.tick()
	}
	n.tick()
}

func (n *night) wait(d time.Duration) { n.until(n.now.Add(d)) }

func TestStatusNightWholePlan(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 20, 0), fakeCar{soc: 50, startLag: time.Minute}, nightPrices(2), nil)
	n.every = time.Minute
	n.wait(time.Minute)
	n.says("not_plugged", "smart", "Ikke sat til. Sæt kablet i, så lader bilen kl. ", "og er på 100 % kl. 06:15.")
	n.box.plugIn()
	n.wait(3 * time.Minute) // En tom boks spørges kun hvert andet minut
	b := n.eng.State().Vehicles[0].Blocks[0]
	n.says("waiting_cheap", "smart", "Venter på billig strøm. Lader kl. "+b.Start.In(cph).Format("15:04")+"–", "100 % kl. 06:15. Ca. ")
	for n.box.starts == 0 {
		n.tick()
	}
	n.says("starting", "smart", "Starter")
	n.untilCharging()
	n.says("scheduled_charging", "smart", "Lader nu, fordi strømmen er billig. Færdig ca. kl. ", "på 100 %.")
	n.wait(10 * time.Minute)
	n.says("scheduled_charging", "smart")

	n.box.mu.Lock()
	n.box.offline = true
	n.box.mu.Unlock()
	n.wait(2 * time.Minute)
	n.says("offline", "smart", "Ladeboksen svarer ikke.")
	n.box.mu.Lock()
	n.box.offline = false
	n.box.mu.Unlock()
	n.wait(time.Minute)
	n.says("scheduled_charging", "smart")

	n.until(at(29, 6, 0))
	n.says("target_reached", "smart", "Færdig. Bilen er på 100 %.")
	if a := n.eng.State().Vehicles[0].Activity; a.Code != "finished" || a.Label != "Færdig. Bilen er på 100 %." {
		t.Fatalf("aktivitet: %+v", a)
	}
	n.box.unplug()
	n.wait(2 * time.Minute)
	n.says("not_plugged", "smart", "så den behøver ikke lade.")
	n.want(1, 0, 98)
	ev, _ := n.db.ListEvents(500)
	c := 0
	for _, e := range ev {
		if e.Category == "status" {
			c++
		}
	}
	if c < 4 || c > 8 {
		t.Fatalf("%d statuslinjer i loggen\n%s", c, n.dump())
	}
}

func TestStatusNightStopAndBack(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 20, 0), fakeCar{soc: 40}, nightPrices(2), nil)
	n.box.plugIn()
	n.untilCharging()
	n.wait(10 * time.Minute)
	n.press(domain.ModePause)
	n.says("stopping", "stop", "Stopper")
	n.wait(3 * time.Minute)
	n.says("stopped", "stop", "Du har stoppet ladningen.")
	if a := n.eng.State().Vehicles[0].Activity; a.Code != "plugged_idle" {
		t.Fatalf("aktivitet efter stop: %+v", a)
	}
	n.press(domain.ModeSmart)
	n.wait(30 * time.Second)
	n.says("starting", "smart", "Starter om et par minutter. Ladeboksen skal have lidt ro")
	n.wait(150 * time.Second)
	n.untilCharging()
	n.says("scheduled_charging", "smart")

	// Et stop som kommando midt i planen lyser også på Stop, selv om tilstanden er smart
	cmdT(t, n, "stop")
	n.wait(3 * time.Minute)
	n.says("stopped", "stop", "Du har stoppet ladningen.")
	n.box.unplug()
	n.wait(2 * time.Minute)
	n.says("not_plugged", "smart")
}

func TestStatusNightChargeNow(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 17, 0), fakeCar{soc: 70}, nightPrices(2), func(v *domain.Vehicle) { v.TargetSoc = 80 })
	n.every = time.Minute
	n.box.plugIn()
	n.wait(3 * time.Minute) // En tom boks spørges kun hvert andet minut
	n.press(domain.ModeNow)
	n.says("starting", "now", "Starter")
	n.untilCharging()
	n.says("charging_now", "now", "Lader nu til 80 %, fordi du trykkede Lad nu.")
	n.until(at(28, 19, 0))
	n.says("target_reached", "smart", "Færdig. Bilen er på 80 %.")
	if m := n.vehicle().ChargeMode; m != domain.ModeSmart {
		t.Fatalf("tilstand: %s", m)
	}
}

// Mens gæsten lader, og så længe gæstens kabel sidder i, må husets egen bil ikke se ud, som om den er sat til.
func TestStatusNightGuest(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 20, 0), fakeCar{soc: 40}, nightPrices(2), nil)
	n.tick()
	if _, err := n.eng.StartGuestCharge(context.Background(), GuestStartRequest{GuestName: "Per"}, "t"); err != nil {
		t.Fatal(err)
	}
	notMine := func() {
		t.Helper()
		if v := n.eng.State().Vehicles[0]; v.Vehicle.Plugged || v.Vehicle.Charging || v.Activity.Code == "charging" {
			t.Fatalf("gæstens bil vises som husets egen: %+v %+v", v.Vehicle, v.Activity)
		}
	}
	n.tick()
	n.says("guest_ready", "", "Klar til gæst.")
	if !n.eng.CableOut(context.Background(), "bil") {
		t.Fatal("husets egen bil sidder ikke i")
	}
	n.box.plugIn()
	n.untilCharging()
	n.says("guest_charging", "", "Gæst lader.")
	notMine()
	if id := n.eng.pluggedCharger("bil"); id != "" {
		t.Fatalf("et stop til husets egen bil ville ramme gæsten på %s", id)
	}
	n.wait(10 * time.Minute)
	if _, err := n.eng.StopGuestCharge(context.Background(), "t", ""); err != nil {
		t.Fatal(err)
	}
	n.tick()
	n.says("guest_hold", "")
	n.wait(3 * time.Minute)
	n.says("guest_hold", "", "tryk Smart")
	notMine()
	n.eng.UserChoseMode("bil")
	n.tick()
	n.says("waiting_cheap", "smart")
	if !n.eng.State().Vehicles[0].Vehicle.Plugged {
		t.Fatal("efter Smart er det igen husets egen bil")
	}
}

func TestStatusNightCarWillNotStart(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 21, 0), fakeCar{soc: 40, ignoreStarts: 9}, nightPrices(2), nil)
	n.box.plugIn()
	for n.box.starts < 2 {
		n.tick()
	}
	n.says("starting", "smart")
	n.wait(3 * time.Minute)
	n.says("start_failed", "smart", "tryk Lad nu")
}

func TestStatusNightDryRun(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 21, 0), fakeCar{soc: 40}, nightPrices(2), nil)
	_ = n.db.SetSetting("dry_run", "1")
	n.box.plugIn()
	n.until(at(29, 6, 0), func() {
		vv := n.eng.State().Vehicles[0]
		if !strings.HasPrefix(vv.Status.Text, "Prøvekørsel – intet bliver sendt. ") || vv.ShadowDecision != vv.Status.Text || vv.Status.Code == "start_failed" {
			t.Fatalf("%+v / %q", vv.Status, vv.ShadowDecision)
		}
	})
	if len(n.box.log) != 0 {
		t.Fatalf("der blev sendt noget: %v", n.box.log)
	}
}

// To biler og én boks uden valgt bil: ingen af dem må vises som sat til.
func TestStatusNightNoCarChosen(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 21, 0), fakeCar{soc: 40}, nightPrices(2), nil)
	_ = n.db.SaveVehicle(domain.Vehicle{ID: "bil2", Name: "Anden", CapacityKwh: 60, ChargeMode: domain.ModeSmart, DefaultChargeMode: "smart", TargetSoc: 80, ReadyBy: "07:00", APIDriver: "manual"})
	chs, _ := n.db.ListChargers()
	chs[0].ActiveVehicleID = ""
	_ = n.db.SaveCharger(chs[0])
	n.box.plugIn()
	n.box.mode, n.box.openAt = "3", n.now
	n.every = 100 * time.Hour
	n.seenAt = n.now
	n.wait(time.Minute)
	st := n.eng.State()
	for _, vv := range st.Vehicles {
		if vv.Status.Code != "no_vehicle" || vv.Vehicle.Plugged || vv.Activity.Code == "charging" || vv.Activity.Code == "plugged_idle" {
			t.Fatalf("%s: %+v %+v", vv.Vehicle.Name, vv.Status, vv.Activity)
		}
	}
	if st.Chargers[0].Status.Code != "no_vehicle" {
		t.Fatalf("%+v", st.Chargers[0].Status)
	}
}

// Tur torsdag gemt mandag: tirsdag morgen er bilen klar som altid, og turen overtager først det sidste døgn.
func TestNightTripDaysAhead(t *testing.T) {
	t.Parallel()
	full := 100.0
	n := newNight(t, at(27, 20, 0), fakeCar{soc: 50, limit: 80}, nightPrices(2), func(v *domain.Vehicle) {
		v.TargetSoc = 80
		v.OneTimeDeadline, v.OneTimeTargetSoc = at(29, 9, 0).Format(time.RFC3339), &full
	})
	n.every = time.Minute
	n.box.plugIn()
	n.wait(3 * time.Minute) // En tom boks spørges kun hvert andet minut
	n.says("waiting_cheap", "smart", "80 % kl. 06:15")
	n.until(at(28, 6, 15))
	n.want(1, 0, 79.5)
	n.says("target_reached", "smart")
	n.box.car.limit = 100
	n.until(at(28, 20, 0))
	n.says("waiting_trip", "smart", "til din tur", "100 % tirsdag kl. 09:00")
	n.until(at(29, 9, 0))
	n.want(2, 0, 98)
	// Turen forsvinder af sig selv, også med kablet i
	n.until(at(29, 10, 1))
	if v := n.vehicle(); v.OneTimeDeadline != "" || v.OneTimeTargetSoc != nil {
		t.Fatalf("turen hænger ved: %q", v.OneTimeDeadline)
	}
}

// Med prisgrænse må sætningen ikke love mere, end grænsen giver lov til.
func TestStatusNightPriceCap(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 20, 0), fakeCar{soc: 20}, nightPrices(6), func(v *domain.Vehicle) {
		v.ChargeMode, v.DefaultChargeMode, v.PriceCap, v.TargetSoc = domain.ModePriceCap, "price_cap", 0.5, 80
	})
	n.box.plugIn()
	n.wait(3 * time.Minute)
	n.says("waiting_cheap", "smart", "04:30–05:00 og er på ca. 28 %")
	n.untilCharging()
	n.says("scheduled_charging", "smart", "Det varer til kl. 05:00, hvor prisen går over 0,50 kr.")
	n.until(at(29, 5, 5))
	n.says("price_too_high", "smart", "Hæv prisen i Ladeplan, eller tryk Lad nu.")
}

// Gæstens bil bliver fyldt op og holder selv op. Så må der ikke stå, at den ikke vil lade.
func TestStatusNightGuestCarFull(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 20, 0), fakeCar{soc: 90, limit: 92}, nightPrices(2), nil)
	n.tick()
	if _, err := n.eng.StartGuestCharge(context.Background(), GuestStartRequest{GuestName: "Per"}, "t"); err != nil {
		t.Fatal(err)
	}
	n.box.plugIn()
	n.untilCharging()
	n.until(at(28, 21, 0), func() {
		if st := n.eng.State().Chargers[0].Status; st.Code == "start_failed" || strings.Contains(st.Text, "vil ikke lade") {
			n.t.Fatalf("kl. %s: %+v", n.now.In(cph).Format("15:04"), st)
		}
	})
	n.says("guest_ready", "", "den er nok fyldt op")
}

// Prisgrænsen er en indstilling. Den må hverken ophæve et stop eller lade gæstens bil på husets plan.
func TestNightPriceLimitKeepsStopAndGuest(t *testing.T) {
	t.Parallel()
	limit := func(n *night, m domain.ChargeMode) {
		n.edit(func(v *domain.Vehicle) { v.ChargeMode, v.DefaultChargeMode = m, string(m) })
	}
	n := newNight(t, at(28, 21, 0), fakeCar{soc: 40}, nightPrices(2), nil)
	n.box.plugIn()
	n.untilCharging()
	n.wait(20 * time.Minute)
	if _, err := n.eng.SendZaptecCommand(context.Background(), "boks", "stop", nil, "test"); err != nil {
		t.Fatal(err)
	}
	n.wait(3 * time.Minute)
	n.says("stopped", "stop")
	for _, m := range []domain.ChargeMode{domain.ModePriceCap, domain.ModeSmart, domain.ModePriceCap} {
		limit(n, m)
		n.wait(10 * time.Minute)
		n.says("stopped", "stop")
	}
	n.until(at(29, 6, 0))
	n.want(1, 1, 40)
	n.press(domain.ModeSmart)
	n.wait(3 * time.Minute)
	if got := n.eng.State().Vehicles[0].Status; got.Button != "smart" {
		t.Fatalf("Smart ophævede ikke stoppet: %+v", got)
	}

	g := newNight(t, at(28, 20, 0), fakeCar{soc: 40}, nightPrices(2), nil)
	g.tick()
	if _, err := g.eng.StartGuestCharge(context.Background(), GuestStartRequest{GuestName: "Per"}, "t"); err != nil {
		t.Fatal(err)
	}
	g.box.plugIn()
	g.untilCharging()
	g.wait(10 * time.Minute)
	if _, err := g.eng.StopGuestCharge(context.Background(), "t", ""); err != nil {
		t.Fatal(err)
	}
	g.wait(3 * time.Minute)
	limit(g, domain.ModePriceCap)
	g.until(at(29, 6, 0))
	g.says("guest_hold", "")
	g.want(1, 1, 40)
}

// Et gammelt "off" fra før 2.0.0-beta.24 slutter også, når kablet tages ud, som sætningen lover.
func TestOldOffEndsWhenUnplugged(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 20, 0), fakeCar{soc: 40}, nightPrices(2), func(v *domain.Vehicle) { v.ChargeMode = domain.ModeOff })
	n.box.plugIn()
	n.until(at(29, 1, 0))
	n.want(0, 0, 40)
	n.box.unplug()
	n.wait(5 * time.Minute)
	if m := n.vehicle().ChargeMode; m != domain.ModeSmart {
		t.Fatalf("tilstand efter frakobling: %s", m)
	}
}
