package engine

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/core"
	"github.com/MRDonnii/evledger-v2/internal/domain"
	"github.com/MRDonnii/evledger-v2/internal/store"
)

// activeCharge er den ladning, der er i gang. Den gemmes løbende, så en genstart fortsætter samme ladning.
type activeCharge struct {
	ID         string    `json:"id"`
	ChargerID  string    `json:"charger_id"`
	ChargerNm  string    `json:"charger_name"`
	VehicleID  string    `json:"vehicle_id"`
	VehicleNm  string    `json:"vehicle_name"`
	StartedAt  time.Time `json:"started_at"`
	LastEnergy float64   `json:"last_energy"` // Målerens seneste tal
	HasMeter   bool      `json:"has_meter"`   // Ladeboksen har en måler, der tæller
	Kwh        float64   `json:"kwh"`
	Cost       float64   `json:"cost"`
	Currency   string    `json:"currency"`
	StartSoc   *float64  `json:"start_soc"`
	EndSoc     *float64  `json:"end_soc"`
	LastActive time.Time `json:"last_active"` // Sidst bilen trak strøm
	LastSeen   time.Time `json:"last_seen"`   // Sidste måling
	ZaptecSID  string    `json:"session_id"`
}

// maxChargeKw bruges kun til at afvise umulige spring i måleren.
const maxChargeKw = 45.0

// add lægger det nye forbrug til. Er der en måler, tæller kun den. Effekt gange tid bruges kun uden måler.
func (c *activeCharge) add(now time.Time, tel domain.ChargerTelemetry, priceNow *float64) {
	dt := now.Sub(c.LastSeen).Hours()
	c.LastSeen = now
	delta := 0.0
	switch {
	case tel.EnergyKwh > c.LastEnergy:
		c.HasMeter = true
		if d := tel.EnergyKwh - c.LastEnergy; d <= maxChargeKw*math.Max(dt, 0.02)+1 || d < 120 && dt > 0.2 {
			delta = d
		}
	case tel.EnergyKwh < c.LastEnergy:
		// Måleren er begyndt forfra
		if tel.EnergyKwh <= maxChargeKw*math.Max(dt, 0.02) {
			delta = tel.EnergyKwh
		}
	case !c.HasMeter && tel.EnergyKwh == 0 && tel.PowerW >= 100 && dt > 0 && dt < 0.2:
		delta = tel.PowerW / 1000 * dt
	}
	c.LastEnergy = tel.EnergyKwh
	if delta > 0 {
		c.Kwh += delta
		if priceNow != nil {
			c.Cost += delta * *priceNow
		}
	}
}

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
}

// SessionTracker sporer løbende opladninger (med kvarters-pris og start/slut SoC)
// samt køreture (fra shift D/R/N -> parkeret) og persisterer dem i SQLite.
type SessionTracker struct {
	mu      sync.Mutex
	charges map[string]*activeCharge
	idle    map[string]float64 // Målerens tal, sidst boksen stod stille. Så tæller det første halve minut også med.
	trips   map[string]*activeTrip
	routes  map[string]*liveRoute
}

const (
	liveRouteMaxPoints = 1000            // Derefter udtyndes sporet, så hele turen bevares
	liveRouteMinMoveM  = 15.0            // Filtrerer GPS-støj ved holdt stille
	liveRouteEndAfter  = 2 * time.Minute // Samme grænse som når turen gemmes
)

// liveRoute er GPS-sporet for den igangværende tur. Ligger kun i hukommelsen.
type liveRoute struct {
	points     [][]float64
	lastMoving time.Time
}

func NewSessionTracker() *SessionTracker {
	return &SessionTracker{
		charges: map[string]*activeCharge{},
		idle:    map[string]float64{},
		trips:   map[string]*activeTrip{},
		routes:  map[string]*liveRoute{},
	}
}

