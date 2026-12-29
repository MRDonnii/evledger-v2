package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
	"github.com/MRDonnii/evledger-v2/internal/drivers"
	"github.com/MRDonnii/evledger-v2/internal/store"
)

// Prøverne her kører hele nætter gennem den rigtige motor (Tick) mod en efterligning af Zaptecs sky og en bil.
// Kun uret, priserne og bilen er opdigtede. Alt andet er den kode, der styrer den rigtige ladeboks.

type fakeCar struct {
	soc, limit, capacity float64
	kw                   float64
	startLag             time.Duration // Fra start er sendt, til bilen trækker strøm
	ignoreStarts         int           // Så mange starter bliver taget imod, men bilen gør ingenting
}

type fakeBox struct {
	mu        sync.Mutex
	now       time.Time
	plugged   bool
	session   int
	mode      string // Zaptecs egne tal: 1 tom, 2 venter på godkendelse, 3 åben, 5 afsluttet
	finalStop bool
	energy    float64
	openAt    time.Time
	stalled   bool // Bilen trækker ikke, selv om boksen er åben
	offline   bool
	failCmds  int    // Så mange kommandoer svarer skyen fejl på
	blank     bool   // Skyen svarer uden tilstand
	onState   func() // Kaldes én gang, mens motoren venter på svar fra skyen
	onCmd     func() // Kaldes, når en kommando når frem
	car       *fakeCar

	charging bool
	toggles  int
	log      []string
	starts   int
	stops    int
	sets     int
}

func (b *fakeBox) power() float64 {
	if !b.plugged || b.mode != "3" || b.stalled || b.finalStop || b.now.Before(b.openAt.Add(b.car.startLag)) || b.car.soc >= b.car.limit {
		return 0
	}
	kw := b.car.kw
	switch {
	case b.car.soc >= 98:
		kw *= 0.35
	case b.car.soc >= 90:
		kw *= 0.75
	}
	return kw
}

func (b *fakeBox) step(d time.Duration) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.now = b.now.Add(d)
	kw := b.power()
	if on := kw > 0; on != b.charging {
		b.charging = on
		b.toggles++
		b.log = append(b.log, fmt.Sprintf("%s bil lader=%v soc=%.1f", b.now.Format("15:04:05"), on, b.car.soc))
	}
	kwh := kw * d.Hours()
	b.energy += kwh
	b.car.soc = math.Min(100, b.car.soc+kwh*0.92/b.car.capacity*100)
	if b.plugged && b.mode == "3" && b.car.soc >= b.car.limit {
		b.mode = "5"
	}
}

func (b *fakeBox) note(cmd string) {
	b.log = append(b.log, fmt.Sprintf("%s kommando %s", b.now.Format("15:04:05"), cmd))
}

func (b *fakeBox) open() {
	b.starts++
	if !b.plugged {
		return
	}
	if b.car.ignoreStarts > 0 {
		b.car.ignoreStarts--
		return
	}
	b.mode, b.finalStop, b.openAt = "3", false, b.now
}

func (b *fakeBox) plugIn() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.plugged, b.mode, b.finalStop, b.energy = true, "2", false, 0
	b.session++
}

func (b *fakeBox) unplug() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.plugged, b.mode = false, "1"
}

func (b *fakeBox) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if hook := b.onState; hook != nil && strings.HasSuffix(r.URL.Path, "/state") {
		b.onState = nil
		hook()
	}
	switch {
	case strings.HasSuffix(r.URL.Path, "/oauth/token"):
		_, _ = w.Write([]byte(`{"access_token":"x","expires_in":999999}`))
	case strings.HasSuffix(r.URL.Path, "/state"):
		online, mode := "1", b.mode
		if b.offline {
			online = "0"
		}
		if b.blank {
			mode = ""
		}
		kw := b.power()
		amps := kw * 1000 / 690
		row := func(id int, v string) map[string]any {
			return map[string]any{"StateId": id, "ValueAsString": v, "Timestamp": b.now.UTC().Format("2006-01-02T15:04:05")}
		}
		fs := "0"
		if b.finalStop {
			fs = "1"
		}
		num := func(f float64) string { return strconv.FormatFloat(f, 'f', 3, 64) }
		_ = json.NewEncoder(w).Encode([]map[string]any{
			row(-2, online), row(710, mode), row(513, num(kw*1000)), row(553, num(b.energy)),
			row(507, num(amps)), row(508, num(amps)), row(509, num(amps)), row(510, "16"), row(718, fs),
			row(721, fmt.Sprintf("s%d", b.session)),
		})
	default:
		cmd := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		b.note(cmd)
		if b.onCmd != nil {
			b.onCmd()
		}
		if b.failCmds > 0 {
			b.failCmds--
			http.Error(w, "fejl", http.StatusInternalServerError)
			return
		}
		switch cmd {
		case "authorizecharge", "507":
			b.open()
		case "506":
			b.stops++
			if b.plugged { // En tom boks bliver ved med at være tom
				b.mode, b.finalStop = "5", true
			}
		case "update":
			b.sets++
		default:
			b.log = append(b.log, "UVENTET "+cmd)
		}
	}
}

