package engine

import (
	"strings"
	"testing"
)

// Bliver bilen færdig om natten, kommer beskeden kl. 6 og kun én gang, også når serveren er genstartet imens.
func TestFinishedMessageWaitsForMorning(t *testing.T) {
	t.Parallel()
	prices := nightPrices(5)
	n := newNight(t, at(28, 20, 0), fakeCar{soc: 85}, prices, nil)
	n.box.plugIn()
	n.until(at(29, 5, 50))
	n.want(1, 0, 98)
	if len(n.alerts) != 0 {
		t.Fatalf("telefonen ringede om natten: %v", n.alerts)
	}
	if n.db.LoadRuntime(keyMorning+n.vehicle().ID) == "" {
		t.Fatalf("beskeden er ikke gemt til om morgenen\n%s", n.dump())
	}
	n.boot(prices)
	n.until(at(29, 6, 30))
	n.boot(prices)
	n.until(at(29, 9, 0))
	if len(n.alerts) != 1 || !strings.HasPrefix(n.alerts[0], "06:00") || !strings.Contains(n.alerts[0], "færdigladet") {
		t.Fatalf("beskeder: %v", n.alerts)
	}
}

// Om dagen kommer beskeden med det samme.
func TestFinishedMessageByDayIsImmediate(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 13, 0), fakeCar{soc: 92}, nightPrices(5), nil)
	v := n.vehicle()
	v.ChargeMode = "now"
	if err := n.db.SaveVehicle(v); err != nil {
		t.Fatal(err)
	}
	n.box.plugIn()
	n.until(at(28, 17, 0))
	if len(n.alerts) != 1 || !strings.Contains(n.alerts[0], "færdigladet") {
		t.Fatalf("beskeder: %v\n%s", n.alerts, n.dump())
	}
}
