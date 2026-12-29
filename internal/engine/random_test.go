package engine

// Tilfældige døgn: hvert forløb laves ud fra et fast frø, køres gennem den rigtige motor og holdes op mod de regler, der altid gælder.
//
//	go test ./internal/engine -run TestRandomDays                      nogle få forløb (til hver dag)
//	EVL_RND_FROM=1 EVL_RND_N=500 go test ... -run TestRandomDays       mange forløb
//	EVL_RND_SEED=123 go test ... -run TestRandomOne -v                 ét forløb med hele loggen; EVL_RND_SHRINK=1 finder den mindste udgave

import (
	"context"
	"fmt"
	"math"
	"math/rand"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/core"
	"github.com/MRDonnii/evledger-v2/internal/domain"
)

type rndEv struct {
	At    time.Duration // Fra forløbets start, eller efter kommando/ladestart nr. After
	After int           // 0: fast tidspunkt, n: efter n'te kommando, -n: efter n'te gang bilen går i gang
	Kind  string
	A, B  float64
	S     string
}

func (e rndEv) String() string {
	w := e.At.Round(time.Second).String()
	if e.After > 0 {
		w = fmt.Sprintf("kommando%d+%s", e.After, w)
	} else if e.After < 0 {
		w = fmt.Sprintf("ladestart%d+%s", -e.After, w)
	}
	return fmt.Sprintf("[%s %s a=%.1f b=%.0f %s]", w, e.Kind, e.A, e.B, e.S)
}

type rndCase struct {
	seed    int64
	start   time.Time
	dur     time.Duration
	car     fakeCar
	every   time.Duration
	target  float64
	ready   string
	mode    domain.ChargeMode
	cap     float64
	driver  string
	prices  []domain.PriceSlot
	kind    int
	publish bool // Morgendagens priser kommer først kl. 13
	second  bool // Der er også en anden bil, som aldrig må styres
	newSID  bool // Zaptec giver nyt nummer efter en start
	ev      []rndEv
}

func rndPrices(r *rand.Rand, from time.Time, kind int) []domain.PriceSlot {
	base := []float64{0.62, 0.58, 0.50, 0.44, 0.47, 0.66, 1.10, 1.60, 1.70, 1.45, 1.25, 1.10, 1.00, 1.05, 1.20, 1.50, 2.10, 2.70, 2.80, 2.40, 1.70, 1.20, 0.95, 0.80}
	low, noise := r.Intn(4), r.Float64()*0.3
	span, amp := 2+r.Intn(8), 1+r.Float64()*3
	l := from.In(cph)
	var out []domain.PriceSlot
	i := 0
	for s := time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, cph); s.Before(from.Add(96 * time.Hour)); s = s.Add(15 * time.Minute) {
		h := s.In(cph).Hour()
		if h < 6 {
			h = (h + low) % 6
		}
		p := base[h] + r.Float64()*noise
		switch kind {
		case 0:
			p = 1.2
		case 1: // Falder hele tiden: planen ligger sidst
			p = 4 - float64(i)*0.005
		case 2: // Stiger hele tiden
			p = 0.3 + float64(i)*0.005
		case 3: // Zigzag
			p = 0.5 + amp*float64((i/span)%2) + r.Float64()*0.1
		case 4: // Under nul
			p -= 1
		}
		out = append(out, domain.PriceSlot{Start: s.UTC(), End: s.Add(15 * time.Minute).UTC(), Price: math.Round(p*10000) / 10000})
		i++
	}
	return out
}

var rndDays = []time.Time{
	time.Date(2026, 12, 28, 0, 0, 0, 0, cph), time.Date(2026, 12, 29, 0, 0, 0, 0, cph), time.Date(2026, 12, 31, 0, 0, 0, 0, cph),
	time.Date(2027, 1, 1, 0, 0, 0, 0, cph), time.Date(2027, 3, 27, 0, 0, 0, 0, cph), time.Date(2027, 10, 30, 0, 0, 0, 0, cph),
	time.Date(2027, 2, 28, 0, 0, 0, 0, cph), time.Date(2027, 6, 12, 0, 0, 0, 0, cph),
}

func rndMake(seed int64) rndCase {
	r := rand.New(rand.NewSource(seed))
	pick := func(s ...string) string { return s[r.Intn(len(s))] }
	c := rndCase{seed: seed, every: time.Duration(1+r.Intn(10)) * time.Minute, driver: pick("manual", "tesla_owner", "tesla_owner"),
		ready: pick("06:15", "06:15", "07:00", "05:20", "00:05", "00:00", "23:50", "02:30", "16:30", "08:40"), mode: domain.ModeSmart,
		publish: r.Intn(2) == 0, second: r.Intn(4) == 0, newSID: r.Intn(3) == 0}
	c.target = []float64{100, 100, 80, 90, 60}[r.Intn(5)]
	c.start = rndDays[r.Intn(len(rndDays))].Add(time.Duration(8*60+r.Intn(15*60)) * time.Minute)
	c.dur = time.Duration(20+r.Intn(28)) * time.Hour
	c.car = fakeCar{soc: 10 + r.Float64()*75, kw: 10.4 + r.Float64()*0.6, limit: math.Max(c.target, []float64{100, c.target}[r.Intn(2)]), startLag: time.Duration(r.Intn(150)) * time.Second}
	if r.Intn(6) == 0 {
		c.mode = domain.ModePriceCap
	}
	c.cap = 0.5 + r.Float64()*1.5
	c.kind = r.Intn(8)
	c.prices = rndPrices(r, c.start, c.kind)

	add := func(e rndEv) { c.ev = append(c.ev, e) }
	add(rndEv{At: time.Duration(r.Intn(240)) * time.Minute, Kind: "plug"})
	kinds := []string{
		"replug", "replug", "replug", "unplug", "smart", "smart", "now", "now", "stop", "stop", "off", "manual", "cap", "limit_on", "limit_off",
		"zstart", "zstop", "zstop", "target", "session", "ready", "week", "week_off", "trip", "trip_off", "guest", "guest", "guest_off",
		"offline", "offline", "blank", "fail", "ignore", "selfstart", "selfstart", "cut", "dataoff", "prices", "prices", "noprices",
		"restart", "restart", "restart", "crash", "hop", "disable", "dry", "blink", "guestkwh", "nocar", "stall", "gap",
	}
	n := r.Intn(13)
	last := rndEv{At: time.Hour}
	for i := 0; i < n; i++ {
		e := rndEv{Kind: kinds[r.Intn(len(kinds))]}
		switch k := r.Intn(10); {
		case k < 4:
			e.At = time.Duration(r.Int63n(int64(c.dur)))
		case k < 7: // Lige efter den forrige hændelse
			e.At, e.After = last.At+time.Duration(r.Intn(900))*time.Second, last.After
			if r.Intn(2) == 0 {
				e.At = last.At + time.Duration(r.Intn(120))*time.Second
			}
		case k < 9:
			e.After, e.At = 1+r.Intn(4), time.Duration(r.Intn(400))*time.Second
		default:
			e.After, e.At = -1-r.Intn(2), time.Duration(r.Intn(5400))*time.Second
		}
		switch e.Kind {
		case "replug":
			e.A = float64(r.Intn(40))
			e.B = []float64{float64(5 + r.Intn(60)), float64(60 + r.Intn(300)), float64(600 + r.Intn(3600)), float64(3600 * (1 + r.Intn(8)))}[r.Intn(4)]
		case "target", "session":
			e.A = float64(50 + 5*r.Intn(11))
		case "ready":
			e.S = pick("06:15", "05:00", "00:05", "08:30", "23:55", "12:00")
		case "week":
			var d []string
			for i := 0; i < 7; i++ {
				d = append(d, fmt.Sprintf(`"%d":{"enabled":%v,"ready_by":"%s","target_soc":%d}`, i, r.Intn(5) > 0, pick("06:00", "09:00", "00:05", "23:30", "05:15"), 60+10*r.Intn(5)))
			}
			e.S = "{" + strings.Join(d, ",") + "}"
		case "trip":
			e.A, e.B = float64(60+10*r.Intn(5)), float64(3600+r.Intn(40*3600))
		case "offline", "blank", "dataoff", "noprices", "disable", "dry", "nocar", "stall", "gap":
			e.B = float64(20 + r.Intn(300))
			if r.Intn(2) == 0 {
				e.B = float64(300 + r.Intn(3*3600))
			}
		case "blink":
			e.B = float64(10 + r.Intn(35))
		case "fail", "ignore":
			e.A = float64(1 + r.Intn(5))
		case "hop":
			e.B = float64(30 + r.Intn(2*3600))
		case "guestkwh":
			e.A = float64(2 + r.Intn(15))
		case "prices":
			e.A = r.Float64()*3 - 0.5
		}
		add(e)
		last = e
	}
	return c
}