// boxRouter sender hvert kald videre til den rigtige efterligning, så mange nætter kan køre samtidig.
type boxRouter struct {
	mu    sync.Mutex
	boxes map[string]*fakeBox
}

func (r *boxRouter) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if strings.HasSuffix(req.URL.Path, "/oauth/token") {
		_, _ = w.Write([]byte(`{"access_token":"x","expires_in":999999}`))
		return
	}
	parts := strings.Split(strings.Trim(req.URL.Path, "/"), "/")
	r.mu.Lock()
	b := r.boxes[parts[2]]
	r.mu.Unlock()
	b.ServeHTTP(w, req)
}

var (
	fakeCloudOnce sync.Once
	fakeCloud     = &boxRouter{boxes: map[string]*fakeBox{}}
)

type night struct {
	mu     sync.Mutex
	t      *testing.T
	db     *store.DB
	eng    *Engine
	box    *fakeBox
	now    time.Time
	alerts []string
	every  time.Duration // Så tit får motoren bilens batteriprocent at se
	seenAt time.Time
}

var cph = func() *time.Location {
	loc, err := time.LoadLocation("Europe/Copenhagen")
	if err != nil {
		return time.FixedZone("CET", 3600)
	}
	return loc
}()

func at(day, hour, minute int) time.Time {
	return time.Date(2026, 12, day, hour, minute, 0, 0, cph)
}

