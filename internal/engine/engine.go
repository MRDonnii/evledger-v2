package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/core"
	"github.com/MRDonnii/evledger-v2/internal/domain"
	"github.com/MRDonnii/evledger-v2/internal/drivers"
	"github.com/MRDonnii/evledger-v2/internal/store"
)

const AppVersion = "2.0.0-beta.1"

// Engine orkestrerer isolerede enheds-actors, prisopdatering, sikker ladeplanlægning,
// Dry-Run / Shadow-mode og live SSE-opdateringer.
type Engine struct {
	db          *store.DB
	ocpp        *drivers.OCPPServer
	ocppPort    int
	prices      *drivers.PriceFetcher
	mirror      *drivers.V1MirrorClient
	governor    *core.CommandGovernor
	controllers map[string]*core.Controller
	loc         *time.Location

	mu           sync.RWMutex
	priceSlots   []domain.PriceSlot
	priceSource  string
	lastState    domain.DashboardState
	lastShadow   map[string]string
	subscribers  map[chan []byte]struct{}
	subMu        sync.Mutex
	tickCh       chan struct{}
}

func New(db *store.DB, ocpp *drivers.OCPPServer, ocppPort int, mirror *drivers.V1MirrorClient) *Engine {
	loc, err := time.LoadLocation("Europe/Copenhagen")
	if err != nil {
		loc = time.FixedZone("CET", 3600)
	}
	cachedPrices, _ := db.LoadPrices()
	return &Engine{
		db:          db,
		ocpp:        ocpp,
		ocppPort:    ocppPort,
		prices:      drivers.NewPriceFetcher(),
		mirror:      mirror,
		governor:    core.NewGovernor(time.Now),
		controllers: make(map[string]*core.Controller),
		loc:         loc,
		priceSlots:  cachedPrices,
		priceSource: "Cache",
		lastShadow:  make(map[string]string),
		subscribers: make(map[chan []byte]struct{}),
		tickCh:      make(chan struct{}, 1),
	}
}

func (e *Engine) Start(ctx context.Context) {
	// 1. Pris-actor (henter straks + hver 15. minut i egen goroutine)
	go func() {
		e.refreshPrices(ctx)
		t := time.NewTicker(15 * time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				e.refreshPrices(ctx)
			}
		}
	}()

	// 2. Realtids-tick (hvert 10. sekund + øjeblikkeligt ved brugerhandling)
	go func() {
		e.Tick(ctx)
		t := time.NewTicker(10 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				e.Tick(ctx)
			case <-e.tickCh:
				e.Tick(ctx)
			}
		}
	}()
}

func (e *Engine) TriggerTick() {
	select {
	case e.tickCh <- struct{}{}:
	default:
	}
}

func (e *Engine) State() domain.DashboardState {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.lastState
}

func (e *Engine) Prices() ([]domain.PriceSlot, string) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make([]domain.PriceSlot, len(e.priceSlots))
	copy(out, e.priceSlots)
	return out, e.priceSource
}

func (e *Engine) Subscribe() chan []byte {
	ch := make(chan []byte, 8)
	e.subMu.Lock()
	e.subscribers[ch] = struct{}{}
	e.subMu.Unlock()
	return ch
}

func (e *Engine) Unsubscribe(ch chan []byte) {
	e.subMu.Lock()
	delete(e.subscribers, ch)
	e.subMu.Unlock()
	close(ch)
}

func (e *Engine) broadcast(state domain.DashboardState) {
	data, err := json.Marshal(state)
	if err != nil {
		return
	}
	e.subMu.Lock()
	defer e.subMu.Unlock()
	for ch := range e.subscribers {
		select {
		case ch <- data:
		default:
		}
	}
}

func (e *Engine) refreshPrices(ctx context.Context) {
	settings, _ := e.db.GetSettings()
	res, err := e.prices.Fetch(ctx, settings)
	if err != nil || res == nil || len(res.Slots) == 0 {
		return
	}
	_ = e.db.SavePrices(res.Slots)
	e.mu.Lock()
	e.priceSlots = res.Slots
	e.priceSource = res.Source
	e.mu.Unlock()
	e.TriggerTick()
}