type rndCmd struct {
	at      time.Time
	start   bool
	user    bool
	ok      bool
	guest   bool
	guard   bool
	periods time.Time
}

type rndWorld struct {
	*night
	c     rndCase
	shown []domain.PriceSlot
	bias  float64
	cmds  []rndCmd
	viol  []string
	trace []string
	on    []time.Time // Tidspunkter, hvor bilen gik i gang

	todo []rndEv

	// Brugerens valg og verdens tilstand, som de burde være
	stopped     bool // Brugeren har stoppet; må ikke startes igen
	hold        bool // Gæsten er slut, men kablet sidder i
	guest       bool
	guestEnd    time.Time
	touched     time.Time // Seneste gang nogen trykkede eller ændrede noget
	calmStarts  int
	calmStops   int
	clean       time.Time // Siden da har intet forhindret, at bilen bliver klar
	cleanSoc    float64
	lenient     time.Duration
	plugAt      time.Time
	outAt       time.Time
	seenOut     bool
	offSince    time.Time
	offTil      time.Time
	offWas      time.Time // Hvornår det seneste udfald begyndte
	unsure      time.Time
	nowAt       time.Time // "Lad nu" trykket med kablet i
	balky       bool
	blankTil    time.Time
	dataOffTil  time.Time
	noPriceTil  time.Time
	stallTil    time.Time
	gapFrom     time.Time
	disabledTil time.Time
	dryTil      time.Time
	noCarTil    time.Time
	blinkTil    time.Time
	blinkMode   string
	hot         time.Time
	outside     time.Duration
	overCap     time.Duration
	idleSay     time.Duration
	chargeFor   time.Duration
	codeFor     time.Duration
	lastCode    string
	dueAt       time.Time
	dueTarget   float64
	replugAt    time.Time
	replugDrop  float64
	steps       int
	readyChecks int
	readyOK     int
}

func (w *rndWorld) bad(rule, format string, a ...any) {
	s := w.now.In(cph).Format("02/01 15:04:05") + " " + rule + ": " + fmt.Sprintf(format, a...)
	w.trace = append(w.trace, "  !! "+s)
	for _, v := range w.viol {
		if strings.Contains(v, " "+rule+":") {
			return
		}
	}
	w.viol = append(w.viol, s)
}

func (w *rndWorld) note(format string, a ...any) {
	w.trace = append(w.trace, w.now.In(cph).Format("02/01 15:04:05")+" "+fmt.Sprintf(format, a...))
}

func (w *rndWorld) veh() domain.Vehicle {
	vs, err := w.db.ListVehicles()
	if err != nil {
		w.t.Fatal(err)
	}
	for _, v := range vs {
		if v.ID == "bil" {
			return v
		}
	}
	w.t.Fatal("bilen er væk")
	return domain.Vehicle{}
}

func (w *rndWorld) change(f func(*domain.Vehicle)) {
	v := w.veh()
	f(&v)
	if err := w.db.SaveVehicle(v); err != nil {
		w.t.Fatal(err)
	}
}

func (w *rndWorld) ctrl() *core.Controller { return w.eng.controllerFor("boks") }

// disturb: noget er ændret, så tællinger og klar-tid begynder forfra.
func (w *rndWorld) disturb(lenient time.Duration) {
	w.touched, w.calmStarts, w.calmStops = w.now, 0, 0
	w.clean, w.cleanSoc, w.lenient = w.now, w.box.car.soc, lenient
}

// tap er et tryk på en tilstand, gjort som handlePatchVehicle gør det for web, telefon og Home Assistant.
func (w *rndWorld) tap(m domain.ChargeMode) {
	out := m == domain.ModePause && w.eng.CableOut(context.Background(), "bil")
	w.change(func(v *domain.Vehicle) {
		if m == domain.ModeSmart || m == domain.ModePriceCap {
			v.DefaultChargeMode = string(m)
		}
		if out {
			m = domain.ChargeMode(v.DefaultChargeMode)
		}
		v.ChargeMode = m
	})
	w.eng.UserChoseMode("bil")
	w.hold = false
	w.stopped = m == domain.ModePause
}

