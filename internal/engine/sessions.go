package engine

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/core"
	"github.com/MRDonnii/evledger-v2/internal/domain"
	"github.com/MRDonnii/evledger-v2/internal/store"
)

type activeCharge struct {
	ID         string
	ChargerID  string
	ChargerNm  string
	VehicleID  string
	VehicleNm  string
	StartedAt  time.Time
	LastEnergy float64
	Kwh        float64
	Cost       float64
	Currency   string
	StartSoc   *float64
	EndSoc     *float64
	LastActive time.Time
	ZaptecSID  string
	Persisted  bool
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
	trips   map[string]*activeTrip
}

func NewSessionTracker() *SessionTracker {
	return &SessionTracker{
		charges: map[string]*activeCharge{},
		trips:   map[string]*activeTrip{},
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
			cur = &activeCharge{
				ID:         newShortID("chg"),
				ChargerID:  ch.ID,
				ChargerNm:  ch.Name,
				VehicleID:  vid,
				VehicleNm:  vname,
				StartedAt:  now,
				LastEnergy: tel.EnergyKwh,
				Kwh:        0,
				Cost:       0,
				Currency:   currency,
				StartSoc:   startSoc,
				EndSoc:     startSoc,
				LastActive: now,
				ZaptecSID:  zaptecSID,
			}
			st.charges[ch.ID] = cur
		} else {
			deltaKwh := 0.0
			if tel.EnergyKwh > cur.LastEnergy && (tel.EnergyKwh-cur.LastEnergy) < 120.0 {
				deltaKwh = tel.EnergyKwh - cur.LastEnergy
			} else if dt := now.Sub(cur.LastActive).Hours(); dt > 0 && dt < 0.2 {
				deltaKwh = (tel.PowerW / 1000.0) * dt
			}
			cur.LastEnergy = tel.EnergyKwh
			if deltaKwh > 0 {
				cur.Kwh += deltaKwh
				if priceNow != nil {
					cur.Cost += deltaKwh * (*priceNow)
				}
			}
			if !isGuest && veh != nil && veh.Soc != nil {
				s := *veh.Soc
				if cur.StartSoc == nil {
					cur.StartSoc = &s
				}
				cur.EndSoc = &s
			}
			cur.LastActive = now
			// Gem løbende hver gang vi passerer 0.2 kWh så data aldrig mistes ved strømafbrydelse/genstart
			if cur.Kwh >= 0.2 {
				_ = db.SaveSession(cur.toDomain(now))
				cur.Persisted = true
			}
		}
		return nil
	}

	// Ikke længere aktiv ladning: afslut ved frakobling eller efter 35 min uden ladning (efter opdateret slut-SoC)
	if cur != nil {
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
	sess := cur.toDomain(now)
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
				})
			}
			delete(st.trips, v.ID)
		}
	}
}

func newShortID(prefix string) string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}