func newNight(t *testing.T, start time.Time, car fakeCar, prices []domain.PriceSlot, change func(*domain.Vehicle)) *night {
	t.Helper()
	fakeCloudOnce.Do(func() { drivers.SetZaptecBaseURL(httptest.NewServer(fakeCloud).URL) })
	id := newShortID("box")
	if car.capacity == 0 {
		car.capacity = 57.5
	}
	if car.kw == 0 {
		car.kw = 10.9
	}
	if car.limit == 0 {
		car.limit = 100
	}
	box := &fakeBox{now: start, mode: "1", car: &car}
	fakeCloud.mu.Lock()
	fakeCloud.boxes[id] = box
	fakeCloud.mu.Unlock()

	db, err := store.Open(filepath.Join(t.TempDir(), "n.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	cfg, _ := json.Marshal(map[string]string{"id": id, "user": "u", "password": "p"})
	ch := domain.Charger{ID: "boks", Name: "Boks", Driver: "zaptec", ConfigJSON: string(cfg), MaxCurrentA: 16, MinCurrentA: 6, Phases: 3, ActiveVehicleID: "bil", Enabled: true}
	soc := math.Floor(car.soc)
	v := domain.Vehicle{ID: "bil", Name: "Bilen", CapacityKwh: car.capacity, Chemistry: "lfp", ChargeMode: domain.ModeSmart, DefaultChargeMode: "smart",
		TargetSoc: 100, ReadyBy: "06:15", PriceCap: 2, Soc: &soc, APIDriver: "manual"}
	if change != nil {
		change(&v)
	}
	if err := db.SaveVehicle(v); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveCharger(ch); err != nil {
		t.Fatal(err)
	}
	for k, val := range map[string]string{"dry_run": "0", "plan_merge_gap_min": "60", "plan_merge_max_kr": "10", "plan_keep_min_kr": "0.50", "plan_keep_min_pct": "2"} {
		_ = db.SetSetting(k, val)
	}
	n := &night{t: t, db: db, box: box, now: start, every: 5 * time.Minute}
	n.boot(prices)
	return n
}

// boot starter motoren forfra på samme database, som når serveren genstartes.
func (n *night) boot(prices []domain.PriceSlot) {
	n.eng = New(n.db, nil, 0, nil, nil)
	n.eng.clock = func() time.Time { n.mu.Lock(); defer n.mu.Unlock(); return n.now }
	n.eng.priceSlots = prices
	n.eng.notifyHook = func(title, text string) {
		n.alerts = append(n.alerts, n.now.In(cph).Format("15:04")+" "+title)
	}
}

func (n *night) tick() {
	n.mu.Lock()
	n.now = n.now.Add(10 * time.Second)
	n.mu.Unlock()
	n.box.step(10 * time.Second)
	if n.now.Sub(n.seenAt) >= n.every {
		n.seenAt = n.now
		v := n.vehicle()
		soc := math.Floor(n.box.car.soc)
		v.Soc = &soc
		if err := n.db.UpdateVehicleLive(v); err != nil {
			n.t.Fatalf("prøvens database: %v", err)
		}
	}
	n.eng.Tick(context.Background())
}

func (n *night) until(end time.Time, each ...func()) {
	for n.now.Before(end) {
		n.tick()
		for _, f := range each {
			f()
		}
	}
}

func (n *night) vehicle() domain.Vehicle {
	vs, err := n.db.ListVehicles()
	if err != nil || len(vs) != 1 {
		n.t.Fatalf("bil: %v", err)
	}
	return vs[0]
}

func (n *night) edit(f func(*domain.Vehicle)) {
	v := n.vehicle()
	f(&v)
	if err := n.db.SaveVehicle(v); err != nil {
		n.t.Fatal(err)
	}
}

func (n *night) dump() string {
	out := strings.Join(n.box.log, "\n") + "\nbeskeder: " + strings.Join(n.alerts, " | ")
	if ev, err := n.db.ListEvents(60); err == nil {
		for i := len(ev) - 1; i >= 0; i-- {
			out += fmt.Sprintf("\n  %s %s [%s] %s", ev[i].Category, ev[i].Message, ev[i].Reason, ev[i].Result)
		}
	}
	return out
}

func (n *night) want(starts, stops int, minSoc float64) {
	n.t.Helper()
	if n.box.starts != starts || n.box.stops != stops || n.box.car.soc < minSoc || n.box.sets != 0 {
		n.t.Fatalf("starter=%d (skal være %d) stop=%d (%d) strøm sat=%d soc=%.1f (mindst %.1f)\n%s",
			n.box.starts, starts, n.box.stops, stops, n.box.sets, n.box.car.soc, minSoc, n.dump())
	}
}

func (n *night) noAlerts() {
	n.t.Helper()
	for _, a := range n.alerts {
		if !strings.Contains(a, "færdigladet") {
			n.t.Fatalf("uventet besked: %s\n%s", a, n.dump())
		}
	}
}

// nightPrices ligner danske døgnpriser: dyr aften, billig nat, dyr morgen, med lidt uro kvarter for kvarter.
func nightPrices(seed int64) []domain.PriceSlot {
	r := rand.New(rand.NewSource(seed))
	base := []float64{0.62, 0.58, 0.50, 0.44, 0.47, 0.66, 1.10, 1.60, 1.70, 1.45, 1.25, 1.10, 1.00, 1.05, 1.20, 1.50, 2.10, 2.70, 2.80, 2.40, 1.70, 1.20, 0.95, 0.80}
	low := r.Intn(4)
	var out []domain.PriceSlot
	for s := at(27, 12, 0); s.Before(at(30, 0, 0)); s = s.Add(15 * time.Minute) {
		h := s.Hour()
		if h < 6 {
			h = (h + low) % 6
		}
		out = append(out, domain.PriceSlot{Start: s, End: s.Add(15 * time.Minute), Price: math.Round((base[h]+r.Float64()*0.12)*10000) / 10000})
	}
	return out
}

func cost(prices []domain.PriceSlot, from time.Time, kwh, kw float64) float64 {
	sum := 0.0
	for t := from; kwh > 0; t = t.Add(time.Minute) {
		for _, s := range prices {
			if !t.Before(s.Start) && t.Before(s.End) {
				sum += s.Price * kw / 60
			}
		}
		kwh -= kw / 60
	}
	return sum
}

// Almindelige nætter: præcis én start, intet stop, og bilen er klar til tiden.
func TestNightsOneStartNoStop(t *testing.T) {
	nights := 24
	if v, err := strconv.Atoi(os.Getenv("EVL_NIGHTS")); err == nil {
		nights = v
	}
	for i := 0; i < nights; i++ {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			t.Parallel()
			r := rand.New(rand.NewSource(int64(1000 + i)))
			car := fakeCar{soc: 15 + r.Float64()*82, kw: 8 + r.Float64()*3, startLag: time.Duration(r.Intn(180)) * time.Second}
			prices := nightPrices(int64(i))
			n := newNight(t, at(28, 17+r.Intn(5), r.Intn(60)), car, prices, nil)
			n.every = time.Duration(1+r.Intn(10)) * time.Minute
			n.tick()
			n.box.plugIn()
			restarts := map[int]bool{}
			for k := r.Intn(4); k > 0; k-- {
				restarts[r.Intn(4000)] = true
			}
			count := 0
			n.until(at(29, 6, 15), func() {
				if count++; restarts[count] {
					n.boot(prices)
				}
			})
			n.want(1, 0, 98)
			n.until(at(29, 8, 0))
			n.want(1, 0, 98)
			n.noAlerts()
			if n.box.toggles != 2 {
				t.Fatalf("bilen gik i gang/stod stille %d gange\n%s", n.box.toggles, n.dump())
			}
		})
	}
}