func (w *rndWorld) setPrices() {
	now := w.now
	var out []domain.PriceSlot
	if !now.Before(w.noPriceTil) {
		l := now.In(cph)
		end := time.Date(l.Year(), l.Month(), l.Day()+1, 0, 0, 0, 0, cph)
		if l.Hour() >= 13 {
			end = time.Date(l.Year(), l.Month(), l.Day()+2, 0, 0, 0, 0, cph)
		}
		for i, s := range w.c.prices {
			if s.End.Before(now.Add(-time.Hour)) || (w.c.publish && !s.Start.Before(end)) {
				continue
			}
			if !w.gapFrom.IsZero() && s.End.After(w.gapFrom) && s.Start.Before(w.gapFrom.Add(100*time.Minute)) {
				continue
			}
			s.Price += w.bias * math.Sin(float64(i))
			out = append(out, s)
		}
	}
	if len(out) == len(w.shown) && len(out) > 0 && out[0] == w.shown[0] && out[len(out)-1] == w.shown[len(out)-1] {
		return
	}
	w.shown = out
	w.eng.mu.Lock()
	w.eng.priceSlots = out
	w.eng.mu.Unlock()
}

func (w *rndWorld) reboot() {
	w.boot(w.shown)
	w.eng.notifyHook = func(title, text string) {
		w.alerts = append(w.alerts, w.now.In(cph).Format("02/01 15:04")+" "+title)
		w.note("besked: %s", title)
	}
}

func (w *rndWorld) plugIt() {
	if w.box.plugged {
		return
	}
	w.box.plugIn()
	w.plugAt = w.now
	w.balky = w.box.car.ignoreStarts > 1
	w.disturb(5 * time.Minute)
	if w.now.Sub(w.outAt) < 4*time.Minute { // Motoren kan tro, at kablet aldrig var ude
		w.lenient = 20 * time.Minute
	}
	if !w.seenOut {
		w.unsure = w.now.Add(5 * time.Minute)
	}
}

func (w *rndWorld) unplugIt() {
	if !w.box.plugged {
		return
	}
	w.box.unplug()
	w.outAt, w.seenOut = w.now, false
	w.disturb(0)
}

func (w *rndWorld) setBox(f func(b *fakeBox)) {
	w.box.mu.Lock()
	f(w.box)
	w.box.mu.Unlock()
}

func (w *rndWorld) do(e rndEv) {
	w.note("HÆNDELSE %s %.1f %.0f %s", e.Kind, e.A, e.B, e.S)
	w.hot = w.now.Add(6 * time.Minute)
	n0 := len(w.box.log)
	user := true
	mode := w.veh().ChargeMode
	d := time.Duration(e.B) * time.Second
	switch e.Kind {
	case "plug":
		w.plugIt()
	case "unplug":
		w.unplugIt()
	case "replug":
		if w.box.plugged {
			w.unplugIt()
			w.replugAt, w.replugDrop = w.now.Add(d), e.A
			if d < 10*time.Minute {
				w.replugDrop = math.Min(1, e.A)
			}
		}
	case "smart":
		if domain.ChargeMode(w.veh().DefaultChargeMode) == domain.ModePriceCap {
			w.tap(domain.ModePriceCap)
		} else {
			w.tap(domain.ModeSmart)
		}
		w.disturb(6 * time.Minute)
	case "cap":
		w.tap(domain.ModePriceCap)
		w.disturb(6 * time.Minute)
	case "now":
		w.tap(domain.ModeNow)
		w.disturb(6 * time.Minute)
		if w.box.plugged {
			w.nowAt = w.now
		}
	case "stop", "off":
		w.tap(domain.ModePause)
		w.disturb(0)
	case "manual":
		w.tap(domain.ModeManual)
		w.disturb(0)
	case "limit_on", "limit_off":
		w.change(func(v *domain.Vehicle) {
			m := domain.ModeSmart
			if e.Kind == "limit_on" {
				m = domain.ModePriceCap
			}
			v.DefaultChargeMode = string(m)
			if v.ChargeMode == domain.ModeSmart || v.ChargeMode == domain.ModePriceCap {
				v.ChargeMode = m
			}
		})
		w.disturb(6 * time.Minute)
	case "zstart", "zstop":
		if !w.box.plugged { // Efterligningen kan ikke tage imod start og stop uden kabel
			return
		}
		before := w.ctrl().Snapshot()
		_, err := w.eng.SendZaptecCommand(context.Background(), "boks", e.Kind[1:], nil, "prøve")
		w.note("svar: %v", err)
		if err == nil {
			if e.Kind == "zstart" {
				w.stopped, w.hold = false, false
			} else if before.Want || before.Mode == domain.ModeNow || w.eng.State().Vehicles[0].ChargeNow {
				w.stopped = w.stopped || w.ctrl().Snapshot().UserStopped || before.Plugged
			}
			w.disturb(6 * time.Minute)
		}
	case "target":
		w.change(func(v *domain.Vehicle) {
			if v.TargetSoc != e.A {
				v.SessionTargetSoc = nil
			}
			v.TargetSoc = e.A
		})
		w.disturb(6 * time.Minute)
	case "session":
		a := e.A
		w.change(func(v *domain.Vehicle) { v.SessionTargetSoc = &a })
		w.disturb(6 * time.Minute)
	case "ready":
		w.change(func(v *domain.Vehicle) { v.ReadyBy = e.S })
		w.disturb(6 * time.Minute)
	case "week":
		w.change(func(v *domain.Vehicle) { v.WeekPlanEnabled, v.WeekPlanJSON = true, e.S })
		w.disturb(6 * time.Minute)
	case "week_off":
		w.change(func(v *domain.Vehicle) { v.WeekPlanEnabled = false })
		w.disturb(6 * time.Minute)
	case "trip":
		a := e.A
		w.change(func(v *domain.Vehicle) {
			v.OneTimeDeadline, v.OneTimeTargetSoc = w.now.Add(d).Truncate(time.Minute).UTC().Format(time.RFC3339), &a
		})
		w.disturb(6 * time.Minute)
	case "trip_off":
		w.change(func(v *domain.Vehicle) { v.OneTimeDeadline, v.OneTimeTargetSoc = "", nil })
		w.disturb(6 * time.Minute)
	case "guest", "guestkwh":
		req := GuestStartRequest{ChargerID: "boks", GuestName: "Per"}
		if e.Kind == "guestkwh" {
			req.MaxKwh = &e.A
		}
		if _, err := w.eng.StartGuestCharge(context.Background(), req, "prøve"); err == nil {
			w.guest, w.hold, w.stopped = true, false, mode == domain.ModePause || mode == domain.ModeOff
		}
		w.disturb(0)
	case "guest_off":
		if _, err := w.eng.StopGuestCharge(context.Background(), "prøve", ""); err == nil {
			w.guestOver()
		}
	case "offline":
		w.offTil = w.now.Add(d)
	case "blank":
		w.blankTil = w.now.Add(d)
	case "blink":
		if w.box.plugged && !w.now.Before(w.blinkTil) {
			w.setBox(func(b *fakeBox) { w.blinkMode, b.mode = b.mode, "1" })
			w.blinkTil = w.now.Add(d)
			w.disturb(15 * time.Minute)
		}
	case "fail":
		w.setBox(func(b *fakeBox) { b.failCmds = int(e.A) })
	case "ignore":
		w.setBox(func(b *fakeBox) { b.car.ignoreStarts = int(e.A) })
		w.balky = e.A > 1 // Bilen vil ikke, og der må kun prøves få gange. Så kan den ikke blive klar
	case "selfstart":
		w.setBox(func(b *fakeBox) {
			if b.plugged && b.car.soc < b.car.limit-1 && b.mode != "1" {
				b.mode, b.finalStop, b.openAt = "3", false, b.now
			}
		})
		w.disturb(6 * time.Minute)
	case "cut":
		w.setBox(func(b *fakeBox) {
			if b.plugged && b.mode == "3" {
				b.mode, b.finalStop = "5", true
			}
		})
		w.disturb(20 * time.Minute)
	case "dataoff":
		w.dataOffTil = w.now.Add(d)
	case "prices":
		w.bias = e.A
		w.shown = nil
	case "gap": // Der mangler et stykke midt i priserne
		w.gapFrom = w.now.Add(time.Duration(e.B) * time.Second)
		w.shown = nil
	case "stall": // Boksen tilbyder strøm, men bilen holder pause
		w.stallTil = w.now.Add(d)
	case "noprices":
		w.noPriceTil = w.now.Add(d)
	case "restart":
		w.reboot()
	case "hop": // Serveren står stille, og verden går videre
		w.advance(d)
		w.disturb(6 * time.Minute)
	case "disable":
		w.disabledTil = w.now.Add(d)
		w.enable(false)
	case "nocar": // Med to biler og ingen valgt må ladeboksen ikke røres
		if w.c.second {
			w.noCarTil = w.now.Add(d)
			w.pickCar("")
		}
	case "dry":
		w.dryTil = w.now.Add(d)
		_ = w.db.SetSetting("dry_run", "1")
	}
	switch e.Kind {
	case "target", "session", "trip", "week":
		w.setBox(func(b *fakeBox) { b.car.limit = 100 }) // Bilens egen grænse følger med et nyt mål
	}
	w.newCmds(n0, user)
}

