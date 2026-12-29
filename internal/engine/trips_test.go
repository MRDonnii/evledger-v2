package engine

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
	"github.com/MRDonnii/evledger-v2/internal/store"
)

type tripRig struct {
	t  *testing.T
	db *store.DB
	st *SessionTracker
}

func newTripRig(t *testing.T) *tripRig {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return &tripRig{t: t, db: db, st: NewSessionTracker()}
}

func (r *tripRig) see(at time.Time, gear string, odo, soc float64) {
	tel := telAt(50+(odo-1000)/111, 10.5, gear)
	tel.OdometerKm, tel.UpdatedAt = &odo, at.Format(time.RFC3339)
	r.st.ObserveVehicle(r.db, at, domain.Vehicle{ID: "v1", Name: "Bil", Soc: &soc}, *tel, false)
	r.st.ObserveRoute(at, "v1", tel)
}

func (r *tripRig) restart() {
	r.t.Helper()
	raw, _ := r.st.ExportTrip("v1")
	r.st = NewSessionTracker()
	r.st.ImportTrip("v1", raw)
}

func (r *tripRig) trips(n int) []domain.Trip {
	r.t.Helper()
	got, err := r.db.ListTrips(10)
	if err != nil || len(got) != n {
		r.t.Fatalf("%d ture, ventede %d: %+v %v", len(got), n, got, err)
	}
	if err := r.db.AttachTripRoutes(got); err != nil {
		r.t.Fatal(err)
	}
	return got
}

func clockIs(t *testing.T, what, got string, want time.Time) {
	t.Helper()
	at, err := time.Parse(time.RFC3339, got)
	if d := at.Sub(want); err != nil || d > 30*time.Second || d < -30*time.Second {
		t.Fatalf("%s: %s, ventede %s", what, got, want.Format(time.RFC3339))
	}
}

// Serveren blev opdateret, mens bilen kørte. Turen skal fortsætte og gemmes med hele vejen.
func TestTripSurvivesRestart(t *testing.T) {
	r, t0 := newTripRig(t), time.Date(2026, 1, 1, 7, 0, 0, 0, time.UTC)
	r.see(t0, "P", 1000, 100)
	for i := 1; i <= 20; i++ {
		if i == 10 || i == 15 {
			r.restart()
		}
		r.see(t0.Add(time.Duration(i)*30*time.Second), "D", 1000+float64(i)*0.5, 100-float64(i)*0.2)
	}
	r.restart() // Også mens den lige har parkeret
	for i := 21; i <= 26; i++ {
		r.see(t0.Add(time.Duration(i)*30*time.Second), "P", 1010.2, 96)
	}
	trip := r.trips(1)[0]
	if trip.DistanceKm != 10.2 || *trip.StartSoc != 100 || *trip.EndSoc != 96 || len(trip.Route) < 18 {
		t.Fatalf("turen er forkert: %+v", trip)
	}
	clockIs(t, "slut", trip.EndedAt, t0.Add(21*30*time.Second))
	r.restart()
	r.see(t0.Add(time.Hour), "P", 1010.2, 96)
	r.trips(1)
}

// Bilen sov, og turen blev først opdaget efter 3 km. De første km hører med.
func TestTripCountsFromWhereTheCarWasParked(t *testing.T) {
	for _, restarted := range []bool{false, true} {
		r, t0 := newTripRig(t), time.Date(2026, 1, 1, 7, 0, 0, 0, time.UTC)
		r.see(t0, "P", 1000, 100)
		if restarted {
			r.restart()
		}
		at := t0.Add(5 * time.Minute)
		r.see(at, "D", 1003, 99)
		r.see(at.Add(5*time.Minute), "D", 1008, 97)
		r.see(at.Add(6*time.Minute), "P", 1008, 97)
		r.see(at.Add(9*time.Minute), "P", 1008, 97)
		trip := r.trips(1)[0]
		if trip.DistanceKm != 8 || *trip.StartOdometerKm != 1000 || *trip.StartSoc != 100 {
			t.Fatalf("starten mangler (genstartet: %v): %+v", restarted, trip)
		}
		clockIs(t, "start", trip.StartedAt, at.Add(-4*time.Minute))
	}
}

