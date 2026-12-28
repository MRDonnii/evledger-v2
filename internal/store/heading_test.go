package store_test

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/MRDonnii/evledger-v2/internal/domain"
	"github.com/MRDonnii/evledger-v2/internal/store"
)

// En database fra før heading-kolonnen skal opgraderes uden at miste den gemte telemetri.
func TestHeadingMigrationKeepsExistingTelemetry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	open := func() *store.DB {
		t.Helper()
		db, err := store.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		return db
	}
	db := open()
	if err := db.SaveVehicle(domain.Vehicle{ID: "v1", Name: "TestEV"}); err != nil {
		t.Fatal(err)
	}
	odo := 1234.5
	if err := db.SaveVehicleTelemetry(domain.VehicleTelemetry{VehicleID: "v1", OdometerKm: &odo}); err != nil {
		t.Fatal(err)
	}
	db.Close()

	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`ALTER TABLE vehicle_telemetry DROP COLUMN heading`, `DELETE FROM schema_migrations WHERE version = 4`} {
		if _, err := raw.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	raw.Close()

	db = open()
	tel, err := db.GetVehicleTelemetry("v1")
	if err != nil || tel == nil || tel.OdometerKm == nil || *tel.OdometerKm != odo || tel.Heading != nil {
		t.Fatalf("gammel telemetri gik tabt: %+v (%v)", tel, err)
	}
	hdg := 182.0
	tel.Heading = &hdg
	if err := db.SaveVehicleTelemetry(*tel); err != nil {
		t.Fatal(err)
	}
	db.Close()

	db = open()
	defer db.Close()
	if tel, err = db.GetVehicleTelemetry("v1"); err != nil || tel.Heading == nil || *tel.Heading != 182 {
		t.Fatalf("heading overlevede ikke genstart: %+v (%v)", tel, err)
	}
}