func (w *rndWorld) pickCar(id string) {
	chs, _ := w.db.ListChargers()
	chs[0].ActiveVehicleID = id
	_ = w.db.SaveCharger(chs[0])
	w.disturb(6 * time.Minute)
}

func (w *rndWorld) enable(on bool) {
	chs, _ := w.db.ListChargers()
	chs[0].Enabled = on
	_ = w.db.SaveCharger(chs[0])
	w.disturb(6 * time.Minute)
}

func (w *rndWorld) guestOver() {
	w.guest, w.guestEnd = false, w.now
	w.hold = w.box.plugged && w.ctrl().Snapshot().GuestHold
	if w.box.plugged && !w.hold && w.ctrl().Plugged() {
		w.bad("gæst", "gæsten er slut med kablet i, men planen er ikke på hold")
	}
	w.disturb(0)
}

// newCmds samler det, der er sendt siden sidst.
func (w *rndWorld) newCmds(from int, user bool) {
	b := w.box
	for _, l := range append([]string{}, b.log[from:]...) {
		i := strings.Index(l, "kommando ")
		if i < 0 {
			continue
		}
		w.hot = w.now.Add(6 * time.Minute)
		cmd := l[i+len("kommando "):]
		snap := w.ctrl().Snapshot()
		c := rndCmd{at: w.now, start: cmd != "506", user: user, guest: w.guest || w.now.Sub(w.guestEnd) < time.Second}
		c.ok = snap.LastErrorAt != w.now.UTC()
		c.guard = snap.GuardUsed && snap.LastStartAt.Equal(w.now)
		c.periods = snap.WantSince
		if cmd == "update" {
			w.bad("strøm", "der blev reguleret på strømmen")
			continue
		}
		w.note("SENDT %s bruger=%v ok=%v kode=%s soc=%.1f", cmd, user, c.ok, w.lastCode, b.car.soc)
		if !user {
			w.judge(c, snap)
		}
		w.cmds = append(w.cmds, c)
		if w.c.newSID && c.start {
			w.setBox(func(b *fakeBox) { b.session++ })
		}
	}
}

// judge holder én kommando, motoren selv har sendt, op mod reglerne.
func (w *rndWorld) judge(c rndCmd, snap core.ControlState) {
	v := w.veh()
	if w.box.offline && w.now.Sub(w.offSince) > 75*time.Second {
		w.bad("offline", "sendt, mens laderen er væk")
	}
	if w.now.Before(w.dryTil) {
		w.bad("prøvekørsel", "sendt under prøvekørsel")
	}
	if w.now.Before(w.noCarTil) && !c.guest {
		w.bad("ingen bil", "sendt, selv om ingen bil er valgt")
	}
	if w.now.Before(w.disabledTil) && !c.guest {
		w.bad("slået fra", "sendt til en slået fra-ladeboks")
	}
	if len(w.cmds) > 0 {
		p := w.cmds[len(w.cmds)-1]
		gap := c.at.Sub(p.at)
		if gap < 90*time.Second && !c.guest {
			w.bad("tæt", "kun %s efter den forrige (stop=%v efter stop=%v bruger=%v)", gap, !c.start, !p.start, p.user)
		}
		if p.start != c.start && gap < 5*time.Minute && c.start && !c.guard && !c.guest && !p.guest {
			w.bad("tæt start", "start %s efter stop", gap)
		}
		if !p.start && !c.start && gap < 5*time.Minute && p.ok && !c.guest && !p.guest && w.touched.Before(p.at) {
			w.bad("tæt stop", "stop %s efter stop", gap)
		}
		if p.start && c.start && gap < 10*time.Minute && p.ok && w.touched.Before(p.at) {
			w.bad("tæt start", "start %s efter start", gap)
		}
	}
	if c.start {
		same := 0
		for _, p := range w.cmds {
			if p.start && !p.user && p.ok && !p.guard && p.periods.Equal(c.periods) && !p.periods.IsZero() && !p.at.Before(w.touched) {
				same++
			}
		}
		if same >= 2 && c.ok && !c.guard {
			w.bad("antal", "start nr. %d i samme periode", same+1)
		}
		if c.ok {
			w.calmStarts++
		}
		if !w.box.plugged && w.now.Sub(w.outAt) > 75*time.Second {
			w.bad("uden kabel", "start uden kabel")
		}
		if !c.guest {
			if w.stopped && !w.now.Before(w.unsure) {
				w.bad("stop glemt", "startet efter brugerens stop")
			}
			if w.hold && !w.now.Before(w.unsure) {
				w.bad("gæst", "startet for gæstens bil")
			}
			switch v.ChargeMode {
			case domain.ModePause, domain.ModeOff, domain.ModeManual:
				w.bad("tilstand", "startet i %s", v.ChargeMode)
			case domain.ModePriceCap:
				p, ok := w.price()
				if ok && p > v.PriceCap+1e-6 {
					w.bad("over pris", "startet ved %.2f, grænsen er %.2f", p, v.PriceCap)
				}
			}
			st := w.eng.State().Vehicles[0]
			if v.Soc != nil && *v.Soc >= st.EffectiveTarget-0.5 && !w.stale() {
				w.bad("målet nået", "startet ved %.0f %% af %.0f %%", *v.Soc, st.EffectiveTarget)
			}
		}
	} else {
		if c.ok {
			w.calmStops++
		}
		if !w.box.plugged && w.now.Sub(w.outAt) > 75*time.Second {
			w.bad("uden kabel", "stop uden kabel")
		}
		if !w.box.charging && !c.guest && w.box.plugged && !w.now.Before(w.blinkTil) && w.sinceCharge() > 75*time.Second {
			w.bad("unødigt stop", "stop til en bil, der ikke lader")
		}
	}
	most := 3
	if w.c.kind == 3 || w.bias != 0 { // Priserne hopper op og ned
		most = 10
	}
	if w.calmStarts > most || w.calmStops > most {
		w.bad("mange", "%d starter og %d stop, uden at nogen har rørt noget siden %s", w.calmStarts, w.calmStops, w.touched.In(cph).Format("02/01 15:04"))
	}
}