// Priserne bliver opdateret midt på natten. En begyndt ladning må ikke flyttes.
func TestNightNewPricesMidCharge(t *testing.T) {
	t.Parallel()
	prices := nightPrices(3)
	n := newNight(t, at(28, 20, 0), fakeCar{soc: 55}, prices, nil)
	n.box.plugIn()
	started := false
	n.until(at(29, 6, 15), func() {
		if n.box.charging && !started {
			started = true
			changed := append([]domain.PriceSlot{}, prices...)
			for i := range changed {
				if changed[i].Start.After(n.now) && changed[i].Start.Before(n.now.Add(2*time.Hour)) {
					changed[i].Price += 3
				}
			}
			n.eng.mu.Lock()
			n.eng.priceSlots = changed
			n.eng.mu.Unlock()
		}
	})
	n.want(1, 0, 98)
}

func TestNightFirstStartIgnored(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 21, 0), fakeCar{soc: 60, ignoreStarts: 1}, nightPrices(1), nil)
	n.box.plugIn()
	n.until(at(29, 6, 15))
	n.want(2, 0, 98)
	n.noAlerts()
}

// Bilen vil slet ikke. Der må højst sendes to forsøg og én afgangssikring, og brugeren skal have besked.
func TestNightCarNeverStarts(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 21, 0), fakeCar{soc: 60, ignoreStarts: 99}, nightPrices(1), nil)
	n.box.plugIn()
	n.until(at(29, 6, 0))
	if n.box.starts < 2 || n.box.starts > 3 || n.box.stops != 0 {
		t.Fatalf("starter=%d stop=%d\n%s", n.box.starts, n.box.stops, n.dump())
	}
	if len(n.alerts) != 1 || !strings.Contains(n.alerts[0], "lader ikke") {
		t.Fatalf("beskeder: %v", n.alerts)
	}
	n.until(at(29, 7, 0))
	if got := strings.Join(n.alerts, "|"); !strings.Contains(got, "nåede ikke målet") {
		t.Fatalf("mangler besked om målet: %v", n.alerts)
	}
}

// Skyen afviser de første forsøg. Det tæller ikke som start, og bilen skal stadig blive klar.
func TestNightCloudErrorsAtStart(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 21, 0), fakeCar{soc: 60}, nightPrices(1), nil)
	n.box.plugIn()
	n.box.failCmds = 3
	n.until(at(29, 6, 15))
	n.want(1, 0, 98)
}