// ObserveCharger opdaterer igangværende ladning, akkumulerer kWh * aktuel elpris og gemmer afsluttede sessioner.
// Hvis guestLabel er sat, registreres sessionen som "guest" (aldrig blandet med ejerens bil).
// Returnerer en færdig session (hvis én lige afsluttede) så notifikation kan sendes.
func (st *SessionTracker) ObserveCharger(
	db *store.DB,
	now time.Time,
	ch domain.Charger,
	tel domain.ChargerTelemetry,
	zaptecSID string,
	veh *domain.Vehicle,
	priceNow *float64,
	currency string,
	dryRun bool,
	guestLabel ...string,
) *domain.ChargeSession {
	if dryRun || !tel.Online {
		return nil
	}
	st.mu.Lock()
	defer st.mu.Unlock()

	gName := ""
	if len(guestLabel) > 0 {
		gName = strings.TrimSpace(guestLabel[0])
	}
	isGuest := gName != "" || veh == nil

	cur := st.charges[ch.ID]
	isCharging := tel.State == domain.ChargerCharging && tel.PowerW >= 100.0
	isDisconnected := tel.State == domain.ChargerDisconnected

	// Lær kun reel ladeeffekt for kendte biler (aldrig gæstebiler)
	if !isGuest && isCharging && veh != nil && veh.Soc != nil && tel.PowerW >= 2000.0 {
		kw := tel.PowerW / 1000.0
		nomKw := core.NominalPowerKw(ch.MaxCurrentA, ch.Phases)
		band := core.RateBandIndex(*veh.Soc)
		if learned, err := db.GetLearnedRates(veh.ID); err == nil {
			var existing *domain.RateBand
			if rb, ok := learned[band]; ok {
				existing = &rb
			}
			if updated, ok := core.LearnRate(existing, *veh.Soc, kw, nomKw, false, true); ok && updated != nil {
				_ = db.SaveLearnedRate(veh.ID, *updated)
			}
		}
	}

	// Skiftede til/fra gæsteladning på samme boks -> afslut evt. gammel session rent først
	if cur != nil && ((cur.VehicleID == "") != isGuest) {
		finished := st.finalizeChargeLocked(db, cur, now)
		delete(st.charges, ch.ID)
		cur = nil
		if finished != nil {
			return finished
		}
	}

	// Ny Zaptec-session startet oven på en gammel? Afslut den gamle rent først.
	if cur != nil && zaptecSID != "" && cur.ZaptecSID != "" && zaptecSID != cur.ZaptecSID {
		finished := st.finalizeChargeLocked(db, cur, now)
		delete(st.charges, ch.ID)
		cur = nil
		if finished != nil {
			return finished
		}
	}

	if isCharging {
		if cur == nil {
			vid, vname := "", "Gæstebil"
			if gName != "" && !strings.EqualFold(gName, "gæst") {
				vname = "Gæst · " + gName
			}
			var startSoc *float64
			if !isGuest && veh != nil {
				vid = veh.ID
				vname = veh.Name
				if veh.Soc != nil {
					s := *veh.Soc
					startSoc = &s
				}
			}
			from := tel.EnergyKwh
			if idle, ok := st.idle[ch.ID]; ok && idle <= from && from-idle < 2 {
				from = idle
			}
			cur = &activeCharge{
				ID:         newShortID("chg"),
				ChargerID:  ch.ID,
				ChargerNm:  ch.Name,
				VehicleID:  vid,
				VehicleNm:  vname,
				StartedAt:  now,
				LastEnergy: from,
				HasMeter:   tel.EnergyKwh > 0,
				Currency:   currency,
				StartSoc:   startSoc,
				EndSoc:     startSoc,
				LastActive: now,
				LastSeen:   now,
				ZaptecSID:  zaptecSID,
			}
			cur.add(now, tel, priceNow)
			st.charges[ch.ID] = cur
			return nil
		}
		cur.add(now, tel, priceNow)
		if zaptecSID != "" {
			cur.ZaptecSID = zaptecSID
		}
		if !isGuest && veh != nil && veh.Soc != nil {
			s := *veh.Soc
			if cur.StartSoc == nil {
				cur.StartSoc = &s
			}
			cur.EndSoc = &s
		}
		cur.LastActive = now
		// Gem løbende, så intet mistes ved strømafbrydelse
		if cur.Kwh >= 0.2 {
			_ = db.SaveSession(cur.toDomain(now))
		}
		return nil
	}

	st.idle[ch.ID] = tel.EnergyKwh

	// Ikke længere aktiv ladning: afslut ved frakobling eller efter 35 min uden ladning (efter opdateret slut-SoC)
	if cur != nil {
		if !isDisconnected && tel.EnergyKwh > cur.LastEnergy {
			cur.add(now, tel, priceNow) // Det sidste, måleren nåede at tælle, før bilen stoppede
		}
		if !isGuest && veh != nil && veh.Soc != nil {
			s := *veh.Soc
			cur.EndSoc = &s
		}
		if isDisconnected || now.Sub(cur.LastActive) >= 35*time.Minute {
			finished := st.finalizeChargeLocked(db, cur, now)
			delete(st.charges, ch.ID)
			return finished
		}
	}
	return nil
}