func (w *rndWorld) stale() bool { return w.eng.socStale(w.veh(), w.ctrl()) }

func (w *rndWorld) sinceCharge() time.Duration { return w.now.Sub(w.ctrl().Snapshot().LastChargingAt) }

func (w *rndWorld) price() (float64, bool) {
	for _, s := range w.shown {
		if !w.now.Before(s.Start) && w.now.Before(s.End) {
			return s.Price, true
		}
	}
	return 0, false
}

func (w *rndWorld) advance(d time.Duration) {
	for d > 0 {
		s := min(d, 10*time.Second)
		w.box.step(s)
		d -= s
		w.mu.Lock()
		w.now = w.now.Add(s)
		w.mu.Unlock()
	}
}

var rndCharging = map[string]bool{"scheduled_charging": true, "charging_now": true, "user_started": true, "deadline_guard": true, "outside_plan": true, "guest_charging": true}

func (w *rndWorld) step() {
	step := 30 * time.Second
	if !w.box.plugged || w.now.Sub(w.hot) > 10*time.Minute {
		step = time.Minute
	}
	if w.now.Before(w.hot) || w.steps < 5 {
		step = 10 * time.Second
	}
	if len(w.eng.State().Vehicles) > 0 {
		vv := w.eng.State().Vehicles[0]
		near := func(t time.Time) bool { d := t.Sub(w.now); return d < 2*time.Minute && d > -3*time.Minute }
		for _, b := range vv.Blocks {
			if near(b.Start) || near(b.End) {
				step = 10 * time.Second
			}
		}
		if t, err := time.Parse(time.RFC3339, vv.Deadline); err == nil && (near(t) || near(t.Add(-10*time.Minute))) {
			step = 10 * time.Second
		}
	}
	w.steps++
	tog := w.box.toggles
	w.advance(step)
	if w.box.toggles != tog {
		w.hot = w.now.Add(6 * time.Minute)
		w.note("bilen lader=%v soc=%.1f", w.box.charging, w.box.car.soc)
		if w.box.charging {
			w.on = append(w.on, w.now)
		}
		w.chargeFor = 0
	}
	w.chargeFor += step

	// Verdens egne ting
	if off := w.now.Before(w.offTil); off != w.box.offline {
		w.setBox(func(b *fakeBox) { b.offline = off })
		if off {
			w.offWas = w.now
		}
		w.offSince, w.hot = w.now, w.now.Add(6*time.Minute)
		if !off {
			w.disturb(6 * time.Minute)
			if w.outAt.After(w.offWas) { // Kablet har været ude, mens boksen var væk. Motoren kan ikke vide, om et stop kom før eller efter
				w.unsure = w.now.Add(5 * time.Minute)
			}
		}
	}
	w.setBox(func(b *fakeBox) { b.blank, b.stalled = w.now.Before(w.blankTil), w.now.Before(w.stallTil) })
	if w.blinkMode != "" && !w.now.Before(w.blinkTil) {
		w.setBox(func(b *fakeBox) {
			if b.plugged && b.mode == "1" {
				b.mode = w.blinkMode
			}
		})
		w.blinkMode = ""
	}
	if !w.disabledTil.IsZero() && !w.now.Before(w.disabledTil) {
		w.disabledTil = time.Time{}
		w.enable(true)
	}
	if !w.noCarTil.IsZero() && !w.now.Before(w.noCarTil) {
		w.noCarTil = time.Time{}
		w.pickCar("bil")
	}
	if !w.dryTil.IsZero() && !w.now.Before(w.dryTil) {
		w.dryTil = time.Time{}
		_ = w.db.SetSetting("dry_run", "0")
		w.hold = w.hold && w.ctrl().Snapshot().GuestHold // Gæstens kabel og et stop huskes, også efter prøvekørsel
		w.disturb(6 * time.Minute)
	}
	if !w.replugAt.IsZero() && !w.now.Before(w.replugAt) {
		w.replugAt = time.Time{}
		if !w.box.plugged {
			w.box.car.soc = math.Max(3, w.box.car.soc-w.replugDrop)
			w.note("kabel i igen soc=%.1f", w.box.car.soc)
			w.plugIt()
		}
	}
	for i := 0; i < len(w.todo); i++ {
		e := w.todo[i]
		at := w.c.start.Add(e.At)
		if e.After > 0 {
			if len(w.cmds) < e.After {
				continue
			}
			at = w.cmds[e.After-1].at.Add(e.At)
		} else if e.After < 0 {
			if len(w.on) < -e.After {
				continue
			}
			at = w.on[-e.After-1].Add(e.At)
		}
		if w.now.Before(at) {
			continue
		}
		w.todo = append(w.todo[:i], w.todo[i+1:]...)
		i--
		if e.Kind == "crash" { // Serveren dør, før den nåede at gemme sin sidste runde
			keep := map[string]string{}
			for _, k := range []string{"control:boks", "governor:boks", "plan:bil", "charge:boks", "zaptec_cmd:boks"} {
				keep[k] = w.db.LoadRuntime(k)
			}
			w.tick2()
			for k, v := range keep {
				if v == "" {
					_ = w.db.DeleteRuntime(k)
				} else {
					_ = w.db.SaveRuntime(k, v)
				}
			}
			w.note("HÆNDELSE crash")
			w.reboot()
			w.lenient += 10 * time.Minute
			continue
		}
		w.do(e)
		w.setPrices()
		w.tick2() // Et tryk sætter en ny runde i gang med det samme
	}
	w.setPrices()
	if w.now.Sub(w.seenAt) >= w.every && !w.now.Before(w.dataOffTil) {
		w.seenAt = w.now
		v := w.veh()
		soc := math.Floor(w.box.car.soc)
		v.Soc = &soc
		_ = w.db.UpdateVehicleLive(v)
		if v.APIDriver != "manual" {
			w.eng.noteSoc("bil", w.now)
			home, limit, state := true, w.box.car.limit, ""
			if w.box.car.soc >= limit {
				state = "Complete"
			}
			_ = w.db.SaveVehicleTelemetry(domain.VehicleTelemetry{VehicleID: "bil", Awake: true, IsHome: &home, ChargeLimitSoc: &limit,
				Details: &domain.VehicleDetails{ChargingState: state}, UpdatedAt: w.now.UTC().Format(time.RFC3339)})
		}
	}
	w.tick2()
	w.check(step)
}