func TestNightOfflineAndBlankAnswers(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 21, 0), fakeCar{soc: 50}, nightPrices(2), nil)
	n.box.plugIn()
	start := time.Time{}
	n.until(at(29, 6, 15), func() {
		if start.IsZero() && n.box.charging {
			start = n.now
		}
		if !start.IsZero() {
			m := n.now.Sub(start)
			n.box.mu.Lock()
			n.box.offline = m > 20*time.Minute && m < 40*time.Minute
			n.box.blank = m > 60*time.Minute && m < 65*time.Minute
			n.box.mu.Unlock()
		}
	})
	n.want(1, 0, 98)
}

// Ladeboksen er væk, når planen begynder. Der sendes intet imens, og ladningen begynder bagefter.
func TestNightOfflineAtPlannedStart(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 21, 0), fakeCar{soc: 70}, nightPrices(2), nil)
	n.box.plugIn()
	n.until(at(28, 23, 0))
	begin := n.eng.State().Vehicles[0].Blocks[0].Start
	n.until(begin.Add(-5 * time.Minute))
	n.box.offline = true
	n.until(begin.Add(25 * time.Minute))
	if len(n.box.log) != 0 {
		t.Fatalf("der blev sendt noget, mens boksen var væk: %v", n.box.log)
	}
	if len(n.alerts) != 1 || !strings.Contains(n.alerts[0], "svarer ikke") {
		t.Fatalf("beskeder: %v", n.alerts)
	}
	n.box.offline = false
	n.until(at(29, 6, 15))
	n.want(1, 0, 98)
}

// Bilen går selv i gang ved tilslutning uden for planen: ét stop, og så planen som normalt.
func TestNightChargesOutsidePlan(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 18, 0), fakeCar{soc: 60}, nightPrices(4), nil)
	n.box.plugIn()
	n.box.mode, n.box.openAt = "3", n.now
	n.until(at(28, 20, 0))
	n.want(0, 1, 60)
	n.until(at(29, 6, 15))
	n.want(1, 1, 98)
	n.noAlerts()
}

// Noget andet bliver ved med at starte bilen. Den må ikke stoppes igen og igen.
func TestNightOutsideRestartIsNotFought(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 17, 0), fakeCar{soc: 20}, nightPrices(4), nil)
	n.box.plugIn()
	n.until(at(28, 21, 0), func() {
		if n.now.Minute()%20 == 0 && n.box.mode != "3" {
			n.box.mu.Lock()
			n.box.mode, n.box.finalStop, n.box.openAt = "3", false, n.now
			n.box.mu.Unlock()
		}
	})
	if n.box.stops != 1 || len(n.alerts) != 1 {
		t.Fatalf("stop=%d beskeder=%v\n%s", n.box.stops, n.alerts, n.dump())
	}
}

func TestNightPauseSendsOneStop(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 21, 0), fakeCar{soc: 40}, nightPrices(2), nil)
	n.box.plugIn()
	n.until(at(29, 6, 0), func() {
		if n.box.charging && n.box.car.soc > 60 && n.vehicle().ChargeMode == domain.ModeSmart {
			n.edit(func(v *domain.Vehicle) { v.ChargeMode = domain.ModePause })
		}
	})
	n.want(1, 1, 60)
	if n.box.car.soc > 65 {
		t.Fatalf("pausen virkede ikke: %.1f", n.box.car.soc)
	}
	// Kablet tages ud: pausen er slut, og næste nat er normal
	n.box.unplug()
	n.until(at(29, 6, 10))
	if m := n.vehicle().ChargeMode; m != domain.ModeSmart {
		t.Fatalf("tilstand efter frakobling: %s", m)
	}
}

// Stop midt i planen holder, også efter en genstart. Start igen giver fri bane.
func TestNightUserStopIsRemembered(t *testing.T) {
	t.Parallel()
	prices := nightPrices(2)
	n := newNight(t, at(28, 21, 0), fakeCar{soc: 40}, prices, nil)
	n.box.plugIn()
	stopped := false
	n.until(at(29, 5, 0), func() {
		if n.box.car.soc > 50 && !stopped {
			stopped = true
			if _, err := n.eng.SendZaptecCommand(context.Background(), "boks", "stop", nil, "test"); err != nil {
				t.Fatal(err)
			}
			n.until(n.now.Add(5 * time.Minute))
			n.boot(prices)
		}
	})
	n.want(1, 1, 50)
	if n.box.car.soc > 53 {
		t.Fatalf("ladningen fortsatte: %.1f", n.box.car.soc)
	}
	if _, err := n.eng.SendZaptecCommand(context.Background(), "boks", "start", nil, "test"); err != nil {
		t.Fatal(err)
	}
	n.until(at(29, 6, 15))
	n.want(2, 1, 60)
}

