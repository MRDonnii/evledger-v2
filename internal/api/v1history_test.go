package api

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
	"github.com/MRDonnii/evledger-v2/internal/store"
)

// Hver bil skal have sine egne tal. Den bil, der aldrig har kørt, må ikke låne den andens.
func TestV1HistorieErOpdeltPaaBiler(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/h.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, id := range []string{"a", "b", "c"} {
		if err := db.SaveVehicle(domain.Vehicle{ID: id, Name: id, CapacityKwh: 60, TargetSoc: 80, ReadyBy: "07:00"}); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()
	at := func(h int) string { return now.Add(-time.Duration(h) * time.Hour).Format(time.RFC3339) }
	odoA, odoB := 5000.0, 900.0
	for i, tr := range []domain.Trip{
		{ID: "t1", VehicleID: "a", StartedAt: at(80), EndedAt: at(79), DistanceKm: 10, EndOdometerKm: &odoA},
		{ID: "t2", VehicleID: "a", StartedAt: at(60), EndedAt: at(59), DistanceKm: 20, EndOdometerKm: &odoA},
		{ID: "t3", VehicleID: "b", StartedAt: at(50), EndedAt: at(49), DistanceKm: 7, EndOdometerKm: &odoB},
	} {
		if err := db.SaveTrip(tr); err != nil {
			t.Fatal(i, err)
		}
	}
	for i, se := range []domain.ChargeSession{
		{ID: "s1", VehicleID: "a", StartedAt: at(70), EndedAt: at(69), Kwh: 30, Cost: 40, Currency: "DKK"},
		{ID: "s2", VehicleID: "b", StartedAt: at(40), EndedAt: at(39), Kwh: 5, Cost: 6, Currency: "DKK"},
	} {
		if err := db.SaveSession(se); err != nil {
			t.Fatal(i, err)
		}
	}
	rec := httptest.NewRecorder()
	(&Server{db: db}).handleV1HistorySummary(rec, nil, nil)
	type hist struct {
		Sessions   int      `json:"sessions_count"`
		Trips      int      `json:"trips_count"`
		Km         float64  `json:"total_km"`
		Kwh        float64  `json:"total_kwh"`
		Odo        *float64 `json:"odometer_km"`
		LastCharge *struct {
			Kwh float64 `json:"kwh"`
		} `json:"last_charge"`
		LastTrip *struct {
			Km float64 `json:"distance_km"`
		} `json:"last_trip"`
		Months   []domain.MonthSummary `json:"months"`
		Vehicles map[string]hist0      `json:"vehicles"`
	}
	var got hist
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Sessions != 2 || got.Trips != 3 || got.Km != 37 || got.Kwh != 35 {
		t.Errorf("samlet er forkert: %+v", got)
	}
	a, b, c := got.Vehicles["a"], got.Vehicles["b"], got.Vehicles["c"]
	if a.Sessions != 1 || a.Trips != 2 || a.Km != 30 || a.Odo == nil || *a.Odo != 5000 || a.LastCharge.Kwh != 30 || a.LastTrip.Km != 20 {
		t.Errorf("bil a: %+v", a)
	}
	if b.Sessions != 1 || b.Trips != 1 || b.Km != 7 || b.Odo == nil || *b.Odo != 900 || b.LastCharge.Kwh != 5 {
		t.Errorf("bil b: %+v", b)
	}
	if c.Sessions != 0 || c.Trips != 0 || c.Km != 0 || c.Odo != nil || c.LastCharge != nil || c.LastTrip != nil || len(c.Months) != 0 {
		t.Errorf("bil c har aldrig kørt, men viser %+v", c)
	}
}

type hist0 struct {
	Sessions   int      `json:"sessions_count"`
	Trips      int      `json:"trips_count"`
	Km         float64  `json:"total_km"`
	Odo        *float64 `json:"odometer_km"`
	LastCharge *struct {
		Kwh float64 `json:"kwh"`
	} `json:"last_charge"`
	LastTrip *struct {
		Km float64 `json:"distance_km"`
	} `json:"last_trip"`
	Months []domain.MonthSummary `json:"months"`
}
