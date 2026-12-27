package engine

import (
	"testing"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
	"github.com/MRDonnii/evledger-v2/internal/store"
)

func TestGuestChargeSessionSavesAsGuestWithOverridePrice(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	st := NewSessionTracker()
	ch := domain.Charger{ID: "ch1", Name: "Zaptec", Driver: "zaptec", MaxCurrentA: 16, Phases: 3, Enabled: true}
	now := time.Now().UTC()
	guestPrice := 2.50

	// 1. Start gæsteladning (veh = nil, guestLabel = "Søren")
	st.ObserveCharger(db, now, ch, domain.ChargerTelemetry{
		ChargerID: "ch1", State: domain.ChargerCharging, Online: true, PowerW: 11000, CurrentA: 16, EnergyKwh: 0, UpdatedAt: now,
	}, "sid-g1", nil, &guestPrice, "DKK", false, "Søren")

	// 2. Lever 10 kWh til 2,50 kr/kWh = 25,00 kr
	st.ObserveCharger(db, now.Add(30*time.Minute), ch, domain.ChargerTelemetry{
		ChargerID: "ch1", State: domain.ChargerCharging, Online: true, PowerW: 11000, CurrentA: 16, EnergyKwh: 10.0, UpdatedAt: now.Add(30 * time.Minute),
	}, "sid-g1", nil, &guestPrice, "DKK", false, "Søren")

	kwh, cost, active := st.ActiveStats("ch1")
	if !active || kwh != 10.0 || cost != 25.0 {
		t.Fatalf("forventede aktiv 10.0 kWh / 25.0 kr, fik active=%v kwh=%.2f cost=%.2f", active, kwh, cost)
	}

	// 3. Afslut gæstesession og verificér at den gemmes i SQLite med kind="guest" og nul vehicle_id
	fin := st.ForceFinalizeCharger(db, "ch1", now.Add(35*time.Minute))
	if fin == nil {
		t.Fatalf("forventede afsluttet gæstesession")
	}
	if fin.Kind != "guest" || fin.VehicleID != "" || fin.VehicleName != "Gæst · Søren" {
		t.Fatalf("forkert gæstesession: %+v", fin)
	}
	sessions, err := db.ListSessions(10)
	if err != nil || len(sessions) != 1 || sessions[0].Kind != "guest" || sessions[0].Cost != 25.0 {
		t.Fatalf("session ikke korrekt gemt i DB: %+v (err=%v)", sessions, err)
	}
}