// Tick samler friske enhedsmålinger parallelt, beregner sikre ladeplaner og opdaterer DashboardState.
func (e *Engine) Tick(ctx context.Context) {
	now := time.Now().UTC()
	nowLocal := now.In(e.loc)
	settings, _ := e.db.GetSettings()

	// Dry-Run er slået TIL som standard i v2 indtil brugeren eksplicit aktiverer live styring!
	dryRun := settings["dry_run"] != "0" && strings.ToLower(settings["dry_run"]) != "false"
	currency := settings["currency"]
	if currency == "" {
		currency = "DKK"
	}

	vehicles, _ := e.db.ListVehicles()
	chargers, _ := e.db.ListChargers()

	// Parallel read-only polling fra v1-mirror (hvis sat i shadow-mode) + lokal OCPP/go-e
	var mirrorSnap *drivers.V1MirrorSnapshot
	if e.mirror != nil {
		if snap, err := e.mirror.Fetch(ctx); err == nil {
			mirrorSnap = snap
		}
	}

	// Opdatér bilernes live-status i shadow/mirror uden at røre brugerens v2-planindstillinger
	if mirrorSnap != nil {
		for i := range vehicles {
			v := &vehicles[i]
			if mv, ok := mirrorSnap.Vehicles[v.ID]; ok {
				if mv.Soc != nil {
					v.Soc = mv.Soc
				}
				if mv.RangeKm != nil {
					v.RangeKm = mv.RangeKm
				}
				v.Plugged = mv.Plugged
				v.Charging = mv.Charging
				if mv.LastAPISync != "" {
					v.LastAPISync = mv.LastAPISync
				}
				_ = e.db.SaveVehicle(*v)
				_ = e.db.SaveVehicleTelemetry(domain.VehicleTelemetry{
					VehicleID:      v.ID,
					Awake:          mv.Telemetry.Awake,
					Locked:         mv.Telemetry.Locked,
					ClimateOn:      mv.Telemetry.ClimateOn,
					SentryMode:     mv.Telemetry.SentryMode,
					DefrostOn:      mv.Telemetry.DefrostOn,
					InsideTempC:    mv.Telemetry.InsideTempC,
					OutsideTempC:   mv.Telemetry.OutsideTempC,
					DriverTempC:    mv.Telemetry.DriverTempC,
					OdometerKm:     mv.Telemetry.OdometerKm,
					ShiftState:     mv.Telemetry.ShiftState,
					SpeedKmh:       mv.Telemetry.SpeedKmh,
					Latitude:       mv.Telemetry.Latitude,
					Longitude:      mv.Telemetry.Longitude,
					ChargeLimitSoc: mv.Telemetry.ChargeLimitSoc,
					ChargerPowerKw: mv.Telemetry.ChargerPowerKw,
					IsHome:         mv.Telemetry.IsHome,
					LocationName:   mv.Telemetry.LocationName,
					UpdatedAt:      now.Format(time.RFC3339),
				})
			}
		}
	}

	// Parallel polling af ladebokse (hver lader i sin egen goroutine med 5s timeout)
	chargerTels := make(map[string]domain.ChargerTelemetry, len(chargers))
	var chMu sync.Mutex
	var wg sync.WaitGroup
	for _, ch := range chargers {
		wg.Add(1)
		go func(c domain.Charger) {
			defer wg.Done()
			tel := e.pollCharger(ctx, c, mirrorSnap, now)
			chMu.Lock()
			chargerTels[c.ID] = tel
			chMu.Unlock()
		}(ch)
	}
	wg.Wait()

	e.mu.RLock()
	slots := e.priceSlots
	priceSource := e.priceSource
	e.mu.RUnlock()

	var priceNow, priceMin, priceMax, priceAvg *float64
	if len(slots) > 0 {
		hEnd := now.Add(24 * time.Hour)
		sum, n := 0.0, 0
		minP, maxP := math.MaxFloat64, -math.MaxFloat64
		for _, s := range slots {
			if !now.Before(s.Start) && now.Before(s.End) {
				p := s.Price
				priceNow = &p
			}
			if s.End.After(now) && s.Start.Before(hEnd) {
				if s.Price < minP {
					minP = s.Price
				}
				if s.Price > maxP {
					maxP = s.Price
				}
				sum += s.Price
				n++
			}
		}
		if n > 0 {
			avg := sum / float64(n)
			priceMin, priceMax, priceAvg = &minP, &maxP, &avg
		}
	}

	// Byg VehicleViews + beregn ladeplan & server-beregnede grafer
	vehByID := make(map[string]domain.Vehicle, len(vehicles))
	planByVeh := make(map[string]core.PlanResult, len(vehicles))
	deadlineByVeh := make(map[string]time.Time, len(vehicles))
	vehViews := make([]domain.VehicleView, 0, len(vehicles))

	for _, v := range vehicles {
		vehByID[v.ID] = v
		tel, _ := e.db.GetVehicleTelemetry(v.ID)
		learned, _ := e.db.GetLearnedRates(v.ID)

		// Find tilknyttet ladeboks
		var linkedCh *domain.Charger
		var linkedTel *domain.ChargerTelemetry
		for i := range chargers {
			if chargers[i].ActiveVehicleID == v.ID || (len(chargers) == 1 && linkedCh == nil) {
				linkedCh = &chargers[i]
				t := chargerTels[chargers[i].ID]
				linkedTel = &t
			}
		}

		nomKw := 11.04
		fullAmps := 16
		if linkedCh != nil {
			nomKw = core.NominalPowerKw(linkedCh.MaxCurrentA, linkedCh.Phases)
			fullAmps = int(math.Round(linkedCh.MaxCurrentA))
		}

		effTarget := v.TargetSoc
		if v.SessionTargetSoc != nil {
			effTarget = *v.SessionTargetSoc
		}
		deadline := core.NextDeadline(nowLocal, v.ReadyBy)
		if v.OneTimeDeadline != "" {
			if dt, err := time.Parse(time.RFC3339, v.OneTimeDeadline); err == nil && dt.After(now) {
				deadline = dt.In(e.loc)
				if v.OneTimeTargetSoc != nil {
					effTarget = *v.OneTimeTargetSoc
				}
			}
		}
		deadlineByVeh[v.ID] = deadline

		socVal := 50.0
		if v.Soc != nil {
			socVal = *v.Soc
		}

		plan := core.BuildPlan(core.PlanInput{
			Now:          nowLocal,
			Mode:         v.ChargeMode,
			Soc:          socVal,
			TargetSoc:    effTarget,
			CapacityKwh:  v.CapacityKwh,
			NominalKw:    nomKw,
			FullAmps:     fullAmps,
			Deadline:     deadline,
			PriceCap:     v.PriceCap,
			MergeGapMin:  60,
			MergeMaxKr:   10.0,
			LearnedRates: learned,
			PriceSlots:   slots,
		})
		planByVeh[v.ID] = plan

		if v.Plugged && len(plan.Blocks) > 0 {
			_ = e.db.SaveActivePlan(v.ID, string(v.ChargeMode), effTarget, deadline.Format(time.RFC3339), plan.Blocks)
		} else if !v.Plugged {
			_ = e.db.ClearActivePlan(v.ID)
		}

		chartPts, assistant := core.BuildChart(now, e.loc, slots, plan.Blocks, socVal, effTarget, v.CapacityKwh, plan.PowerKw)
		if assistant != nil && strings.EqualFold(v.Chemistry, "lfp") {
			assistant.LFPTip = "LFP-batteri tåler fint 100 % opladning og har godt af jævnlig kalibrering til fuldt."
		}

		activity := core.DeriveActivity(v, tel, linkedTel, plan.Blocks, e.loc)

		// "Bilen er færdig"-kvittering for seneste hjemmeladning
		var report *domain.ChargeReport
		if lastSess, err := e.db.LatestHomeSession(v.ID); err == nil && lastSess != nil {
			avgP := 0.0
			if lastSess.Kwh > 0.1 {
				avgP = lastSess.Cost / lastSess.Kwh
			}
			saved := 0.0
			if priceNow != nil && *priceNow > avgP {
				saved = math.Round((*priceNow-avgP)*lastSess.Kwh*10) / 10
			}
			report = &domain.ChargeReport{
				SessionID:   lastSess.ID,
				VehicleName: v.Name,
				StartedAt:   lastSess.StartedAt,
				FinishedAt:  lastSess.EndedAt,
				SocStart:    lastSess.StartSoc,
				SocEnd:      lastSess.EndSoc,
				Kwh:         lastSess.Kwh,
				Cost:        lastSess.Cost,
				AvgPrice:    math.Round(avgP*100) / 100,
				SavedKr:     saved,
				Currency:    currency,
			}
		}

		shadowDecision := ""
		if dryRun {
			if !v.Plugged {
				shadowDecision = "Dry-Run: Bilen er ikke tilsluttet – ingen kommando."
			} else if plan.ChargeNow {
				shadowDecision = fmt.Sprintf("Dry-Run: Ville STARTE ladning nu (%d A · %.1f kW).", fullAmps, plan.PowerKw)
			} else if len(plan.Blocks) > 0 {
				shadowDecision = fmt.Sprintf("Dry-Run: Ville VENTE til kl. %s (%.1f kWh · ca. %.2f kr).",
					plan.Blocks[0].Start.In(e.loc).Format("15:04"), plan.PlannedKwh, plan.PlannedCost)
			} else {
				shadowDecision = "Dry-Run: Mål nået eller pause – ingen handling."
			}
		}

		if chartPts == nil {
			chartPts = []domain.ChartPoint{}
		}
		if plan.Blocks == nil {
			plan.Blocks = []domain.PlanBlock{}
		}
		vehViews = append(vehViews, domain.VehicleView{
			Vehicle:          v,
			Telemetry:        tel,
			Activity:         activity,
			EffectiveTarget:  effTarget,
			Deadline:         deadline.Format(time.RFC3339),
			ChargeNow:        plan.ChargeNow,
			PlanPowerKw:      plan.PowerKw,
			PlanPowerLearned: plan.PowerLearned,
			PlannedKwh:       plan.PlannedKwh,
			PlannedCost:      plan.PlannedCost,
			Blocks:           plan.Blocks,
			ShadowDecision:   shadowDecision,
			ChargeReport:     report,
			Assistant:        assistant,
			Chart:            chartPts,
		})
	}

	// Evaluér styrebeslutning for hver ladeboks gennem Controller + CommandGovernor
	chargerViews := make([]domain.ChargerView, 0, len(chargers))
	checks := []domain.CheckFinding{}
	if dryRun {
		checks = append(checks, domain.CheckFinding{
			ID:       "dry_run_active",
			Severity: "info",
			Title:    "Prøvekørsel (Dry-Run) er aktiv",
			Detail:   "EV Ledger v2 beregner alle planer og viser nøjagtigt hvad den ville gøre, men sender ingen kommandoer til din ladeboks eller bil. Din nuværende v1 kører uforstyrret videre.",
			CanFix:   false,
		})
	}

	for _, ch := range chargers {
		tel := chargerTels[ch.ID]
		if !tel.Online {
			checks = append(checks, domain.CheckFinding{
				ID:       "charger_offline_" + ch.ID,
				Severity: "warning",
				Title:    ch.Name + " er offline",
				Detail:   "Ladeboksen svarer ikke lige nu – v2 sender ingen kommandoer før friske målinger er tilbage.",
				CanFix:   false,
			})
		}

		ctrl := e.controllerFor(ch.ID)
		v, hasVeh := vehByID[ch.ActiveVehicleID]
		if !hasVeh && len(vehicles) > 0 {
			v = vehicles[0]
			hasVeh = true
		}

		var out core.ControlOutput
		activeVehName := ""
		if hasVeh {
			activeVehName = v.Name
			plan := planByVeh[v.ID]
			socVal := 50.0
			if v.Soc != nil {
				socVal = *v.Soc
			}
			out = ctrl.Step(core.ControlInput{
				Now:           now,
				ChargerOnline: tel.Online,
				DataAge:       now.Sub(tel.UpdatedAt),
				ChargerState:  tel.State,
				Mode:          v.ChargeMode,
				WantChargeNow: plan.ChargeNow,
				TargetReached: socVal >= v.TargetSoc-0.5,
				Soc:           socVal,
				TargetSoc:     v.TargetSoc,
				CapacityKwh:   v.CapacityKwh,
				PlanPowerKw:   plan.PowerKw,
				Deadline:      deadlineByVeh[v.ID],
				DesiredAmps:   int(math.Round(ch.MaxCurrentA)),
				CurrentAmps:   int(math.Round(tel.CurrentA)),
			})
		}

		shadowAction := ""
		if out.Action != domain.ActionNone {
			govDec := e.governor.Allow(ch.ID, out.Action, out.Priority)
			if dryRun {
				shadowAction = fmt.Sprintf("Ville sende %s (%s)", out.Action, govDec.Reason)
				e.mu.Lock()
				if e.lastShadow[ch.ID] != shadowAction {
					e.lastShadow[ch.ID] = shadowAction
					e.db.AppendEvent("dry_run", "info", ch.ID, ch.Name+": "+shadowAction, out.Explanation, "ikke udført (Dry-Run)")
				}
				e.mu.Unlock()
			} else if govDec.Allowed {
				err := e.executeChargerCommand(ctx, ch, out.Action, out.TargetAmps)
				e.governor.Record(ch.ID, out.Action, err == nil)
				resStr := "ok"
				sev := "info"
				if err != nil {
					resStr = err.Error()
					sev = "error"
				}
				e.db.AppendEvent("charge", sev, ch.ID, fmt.Sprintf("%s → %s", ch.Name, out.Action), out.Explanation, resStr)
			} else {
				e.db.AppendEvent("governor", "warn", ch.ID, fmt.Sprintf("Blokeret %s på %s", out.Action, ch.Name), govDec.Reason, "afvist")
			}
		}

		explain := out.Explanation
		if dryRun && shadowAction != "" {
			explain = "Prøvekørsel: " + shadowAction
		}
		chargerViews = append(chargerViews, domain.ChargerView{
			Charger:           ch,
			Telemetry:         tel,
			ActiveVehicleName: activeVehName,
			StatusExplain:     explain,
			ShadowAction:      shadowAction,
			DryRun:            dryRun,
		})
	}

	if len(slots) == 0 {
		checks = append(checks, domain.CheckFinding{
			ID:       "no_prices",
			Severity: "error",
			Title:    "Ingen elpriser hentet endnu",
			Detail:   "Tjek internetforbindelse eller prisopsætning under Indstillinger.",
			CanFix:   false,
		})
	}

	site := domain.SiteSummary{Online: mirrorSnap != nil && mirrorSnap.Site.Online}
	haConnected := false
	if mirrorSnap != nil {
		site.GridW = mirrorSnap.Site.GridW
		site.PVW = mirrorSnap.Site.PVW
		site.HouseW = mirrorSnap.Site.HouseW
		site.HasSolar = mirrorSnap.Site.HasSolar
		site.HasBattery = mirrorSnap.Site.HasBattery
		site.SurplusW = mirrorSnap.Site.SurplusW
		site.ChargerTotalW = mirrorSnap.Site.ChargerTotalW
		haConnected = mirrorSnap.HA.Connected
	}

	ocppConn := []string{}
	if e.ocpp != nil {
		ocppConn = e.ocpp.ConnectedIDs()
	}

	state := domain.DashboardState{
		Version:       AppVersion,
		UpdatedAt:     now.Format(time.RFC3339),
		DryRun:        dryRun,
		Currency:      currency,
		PriceSource:   priceSource,
		PriceNow:      priceNow,
		PriceMin24h:   priceMin,
		PriceMax24h:   priceMax,
		PriceAvg24h:   priceAvg,
		HAConnected:   haConnected,
		OCPPPort:      e.ocppPort,
		OCPPConnected: ocppConn,
		Site:          site,
		Vehicles:      vehViews,
		Chargers:      chargerViews,
		Checks:        checks,
	}

	e.mu.Lock()
	e.lastState = state
	e.mu.Unlock()
	e.broadcast(state)
}