func (w *rndWorld) tick2() {
	select {
	case <-w.eng.tickCh:
	default:
	}
	n0, ended := len(w.box.log), false
	w.eng.Tick(context.Background())
	if g := w.eng.State().Guest; w.guest && (g == nil || (g.MaxKwh != nil && g.KwhDelivered >= *g.MaxKwh) || (g.SeenPlugged && !w.box.plugged && !w.ctrl().Plugged())) {
		select { // Gæsten afsluttes i baggrunden
		case <-w.eng.tickCh:
		case <-time.After(2 * time.Second):
		}
	}
	w.box.mu.Lock()
	n1 := len(w.box.log)
	w.box.mu.Unlock()
	if w.guest && w.eng.GuestState() == nil {
		ended = true
		w.note("gæst slut af sig selv")
		w.guestOver()
	}
	if n1 > n0 {
		w.newCmds(n0, false)
	}
	if ended {
		w.tick2()
	}
}

func (w *rndWorld) goal() (time.Time, float64) {
	vv := w.eng.State().Vehicles[0]
	t, _ := time.Parse(time.RFC3339, vv.Deadline)
	return t, vv.EffectiveTarget
}

func (w *rndWorld) check(step time.Duration) {
	st := w.eng.State()
	vv, cv := st.Vehicles[0], st.Chargers[0]
	code, button := vv.Status.Code, vv.Status.Button
	if code != w.lastCode {
		w.note("status %s/%s %q", code, button, vv.Status.Text)
		w.lastCode, w.codeFor = code, 0
	}
	w.codeFor += step
	mode := w.veh().ChargeMode
	charging := w.box.charging && w.box.car.soc < w.box.car.limit
	quiet := !w.box.offline && !w.box.blank && w.now.Sub(w.offSince) > 3*time.Minute && w.now.Sub(w.blankTil) > 3*time.Minute && w.now.Sub(w.blinkTil) > 5*time.Minute && w.now.Sub(w.stallTil).Abs() > 3*time.Minute
	if w.now.Before(w.unsure) {
		w.hold = w.hold && w.ctrl().Snapshot().GuestHold
		w.stopped = w.stopped && (mode == domain.ModePause || w.ctrl().Snapshot().UserStopped)
	}
	live := !w.now.Before(w.noCarTil) && !w.now.Before(w.dryTil) && !w.now.Before(w.disabledTil)

	if !w.box.plugged && quiet && w.now.Sub(w.outAt) > 5*time.Minute {
		if !w.seenOut {
			w.seenOut = true
			w.stopped, w.hold = false, false
			if live && !w.guest && w.now.Sub(w.touched) > 5*time.Minute && (mode == domain.ModeNow || mode == domain.ModePause || mode == domain.ModeOff || mode == domain.ModeManual) && w.touched.Equal(w.outAt) {
				w.bad("engangsvalg", "%s hænger ved, efter kablet er taget ud", mode)
			}
		}
		if code != "not_plugged" && !w.guest && live {
			w.bad("status", "kablet er ude, men der står %s", code)
		}
	}

	settled := quiet && w.now.Sub(w.touched) > 3*time.Minute && w.chargeFor > 2*time.Minute && w.box.plugged && w.now.Sub(w.plugAt) > 4*time.Minute
	if settled && cv.Status != vv.Status && len(st.Vehicles) == 1 {
		w.bad("status", "bil og ladeboks siger hver sit: %s / %s", vv.Status.Text, cv.Status.Text)
	}
	if settled && live && !w.guest && !w.hold {
		if rndCharging[code] != charging && charging == w.box.charging {
			ok := w.box.charging && (code == "stopping" || code == "stop_failed" || code == "manual" || code == "target_reached") || code == "starting" && !w.box.charging
			if !ok {
				w.bad("status", "lader=%v, men der står %s: %s", w.box.charging, code, vv.Status.Text)
			}
		}
		want := "smart"
		switch {
		case mode == domain.ModeManual:
			want = "manual"
		case w.stopped, mode == domain.ModePause, mode == domain.ModeOff:
			want = "stop"
		case mode == domain.ModeNow:
			want = "now"
		}
		if button != want {
			w.bad("knap", "%q lyser, men %q gælder (%s)", button, want, vv.Status.Text)
		}
		if code == "waiting_cheap" || code == "waiting_trip" {
			if len(vv.Blocks) == 0 || !vv.Blocks[0].Start.After(w.now) {
				w.bad("status", "venter på noget, der er begyndt: %s", vv.Status.Text)
			}
			if d, _ := w.goal(); len(vv.Blocks) > 0 && vv.Blocks[len(vv.Blocks)-1].End.After(d.Add(5*time.Minute)) {
				w.bad("status", "planen slutter efter klar-tiden: %s", vv.Status.Text)
			}
		}
		if code == "starting" && w.codeFor > 25*time.Minute {
			w.bad("status", "%q har stået i %s", code, w.codeFor)
		}
		if code == "stopping" && w.codeFor > 12*time.Minute {
			w.bad("status", "%q har stået i %s", code, w.codeFor)
		}
	}
	snap := w.ctrl().Snapshot()
	if w.box.charging && w.stopped && snap.StopErrors == 0 && settled && live && !w.guest && w.chargeFor > 15*time.Minute && len(w.cmds) > 0 && w.cmds[len(w.cmds)-1].at.Before(w.now.Add(-w.chargeFor)) && w.now.Sub(w.touched) > 15*time.Minute {
		w.bad("stop virker ikke", "bilen lader %s efter et stop: %s", w.chargeFor, code)
	}

	// Ladning uden for planen skal give ét stop
	plan := mode == domain.ModeSmart || mode == domain.ModePriceCap
	if w.box.charging && plan && settled && live && !w.guest && !w.hold && !w.stopped && !snap.Want && !snap.UserStarted && !w.now.Before(snap.GuardUntil) {
		w.outside += step
		if w.outside > 10*time.Minute && snap.StopsSent == 0 && snap.StopErrors == 0 && !vv.ChargeNow && code != "target_reached" {
			w.bad("uden for planen", "har ladet %s uden for planen uden et stop (%s)", w.outside, code)
		}
	} else {
		w.outside = 0
	}
	if p, ok := w.price(); w.box.charging && mode == domain.ModePriceCap && settled && live && !w.guest && ok && p > w.veh().PriceCap && !snap.UserStarted && snap.StopsSent == 0 {
		if w.overCap += step; w.overCap > 12*time.Minute {
			w.bad("over pris", "har ladet %s over prisgrænsen (%s)", w.overCap, code)
		}
	} else {
		w.overCap = 0
	}
	// "Lad nu" slutter ved målet
	if mode == domain.ModeNow && settled && live && !w.guest && !w.box.charging && w.chargeFor > 25*time.Minute && w.box.car.soc >= vv.EffectiveTarget+1 && !w.now.Before(w.dataOffTil) && w.now.Sub(w.touched) > 30*time.Minute {
		w.bad("engangsvalg", "Lad nu hænger ved efter målet (%.0f %% af %.0f %%, %s)", w.box.car.soc, vv.EffectiveTarget, code)
	}

	// "Lad nu" skal sætte bilen i gang, når intet er i vejen
	if !w.nowAt.IsZero() {
		free := !w.touched.After(w.nowAt) && live && !w.guest && !w.balky && !w.box.stalled && w.box.failCmds == 0 && !w.now.Before(w.dataOffTil) && !w.box.offline && quiet
		switch {
		case !free || w.box.charging || w.box.car.soc >= vv.EffectiveTarget-2:
			w.nowAt = time.Time{}
		case w.now.Sub(w.nowAt) > 20*time.Minute:
			w.bad("Lad nu virker ikke", "trykket %s, bilen lader ikke (%s, tilstand %s)", w.nowAt.In(cph).Format("15:04:05"), code, mode)
			w.nowAt = time.Time{}
		}
	}

	w.checkReady(mode, live, snap)
}