// Stop om aftenen uden for planen stopper kun den ladning. Natten er stadig planlagt.
func TestEveningStopKeepsNightPlan(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 18, 0), fakeCar{soc: 60}, nightPrices(2), nil)
	n.box.plugIn()
	n.until(at(28, 18, 5))
	if _, err := n.eng.SendZaptecCommand(context.Background(), "boks", "start", nil, "test"); err != nil {
		t.Fatal(err)
	}
	n.until(at(28, 18, 30))
	if !n.box.charging {
		t.Fatalf("brugerens egen start blev stoppet\n%s", n.dump())
	}
	if _, err := n.eng.SendZaptecCommand(context.Background(), "boks", "stop", nil, "test"); err != nil {
		t.Fatal(err)
	}
	n.until(at(29, 6, 15))
	n.want(2, 1, 98)
}

func TestNowModeEndsByItself(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 18, 0), fakeCar{soc: 70, limit: 80}, nightPrices(2), func(v *domain.Vehicle) {
		v.TargetSoc = 80
		v.ChargeMode = domain.ModeNow
	})
	n.box.plugIn()
	n.until(at(28, 20, 0))
	n.want(1, 0, 79.5)
	if m := n.vehicle().ChargeMode; m != domain.ModeSmart {
		t.Fatalf("Lad nu hænger ved: %s\n%s", m, n.dump())
	}
	n.until(at(29, 8, 0))
	n.want(1, 0, 79.5)
}

// "100 % denne gang" gælder både plan og styring, og målet er normalt igen, når kablet er taget ud.
func TestSessionTargetIsUsedAndReverts(t *testing.T) {
	t.Parallel()
	full := 100.0
	n := newNight(t, at(28, 20, 0), fakeCar{soc: 78}, nightPrices(5), func(v *domain.Vehicle) {
		v.TargetSoc = 80
		v.SessionTargetSoc = &full
	})
	n.box.plugIn()
	n.until(at(29, 6, 15))
	n.want(1, 0, 98)
	n.box.unplug()
	n.until(at(29, 6, 25))
	if v := n.vehicle(); v.SessionTargetSoc != nil {
		t.Fatalf("målet for denne gang hænger ved")
	}
}

// Målet er under bilens egen grænse: ét stop ved målet og ingen ny start bagefter.
func TestTargetBelowCarLimit(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 20, 0), fakeCar{soc: 50}, nightPrices(5), func(v *domain.Vehicle) { v.TargetSoc = 80 })
	n.every = time.Minute
	n.box.plugIn()
	n.until(at(29, 8, 0))
	n.want(1, 1, 79)
	if n.box.car.soc > 82 {
		t.Fatalf("ladede for langt: %.1f", n.box.car.soc)
	}
	n.noAlerts()
}

// Ladningen bliver afbrudt udefra. Den får én ny start efter en pause.
func TestExternalStopGetsOneRestart(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 20, 0), fakeCar{soc: 40}, nightPrices(5), nil)
	n.box.plugIn()
	cut := false
	n.until(at(29, 6, 15), func() {
		if !cut && n.box.car.soc > 60 {
			cut = true
			n.box.mu.Lock()
			n.box.mode, n.box.finalStop = "5", true
			n.box.mu.Unlock()
		}
	})
	n.want(2, 0, 98)
}