func (e *Engine) controllerFor(chargerID string) *core.Controller {
	e.mu.Lock()
	defer e.mu.Unlock()
	c, ok := e.controllers[chargerID]
	if !ok {
		c = core.NewController()
		e.controllers[chargerID] = c
	}
	return c
}

func (e *Engine) pollCharger(ctx context.Context, ch domain.Charger, mirrorSnap *drivers.V1MirrorSnapshot, now time.Time) domain.ChargerTelemetry {
	if ch.Driver == "ocpp" && e.ocpp != nil {
		if tel, ok := e.ocpp.Telemetry(ch.ID); ok {
			return tel
		}
	}
	if ch.Driver == "goe" {
		var cfg map[string]any
		if json.Unmarshal([]byte(ch.ConfigJSON), &cfg) == nil {
			if host, ok := cfg["host"].(string); ok && host != "" {
				cli := &drivers.GoeChargerClient{Host: host, Client: drivers.SharedHTTPClient}
				if tel, err := cli.Poll(ctx, ch.ID); err == nil {
					return tel
				}
			}
		}
	}
	if mirrorSnap != nil {
		if mc, ok := mirrorSnap.Chargers[ch.ID]; ok {
			return domain.ChargerTelemetry{
				ChargerID:    ch.ID,
				State:        domain.ChargerState(strings.ToLower(mc.State)),
				Online:       mc.Online,
				PowerW:       mc.PowerW,
				CurrentA:     mc.CurrentA,
				ActivePhases: mc.ActivePhases,
				EnergyKwh:    mc.EnergyKwh,
				RFIDTag:      mc.RFIDTag,
				UpdatedAt:    now,
			}
		}
	}
	return domain.ChargerTelemetry{
		ChargerID:    ch.ID,
		State:        domain.ChargerOffline,
		Online:       false,
		ActivePhases: ch.Phases,
		UpdatedAt:    now,
	}
}