// Har bilen kørt langt, uden at serveren så det, må de km ikke lægges på den næste korte tur.
func TestTripDoesNotTakeUnseenKm(t *testing.T) {
	r, t0 := newTripRig(t), time.Date(2026, 1, 1, 7, 0, 0, 0, time.UTC)
	r.see(t0, "P", 1000, 100)
	r.see(t0.Add(8*time.Hour), "D", 1080, 60)
	r.see(t0.Add(8*time.Hour+5*time.Minute), "D", 1085, 59)
	r.see(t0.Add(8*time.Hour+8*time.Minute), "P", 1085, 59)
	r.see(t0.Add(8*time.Hour+9*time.Minute), "D", 1085, 59) // Kortvarigt i gear igen: samme sted, ingen ny tur
	if trip := r.trips(1)[0]; trip.DistanceKm != 5 {
		t.Fatalf("km: %v", trip.DistanceKm)
	}
	// 9 km på ét minut kan ikke passe
	r = newTripRig(t)
	r.see(t0, "P", 1000, 100)
	r.see(t0.Add(time.Minute), "D", 1009, 99)
	r.see(t0.Add(3*time.Minute), "D", 1011, 99)
	r.see(t0.Add(6*time.Minute), "P", 1011, 99)
	if trip := r.trips(1)[0]; trip.DistanceKm != 2 {
		t.Fatalf("km: %v", trip.DistanceKm)
	}
}

// Var serveren væk, da bilen parkerede, slutter turen, da den sidst blev set køre. En ny tur bliver sin egen.
func TestTripEndsWhenServerWasAway(t *testing.T) {
	r, t0 := newTripRig(t), time.Date(2026, 1, 1, 7, 0, 0, 0, time.UTC)
	r.see(t0, "D", 1000, 100)
	r.see(t0.Add(10*time.Minute), "D", 1010, 97)
	r.restart()
	r.see(t0.Add(3*time.Hour), "P", 1012, 96)
	trip := r.trips(1)[0]
	if trip.DistanceKm != 12 {
		t.Fatalf("km: %v", trip.DistanceKm)
	}
	clockIs(t, "slut", trip.EndedAt, t0.Add(10*time.Minute))

	r = newTripRig(t)
	r.see(t0, "D", 1000, 100)
	r.see(t0.Add(10*time.Minute), "D", 1010, 97)
	r.restart()
	r.see(t0.Add(3*time.Hour), "D", 1013, 96)
	r.see(t0.Add(3*time.Hour+5*time.Minute), "P", 1018, 95)
	trips := r.trips(2)
	if trips[0].DistanceKm+trips[1].DistanceKm != 18 {
		t.Fatalf("km i alt: %v + %v", trips[0].DistanceKm, trips[1].DistanceKm)
	}
}

// Hele vejen gennem motoren: turen gemmes undervejs og ryddes, når den er slut.
func TestTripIsSavedByTheEngine(t *testing.T) {
	n := newNight(t, at(28, 7, 0), fakeCar{soc: 90}, nightPrices(2), nil)
	drive := func(gear string, odo float64) {
		tel := telAt(55.5, 10.5, gear)
		tel.OdometerKm, tel.UpdatedAt = &odo, n.eng.clock().UTC().Format(time.RFC3339)
		n.eng.observeTrip(n.eng.clock().UTC(), n.vehicle(), *tel, false)
	}
	id := n.vehicle().ID
	drive("P", 1000)
	n.wait(time.Minute)
	drive("D", 1001)
	n.boot(nightPrices(2))
	n.wait(time.Minute)
	drive("D", 1002)
	n.wait(time.Minute)
	drive("P", 1003)
	n.wait(3 * time.Minute)
	drive("P", 1003)
	trips, _ := n.db.ListTrips(10)
	if len(trips) != 1 || trips[0].DistanceKm != 3 {
		t.Fatalf("ture: %+v", trips)
	}
	n.boot(nightPrices(2))
	drive("P", 1003)
	if _, active := n.eng.sessions.ExportTrip(id); active {
		t.Fatal("turen lever videre, efter at den er gemt")
	}
}
