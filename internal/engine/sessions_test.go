package engine

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
	"github.com/MRDonnii/evledger-v2/internal/store"
)

func TestSessionTrackerRecordsChargeWithSocAndCost(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	st := NewSessionTracker()
	ch := domain.Charger{ID: "c1", Name: "TestCharger", MaxCurrentA: 16, Phases: 3}
	soc0, soc1 := 40.0, 82.0
	v := &domain.Vehicle{ID: "v1", Name: "TestEV", Soc: &soc0}
	price := 1.50
	t0 := time.Date(2026, 12, 27, 2, 0, 0, 0, time.UTC)

	// Start ladning
	st.ObserveCharger(db, t0, ch, domain.ChargerTelemetry{
		ChargerID: "c1", State: domain.ChargerCharging, Online: true, PowerW: 11000, EnergyKwh: 0.0,
	}, "sid-1", v, &price, "DKK", false)

	// Midt i ladning: +12.5 kWh
	v.Soc = &soc1
	st.ObserveCharger(db, t0.Add(68*time.Minute), ch, domain.ChargerTelemetry{
		ChargerID: "c1", State: domain.ChargerCharging, Online: true, PowerW: 11000, EnergyKwh: 12.5,
	}, "sid-1", v, &price, "DKK", false)

	// Frakoblet -> afslutter session
	fin := st.ObserveCharger(db, t0.Add(75*time.Minute), ch, domain.ChargerTelemetry{
		ChargerID: "c1", State: domain.ChargerDisconnected, Online: true, PowerW: 0, EnergyKwh: 12.5,
	}, "", v, &price, "DKK", false)

	if fin == nil {
		t.Fatal("forventede afsluttet charge_session")
	}
	if fin.Kwh != 12.5 || fin.Cost != 18.75 {
		t.Fatalf("uventet kWh/cost: %.2f kWh, %.2f kr", fin.Kwh, fin.Cost)
	}
	if fin.StartSoc == nil || *fin.StartSoc != 40.0 || fin.EndSoc == nil || *fin.EndSoc != 82.0 {
		t.Fatalf("manglende start/slut SoC: %v -> %v", fin.StartSoc, fin.EndSoc)
	}

	rows, err := db.ListSessions(10)
	if err != nil || len(rows) != 1 {
		t.Fatalf("forventede 1 gemt session i DB, fik %d (err=%v)", len(rows), err)
	}
}
