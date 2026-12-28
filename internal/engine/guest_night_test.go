package engine

import (
	"context"
	"strings"
	"testing"
	"time"
)

// Gæsten trækker kablet ud (standard: autostop). Kvitteringen skal komme med kWh.
func TestGuestNightUnplugReceipt(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 20, 0), fakeCar{soc: 40}, nightPrices(1), nil)
	n.until(at(28, 20, 1))
	if _, err := n.eng.StartGuestCharge(context.Background(), GuestStartRequest{GuestName: "Per"}, "john"); err != nil {
		t.Fatal(err)
	}
	n.box.plugIn()
	n.until(at(28, 21, 0))
	n.box.unplug()
	n.until(at(28, 21, 10), func() { time.Sleep(2 * time.Millisecond) })
	sess, _ := n.db.ListSessions(10)
	ev, _ := n.db.ListEvents(60)
	msg := ""
	for _, e := range ev {
		if strings.Contains(e.Message, "Gæsteladning afsluttet") {
			msg = e.Message
		}
	}
	for _, s := range sess {
		t.Logf("session %s %.2f kWh", s.VehicleName, s.Kwh)
	}
	t.Logf("log: %q", msg)
	if !strings.Contains(msg, "kWh") {
		t.Errorf("kvittering uden kWh/pris (ingen telefonbesked): %q", msg)
	}
	t.Log(n.dump())
}

// Gæsteladning startet med bilen i: hvor mange kommandoer?
func TestGuestNightStartPlugged(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 20, 0), fakeCar{soc: 100, limit: 100, startLag: 30 * time.Second}, nightPrices(1), nil)
	n.box.car.soc = 40
	n.box.car.limit = 100
	n.box.plugIn()
	n.until(at(28, 20, 2))
	n.box.log = nil
	n.box.starts, n.box.stops = 0, 0
	if _, err := n.eng.StartGuestCharge(context.Background(), GuestStartRequest{}, "john"); err != nil {
		t.Fatal(err)
	}
	n.until(at(28, 20, 30))
	if n.box.starts != 1 || n.box.stops != 0 {
		t.Fatalf("starter=%d stop=%d\n%s", n.box.starts, n.box.stops, strings.Join(n.box.log, "\n"))
	}
	// Gæsten stoppes: ét stop, og husets egen plan rører ikke gæstens bil bagefter.
	if _, err := n.eng.StopGuestCharge(context.Background(), "john", ""); err != nil {
		t.Fatal(err)
	}
	n.until(at(29, 7, 0))
	if n.box.starts != 1 || n.box.stops != 1 {
		t.Fatalf("efter stop: starter=%d stop=%d\n%s", n.box.starts, n.box.stops, strings.Join(n.box.log, "\n"))
	}
}

// Ustabil sky: boksen er væk 20 min, tilbage 5 min, hele natten. Højst én besked.
func TestNightOfflineAlertRepeats(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 20, 0), fakeCar{soc: 20}, nightPrices(1), nil)
	n.box.plugIn()
	n.until(at(28, 20, 10))
	for n.now.Before(at(29, 6, 0)) {
		n.box.offline = true
		n.until(n.now.Add(20 * time.Minute))
		n.box.offline = false
		n.until(n.now.Add(5 * time.Minute))
	}
	c := 0
	for _, a := range n.alerts {
		if strings.Contains(a, "svarer ikke") {
			c++
		}
	}
	t.Log(strings.Join(n.alerts, "\n"))
	if c > 1 {
		t.Errorf("%d ens beskeder på én nat", c)
	}
}

// Ét kort udfald, hvor skyen siger "tom boks", må ikke afslutte gæsten og sende stop.
func TestGuestNightBlink(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 20, 0), fakeCar{soc: 40}, nightPrices(1), nil)
	n.box.plugIn()
	n.until(at(28, 20, 1))
	if _, err := n.eng.StartGuestCharge(context.Background(), GuestStartRequest{}, "john"); err != nil {
		t.Fatal(err)
	}
	n.until(at(28, 20, 30))
	n.box.mu.Lock()
	n.box.mode = "1"
	n.box.mu.Unlock()
	end := n.now.Add(30 * time.Second)
	n.until(end, func() { time.Sleep(2 * time.Millisecond) })
	n.box.mu.Lock()
	n.box.mode = "3"
	n.box.mu.Unlock()
	n.until(at(28, 21, 0), func() { time.Sleep(time.Millisecond) })
	if n.eng.GuestState() == nil || n.box.stops != 0 {
		t.Errorf("gæst aktiv=%v stop=%d\n%s", n.eng.GuestState() != nil, n.box.stops, strings.Join(n.box.log, "\n"))
	}
}

// Kort gæsteladning (under 2 kWh) stoppes: de kWh må ikke også ende på husets bil.
func TestGuestNightShortDouble(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 20, 0), fakeCar{soc: 40}, nightPrices(1), nil)
	n.until(at(28, 20, 1))
	if _, err := n.eng.StartGuestCharge(context.Background(), GuestStartRequest{}, "john"); err != nil {
		t.Fatal(err)
	}
	n.box.plugIn()
	n.until(at(28, 20, 9))
	if _, err := n.eng.StopGuestCharge(context.Background(), "john", ""); err != nil {
		t.Fatal(err)
	}
	n.until(at(28, 21, 0))
	n.box.unplug()
	n.until(at(28, 21, 10))
	sess, _ := n.db.ListSessions(10)
	sum := 0.0
	for _, s := range sess {
		sum += s.Kwh
		t.Logf("session %q kind=%s %.3f kWh", s.VehicleName, s.Kind, s.Kwh)
	}
	if sum > n.box.energy+0.05 {
		t.Errorf("regnskab %.2f kWh, måler %.2f kWh", sum, n.box.energy)
	}
}
