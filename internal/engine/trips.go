package engine

import (
	"encoding/json"
	"math"
	"strings"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
	"github.com/MRDonnii/evledger-v2/internal/store"
)

const (
	tripEndAfter  = 2 * time.Minute
	tripSplitGap  = 10 * time.Minute // Er bilen ikke set køre så længe, er det en ny tur
	tripSaveEvery = 20 * time.Second
	missedMaxKm   = 10.0  // Længere stykker uden kontakt lægges ikke på den næste tur
	missedMaxKmh  = 130.0 // Hurtigere kan bilen ikke have kørt, siden den blev set parkeret
	missedAvgKmh  = 45.0
)

type activeTrip struct {
	ID         string
	VehicleID  string
	VehicleNm  string
	StartedAt  time.Time
	StartOdo   float64
	LastOdo    float64
	StartSoc   *float64
	EndSoc     *float64
	OutTemp    *float64
	StartLat   *float64
	StartLon   *float64
	LastLat    *float64
	LastLon    *float64
	LastMoving time.Time
	ParkedAt   time.Time
}

// parkedCar er bilen, sidst den blev set holde stille. En sovende bil opdages først et par minutter inde i turen,
// og så er det herfra, turen begyndte.
type parkedCar struct {
	Odo    float64
	Soc    *float64
	Lat    *float64
	Lon    *float64
	SeenAt time.Time `json:"-"`
}

type savedTrip struct {
	Trip   *activeTrip `json:",omitempty"`
	Route  [][]float64 `json:",omitempty"`
	Parked parkedCar
}

// observeTrip følger bilens køretur og gemmer den undervejs, så den overlever en genstart af serveren.
func (e *Engine) observeTrip(now time.Time, v domain.Vehicle, tel domain.VehicleTelemetry, dryRun bool) {
	if dryRun {
		return
	}
	if !e.sessions.tripLoaded(v.ID) {
		e.sessions.ImportTrip(v.ID, e.recall(keyTrip+v.ID))
	}
	e.sessions.ObserveVehicle(e.db, now, v, tel, dryRun)
	raw, active := e.sessions.ExportTrip(v.ID)
	every := time.Duration(0)
	if active {
		every = tripSaveEvery
	}
	e.remember(keyTrip+v.ID, raw, now, every)
}

// ObserveVehicle sporer køreture ud fra gearvælger (D/R/N -> P) og kilometertæller.
func (st *SessionTracker) ObserveVehicle(db *store.DB, now time.Time, v domain.Vehicle, tel domain.VehicleTelemetry, dryRun bool) {
	if dryRun || tel.OdometerKm == nil || *tel.OdometerKm <= 0 {
		return
	}
	st.mu.Lock()
	defer st.mu.Unlock()

	sh := strings.ToUpper(strings.TrimSpace(tel.ShiftState))
	driving := tel.Awake && (sh == "D" || sh == "R" || sh == "N")
	cur := st.trips[v.ID]

	if driving {
		if cur != nil && now.Sub(cur.LastMoving) > tripSplitGap {
			if !st.finishTrip(db, cur) {
				return
			}
			cur = nil
		}
		if cur == nil {
			cur = st.beginTrip(now, v, tel)
			st.trips[v.ID] = cur
		}
		cur.see(v, tel)
		cur.LastMoving, cur.ParkedAt = now, time.Time{}
		return
	}

	if cur != nil {
		cur.see(v, tel)
		if cur.ParkedAt.IsZero() {
			cur.ParkedAt = now
		}
		if now.Sub(cur.LastMoving) >= tripEndAfter && !st.finishTrip(db, cur) {
			return // Prøves igen næste gang
		}
	}
	seen, err := time.Parse(time.RFC3339, tel.UpdatedAt)
	if err != nil || seen.After(now) {
		seen = now
	}
	st.parked[v.ID] = parkedCar{Odo: *tel.OdometerKm, Soc: v.Soc, Lat: about(tel.Latitude), Lon: about(tel.Longitude), SeenAt: seen}
}