func (e *Engine) executeChargerCommand(ctx context.Context, ch domain.Charger, action domain.Action, amps int) error {
	switch ch.Driver {
	case "ocpp":
		if e.ocpp == nil {
			return fmt.Errorf("OCPP-server ikke aktiv")
		}
		switch action {
		case domain.ActionStart:
			return e.ocpp.SendCommand(ctx, ch.ID, "RemoteStartTransaction", map[string]any{"connectorId": 1, "idTag": "EVLEDGER"})
		case domain.ActionStop:
			return e.ocpp.SendCommand(ctx, ch.ID, "RemoteStopTransaction", map[string]any{"transactionId": 1})
		case domain.ActionRestart:
			return e.ocpp.SendCommand(ctx, ch.ID, "Reset", map[string]any{"type": "Soft"})
		}
	case "goe":
		var cfg map[string]any
		_ = json.Unmarshal([]byte(ch.ConfigJSON), &cfg)
		host, _ := cfg["host"].(string)
		cli := &drivers.GoeChargerClient{Host: host, Client: drivers.SharedHTTPClient}
		switch action {
		case domain.ActionStart:
			return cli.SetAllow(ctx, true)
		case domain.ActionStop:
			return cli.SetAllow(ctx, false)
		case domain.ActionSetCurrent:
			return cli.SetCurrent(ctx, amps)
		}
	}
	return fmt.Errorf("live styring for driver %q kræver aktivering", ch.Driver)
}
