package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/core"
	"github.com/MRDonnii/evledger-v2/internal/domain"
	"github.com/MRDonnii/evledger-v2/internal/drivers"
	"github.com/MRDonnii/evledger-v2/internal/store"
)

const AppVersion = "2.0.0-beta.26"

// Engine orkestrerer isolerede enheds-actors (Zaptec, OCPP, go-e, Tesla Owner, Home Assistant),
// prisopdatering (Strømligning + EDS), sikker ladeplanlægning, session/kørebogs-tracking,
// Dry-Run / Shadow-mode og live SSE-opdateringer.
type Engine struct {
	db          *store.DB
	ocpp        *drivers.OCPPServer
	ocppPort    int
	prices      *drivers.PriceFetcher
	mirror      *drivers.V1MirrorClient
	secrets     *drivers.SecretsStore
	ha          atomic.Pointer[drivers.HAClient]
	sessions    *SessionTracker
	governor    *core.CommandGovernor
	controllers map[string]*core.Controller
	zaptecs     map[string]*drivers.ZaptecClient
	teslas      map[string]*drivers.TeslaOwnerClient
	loc         *time.Location

	mu          sync.RWMutex
	priceSlots  []domain.PriceSlot
	priceSource string
	co2Map      map[int64]float64
	guest       *domain.GuestChargeState
	lastState   domain.DashboardState
	lastShadow  map[string]string
	subscribers map[chan []byte]struct{}
	subMu       sync.Mutex
	tickCh      chan struct{}
	learnedAt   map[string]time.Time // Seneste svar fra hver ladeboks, der er lært af
	choices     atomic.Int64         // Tæller brugerens valg, så en runde kan se, om der er valgt noget nyt undervejs
	choosing    atomic.Int32         // Valg, der er ved at blive gemt lige nu

	clock      func() time.Time
	notifyHook func(title, text string) // Bruges af prøver i stedet for telefonen

	// Kun brugt af selve runden (Tick)
	plans        map[string]*core.PlanMemory
	limits       map[string]*limitMemory
	lastRejected map[string]string
	homeAsked    time.Time
	askedCar     time.Time
	wokenFor     map[string]time.Time
	lastSoc      map[string]float64
	lastStatus   map[string]string
	wasDryRun    bool

	memMu       sync.Mutex
	controlSave sync.Mutex // Så en ældre udgave af styringens hukommelse ikke gemmes oven i en nyere
	saved       map[string]savedValue
	socAt       map[string]time.Time
	ownPlug     map[string]ownPlug
}

// ownPlug er det, bilen selv sidst sagde om sit kabel. Vehicle.Plugged følger også ladeboksen og kan være gæstens kabel.
type ownPlug struct {
	in bool
	at time.Time
}

type savedValue struct {
	value string
	at    time.Time
}

func New(db *store.DB, ocpp *drivers.OCPPServer, ocppPort int, mirror *drivers.V1MirrorClient, secrets *drivers.SecretsStore) *Engine {
	loc, err := time.LoadLocation("Europe/Copenhagen")
	if err != nil {
		loc = time.FixedZone("CET", 3600)
	}
	cachedPrices, _ := db.LoadPrices()
	haURL, haTok := "", ""
	if secrets != nil {
		haURL, haTok = secrets.HA()
	}
	e := &Engine{
		db:          db,
		ocpp:        ocpp,
		ocppPort:    ocppPort,
		prices:      drivers.NewPriceFetcher(),
		mirror:      mirror,
		secrets:     secrets,
		sessions:    NewSessionTracker(),
		controllers: make(map[string]*core.Controller),
		zaptecs:     make(map[string]*drivers.ZaptecClient),
		teslas:      make(map[string]*drivers.TeslaOwnerClient),
		loc:         loc,
		priceSlots:  cachedPrices,
		priceSource: "Cache",
		co2Map:      map[int64]float64{},
		lastShadow:  make(map[string]string),
		subscribers: make(map[chan []byte]struct{}),
		tickCh:      make(chan struct{}, 1),
		learnedAt:   map[string]time.Time{},

		clock:        time.Now,
		plans:        make(map[string]*core.PlanMemory),
		limits:       make(map[string]*limitMemory),
		lastRejected: make(map[string]string),
		saved:        make(map[string]savedValue),
		socAt:        make(map[string]time.Time),
		ownPlug:      make(map[string]ownPlug),
		wokenFor:     make(map[string]time.Time),
		lastSoc:      make(map[string]float64),
		lastStatus:   make(map[string]string),
	}
	e.ha.Store(drivers.NewHAClient(haURL, haTok))
	e.governor = core.NewGovernor(func() time.Time { return e.clock() })
	e.guest = e.loadGuestState()
	return e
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

	// 2. Realtids-tick (hvert 10. sekund, hvert 5. når en bil kører, + øjeblikkeligt ved brugerhandling)
	go func() {
		for {
			started := time.Now()
			e.Tick(ctx)
			wait := tickInterval(e.State(), time.Now()) - time.Since(started)
			t := time.NewTimer(max(wait, 500*time.Millisecond))
			select {
			case <-ctx.Done():
				t.Stop()
				return
			case <-t.C:
			case <-e.tickCh:
				t.Stop()
			}
		}
	}()
}

const (
	idleTickInterval    = 10 * time.Second
	drivingTickInterval = 5 * time.Second
)

// tickInterval vælger hurtigt tempo når mindst én bil kører. Kun friske målinger tæller,
// så en gammel "D"-status ikke holder serveren i højt tempo.
func tickInterval(st domain.DashboardState, now time.Time) time.Duration {
	for _, vv := range st.Vehicles {
		if !vv.Telemetry.IsDriving() {
			continue
		}
		if at, err := time.Parse(time.RFC3339, vv.Telemetry.UpdatedAt); err == nil && now.Sub(at) < 2*time.Minute {
			return drivingTickInterval
		}
	}
	return idleTickInterval
}

// BeginChoice kaldes, før et valg fra brugeren læses og gemmes, og svaret kaldes, når det er gemt.
// Imens sendes der ikke noget til ladeboksen, og en runde, der begyndte på det gamle valg, sender heller ikke noget.
func (e *Engine) BeginChoice() (done func()) {
	e.choosing.Add(1)
	e.choices.Add(1)
	var once sync.Once
	return func() {
		once.Do(func() {
			e.choices.Add(1)
			e.choosing.Add(-1)
			e.TriggerTick()
		})
	}
}

// choiceSince er sand, når brugeren har valgt noget nyt, siden runden begyndte, eller er ved det.
func (e *Engine) choiceSince(round int64) bool {
	return e.choosing.Load() > 0 || e.choices.Load() != round
}

func (e *Engine) TriggerTick() {
	select {
	case e.tickCh <- struct{}{}:
	default:
	}
}

func (e *Engine) Secrets() *drivers.SecretsStore {
	return e.secrets
}

func (e *Engine) PriceFetcher() *drivers.PriceFetcher {
	return e.prices
}

func (e *Engine) ReloadHA(url, token string) {
	e.mu.Lock()
	e.ha.Store(drivers.NewHAClient(url, token))
	e.mu.Unlock()
	e.TriggerTick()
}

func (e *Engine) ReloadCharger(id string) {
	e.mu.Lock()
	if z := e.zaptecs[id]; z != nil {
		_ = e.db.SaveRuntime(keyZaptec+id, z.LastCommand())
	}
	delete(e.zaptecs, id)
	e.mu.Unlock()
	e.TriggerTick()
}

func (e *Engine) RefreshPricesNow(ctx context.Context) {
	e.refreshPrices(ctx)
}