// checkReady: har intet forhindret det, skal bilen være klar til tiden.
func (w *rndWorld) checkReady(mode domain.ChargeMode, live bool, snap core.ControlState) {
	obstacle := !w.box.plugged || !live || w.guest || w.hold || w.stopped || w.box.offline || snap.GuestHold ||
		(mode != domain.ModeSmart && mode != domain.ModeNow) || w.balky || w.box.stalled || w.box.failCmds > 0 || w.now.Before(w.dataOffTil)
	if obstacle {
		w.clean, w.cleanSoc = w.now, w.box.car.soc
	}
	if !w.dueAt.IsZero() && !w.now.Before(w.dueAt) {
		due, target := w.dueAt, w.dueTarget
		w.calmStarts, w.calmStops = 0, 0
		w.dueAt = time.Time{}
		if w.clean.Before(due) && !obstacle {
			hours := 0.0
			car := *w.box.car
			for s := w.cleanSoc; s < target; s++ {
				kw := car.kw
				if s >= 98 {
					kw *= 0.35
				} else if s >= 90 {
					kw *= 0.75
				}
				hours += car.capacity / 100 / 0.92 / kw
			}
			have := due.Sub(w.clean).Hours() - w.lenient.Hours()
			if have > hours*1.25+1.25 && target <= car.limit {
				w.readyChecks++
				if w.box.car.soc < target-5 {
					w.bad("ikke klar", "%.1f %% af %.0f %% kl. %s (fri bane i %.1f t fra %.0f %%, krævede %.1f t), status %s", w.box.car.soc, target, due.In(cph).Format("02/01 15:04"), have, w.cleanSoc, hours, w.lastCode)
				} else {
					w.readyOK++
				}
			}
		}
	}
	if d, tgt := w.goal(); d.After(w.now) && d.Sub(w.now) > 10*time.Minute && d.Sub(w.now) < 12*time.Minute {
		w.dueAt, w.dueTarget = d, tgt
	}
	if !w.dueAt.IsZero() && w.touched.After(w.dueAt.Add(-13*time.Minute)) {
		w.dueAt = time.Time{}
	}
}

func rndRun(t *testing.T, c rndCase) *rndWorld {
	n := newNight(t, c.start, c.car, nil, func(v *domain.Vehicle) {
		v.TargetSoc, v.ReadyBy, v.ChargeMode, v.DefaultChargeMode, v.PriceCap, v.APIDriver = c.target, c.ready, c.mode, string(c.mode), c.cap, c.driver
	})
	n.every = c.every
	w := &rndWorld{night: n, c: c, todo: append([]rndEv{}, c.ev...), clean: c.start, cleanSoc: c.car.soc, outAt: c.start, seenOut: true}
	if c.second {
		s := 20.0
		if err := n.db.SaveVehicle(domain.Vehicle{ID: "anden", Name: "Zebra", Priority: 9, CapacityKwh: 60, Chemistry: "nmc", ChargeMode: domain.ModeNow, DefaultChargeMode: "smart", TargetSoc: 100, ReadyBy: "05:00", Soc: &s, APIDriver: "manual"}); err != nil {
			t.Fatal(err)
		}
	}
	w.setPrices()
	w.reboot()
	// Er der to biler, skal vores stå først i visningen, ellers læser kontrollerne den forkerte
	w.eng.Tick(context.Background())
	if w.eng.State().Vehicles[0].Vehicle.ID != "bil" {
		t.Fatal("rækkefølge")
	}
	if c.driver != "manual" {
		w.eng.noteSoc("bil", w.now)
	}
	for end := c.start.Add(c.dur); w.now.Before(end); {
		w.step()
	}
	seen := map[string]int{}
	for _, a := range w.alerts {
		title := a[12:]
		if strings.Contains(title, "færdigladet") || strings.Contains(title, "kablet er taget ud") {
			continue
		}
		if seen[title]++; seen[title] > 4 {
			w.bad("beskeder", "samme besked %d gange: %s", seen[title], title)
		}
	}
	return w
}

