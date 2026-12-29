package engine

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
	"github.com/MRDonnii/evledger-v2/internal/store"
)

// Kablet tages ud, mens bilen sover. Bilens egen melding er fra før og siger stadig "kabel i", men ladeboksen ved bedre.
func TestCableOutWhileCarSleeps(t *testing.T) {
	n := newNight(t, at(28, 18, 0), fakeCar{soc: 80, limit: 80}, nightPrices(2), func(v *domain.Vehicle) { v.TargetSoc, v.APIDriver = 80, "tesla_owner" })
	n.box.plugIn()
	n.until(n.now.Add(time.Minute))
	if !n.eng.State().Vehicles[0].Vehicle.Plugged {
		t.Fatal("kablet sidder i, men vises ikke")
	}
	v := n.vehicle()
	v.Plugged, v.Charging = true, true
	if err := n.db.UpdateVehicleLive(v); err != nil {
		t.Fatal(err)
	}
	home := true
	if err := n.db.SaveVehicleTelemetry(domain.VehicleTelemetry{VehicleID: "bil", IsHome: &home, ShiftState: "P",
		Details: &domain.VehicleDetails{ChargePortOpen: true, ChargePortLatch: "Engaged", ChargingState: "Complete"}}); err != nil {
		t.Fatal(err)
	}
	n.box.unplug()
	n.until(n.now.Add(time.Minute))
	got := n.eng.State().Vehicles[0]
	if got.Vehicle.Plugged || got.Vehicle.Charging || n.vehicle().Plugged {
		t.Fatalf("kablet er ude, men vises stadig: %+v", got.Vehicle)
	}
	if got.Telemetry != nil && got.Telemetry.Details != nil && got.Telemetry.Details.ChargePortOpen {
		t.Fatal("ladeporten vises stadig åben")
	}
}

// Den kørte vej gemmes sammen med turen og kan hentes til kortet.
func TestTripRouteIsSaved(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "r.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	st := NewSessionTracker()
	t0 := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	step := func(i int, gear string, km float64) {
		tel := telAt(55.5+km/111, 10.5, gear)
		odo := 1000 + km
		tel.OdometerKm = &odo
		now := t0.Add(time.Duration(i) * 5 * time.Second)
		st.ObserveVehicle(db, now, domain.Vehicle{ID: "v1", Name: "Bil"}, *tel, false)
		st.ObserveRoute(now, "v1", tel)
	}
	for i := 0; i <= 60; i++ {
		step(i, "D", float64(i)*0.1)
	}
	for i := 61; i < 100; i++ {
		step(i, "P", 6)
	}
	trips, _ := db.ListTrips(10)
	if err := db.AttachTripRoutes(trips); err != nil || len(trips) != 1 {
		t.Fatalf("ture: %v %v", trips, err)
	}
	if r := trips[0].Route; len(r) < 50 || r[0][0] != 55.5 {
		t.Fatalf("vejen er ikke gemt: %v", r)
	}
}
