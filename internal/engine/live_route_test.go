package engine

import (
	"testing"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
)

func telAt(lat, lon float64, shift string) *domain.VehicleTelemetry {
	return &domain.VehicleTelemetry{Awake: true, ShiftState: shift, Latitude: &lat, Longitude: &lon}
}

func TestLiveRouteAccumulatesFiltersAndClears(t *testing.T) {
	st := NewSessionTracker()
	t0 := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)

	if got := st.ObserveRoute(t0, "v1", telAt(55.5, 10.5, "P")); got != nil {
		t.Fatalf("parkeret bil må ikke have en rute: %v", got)
	}
	st.ObserveRoute(t0, "v1", telAt(55.5, 10.5, "D"))
	st.ObserveRoute(t0.Add(5*time.Second), "v1", telAt(55.50005, 10.5, "D")) // ca. 6 m: GPS-støj
	got := st.ObserveRoute(t0.Add(10*time.Second), "v1", telAt(55.501, 10.5, "D"))
	if len(got) != 2 || got[1][0] != 55.501 {
		t.Fatalf("forventede 2 punkter, fik %v", got)
	}

	// Kort stop beholder ruten, og efter 2 minutter er turen slut
	if got := st.ObserveRoute(t0.Add(70*time.Second), "v1", telAt(55.501, 10.5, "P")); len(got) != 2 {
		t.Fatalf("kort stop må ikke rydde ruten: %v", got)
	}
	if got := st.ObserveRoute(t0.Add(131*time.Second), "v1", telAt(55.501, 10.5, "P")); got != nil {
		t.Fatalf("ruten skal ryddes efter turen: %v", got)
	}
	if got := st.ObserveRoute(t0.Add(10*time.Minute), "v1", telAt(55.6, 10.6, "D")); len(got) != 1 {
		t.Fatalf("ny tur skal starte forfra: %v", got)
	}
}

// En lang tur udtyndes, men skal stadig gå fra start til slut.
func TestLiveRouteKeepsWholeTrip(t *testing.T) {
	st := NewSessionTracker()
	t0 := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	var got [][]float64
	for i := 0; i < 5000; i++ {
		got = st.ObserveRoute(t0.Add(time.Duration(i)*5*time.Second), "v1", telAt(50+float64(i)*0.001, 10.5, "D"))
	}
	if len(got) > liveRouteMaxPoints || len(got) < liveRouteMaxPoints/2 || got[0][0] != 50 || got[len(got)-1][0] != 50+4999*0.001 {
		t.Fatalf("turen mangler start eller slut: %d punkter (%v .. %v)", len(got), got[0], got[len(got)-1])
	}
}

func TestTickIntervalFollowsFreshDriving(t *testing.T) {
	now := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	state := func(shift string, age time.Duration) domain.DashboardState {
		tel := telAt(55.5, 10.5, shift)
		tel.UpdatedAt = now.Add(-age).Format(time.RFC3339)
		return domain.DashboardState{Vehicles: []domain.VehicleView{{}, {Telemetry: tel}}}
	}
	if got := tickInterval(state("D", 5*time.Second), now); got != 5*time.Second {
		t.Errorf("kørende bil: %v", got)
	}
	if got := tickInterval(state("P", 5*time.Second), now); got != 10*time.Second {
		t.Errorf("parkeret bil: %v", got)
	}
	if got := tickInterval(state("D", 10*time.Minute), now); got != 10*time.Second {
		t.Errorf("forældet måling: %v", got)
	}
}