func rndEnv(k string, def int64) int64 {
	if v, err := strconv.ParseInt(os.Getenv(k), 10, 64); err == nil {
		return v
	}
	return def
}

func (w *rndWorld) report() string {
	var ev []string
	for _, e := range w.c.ev {
		ev = append(ev, e.String())
	}
	return fmt.Sprintf("frø %d %s +%s mål=%.0f klar=%s %s loft=%.2f %s soc=%.0f grænse=%.0f priser=%d kl13=%v nysid=%v\n   hændelser: %s\n   %s", w.c.seed, w.c.start.Format("02/01 15:04"), w.c.dur, w.c.target, w.c.ready, w.c.mode, w.c.cap, w.c.driver, w.c.car.soc, w.c.car.limit, w.c.kind, w.c.publish, w.c.newSID,
		strings.Join(ev, " "), strings.Join(w.viol, "\n   "))
}

func TestRandomDays(t *testing.T) {
	from, n := rndEnv("EVL_RND_FROM", 1), rndEnv("EVL_RND_N", 24)
	for i := from; i < from+n; i++ {
		t.Run(strconv.FormatInt(i, 10), func(t *testing.T) {
			t.Parallel()
			w := rndRun(t, rndMake(i))
			_ = w.db.Close()
			t.Logf("TAL starter=%d stop=%d klar=%d/%d skridt=%d", w.box.starts, w.box.stops, w.readyOK, w.readyChecks, w.steps)
			if len(w.viol) > 0 {
				t.Errorf("BRUD %s", w.report())
			}
		})
	}
}

// Ét forløb, og eventuelt den mindste udgave, der stadig bryder samme regel.
func TestRandomOne(t *testing.T) {
	seed := rndEnv("EVL_RND_SEED", 0)
	if seed == 0 {
		t.Skip("sæt EVL_RND_SEED")
	}
	c := rndMake(seed)
	w := rndRun(t, c)
	rule := func(w *rndWorld) string {
		var r []string
		for _, v := range w.viol {
			r = append(r, strings.SplitN(v[15:], ":", 2)[0])
		}
		sort.Strings(r)
		return "|" + strings.Join(r, "|") + "|"
	}
	if os.Getenv("EVL_RND_SHRINK") != "" && len(w.viol) > 0 {
		first := "|" + strings.SplitN(w.viol[0][15:], ":", 2)[0] + "|"
		try := func(k rndCase) bool {
			x := rndRun(t, k)
			if strings.Contains(rule(x), first) {
				c, w = k, x
				return true
			}
			return false
		}
		for again := true; again; {
			again = false
			for i := len(c.ev) - 1; i >= 0; i-- {
				k := c
				k.ev = append(append([]rndEv{}, c.ev[:i]...), c.ev[i+1:]...)
				again = try(k) || again
			}
		}
		for _, f := range []func(*rndCase){
			func(k *rndCase) { k.second = false }, func(k *rndCase) { k.newSID = false }, func(k *rndCase) { k.publish = false },
			func(k *rndCase) { k.driver = "manual" }, func(k *rndCase) { k.mode = domain.ModeSmart }, func(k *rndCase) { k.target = 100; k.car.limit = 100 },
			func(k *rndCase) { k.every = time.Minute }, func(k *rndCase) { k.car.startLag = 0 }, func(k *rndCase) { k.ready = "06:15" },
		} {
			k := c
			f(&k)
			try(k)
		}
	}
	t.Logf("%s\n%s", w.report(), strings.Join(w.trace, "\n"))
	if len(w.viol) > 0 {
		t.Fail()
	}
}

// Samme forløb med og uden genstarter skal give de samme kommandoer på (næsten) samme tid.
func TestRandomRestartsChangeNothing(t *testing.T) {
	from, n := rndEnv("EVL_RND_FROM", 1), rndEnv("EVL_RND_PAIRS", 8)
	for i := from; i < from+n; i++ {
		t.Run(strconv.FormatInt(i, 10), func(t *testing.T) {
			t.Parallel()
			a := rndMake(i)
			var ev []rndEv
			for _, e := range a.ev {
				if e.Kind != "restart" && e.Kind != "crash" {
					ev = append(ev, e)
				}
			}
			a.ev = ev
			b := a
			r := rand.New(rand.NewSource(-i))
			b.ev = append([]rndEv{}, ev...)
			for k := 0; k < 4; k++ {
				b.ev = append(b.ev, rndEv{Kind: "restart", At: time.Duration(r.Int63n(int64(a.dur)))})
			}
			for k := 1; k < 5; k++ {
				b.ev = append(b.ev, rndEv{Kind: "restart", After: k, At: time.Duration(r.Intn(12)*10) * time.Second})
				if r.Intn(2) == 0 {
					b.ev = append(b.ev, rndEv{Kind: "restart", After: -k, At: time.Duration(r.Intn(1200)) * time.Second})
				}
			}
			x, y := rndRun(t, a), rndRun(t, b)
			_, _ = x.db.Close(), y.db.Close()
			t.Logf("TAL starter=%d stop=%d klar=%d/%d skridt=%d", y.box.starts, y.box.stops, y.readyOK, y.readyChecks, y.steps)
			why := ""
			if len(x.cmds) != len(y.cmds) {
				why = fmt.Sprintf("%d kommandoer uden genstart, %d med", len(x.cmds), len(y.cmds))
			} else {
				for k := range x.cmds {
					p, q := x.cmds[k], y.cmds[k]
					if d := p.at.Sub(q.at).Abs(); p.start != q.start || d > 6*time.Minute {
						why = fmt.Sprintf("kommando %d: %s start=%v uden, %s start=%v med genstart", k+1, p.at.In(cph).Format("02/01 15:04:05"), p.start, q.at.In(cph).Format("02/01 15:04:05"), q.start)
						break
					}
				}
			}
			if d := math.Abs(x.box.car.soc - y.box.car.soc); why == "" && d > 3 {
				why = fmt.Sprintf("slutter på %.0f %% uden og %.0f %% med genstart", x.box.car.soc, y.box.car.soc)
			}
			if why != "" || len(y.viol) > 0 {
				t.Errorf("BRUD %s\n   01/01 00:00:00 genstart: %s\n", y.report(), why)
				if n == 1 {
					t.Logf("UDEN:\n%s\nMED:\n%s", strings.Join(x.trace, "\n"), strings.Join(y.trace, "\n"))
				}
			}
		})
	}
}