// ExportCharge giver den igangværende ladning som JSON (tom, når der ingen er).
func (st *SessionTracker) ExportCharge(chargerID string) string {
	st.mu.Lock()
	defer st.mu.Unlock()
	cur := st.charges[chargerID]
	if cur == nil {
		return ""
	}
	raw, _ := json.Marshal(cur)
	return string(raw)
}

func (st *SessionTracker) HasCharge(chargerID string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.charges[chargerID] != nil
}

// ImportCharge fortsætter en ladning, der var i gang før en genstart.
func (st *SessionTracker) ImportCharge(chargerID, raw string) {
	var c activeCharge
	if raw == "" || json.Unmarshal([]byte(raw), &c) != nil || c.ID == "" {
		return
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.charges[chargerID] == nil {
		st.charges[chargerID] = &c
	}
}

// ActiveStats returnerer løbende leverede kWh og pris for en igangværende session på ladeboksen.
func (st *SessionTracker) ActiveStats(chargerID string) (kwh float64, cost float64, active bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	cur := st.charges[chargerID]
	if cur == nil {
		return 0, 0, false
	}
	return math.Round(cur.Kwh*1000) / 1000, math.Round(cur.Cost*100) / 100, true
}

// ForceFinalizeCharger afslutter straks en igangværende session på en ladeboks (fx ved manuelt stop af gæsteladning).
func (st *SessionTracker) ForceFinalizeCharger(db *store.DB, chargerID string, now time.Time) *domain.ChargeSession {
	st.mu.Lock()
	defer st.mu.Unlock()
	cur := st.charges[chargerID]
	if cur == nil {
		return nil
	}
	finished := st.finalizeChargeLocked(db, cur, now)
	delete(st.charges, chargerID)
	return finished
}

func (c *activeCharge) toDomain(ended time.Time) domain.ChargeSession {
	kind := "home"
	if c.VehicleID == "" {
		kind = "guest"
	}
	return domain.ChargeSession{
		ID:            c.ID,
		VehicleID:     c.VehicleID,
		VehicleName:   c.VehicleNm,
		ChargerID:     c.ChargerID,
		ChargerName:   c.ChargerNm,
		Kind:          kind,
		StartedAt:     c.StartedAt.UTC().Format(time.RFC3339),
		EndedAt:       ended.UTC().Format(time.RFC3339),
		Kwh:           math.Round(c.Kwh*1000) / 1000,
		Cost:          math.Round(c.Cost*100) / 100,
		Currency:      c.Currency,
		SolarSharePct: 0,
		StartSoc:      c.StartSoc,
		EndSoc:        c.EndSoc,
		LocationName:  "Hjemme",
	}
}

func (st *SessionTracker) finalizeChargeLocked(db *store.DB, cur *activeCharge, now time.Time) *domain.ChargeSession {
	if cur.Kwh < 0.1 {
		return nil
	}
	ended := now
	if !cur.LastActive.IsZero() && now.Sub(cur.LastActive) > 2*time.Minute {
		ended = cur.LastActive // Ladningen sluttede, da bilen holdt op med at trække strøm
	}
	sess := cur.toDomain(ended)
	_ = db.SaveSession(sess)
	db.AppendEvent("charge", "info", cur.ChargerID,
		fmt.Sprintf("Ladning afsluttet: %s · %.2f kWh · %.2f %s", cur.VehicleNm, sess.Kwh, sess.Cost, sess.Currency),
		"session_complete", "gemt")
	return &sess
}

// ObserveVehicle registrerer automatisk køreture når bilen skifter fra kørsel (D/R/N) til parkeret.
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
		if cur == nil {
			cur = &activeTrip{
				ID:         newShortID("trip"),
				VehicleID:  v.ID,
				VehicleNm:  v.Name,
				StartedAt:  now,
				StartOdo:   *tel.OdometerKm,
				LastOdo:    *tel.OdometerKm,
				StartSoc:   v.Soc,
				EndSoc:     v.Soc,
				OutTemp:    tel.OutsideTempC,
				StartLat:   tel.Latitude,
				StartLon:   tel.Longitude,
				LastLat:    tel.Latitude,
				LastLon:    tel.Longitude,
				LastMoving: now,
			}
			st.trips[v.ID] = cur
		} else {
			if *tel.OdometerKm > cur.LastOdo {
				cur.LastOdo = *tel.OdometerKm
			}
			if v.Soc != nil {
				s := *v.Soc
				cur.EndSoc = &s
			}
			if tel.Latitude != nil && tel.Longitude != nil {
				cur.LastLat = tel.Latitude
				cur.LastLon = tel.Longitude
			}
			cur.LastMoving = now
		}
		return
	}

	if cur != nil {
		if *tel.OdometerKm > cur.LastOdo {
			cur.LastOdo = *tel.OdometerKm
		}
		if v.Soc != nil {
			s := *v.Soc
			cur.EndSoc = &s
		}
		if tel.Latitude != nil && tel.Longitude != nil {
			cur.LastLat = tel.Latitude
			cur.LastLon = tel.Longitude
		}
		if now.Sub(cur.LastMoving) >= 2*time.Minute {
			dist := math.Round((cur.LastOdo-cur.StartOdo)*10) / 10
			if dist >= 0.3 {
				sOdo := cur.StartOdo
				eOdo := cur.LastOdo
				_ = db.SaveTrip(domain.Trip{
					ID:              cur.ID,
					VehicleID:       cur.VehicleID,
					VehicleName:     cur.VehicleNm,
					StartedAt:       cur.StartedAt.UTC().Format(time.RFC3339),
					EndedAt:         now.UTC().Format(time.RFC3339),
					DistanceKm:      dist,
					StartOdometerKm: &sOdo,
					EndOdometerKm:   &eOdo,
					StartSoc:        cur.StartSoc,
					EndSoc:          cur.EndSoc,
					OutsideTempC:    cur.OutTemp,
					StartLat:        cur.StartLat,
					StartLon:        cur.StartLon,
					EndLat:          cur.LastLat,
					EndLon:          cur.LastLon,
					Route:           st.routeCopy(v.ID),
				})
			}
			delete(st.trips, v.ID)
		}
	}
}