func (e *Engine) TestHA(ctx context.Context, url, token string) error {
	if url == "" || token == "" {
		savedURL, savedTok := "", ""
		if e.secrets != nil {
			savedURL, savedTok = e.secrets.HA()
		}
		if url == "" {
			url = savedURL
		}
		if token == "" {
			// Den gemte nøgle må kun sendes til den adresse, den hører til
			if strings.TrimRight(strings.TrimSpace(url), "/") != strings.TrimRight(strings.TrimSpace(savedURL), "/") {
				return fmt.Errorf("skriv også nøglen, når adressen er en ny")
			}
			token = savedTok
		}
	}
	cli := drivers.NewHAClient(url, token)
	return cli.TestConnection(ctx)
}

func (e *Engine) SendTestNotification(ctx context.Context, targets string) (int, error) {
	if strings.TrimSpace(targets) == "" {
		settings, _ := e.db.GetSettings()
		targets = settings["notify_targets"]
	}
	e.mu.RLock()
	ha := e.ha.Load()
	e.mu.RUnlock()
	if ha == nil || !ha.Configured() {
		return 0, fmt.Errorf("Home Assistant er ikke forbundet")
	}
	return ha.NotifyWithError(ctx, targets, "EV Ledger v2 testbesked", "Forbindelsen fra EV Ledger v2 til din telefon virker!")
}