// Regnskabet skal passe med måleren, også hen over genstarter.
func TestNightLedgerMatchesMeter(t *testing.T) {
	t.Parallel()
	prices := nightPrices(7)
	n := newNight(t, at(28, 20, 0), fakeCar{soc: 45}, prices, nil)
	n.box.plugIn()
	booted := false
	n.until(at(29, 7, 0), func() {
		if !booted && n.box.car.soc > 70 {
			booted = true
			n.boot(prices)
		}
	})
	sess, err := n.db.ListSessions(10)
	if err != nil || len(sess) != 1 {
		t.Fatalf("ladninger: %d %v", len(sess), err)
	}
	if math.Abs(sess[0].Kwh-n.box.energy) > 0.05 {
		t.Fatalf("regnskab %.2f kWh, måler %.2f kWh", sess[0].Kwh, n.box.energy)
	}
	began, _ := time.Parse(time.RFC3339, sess[0].StartedAt)
	if exp := cost(prices, began, n.box.energy, 10.9); math.Abs(sess[0].Cost-exp) > exp*0.06 {
		t.Fatalf("pris %.2f, ventet ca. %.2f", sess[0].Cost, exp)
	}
}

// Boksen er åben, men bilen trækker ikke strøm. Der er intet at sende, og brugeren skal have besked.
func TestNightBoxAlreadyOpen(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 21, 0), fakeCar{soc: 60}, nightPrices(1), nil)
	n.box.plugIn()
	n.box.mode, n.box.stalled = "3", true
	n.until(at(29, 6, 0))
	n.want(0, 0, 60)
	if len(n.box.log) != 0 || len(n.alerts) != 1 || !strings.Contains(n.alerts[0], "lader ikke") {
		t.Fatalf("log=%v beskeder=%v", n.box.log, n.alerts)
	}
}

// Prisloft: der lades aldrig i et kvarter over loftet, og der er højst få start og stop.
func TestNightPriceCap(t *testing.T) {
	t.Parallel()
	prices := nightPrices(6)
	n := newNight(t, at(28, 18, 0), fakeCar{soc: 20}, prices, func(v *domain.Vehicle) {
		v.ChargeMode, v.DefaultChargeMode, v.PriceCap = domain.ModePriceCap, "price_cap", 0.60
	})
	n.box.plugIn()
	over := 0
	n.until(at(29, 6, 15), func() {
		if n.box.charging {
			for _, s := range prices {
				if !n.now.Before(s.Start) && n.now.Before(s.End) && s.Price > 0.60 {
					over++
				}
			}
		}
	})
	if n.box.starts > 4 || n.box.stops > 4 || over > 30 {
		t.Fatalf("starter=%d stop=%d tid over loftet=%d s\n%s", n.box.starts, n.box.stops, over*10, n.dump())
	}
}

// Meget dyrt midt på natten: to blokke, og bilen startes og stoppes kun én gang for hver.
func TestNightTwoBlocks(t *testing.T) {
	t.Parallel()
	prices := nightPrices(6)
	for i := range prices {
		if h := prices[i].Start.In(cph).Hour(); h == 1 || h == 2 {
			prices[i].Price = 9
		}
	}
	n := newNight(t, at(28, 21, 0), fakeCar{soc: 20}, prices, nil)
	n.box.plugIn()
	n.until(at(29, 6, 15))
	if n.box.starts > 2 || n.box.stops > 1 || n.box.car.soc < 97 {
		t.Fatalf("starter=%d stop=%d soc=%.1f\n%s", n.box.starts, n.box.stops, n.box.car.soc, n.dump())
	}
	n.noAlerts()
}

// Ugeplanens mål og tid bruges af både plan og styring.
func TestNightWeekPlanGoal(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 21, 0), fakeCar{soc: 60}, nightPrices(6), func(v *domain.Vehicle) {
		v.TargetSoc = 70
		v.WeekPlanEnabled = true
		v.WeekPlanJSON = `{"1":{"enabled":true,"ready_by":"05:00","target_soc":90}}`
	})
	n.every = time.Minute
	n.box.plugIn()
	n.until(at(29, 5, 0))
	n.want(1, 1, 89)
}

// Bilens data er helt gamle hele natten. Den lader til den selv er fuld, uden gentagne starter.
func TestNightCarDataNeverUpdates(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 21, 0), fakeCar{soc: 60}, nightPrices(6), nil)
	n.every = 100 * time.Hour
	n.tick()
	n.box.plugIn()
	n.until(at(29, 6, 30))
	n.want(1, 0, 99)
	n.noAlerts()
}