// ObserveRoute samler [lat, lon]-punkter mens bilen kører og rydder sporet, når turen er slut.
// Sporet er kun til visning, så det følger også med i prøvekørsel og uden kilometertæller.
// Returnerer en kopi, som trygt kan sendes videre til klienterne.
func (st *SessionTracker) ObserveRoute(now time.Time, vehicleID string, tel *domain.VehicleTelemetry) [][]float64 {
	st.mu.Lock()
	defer st.mu.Unlock()

	r := st.routes[vehicleID]
	if tel.IsDriving() {
		if r == nil {
			r = &liveRoute{}
			st.routes[vehicleID] = r
		}
		r.lastMoving = now
	} else if r == nil {
		return nil
	} else if now.Sub(r.lastMoving) >= liveRouteEndAfter {
		delete(st.routes, vehicleID)
		return nil
	}

	if tel != nil && tel.Latitude != nil && tel.Longitude != nil &&
		(math.Abs(*tel.Latitude) > 0.1 || math.Abs(*tel.Longitude) > 0.1) {
		lat, lon := *tel.Latitude, *tel.Longitude
		n := len(r.points)
		if n == 0 || distanceMeters(r.points[n-1][0], r.points[n-1][1], lat, lon) >= liveRouteMinMoveM {
			r.points = append(r.points, []float64{lat, lon})
			if len(r.points) > liveRouteMaxPoints {
				r.points = thinRoute(r.points)
			}
		}
	}
	return append([][]float64(nil), r.points...)
}

// routeCopy giver turens spor til databasen. Kaldes med låsen taget.
func (st *SessionTracker) routeCopy(vehicleID string) [][]float64 {
	r := st.routes[vehicleID]
	if r == nil || len(r.points) < 2 {
		return nil
	}
	return append([][]float64(nil), r.points...)
}

// thinRoute fjerner hvert andet punkt, så en lang tur beholder både start og slut.
func thinRoute(p [][]float64) [][]float64 {
	out := make([][]float64, 0, len(p)/2+2)
	for i := 0; i < len(p)-1; i += 2 {
		out = append(out, p[i])
	}
	return append(out, p[len(p)-1])
}

func distanceMeters(lat1, lon1, lat2, lon2 float64) float64 {
	const rad = math.Pi / 180
	x := (lon2 - lon1) * rad * math.Cos((lat1+lat2)/2*rad)
	y := (lat2 - lat1) * rad
	return math.Hypot(x, y) * 6371000
}

func newShortID(prefix string) string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}