func (e *Engine) RunSelftest(ctx context.Context) map[string]any {
	st := e.State()
	settings, _ := e.db.GetSettings()
	items := []map[string]any{}

	items = append(items, map[string]any{
		"name":   "Elpriser",
		"ok":     st.PriceNow != nil,
		"detail": fmt.Sprintf("Kilde: %s · %d kvarterer hentet", st.PriceSource, len(e.priceSlots)),
	})
	haOK := e.ha.Load() != nil && e.ha.Load().Connected(ctx)
	items = append(items, map[string]any{
		"name":   "Home Assistant",
		"ok":     haOK,
		"detail": map[bool]string{true: "Forbundet (" + settings["ha_url"] + ")", false: "Ikke forbundet"}[haOK],
	})
	for _, cv := range st.Chargers {
		items = append(items, map[string]any{
			"name":   "Ladeboks: " + cv.Charger.Name,
			"ok":     cv.Telemetry.Online,
			"detail": strings.ReplaceAll(fmt.Sprintf("%s · %.1f kW", Word(string(cv.Telemetry.State)), cv.Telemetry.PowerW/1000), ".", ","),
		})
	}
	for _, vv := range st.Vehicles {
		socStr := "ukendt"
		if vv.Vehicle.Soc != nil {
			socStr = fmt.Sprintf("%.0f %%", *vv.Vehicle.Soc)
		}
		items = append(items, map[string]any{
			"name":   "Bil: " + vv.Vehicle.Name,
			"ok":     vv.Vehicle.Soc != nil,
			"detail": fmt.Sprintf("Batteri %s · %s · %s", socStr, vv.Status.Text, Word(string(vv.Vehicle.ChargeMode))),
		})
	}
	allOK := true
	for _, it := range items {
		if ok, _ := it["ok"].(bool); !ok {
			allOK = false
		}
	}
	return map[string]any{"ok": allOK, "items": items}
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

func (e *Engine) CO2Now() *float64 {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if len(e.co2Map) == 0 {
		return nil
	}
	q := time.Now().UTC().Truncate(15 * time.Minute).Unix()
	if v, ok := e.co2Map[q]; ok {
		val := v
		return &val
	}
	var bestK int64
	bestDiff := int64(7201)
	for k := range e.co2Map {
		diff := k - q
		if diff < 0 {
			diff = -diff
		}
		if diff < bestDiff {
			bestDiff = diff
			bestK = k
		}
	}
	if bestDiff <= 7200 {
		val := e.co2Map[bestK]
		return &val
	}
	return nil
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
	e.mu.Lock()
	// Kommer der færre priser end sidst (en kilde er nede), beholdes de sidste af de gamle, så nattens plan ikke forsvinder.
	res.Slots = keepLaterPrices(res.Slots, e.priceSlots)
	_ = e.db.SavePrices(res.Slots)
	e.priceSlots = res.Slots
	e.priceSource = res.Source
	if len(res.CO2) > 0 {
		e.co2Map = res.CO2
	}
	e.mu.Unlock()
	e.TriggerTick()
}

func keepLaterPrices(fresh, old []domain.PriceSlot) []domain.PriceSlot {
	end := fresh[0].End
	for _, s := range fresh {
		if s.End.After(end) {
			end = s.End
		}
	}
	for _, s := range old {
		if !s.Start.Before(end) {
			fresh = append(fresh, s)
		}
	}
	return fresh
}

func (e *Engine) zaptecFor(ch domain.Charger) *drivers.ZaptecClient {
	e.mu.Lock()
	defer e.mu.Unlock()
	if z, ok := e.zaptecs[ch.ID]; ok {
		return z
	}
	var cfg map[string]any
	if e.secrets != nil {
		cfg = e.secrets.ChargerConfig(ch.ID)
	}
	if len(cfg) == 0 && ch.ConfigJSON != "" {
		_ = json.Unmarshal([]byte(ch.ConfigJSON), &cfg)
	}
	z := drivers.NewZaptecClient(ch.ID, cfg, ch.Phases)
	z.SetClock(e.clock)
	z.RestoreLastCommand(e.recall(keyZaptec + ch.ID))
	e.zaptecs[ch.ID] = z
	return z
}

func (e *Engine) teslaFor(v domain.Vehicle) *drivers.TeslaOwnerClient {
	e.mu.Lock()
	defer e.mu.Unlock()
	if tc, ok := e.teslas[v.ID]; ok {
		return tc
	}
	var cfg map[string]any
	if e.secrets != nil {
		cfg = e.secrets.VehicleConfig(v.ID)
	}
	tc := drivers.NewTeslaOwnerClient(v.ID, cfg, e.secrets)
	e.teslas[v.ID] = tc
	return tc
}

// Tick samler friske enhedsmålinger parallelt, beregner sikre ladeplaner og opdaterer DashboardState.
func (e *Engine) Tick(ctx context.Context) {
	now := e.clock().UTC()
	nowLocal := now.In(e.loc)
	round := e.choices.Load() // Skal læses før bilernes valg
	settings, _ := e.db.GetSettings()

	// Dry-Run er slået TIL som standard i v2 indtil brugeren eksplicit aktiverer live styring!
	dryRun := settings["dry_run"] != "0" && strings.ToLower(settings["dry_run"]) != "false"
	currency := settings["currency"]
	if currency == "" {
		currency = "DKK"
	}
	homeLat, homeLon := e.homePosition(ctx, settings, now)

	vehicles, _ := e.db.ListVehicles()
	chargers, _ := e.db.ListChargers()
	linkSingle(chargers, vehicles)
	e.tellMorning(settings["notify_targets"], vehicles, now)
	if e.wasDryRun && !dryRun {
		e.leaveDryRun()
	}
	e.wasDryRun = dryRun

	// 1. Parallel read-only polling: v1-mirror (kun hvis sat) + direkte ladebokse + direkte biler + HA
	var mirrorSnap *drivers.V1MirrorSnapshot
	if e.mirror != nil {
		if snap, err := e.mirror.Fetch(ctx); err == nil {
			mirrorSnap = snap
		}
	}

	// Poll alle biler parallelt (Tesla Owner gratis API + HA fallback + evt. mirror)
	var vwg sync.WaitGroup
	var vMu sync.Mutex
	vehTelems := make(map[string]*domain.VehicleTelemetry, len(vehicles))
	for i := range vehicles {
		vwg.Add(1)
		go func(idx int) {
			defer vwg.Done()
			v := &vehicles[idx]
			tel := e.pollVehicle(ctx, v, mirrorSnap, homeLat, homeLon, now, false)
			if tel != nil {
				vMu.Lock()
				vehTelems[v.ID] = tel
				vMu.Unlock()
			}
		}(i)
	}
	vwg.Wait()
	for _, tel := range vehTelems {
		e.markHome(tel, homeLat, homeLon)
	}

	// Poll alle ladebokse parallelt (Zaptec / OCPP / go-e / evt. mirror)
	chargerTels := make(map[string]domain.ChargerTelemetry, len(chargers))
	zaptecSIDs := make(map[string]string, len(chargers))
	var chMu sync.Mutex
	var cwg sync.WaitGroup
	for _, ch := range chargers {
		cwg.Add(1)
		go func(c domain.Charger) {
			defer cwg.Done()
			tel, sid := e.pollCharger(ctx, c, mirrorSnap, now)
			chMu.Lock()
			chargerTels[c.ID] = tel
			if sid != "" {
				zaptecSIDs[c.ID] = sid
			}
			chMu.Unlock()
		}(ch)
	}
	cwg.Wait()

	// Følg, om kablet sidder i. Er det taget ud, går engangsvalg tilbage til det normale, før der lægges ny plan.
	for _, ch := range chargers {
		tel := chargerTels[ch.ID]
		if !e.controllerFor(ch.ID).Observe(core.ControlInput{
			Now: now, ChargerOnline: tel.Online, DataAge: now.Sub(tel.UpdatedAt), DataAt: tel.UpdatedAt,
			ChargerState: tel.State, SessionID: zaptecSIDs[ch.ID],
		}) || dryRun {
			continue
		}
		e.db.AppendEvent("charge", "info", ch.ID, ch.Name+": kablet er taget ud", "", "ok")
		if gs := e.GuestState(); gs != nil && gs.Active && gs.ChargerID == ch.ID {
			continue
		}
		for i := range vehicles {
			if vehicles[i].ID == ch.ActiveVehicleID {
				e.setPlanMemory(vehicles[i].ID, nil, now)
				e.endOneTime(&vehicles[i], true, e.controllerFor(ch.ID).KeepsChoice(vehicles[i].ChargeMode), now)
			}
		}
	}

	// Synkronisér bilens plugged/charging fra tilknyttet live ladeboks (når bilen sover, er hjemme eller kun har manuel driver)
	for i := range vehicles {
		v := &vehicles[i]
		vt := vehTelems[v.ID]
		e.endTrip(v, now)
		awayFromHome := vt != nil && vt.IsHome != nil && !*vt.IsHome
		asleep := vt != nil && !vt.Awake && followsTesla(*v)
		wasPlugged, wasCharging := v.Plugged, v.Charging
		for _, ch := range chargers {
			// Bruger en gæst ladeboksen, sidder husets egen bil ikke i den. Kun bilens egen friske melding kan sige andet.
			if ch.ActiveVehicleID == v.ID && !awayFromHome && e.guestsCar(ch.ID) && (asleep || v.APIDriver == "manual") {
				v.Plugged, v.Charging = false, false
			}
			// Er det gæstens bil, der sidder i, siger ladeboksen intet om husets egen
			if ch.ActiveVehicleID == v.ID && !awayFromHome && !e.guestsCar(ch.ID) {
				ct := chargerTels[ch.ID]
				if ct.Online {
					switch ct.State {
					case domain.ChargerCharging:
						v.Plugged = true
						v.Charging = true
					case domain.ChargerReady, domain.ChargerConnected, domain.ChargerPaused, domain.ChargerComplete:
						v.Plugged = true
						v.Charging = false
					case domain.ChargerDisconnected:
						// Hvis bilen ikke melder aktiv ladning ude (fx supercharger), er den frakoblet hjemme
						if !v.Charging || asleep {
							v.Plugged = false
							v.Charging = false
						}
						if asleep && vt.Details != nil && vt.Details.ChargePortOpen {
							// Bilen lukker selv porten, når kablet er ude, men melder det først, når den vågner
							d := *vt.Details
							d.ChargePortOpen, d.ChargePortLatch = false, ""
							tel := *vt
							tel.Details = &d
							vt = &tel
							vehTelems[v.ID] = vt
						}
					}
				}
			}
		}
		if v.Plugged != wasPlugged || v.Charging != wasCharging {
			_ = e.db.UpdateVehicleLive(*v)
		}
		if tel := vehTelems[v.ID]; tel != nil {
			e.observeTrip(now, *v, *tel, dryRun)
		}
	}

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
	planInByVeh := make(map[string]core.PlanInput, len(vehicles))
	goalByVeh := make(map[string]goal, len(vehicles))
	vehViews := make([]domain.VehicleView, 0, len(vehicles))

	mergeGapMin := 60
	if g, err := strconv.Atoi(settings["plan_merge_gap_min"]); err == nil && g >= 0 {
		mergeGapMin = g
	}
	mergeMaxKr := 10.0
	if mk, err := strconv.ParseFloat(settings["plan_merge_max_kr"], 64); err == nil && mk >= 0 {
		mergeMaxKr = mk
	}

	keepMinKr := settingFloat(settings, "plan_keep_min_kr", 0.5)
	keepMinPct := settingFloat(settings, "plan_keep_min_pct", 2)

	for _, v := range vehicles {
		vehByID[v.ID] = v
		tel := vehTelems[v.ID]
		if tel == nil {
			tel, _ = e.db.GetVehicleTelemetry(v.ID)
		}
		learned, _ := e.db.GetLearnedRates(v.ID)

		var linkedCh *domain.Charger
		var linkedTel *domain.ChargerTelemetry
		for i := range chargers {
			if chargers[i].ActiveVehicleID == v.ID || (len(chargers) == 1 && chargers[i].ActiveVehicleID == "" && linkedCh == nil) {
				linkedCh, linkedTel = &chargers[i], nil
				if chargers[i].ActiveVehicleID == v.ID { // Ellers bruges boksen kun til at regne effekt og faser ud
					t := chargerTels[chargers[i].ID]
					linkedTel = &t
				}
			}
		}

		nomKw := 11.04
		fullAmps := 16
		if linkedCh != nil {
			nomKw = core.NominalPowerKw(linkedCh.MaxCurrentA, linkedCh.Phases)
			fullAmps = int(math.Round(linkedCh.MaxCurrentA))
		}

		g := goalFor(v, now, e.loc)
		effTarget, deadline := g.Target, g.Deadline
		goalByVeh[v.ID] = g

		e.seeSoc(v, now)
		socVal, socOK := 50.0, true
		if v.Soc != nil {
			socVal = *v.Soc
		}

		// Sidder netop denne bil i laderen? Kun da holdes planen fast. Ellers vises bare, hvad den ville blive.
		connected := false
		reached := socVal >= effTarget-0.5
		if linkedCh != nil && linkedCh.ActiveVehicleID == v.ID && !e.guestOn(linkedCh.ID) {
			ctrl := e.controllerFor(linkedCh.ID)
			connected = ctrl.Plugged()
			mem := e.planMemory(v.ID)
			if v.WeekPlanEnabled && mem != nil && mem.Running && g.Deadline.Sub(mem.Deadline) > 6*time.Hour && g.Target != mem.TargetSoc {
				// Afgangen er lige skiftet til næste dag. Den ladning, der er i gang, gør stadig dagens mål færdigt.
				g.Target, effTarget = mem.TargetSoc, mem.TargetSoc
				goalByVeh[v.ID] = g
			}
			if connected {
				e.askCar(ctx, v, ctrl, now, dryRun)
				socVal, _ = e.socNow(v, ctrl, now)
				socOK = !e.socStale(v, ctrl)
				reached = socVal >= effTarget-0.5
			}
			if connected && !reached {
				reached = ctrl.CarDone(e.controlInput(now, *linkedCh, *linkedTel, zaptecSIDs[linkedCh.ID], v, tel, g))
			}
			if connected && reached && socOK && v.ChargeMode == domain.ModeNow && linkedTel.Online && linkedTel.State != domain.ChargerCharging && !dryRun {
				e.endOneTime(&v, false, false, now)
				vehByID[v.ID] = v
			}
		}
		planIn := core.PlanInput{
			Now:          nowLocal,
			Mode:         v.ChargeMode,
			Soc:          socVal,
			TargetSoc:    effTarget,
			CapacityKwh:  v.CapacityKwh,
			NominalKw:    nomKw,
			FullAmps:     fullAmps,
			Deadline:     deadline,
			PriceCap:     v.PriceCap,
			MergeGapMin:  mergeGapMin,
			MergeMaxKr:   mergeMaxKr,
			LearnedRates: learned,
			PriceSlots:   slots,
		}
		plan, mem, change := core.HoldPlan(e.planMemory(v.ID), core.HoldInput{
			Plan: planIn, Plugged: connected, Reached: reached, MinKr: keepMinKr, MinPct: keepMinPct,
		})
		e.setPlanMemory(v.ID, mem, now)
		if change != "" {
			e.logPlan(v, change, g, plan, priceNow)
		}
		planByVeh[v.ID] = plan
		planInByVeh[v.ID] = planIn
		if connected || v.APIDriver != "manual" {
			e.syncCarLimit(ctx, now, v, tel, effTarget, connected, dryRun)
		}

		chartPts, assistant := core.BuildChart(now, e.loc, slots, plan.Blocks, socVal, effTarget, v.CapacityKwh, plan.PowerKw)
		if assistant != nil && strings.EqualFold(v.Chemistry, "lfp") {
			assistant.LFPTip = "LFP-batteri tåler fint 100 % opladning og har godt af jævnlig kalibrering til fuldt."
		}

		activityTel := linkedTel
		if linkedCh != nil && e.guestsCar(linkedCh.ID) {
			activityTel = nil
		}
		activity := core.DeriveActivity(v, tel, activityTel, plan.Blocks, e.loc)

		var report *domain.ChargeReport
		if lastSess, err := e.db.LatestHomeSession(v.ID); err == nil && lastSess != nil {
			avgP := 0.0
			if lastSess.Kwh > 0.1 {
				avgP = lastSess.Cost / lastSess.Kwh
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
				Currency:    currency,
			}
		}

		if chartPts == nil {
			chartPts = []domain.ChartPoint{}
		}
		if plan.Blocks == nil {
			plan.Blocks = []domain.PlanBlock{}
		}
		climatePlan := e.evalAndSyncClimatePlan(ctx, nowLocal, v, tel, dryRun)
		vehViews = append(vehViews, domain.VehicleView{
			Vehicle:          v,
			Telemetry:        tel,
			ClimatePlan:      climatePlan,
			ActiveTripRoute:  e.sessions.ObserveRoute(now, v.ID, tel),
			Activity:         activity,
			EffectiveTarget:  effTarget,
			Deadline:         deadline.Format(time.RFC3339),
			ChargeNow:        plan.ChargeNow,
			PlanPowerKw:      plan.PowerKw,
			PlanPowerLearned: plan.PowerLearned,
			PlannedKwh:       plan.PlannedKwh,
			PlannedCost:      plan.PlannedCost,
			Blocks:           plan.Blocks,
			ChargeReport:     report,
			Assistant:        assistant,
			Chart:            chartPts,
		})
	}

	// Evaluér styrebeslutning for hver ladeboks gennem Controller + CommandGovernor + SessionTracker
	chargerViews := make([]domain.ChargerView, 0, len(chargers))
	checks := []domain.CheckFinding{}
	if dryRun {
		checks = append(checks, domain.CheckFinding{
			ID:       "dry_run_active",
			Severity: "info",
			Title:    "Prøvekørsel er slået til",
			Detail:   "EV Ledger viser kun, hvad den ville gøre. Der bliver ikke sendt noget til ladeboksen eller bilen.",
			CanFix:   false,
		})
	}

	var chargerTotalW float64
	vehStatus := make(map[string]domain.Status, len(vehicles))
	noVehicle := false
	for _, ch := range chargers {
		tel := chargerTels[ch.ID]
		if tel.Online && tel.PowerW > 0 {
			chargerTotalW += tel.PowerW
		}
		if !tel.Online {
			checks = append(checks, domain.CheckFinding{
				ID:       "charger_offline_" + ch.ID,
				Severity: "warning",
				Title:    ch.Name + " er offline",
				Detail:   "Ladeboksen svarer ikke. Jeg fortsætter, så snart den er tilbage.",
				CanFix:   false,
			})
		}

		var out core.ControlOutput
		cmdDetail := ""
		reached := false
		activeVehName := ""
		gs := e.GuestState()
		isGuestCharger := gs != nil && gs.Active && gs.ChargerID == ch.ID

		if isGuestCharger {
			out, activeVehName = e.evaluateGuestCharger(ctx, now, ch, tel, zaptecSIDs[ch.ID], priceNow, currency, dryRun)
		} else {
			ctrl := e.controllerFor(ch.ID)
			v, hasVeh := vehByID[ch.ActiveVehicleID]

			var vehPtr *domain.Vehicle
			if hasVeh {
				vCopy := v
				vehPtr = &vCopy
			}

			// Spor aktiv opladning i regnskabet
			wasActive := e.sessions.HasCharge(ch.ID)
			var finished *domain.ChargeSession
			if tel.State != domain.ChargerDisconnected || !ctrl.Plugged() { // Ét tomt svar fra skyen må ikke dele ladningen i to
				finished = e.sessions.ObserveCharger(e.db, now, ch, tel, zaptecSIDs[ch.ID], vehPtr, priceNow, currency, dryRun)
			}
			if wasActive && hasVeh && tel.Online && tel.State != domain.ChargerCharging {
				// Bilen er lige holdt op: spørg den snart, så batteriprocenten er frisk
				if tc := e.teslaFor(v); tc != nil && tc.Configured() && now.Sub(e.askedCar) > 10*time.Minute {
					e.askedCar = now
					tc.PollFast(5 * time.Minute)
				}
			}

			if hasVeh {
				activeVehName = v.Name
				g, plan := goalByVeh[v.ID], planByVeh[v.ID]
				in := e.controlInput(now, ch, tel, zaptecSIDs[ch.ID], v, vehTelems[v.ID], g)
				in.WantChargeNow = plan.ChargeNow
				in.PlanPowerKw = plan.PowerKw
				in.PlanCovers = plan.Covers(planInByVeh[v.ID])
				in.NoPrices = !core.HasPrices(planInByVeh[v.ID])
				if !plan.ChargeNow && len(plan.Blocks) > 0 {
					in.NextStart = plan.Blocks[0].Start
				}
				mem := e.planMemory(v.ID)
				if mem != nil && mem.Running {
					in.PlanRun = mem.RunStart
				}
				in.TargetReached = in.Soc >= g.Target-0.5 || (mem != nil && mem.Done)
				if tel.State == domain.ChargerCharging && e.socStale(v, ctrl) {
					in.TargetReached = false // Procenten er fra før kablet blev sat i. Stop ikke bilen på et gammelt tal.
				}
				reached = in.TargetReached
				if !dryRun && !reached && !in.SocUnknown {
					e.learnRate(ch, tel, v, vehTelems[v.ID])
				}
				if finished != nil && (!in.TargetReached || ctrl.TellDone(g.Target)) {
					e.notifyFinished(settings["notify_targets"], *finished, in.TargetReached, in.TargetSoc, tel.State, now)
				}
				if ch.Enabled {
					out = ctrl.Decide(in)
				} else {
					out = core.ControlOutput{Action: domain.ActionNone, StatusCode: "disabled", Explanation: "Ladeboksen er slået fra her, så den styres ikke."}
				}
				if out.Action != domain.ActionNone {
					cmdDetail = decisionDetail(v.Soc, g, plan, priceNow, e.loc)
				}
				if !dryRun {
					e.sendAlerts(ch, v.Name, settings["notify_targets"], out.Alerts)
				}
			}
		}

		shadowAction := ""
		if out.Action != domain.ActionNone && out.Action != "" {
			ctrl := e.controllerFor(ch.ID)
			if dryRun {
				govDec := e.governor.Allow(ch.ID, out.Action, out.Priority)
				shadowAction = fmt.Sprintf("Ville sende %s (%s)", Word(string(out.Action)), govDec.Reason)
				ctrl.Commit(out, core.CommandSent, now)
				e.mu.Lock()
				if e.lastShadow[ch.ID] != shadowAction {
					e.lastShadow[ch.ID] = shadowAction
					e.db.AppendEvent("dry_run", "info", ch.ID, ch.Name+": "+shadowAction, out.Explanation, "ikke udført (prøvekørsel)")
				}
				e.mu.Unlock()
			} else {
				var car *domain.Vehicle
				if v, ok := vehByID[ch.ActiveVehicleID]; ok && !isGuestCharger {
					car = &v
				}
				e.runCommand(ctx, now, round, ch, car, ctrl, out, cmdDetail)
			}
		}
		if !dryRun {
			e.saveControl(ch, now)
		}

		// Statussætningen laves her og ingen andre steder, når styringen har besluttet sig, og kommandoen er sendt
		sin := e.statusInput(now, ch, tel, out.StatusCode, isGuestCharger, dryRun)
		sin.Resting = out.Action == domain.ActionStart && strings.HasPrefix(e.lastRejected[ch.ID], string(domain.ActionStart)+":")
		v, hasVeh := vehByID[ch.ActiveVehicleID]
		if sin.NoVehicle = !hasVeh; hasVeh {
			sin.addVehicle(v, goalByVeh[v.ID], planByVeh[v.ID], planInByVeh[v.ID], reached || out.StatusCode == "target_reached", tel.EnergyKwh)
		} else if ch.Enabled {
			noVehicle = true
		}
		status := core.BuildStatus(sin.StatusInput)
		if _, seen := vehStatus[v.ID]; hasVeh && (!seen || sin.Snap.Plugged) {
			sin.Away = chargesAway(v, vehTelems[v.ID])
			vehStatus[v.ID] = core.BuildStatus(sin.StatusInput)
		}
		if sin.Snap.GuestHold {
			activeVehName = "Gæst"
		}
		e.logStatus(ch, status)
		chargerViews = append(chargerViews, domain.ChargerView{
			Charger:           ch,
			Telemetry:         tel,
			ActiveVehicleName: activeVehName,
			Status:            status,
			StatusExplain:     status.Text,
			ShadowAction:      shadowAction,
			DryRun:            dryRun,
		})
	}

	for i := range vehViews {
		vv := &vehViews[i]
		st, ok := vehStatus[vv.Vehicle.ID]
		if !ok {
			st = core.BuildStatus(core.StatusInput{
				DryRun: dryRun, Enabled: true, Online: true, State: domain.ChargerConnected, Mode: vv.Vehicle.ChargeMode,
				Away: chargesAway(vv.Vehicle, vv.Telemetry), NoVehicle: noVehicle, NoCharger: !noVehicle,
			})
		}
		vv.Status = st
		vv.Activity = core.ApplyStatus(vv.Activity, st)
		if dryRun {
			vv.ShadowDecision = st.Text
		}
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

	haConnected := e.ha.Load() != nil && e.ha.Load().Connected(ctx)
	site := domain.SiteSummary{
		Online:        haConnected || chargerTotalW > 0,
		ChargerTotalW: chargerTotalW,
	}
	if mirrorSnap != nil {
		site.Online = site.Online || mirrorSnap.Site.Online
		site.GridW = mirrorSnap.Site.GridW
		site.PVW = mirrorSnap.Site.PVW
		site.HouseW = mirrorSnap.Site.HouseW
		site.HasSolar = mirrorSnap.Site.HasSolar
		site.HasBattery = mirrorSnap.Site.HasBattery
		site.SurplusW = mirrorSnap.Site.SurplusW
		if mirrorSnap.Site.ChargerTotalW > site.ChargerTotalW {
			site.ChargerTotalW = mirrorSnap.Site.ChargerTotalW
		}
		if !haConnected {
			haConnected = mirrorSnap.HA.Connected
		}
	}

	ocppConn := []string{}
	if e.ocpp != nil {
		ocppConn = e.ocpp.ConnectedIDs()
	}

	for _, v := range vehicles {
		if at := e.socMeasured(v.ID); followsTesla(v) && !at.IsZero() {
			e.remember(keySoc+v.ID, at.UTC().Format(time.RFC3339), now, time.Minute)
		}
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
		Guest:         e.GuestState(),
		Vehicles:      vehViews,
		Chargers:      chargerViews,
		Checks:        checks,
	}

	e.mu.Lock()
	e.lastState = state
	e.mu.Unlock()
	e.broadcast(state)
}

func (e *Engine) pollVehicle(ctx context.Context, v *domain.Vehicle, mirrorSnap *drivers.V1MirrorSnapshot, homeLat, homeLon float64, now time.Time, force bool) *domain.VehicleTelemetry {
	// 1. Direkte gratis Tesla Owner API (hvis tokens findes i secrets.json)
	if v.APIDriver == "tesla_owner" || v.APIDriver == "tesla_fleet" {
		tc := e.teslaFor(*v)
		if tc.Configured() {
			v.SupportsCommands = (e.ha.Load() != nil && e.ha.Load().Configured() && v.HAConfigJSON != "" && v.HAConfigJSON != "{}") || tc.SupportsCommands()
			res := tc.Poll(ctx, homeLat, homeLon, force)
			if res != nil && res.Online {
				if res.Soc != nil {
					v.Soc = res.Soc
				}
				if res.RangeKm != nil {
					v.RangeKm = res.RangeKm
				}
				// Sover bilen, er dens kabelmelding gammel. Så gælder det, ladeboksen sidst sagde.
				if res.Awake && res.Plugged != nil {
					v.Plugged = *res.Plugged
					e.noteOwnPlug(v.ID, *res.Plugged, res.ReadAt)
				}
				if res.Awake && res.Charging != nil {
					v.Charging = *res.Charging
				}
				if res.Awake && res.Soc != nil {
					e.noteSoc(v.ID, res.ReadAt)
				}
				v.LastAPISync = now.Format(time.RFC3339)
				_ = e.db.UpdateVehicleLive(*v)

				tel := res.Telemetry
				// Bevar seneste kendte GPS, temperaturer, odometer, detaljer og låsestatus fra DB hvis bilen sover efter opstart
				if !res.Awake {
					if prev, err := e.db.GetVehicleTelemetry(v.ID); err == nil && prev != nil {
						if tel.Latitude == nil {
							tel.Latitude = prev.Latitude
						}
						if tel.Longitude == nil {
							tel.Longitude = prev.Longitude
						}
						if tel.Heading == nil {
							tel.Heading = prev.Heading
						}
						if tel.IsHome == nil {
							tel.IsHome = prev.IsHome
						}
						if tel.LocationName == "" && prev.LocationName != "" {
							moved := false
							if tel.Latitude != nil && tel.Longitude != nil && prev.Latitude != nil && prev.Longitude != nil {
								dLat := (*tel.Latitude - *prev.Latitude) * 111320
								dLon := (*tel.Longitude - *prev.Longitude) * 62000
								moved = math.Hypot(dLat, dLon) > 100
							}
							if !moved {
								tel.LocationName = prev.LocationName
							}
						}
						if tel.InsideTempC == nil {
							tel.InsideTempC = prev.InsideTempC
						}
						if tel.OutsideTempC == nil {
							tel.OutsideTempC = prev.OutsideTempC
						}
						if tel.DriverTempC == nil {
							tel.DriverTempC = prev.DriverTempC
						}
						if tel.OdometerKm == nil {
							tel.OdometerKm = prev.OdometerKm
						}
						if tel.Locked == nil {
							tel.Locked = prev.Locked
						}
						if tel.SentryMode == nil {
							tel.SentryMode = prev.SentryMode
						}
						if tel.ChargeLimitSoc == nil {
							tel.ChargeLimitSoc = prev.ChargeLimitSoc
						}
						if prev.Details != nil {
							cp := *prev.Details
							cp.Preconditioning = false
							cp.FrontDefrost = false
							cp.RearDefrost = false
							cp.FanStatus = 0
							if !v.Plugged && !v.Charging {
								cp.ChargePortOpen = false
							}
							cp.FleetConnected = tc.SupportsCommands()
							tel.Details = &cp
						}
					}
					e.mergeHAControls(ctx, v.HAConfigJSON, &tel)
				}
				if tel.Details == nil {
					tel.Details = &domain.VehicleDetails{}
				}
				tel.Details.FleetConnected = tc.SupportsCommands()
				_ = e.db.SaveVehicleTelemetry(tel)
				return &tel
			}
		}
	}

	// 2. Direkte Home Assistant fallback/bridge (ha_config)
	if e.ha.Load() != nil && e.ha.Load().Configured() && v.HAConfigJSON != "" && v.HAConfigJSON != "{}" {
		soc, rng, plg, chg := e.ha.Load().PollVehicleHA(ctx, v.HAConfigJSON)
		tel, _ := e.db.GetVehicleTelemetry(v.ID)
		if tel == nil {
			tel = &domain.VehicleTelemetry{VehicleID: v.ID}
		}
		ctrlChanged := e.mergeHAControls(ctx, v.HAConfigJSON, tel)
		if soc != nil || rng != nil || chg != nil || ctrlChanged {
			if soc != nil {
				v.Soc = soc
			}
			if rng != nil {
				v.RangeKm = rng
			}
			if plg != nil {
				v.Plugged = *plg
				if tel.Awake { // Sover bilen, er det en gammel melding
					e.noteOwnPlug(v.ID, *plg, now)
				}
			}
			if chg != nil {
				v.Charging = *chg
			}
			v.LastAPISync = now.Format(time.RFC3339)
			_ = e.db.UpdateVehicleLive(*v)
			tel.UpdatedAt = now.Format(time.RFC3339)
			_ = e.db.SaveVehicleTelemetry(*tel)
			return tel
		}
	}

	// 3. Valgfri v1-mirror (kun i shadow-mode)
	if mirrorSnap != nil {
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
			_ = e.db.UpdateVehicleLive(*v)
			tel := domain.VehicleTelemetry{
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
				Heading:        mv.Telemetry.Heading,
				ChargeLimitSoc: mv.Telemetry.ChargeLimitSoc,
				ChargerPowerKw: mv.Telemetry.ChargerPowerKw,
				IsHome:         mv.Telemetry.IsHome,
				LocationName:   mv.Telemetry.LocationName,
				UpdatedAt:      now.Format(time.RFC3339),
			}
			_ = e.db.SaveVehicleTelemetry(tel)
			return &tel
		}
	}

	tel, _ := e.db.GetVehicleTelemetry(v.ID)
	return tel
}

func (e *Engine) pollCharger(ctx context.Context, ch domain.Charger, mirrorSnap *drivers.V1MirrorSnapshot, now time.Time) (domain.ChargerTelemetry, string) {
	if ch.Driver == "zaptec" {
		z := e.zaptecFor(ch)
		if z.Configured() {
			tel := z.Poll(ctx)
			return tel, z.SessionID()
		}
	}
	if ch.Driver == "ocpp" && e.ocpp != nil {
		if tel, ok := e.ocpp.Telemetry(ch.ID); ok {
			return tel, ""
		}
	}
	if ch.Driver == "goe" {
		var cfg map[string]any
		if json.Unmarshal([]byte(ch.ConfigJSON), &cfg) == nil {
			if host, ok := cfg["host"].(string); ok && host != "" {
				cli := &drivers.GoeChargerClient{Host: host, Client: drivers.SharedHTTPClient}
				if tel, err := cli.Poll(ctx, ch.ID); err == nil {
					return tel, ""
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
			}, ""
		}
	}
	return domain.ChargerTelemetry{
		ChargerID:    ch.ID,
		State:        domain.ChargerOffline,
		Online:       false,
		ActivePhases: ch.Phases,
		UpdatedAt:    now,
	}, ""
}

func (e *Engine) executeChargerCommand(ctx context.Context, ch domain.Charger, action domain.Action, amps int) error {
	switch ch.Driver {
	case "zaptec":
		z := e.zaptecFor(ch)
		if !z.Configured() {
			return fmt.Errorf("Zaptec credentials mangler i secrets.json")
		}
		switch action {
		case domain.ActionStart:
			return z.Start(ctx)
		case domain.ActionStop:
			return z.Stop(ctx)
		case domain.ActionSetCurrent:
			return z.SetCurrent(ctx, float64(amps))
		case domain.ActionRestart:
			return z.Restart(ctx)
		}
	case "ocpp":
		if e.ocpp == nil {
			return fmt.Errorf("OCPP-server ikke aktiv")
		}
		switch action {
		case domain.ActionStart:
			return e.ocpp.SendCommand(ctx, ch.ID, "RemoteStartTransaction", map[string]any{"connectorId": 1, "idTag": "EVLEDGER"})
		case domain.ActionStop:
			tx := e.ocpp.Transaction(ch.ID)
			if tx == 0 {
				return fmt.Errorf("ladeboksen har ikke meldt en ladning, der kan stoppes")
			}
			return e.ocpp.SendCommand(ctx, ch.ID, "RemoteStopTransaction", map[string]any{"transactionId": tx})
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
	return fmt.Errorf("live styring for driver %q understøtter ikke %s", ch.Driver, action)
}

// SendVehicleCommand udfører en bruger-initieret bilkommando (direkte via signeret Tesla Fleet API, med HA som fallback).
func (e *Engine) SendVehicleCommand(ctx context.Context, vehicleID, command string, params map[string]any, actor string) (string, error) {
	if e.State().DryRun {
		e.db.AppendEvent("dry_run", "info", vehicleID, fmt.Sprintf("%s, bedt om af %s", Word(command), actor), "prøvekørsel", "ikke sendt")
		return fmt.Sprintf("Prøvekørsel: '%s' blev logget men ikke sendt.", command), nil
	}
	vehicles, err := e.db.ListVehicles()
	if err != nil {
		return "", err
	}
	var veh *domain.Vehicle
	for i := range vehicles {
		if vehicles[i].ID == vehicleID {
			veh = &vehicles[i]
			break
		}
	}
	if veh == nil {
		return "", fmt.Errorf("bil ikke fundet")
	}

	// Start og stop af ladningen går gennem samme kommandovagt som ladeboksen, når bilen holder hjemme i laderen.
	chargeAction := domain.ActionNone
	switch command {
	case "charge_start":
		chargeAction = domain.ActionStart
	case "charge_stop":
		chargeAction = domain.ActionStop
	}
	homeCharger := ""
	if chargeAction != domain.ActionNone {
		homeCharger = e.pluggedCharger(vehicleID)
	}
	if homeCharger != "" {
		defer e.BeginChoice()() // Så planen ikke sender noget oveni imens
		if dec := e.governor.Allow(homeCharger, chargeAction, true); !dec.Allowed {
			e.db.AppendEvent("governor", "warn", homeCharger, "Holdt tilbage: "+Word(command), dec.Reason, "afvist")
			return "", fmt.Errorf("vent lidt: %s", dec.Reason)
		}
	}

	via := "HA"
	var cmdErr error
	tc := e.teslaFor(*veh)
	if tc != nil && tc.SupportsCommands() {
		via = "Tesla Fleet"
		cmdErr = tc.SendFleetCommand(ctx, command, params)
	} else if e.ha.Load() != nil && e.ha.Load().Configured() {
		cmdErr = e.ha.Load().SendVehicleCommand(ctx, veh.HAConfigJSON, command, params)
	} else {
		return "", fmt.Errorf("hverken Tesla Fleet eller Home Assistant er konfigureret til bilkommandoer")
	}
	if homeCharger != "" {
		e.governor.Record(homeCharger, chargeAction, cmdErr == nil)
		if cmdErr == nil {
			e.markUser(homeCharger, chargeAction)
		}
	}
	if cmdErr != nil {
		e.db.AppendEvent("vehicle", "error", vehicleID, fmt.Sprintf("%s: %s lykkedes ikke (via %s)", veh.Name, Word(command), via), actor, cmdErr.Error())
		return "", cmdErr
	}

	// Opdatér bilens telemetri optimistisk med det samme så brugeren straks ser knapper og bil-animation skifte tilstand,
	// og følg op med friske polls efter 3s og 8s så den rigtige status fra bilen bekræftes.
	e.applyOptimisticCommand(vehicleID, command, params)
	if tc != nil && tc.Configured() {
		tc.PollFast(5 * time.Minute)
	}
	e.db.AppendEvent("vehicle", "info", vehicleID, fmt.Sprintf("%s: %s, sendt af %s (via %s)", veh.Name, Word(command), actor, via), "bruger", "ok")
	e.TriggerTick()
	go func() {
		time.Sleep(3 * time.Second)
		if tc != nil && tc.Configured() {
			tc.PollFast(5 * time.Minute)
		}
		e.TriggerTick()
		time.Sleep(5 * time.Second)
		if tc != nil && tc.Configured() {
			tc.PollFast(5 * time.Minute)
		}
		e.TriggerTick()
	}()
	return fmt.Sprintf("Udført på %s (%s)", veh.Name, via), nil
}

func (e *Engine) mergeHAControls(ctx context.Context, haConfigJSON string, tel *domain.VehicleTelemetry) bool {
	if e.ha.Load() == nil || !e.ha.Load().Configured() || haConfigJSON == "" || haConfigJSON == "{}" {
		return false
	}
	ctrl := e.ha.Load().PollVehicleControlsHA(ctx, haConfigJSON)
	if ctrl == nil {
		return false
	}
	if ctrl.Locked != nil {
		tel.Locked = ctrl.Locked
	}
	if ctrl.ClimateOn != nil {
		tel.ClimateOn = ctrl.ClimateOn
	}
	if ctrl.DefrostOn != nil {
		tel.DefrostOn = ctrl.DefrostOn
	}
	if ctrl.SentryMode != nil {
		tel.SentryMode = ctrl.SentryMode
	}
	if ctrl.InsideTempC != nil {
		tel.InsideTempC = ctrl.InsideTempC
	}
	if ctrl.OutsideTempC != nil {
		tel.OutsideTempC = ctrl.OutsideTempC
	}
	if ctrl.DriverTempC != nil {
		tel.DriverTempC = ctrl.DriverTempC
	}
	if ctrl.ChargeLimitSoc != nil {
		tel.ChargeLimitSoc = ctrl.ChargeLimitSoc
	}
	return true
}

func (e *Engine) applyOptimisticCommand(vehicleID, command string, params map[string]any) {
	tel, _ := e.db.GetVehicleTelemetry(vehicleID)
	if tel == nil {
		tel = &domain.VehicleTelemetry{VehicleID: vehicleID}
	}
	if tel.Details == nil {
		tel.Details = &domain.VehicleDetails{}
	}
	det := tel.Details
	t, f := true, false
	changed := true
	switch strings.ToLower(strings.TrimSpace(command)) {
	case "lock", "door_lock":
		tel.Locked = &t
	case "unlock", "door_unlock":
		tel.Locked = &f
	case "open_frunk":
		det.FrunkOpen = true
	case "open_trunk", "actuate_trunk":
		det.TrunkOpen = !det.TrunkOpen
	case "close_trunk":
		det.TrunkOpen = false
	case "vent_windows":
		det.WindowFL, det.WindowFR, det.WindowRL, det.WindowRR = true, true, true, true
	case "close_windows":
		det.WindowFL, det.WindowFR, det.WindowRL, det.WindowRR = false, false, false, false
	case "open_charge_port":
		det.ChargePortOpen = true
	case "close_charge_port":
		det.ChargePortOpen = false
	case "climate_on":
		tel.ClimateOn = &t
	case "climate_off":
		tel.ClimateOn = &f
		tel.DefrostOn = &f
		det.FrontDefrost = false
		det.RearDefrost = false
		det.Preconditioning = false
		det.ClimateKeeper = "off"
	case "defrost_on":
		tel.DefrostOn = &t
		tel.ClimateOn = &t
		det.FrontDefrost = true
		det.RearDefrost = true
		det.Preconditioning = true
	case "defrost_off":
		tel.DefrostOn = &f
		det.FrontDefrost = false
		det.RearDefrost = false
	case "sentry_on":
		tel.SentryMode = &t
	case "sentry_off":
		tel.SentryMode = &f
	case "set_temperature", "set_temps":
		for _, k := range []string{"driver_temp", "temp", "temperature", "value"} {
			if raw, ok := params[k]; ok {
				if v, ok := raw.(float64); ok && v >= 15 && v <= 28 {
					tel.DriverTempC = &v
					tel.ClimateOn = &t
					break
				}
			}
		}
		if raw, ok := params["passenger_temp"]; ok {
			if v, ok := raw.(float64); ok && v >= 15 && v <= 28 {
				det.PassengerTempC = &v
			}
		} else if tel.DriverTempC != nil {
			v := *tel.DriverTempC
			det.PassengerTempC = &v
		}
	case "set_seat_heater":
		seat, _ := params["seat"].(string)
		lvl := 0
		if v, ok := params["level"].(float64); ok {
			lvl = int(v)
		}
		switch strings.ToLower(seat) {
		case "fl", "front_left", "driver", "0":
			det.SeatHeaterFL = lvl
		case "fr", "front_right", "passenger", "1":
			det.SeatHeaterFR = lvl
		case "rl", "rear_left", "2":
			det.SeatHeaterRL = lvl
		case "rc", "rear_center", "4":
			det.SeatHeaterRC = lvl
		case "rr", "rear_right", "5":
			det.SeatHeaterRR = lvl
		}
	case "set_auto_seat":
		on, _ := params["on"].(bool)
		seat, _ := params["seat"].(string)
		switch strings.ToLower(seat) {
		case "fl", "front_left", "driver":
			det.AutoSeatFL = on
		case "fr", "front_right", "passenger":
			det.AutoSeatFR = on
		default:
			det.AutoSeatFL = on
			det.AutoSeatFR = on
		}
	case "steering_heater_on":
		det.SteeringWheelHeater = true
	case "steering_heater_off":
		det.SteeringWheelHeater = false
	case "set_steering_heater":
		if on, ok := params["on"].(bool); ok {
			det.SteeringWheelHeater = on
		}
	case "set_climate_keeper":
		if m, ok := params["mode"].(string); ok {
			det.ClimateKeeper = strings.ToLower(m)
			if det.ClimateKeeper != "off" {
				tel.ClimateOn = &t
			}
		}
	case "set_cabin_overheat":
		if m, ok := params["mode"].(string); ok {
			det.CabinOverheat = strings.ToLower(m)
		}
	case "set_bioweapon":
		if on, ok := params["on"].(bool); ok {
			det.BioweaponMode = on
			if on {
				tel.ClimateOn = &t
			}
		}
	case "set_charge_limit":
		for _, k := range []string{"percent", "value"} {
			if raw, ok := params[k]; ok {
				if v, ok := raw.(float64); ok && v >= 50 && v <= 100 {
					tel.ChargeLimitSoc = &v
					break
				}
			}
		}
	case "set_charging_amps":
		for _, k := range []string{"amps", "charging_amps", "value"} {
			if raw, ok := params[k]; ok {
				if v, ok := raw.(float64); ok && v >= 5 && v <= 32 {
					iv := int(v)
					det.ChargingAmps = &iv
					break
				}
			}
		}
	case "set_valet":
		if on, ok := params["on"].(bool); ok {
			det.ValetMode = on
		}
	case "activate_speed_limit":
		det.SpeedLimitActive = true
	case "deactivate_speed_limit":
		det.SpeedLimitActive = false
	case "set_speed_limit":
		if v, ok := params["kmh"].(float64); ok {
			det.SpeedLimitKmh = &v
		}
	default:
		changed = false
	}
	if changed {
		tel.Awake = true
		tel.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		_ = e.db.SaveVehicleTelemetry(*tel)
	}
}

// SyncVehicle tvinger et friskt bil-poll (og vækker bilen direkte via Tesla Fleet eller HA hvis wake=true og live).
func (e *Engine) SyncVehicle(ctx context.Context, vehicleID string, wake bool, actor string) error {
	vehicles, err := e.db.ListVehicles()
	if err != nil {
		return err
	}
	var veh *domain.Vehicle
	for i := range vehicles {
		if vehicles[i].ID == vehicleID {
			veh = &vehicles[i]
			break
		}
	}
	if veh == nil {
		return fmt.Errorf("bil ikke fundet")
	}
	tc := e.teslaFor(*veh)
	if wake && !e.State().DryRun {
		if tc != nil && tc.SupportsCommands() {
			_ = tc.WakeUp(ctx)
		} else if e.ha.Load() != nil && e.ha.Load().Configured() {
			_ = e.ha.Load().SendVehicleCommand(ctx, veh.HAConfigJSON, "wake", nil)
		}
	}
	if tc != nil && tc.Configured() {
		tc.PollFast(3 * time.Minute)
	}
	e.db.AppendEvent("vehicle", "info", vehicleID, fmt.Sprintf("%s: nye tal hentet af %s", veh.Name, actor), "bruger", "ok")
	e.TriggerTick()
	if wake {
		go func() {
			time.Sleep(5 * time.Second)
			if tc != nil && tc.Configured() {
				tc.PollFast(3 * time.Minute)
			}
			e.TriggerTick()
		}()
	}
	return nil
}

// SendZaptecCommand sender en eksplicit bruger-kommando til en Zaptec-ladeboks gennem CommandGovernor.
func (e *Engine) SendZaptecCommand(ctx context.Context, chargerID, command string, val any, actor string) (string, error) {
	if e.State().DryRun {
		e.db.AppendEvent("dry_run", "info", chargerID, fmt.Sprintf("Ladeboksen: %s, bedt om af %s", Word(command), actor), "prøvekørsel", "ikke sendt")
		return fmt.Sprintf("Prøvekørsel: Zaptec '%s' blev ikke sendt.", command), nil
	}
	chargers, err := e.db.ListChargers()
	if err != nil {
		return "", err
	}
	var ch *domain.Charger
	for i := range chargers {
		if chargers[i].ID == chargerID {
			ch = &chargers[i]
			break
		}
	}
	if ch == nil || ch.Driver != "zaptec" {
		return "", fmt.Errorf("Zaptec-ladeboks ikke fundet")
	}
	z := e.zaptecFor(*ch)
	if !z.Configured() {
		return "", fmt.Errorf("Zaptec credentials mangler")
	}

	var action domain.Action
	switch command {
	case "start", "resume", "authorize":
		action = domain.ActionStart
	case "stop", "deauthorize":
		action = domain.ActionStop
	case "restart":
		action = domain.ActionRestart
	case "set_current", "set_phases":
		action = domain.ActionSetCurrent
	default:
		return "", fmt.Errorf("ukendt Zaptec-kommando: %s", command)
	}

	dec := e.governor.Allow(ch.ID, action, true)
	if !dec.Allowed {
		e.db.AppendEvent("governor", "warn", ch.ID, "Ladeboksen skal have lidt ro. Ikke sendt: "+Word(command), dec.Reason, "afvist")
		return "", fmt.Errorf("afvist af sikkerhedsvagt: %s", dec.Reason)
	}

	var cmdErr error
	switch command {
	case "start":
		cmdErr = z.Start(ctx)
	case "resume":
		cmdErr = z.Resume(ctx)
	case "authorize":
		cmdErr = z.Authorize(ctx)
	case "stop":
		cmdErr = z.Stop(ctx)
	case "deauthorize":
		cmdErr = z.Deauthorize(ctx)
	case "restart":
		cmdErr = z.Restart(ctx)
	case "set_current":
		amps := 16.0
		if f, ok := val.(float64); ok {
			amps = f
		}
		cmdErr = z.SetCurrent(ctx, amps)
	case "set_phases":
		ph := 3
		if f, ok := val.(float64); ok {
			ph = int(f)
		}
		cmdErr = z.SetPhases(ctx, ph)
	}
	msg := "Zaptec-kommando udført"
	if errors.Is(cmdErr, drivers.ErrNothingSent) {
		// Boksen er åben. Så er det bilen selv, der skal i gang.
		cmdErr = nil
		msg = "Ladeboksen er allerede åben – bilen skal selv begynde"
		if v := e.vehicleByID(ch.ActiveVehicleID); v != nil {
			if tc := e.teslaFor(*v); tc != nil && tc.SupportsCommands() {
				if cmdErr = tc.SendFleetCommand(ctx, "charge_start", nil); cmdErr == nil {
					msg = "Bilen er bedt om at begynde"
				}
			}
		}
	}
	e.governor.Record(ch.ID, action, cmdErr == nil)
	if cmdErr != nil {
		e.db.AppendEvent("charge", "error", ch.ID, "Ladeboksen: "+Word(command)+" lykkedes ikke", actor, cmdErr.Error())
		return "", cmdErr
	}
	if action == domain.ActionStart || action == domain.ActionStop {
		e.markUser(ch.ID, action)
	}
	e.db.AppendEvent("charge", "info", ch.ID, fmt.Sprintf("Ladeboksen: %s, sendt af %s", Word(command), actor), "bruger", "ok")
	e.TriggerTick()
	return msg, nil
}

// resolveWeekPlan finder næste aktiverede dag i ugeplanen (0=Man .. 6=Søn) og returnerer (ready_by, target_soc, ok).
func resolveWeekPlan(rawJSON string, nowLocal time.Time) (string, float64, bool) {
	var plan map[string]struct {
		Enabled   bool    `json:"enabled"`
		ReadyBy   string  `json:"ready_by"`
		TargetSoc float64 `json:"target_soc"`
	}
	if json.Unmarshal([]byte(rawJSON), &plan) != nil || len(plan) == 0 {
		return "", 0, false
	}
	// Go Weekday: Sunday=0, Monday=1..Saturday=6 -> v1 index: Monday=0..Sunday=6
	wd := (int(nowLocal.Weekday()) + 6) % 7
	for offset := 0; offset < 7; offset++ {
		dayIdx := (wd + offset) % 7
		entry, ok := plan[strconv.Itoa(dayIdx)]
		if !ok || !entry.Enabled {
			continue
		}
		if offset == 0 && entry.ReadyBy != "" {
			parts := strings.Split(entry.ReadyBy, ":")
			if len(parts) == 2 {
				hh, _ := strconv.Atoi(parts[0])
				mm, _ := strconv.Atoi(parts[1])
				todayTarget := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), hh, mm, 0, 0, nowLocal.Location())
				if !todayTarget.After(nowLocal) {
					continue
				}
			}
		}
		return entry.ReadyBy, entry.TargetSoc, true
	}
	return "", 0, false
}