func (st *SessionTracker) beginTrip(now time.Time, v domain.Vehicle, tel domain.VehicleTelemetry) *activeTrip {
	t := &activeTrip{
		ID:        newShortID("trip"),
		VehicleID: v.ID,
		VehicleNm: v.Name,
		StartedAt: now,
		StartOdo:  *tel.OdometerKm,
		LastOdo:   *tel.OdometerKm,
		StartSoc:  v.Soc,
		OutTemp:   tel.OutsideTempC,
		StartLat:  tel.Latitude,
		StartLon:  tel.Longitude,
	}
	p, known := st.parked[v.ID]
	missed := *tel.OdometerKm - p.Odo
	if !known || missed <= 0 || missed > missedMaxKm {
		return t
	}
	if !p.SeenAt.IsZero() && missed > 1+missedMaxKmh*now.Sub(p.SeenAt).Hours() {
		return t
	}
	t.StartOdo = p.Odo
	t.StartedAt = now.Add(-time.Duration(missed / missedAvgKmh * float64(time.Hour)))
	if t.StartedAt.Before(p.SeenAt) {
		t.StartedAt = p.SeenAt
	}
	if p.Soc != nil {
		t.StartSoc = p.Soc
	}
	if p.Lat != nil && p.Lon != nil {
		t.StartLat, t.StartLon = p.Lat, p.Lon
	}
	return t
}

func (t *activeTrip) see(v domain.Vehicle, tel domain.VehicleTelemetry) {
	if *tel.OdometerKm > t.LastOdo {
		t.LastOdo = *tel.OdometerKm
	}
	if v.Soc != nil {
		s := *v.Soc
		t.EndSoc = &s
	}
	if tel.Latitude != nil && tel.Longitude != nil {
		t.LastLat, t.LastLon = tel.Latitude, tel.Longitude
	}
}

// finishTrip gemmer turen. Falsk, hvis den ikke kunne gemmes. Kaldes med låsen taget.
func (st *SessionTracker) finishTrip(db *store.DB, t *activeTrip) bool {
	end := t.ParkedAt
	if end.IsZero() || end.Sub(t.LastMoving) > tripSplitGap { // Serveren har været væk, da bilen parkerede
		end = t.LastMoving
	}
	if dist := math.Round((t.LastOdo-t.StartOdo)*10) / 10; dist >= 0.3 {
		sOdo, eOdo := t.StartOdo, t.LastOdo
		if db.SaveTrip(domain.Trip{
			ID:              t.ID,
			VehicleID:       t.VehicleID,
			VehicleName:     t.VehicleNm,
			StartedAt:       t.StartedAt.UTC().Format(time.RFC3339),
			EndedAt:         end.UTC().Format(time.RFC3339),
			DistanceKm:      dist,
			StartOdometerKm: &sOdo,
			EndOdometerKm:   &eOdo,
			StartSoc:        t.StartSoc,
			EndSoc:          t.EndSoc,
			OutsideTempC:    t.OutTemp,
			StartLat:        t.StartLat,
			StartLon:        t.StartLon,
			EndLat:          t.LastLat,
			EndLon:          t.LastLon,
			Route:           st.routeCopy(t.VehicleID),
		}) != nil {
			return false
		}
	}
	delete(st.trips, t.VehicleID)
	delete(st.routes, t.VehicleID)
	st.parked[t.VehicleID] = parkedCar{Odo: t.LastOdo, Soc: t.EndSoc, Lat: about(t.LastLat), Lon: about(t.LastLon), SeenAt: end}
	return true
}

func (st *SessionTracker) tripLoaded(vehicleID string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.loaded[vehicleID]
}

// ExportTrip giver turen med den kørte vej og det sted, bilen sidst holdt.
func (st *SessionTracker) ExportTrip(vehicleID string) (raw string, active bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	s := savedTrip{Trip: st.trips[vehicleID], Parked: st.parked[vehicleID]}
	if s.Trip != nil {
		s.Route = st.routeCopy(vehicleID)
	} else if s.Parked.Odo <= 0 {
		return "", false
	}
	b, err := json.Marshal(s)
	if err != nil {
		return "", false
	}
	return string(b), s.Trip != nil
}

// ImportTrip fortsætter den tur, der var i gang før en genstart.
func (st *SessionTracker) ImportTrip(vehicleID, raw string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.loaded[vehicleID] = true
	var s savedTrip
	if raw == "" || json.Unmarshal([]byte(raw), &s) != nil {
		return
	}
	if s.Parked.Odo > 0 {
		st.parked[vehicleID] = s.Parked
	}
	if s.Trip != nil && s.Trip.VehicleID == vehicleID {
		st.trips[vehicleID] = s.Trip
		if len(s.Route) > 0 {
			st.routes[vehicleID] = &liveRoute{points: s.Route, lastMoving: s.Trip.LastMoving}
		}
	}
}

// about runder en position til ca. 10 meter, så en parkeret bil ikke skrives igen for hver lille GPS-ændring.
func about(x *float64) *float64 {
	if x == nil {
		return nil
	}
	r := math.Round(*x*1e4) / 1e4
	return &r
}
