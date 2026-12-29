package engine

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/core"
	"github.com/MRDonnii/evledger-v2/internal/domain"
)

// Stop trykkes, mens motoren er midt i en runde og på vej til at sende en start. Der må ikke komme nogen start.
func TestStopInTheMiddleOfARound(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 20, 0), fakeCar{soc: 40}, nightPrices(1), func(v *domain.Vehicle) { v.ChargeMode = domain.ModeNow })
	n.until(at(28, 20, 2))
	n.box.plugIn()
	pressed := false
	n.box.onState = func() {
		done := n.eng.BeginChoice()
		n.edit(func(v *domain.Vehicle) { v.ChargeMode = domain.ModePause })
		n.eng.UserChoseMode("bil")
		done()
		pressed = true
	}
	n.until(at(28, 20, 30))
	if !pressed {
		t.Fatal("prøven nåede ikke at trykke")
	}
	n.want(0, 0, 40)
	n.press(domain.ModeSmart) // Bagefter lader den som planlagt
	n.until(at(29, 7, 0))
	n.want(1, 0, 99)
}

// Mens et valg er ved at blive gemt, sendes der ikke noget. Bagefter sendes præcis én start.
func TestNothingSentWhileChoosing(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 20, 0), fakeCar{soc: 40}, nightPrices(1), func(v *domain.Vehicle) { v.ChargeMode = domain.ModeNow })
	n.until(at(28, 20, 2))
	done := n.eng.BeginChoice()
	n.box.plugIn()
	n.until(at(28, 20, 10))
	n.want(0, 0, 40)
	done()
	done() // Må gerne kaldes to gange
	n.until(at(28, 20, 12))
	n.want(1, 0, 40)
}

// Serveren dør i det øjeblik, starten er sendt, men før det er gemt. Efter genstart må den ikke sende starten igen med det samme.
func TestRestartInTheMiddleOfAStart(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 20, 0), fakeCar{soc: 40, startLag: 5 * time.Minute, ignoreStarts: 1}, nightPrices(1), func(v *domain.Vehicle) { v.ChargeMode = domain.ModeNow })
	n.until(at(28, 20, 2))
	id := n.eng.State().Chargers[0].Charger.ID
	n.box.plugIn()
	key := func(k string) string { return n.db.LoadRuntime(k + id) }
	control, gov, pending := key(keyControl), key(keyGovernor), ""
	n.box.onCmd = func() { control, gov, pending = key(keyControl), key(keyGovernor), key(keyPending) } // Det, der er gemt, når starten når frem
	for i := 0; n.box.starts == 0; i++ {
		if i > 60 {
			t.Fatal("ingen start", n.dump())
		}
		n.tick()
	}
	if pending == "" || key(keyPending) != "" {
		t.Fatalf("før: %q, efter: %q", pending, key(keyPending))
	}
	_ = n.db.SaveRuntime(keyControl+id, control)
	_ = n.db.SaveRuntime(keyGovernor+id, gov)
	_ = n.db.SaveRuntime(keyPending+id, pending)
	n.boot(nightPrices(1))
	n.until(n.now.Add(8 * time.Minute))
	n.want(1, 0, 40)
	n.until(at(28, 20, 40)) // Det ene rolige ekstra forsøg kommer stadig
	n.want(2, 0, 41)
}

// Gæst slås fra, mens gæstens bil sidder i uden at lade: der er intet at stoppe.
func TestGuestOffWithIdleCarSendsNothing(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 20, 0), fakeCar{soc: 40}, nightPrices(1), nil)
	n.box.stalled = true
	n.box.plugIn()
	n.until(at(28, 20, 1))
	if _, err := n.eng.StartGuestCharge(context.Background(), GuestStartRequest{}, "bruger"); err != nil {
		t.Fatal(err)
	}
	n.until(at(28, 20, 25))
	if _, err := n.eng.StopGuestCharge(context.Background(), "bruger", ""); err != nil {
		t.Fatal(err)
	}
	if n.box.stops != 0 {
		t.Fatalf("stop=%d\n%s", n.box.stops, n.dump())
	}
	// Begynder gæstens bil alligevel, stoppes den én gang
	n.box.mu.Lock()
	n.box.stalled = false
	n.box.mu.Unlock()
	n.until(at(28, 21, 0))
	if n.box.stops != 1 || n.box.charging {
		t.Fatalf("stop=%d lader=%v\n%s", n.box.stops, n.box.charging, n.dump())
	}
}

// Gæst til og fra igen og igen må ikke give mere, end kommandovagten tillader.
func TestGuestTogglingIsLimited(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 20, 0), fakeCar{soc: 40}, nightPrices(1), nil)
	n.box.plugIn()
	n.until(at(28, 20, 1))
	for i := 0; i < 8; i++ {
		if _, err := n.eng.StartGuestCharge(context.Background(), GuestStartRequest{}, "bruger"); err != nil {
			t.Fatal(err)
		}
		n.until(n.now.Add(20 * time.Second))
		if _, err := n.eng.StopGuestCharge(context.Background(), "bruger", ""); err != nil {
			t.Fatal(err)
		}
		n.until(n.now.Add(20 * time.Second))
	}
	if sum := n.box.starts + n.box.stops; sum > core.MaxStartStopPer5m*2 {
		t.Fatalf("starter=%d stop=%d\n%s", n.box.starts, n.box.stops, n.dump())
	}
	n.until(at(28, 21, 0))
	if n.box.charging {
		t.Fatalf("gæstens bil lader stadig\n%s", n.dump())
	}
}

// Måleren viser 0 det første halve minut. Det, der er regnet ud imens, må ikke tælle med én gang til.
func TestFirstHalfMinuteCountsOnce(t *testing.T) {
	price := 2.0
	c := &activeCharge{LastSeen: at(28, 20, 0)}
	c.add(at(28, 20, 0).Add(10*time.Second), domain.ChargerTelemetry{PowerW: 10800}, &price)
	c.add(at(28, 20, 0).Add(20*time.Second), domain.ChargerTelemetry{PowerW: 10800}, &price)
	if c.Kwh < 0.05 {
		t.Fatalf("uden måler skal effekten tælle: %.3f", c.Kwh)
	}
	c.add(at(28, 20, 0).Add(40*time.Second), domain.ChargerTelemetry{PowerW: 10800, EnergyKwh: 0.12}, &price)
	c.add(at(28, 20, 1), domain.ChargerTelemetry{PowerW: 10800, EnergyKwh: 0.18}, &price)
	if math.Abs(c.Kwh-0.18) > 1e-9 || math.Abs(c.Cost-0.36) > 1e-9 {
		t.Fatalf("%.3f kWh, %.3f kr", c.Kwh, c.Cost)
	}
}

// Ladefarten læres én gang pr. svar og ikke, mens der er varme på i bilen.
func TestLearnRateSkipsHeatAndRepeats(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 20, 0), fakeCar{soc: 40}, nightPrices(1), nil)
	soc, on, off := 95.0, true, false
	ch := domain.Charger{ID: "x", MaxCurrentA: 16, Phases: 3}
	v := domain.Vehicle{ID: "bil", Soc: &soc}
	tel := domain.ChargerTelemetry{Online: true, State: domain.ChargerCharging, PowerW: 9000, UpdatedAt: at(28, 20, 0)}
	n.eng.learnRate(ch, tel, v, &domain.VehicleTelemetry{ClimateOn: &on})
	if got, _ := n.db.GetLearnedRates("bil"); len(got) != 0 {
		t.Fatalf("lærte med varme på: %+v", got)
	}
	tel.UpdatedAt = at(28, 20, 1)
	for i := 0; i < 3; i++ {
		n.eng.learnRate(ch, tel, v, &domain.VehicleTelemetry{ClimateOn: &off})
	}
	got, _ := n.db.GetLearnedRates("bil")
	if rb := got[core.RateBandIndex(soc)]; rb.Samples != 1 || rb.Kw != 9 {
		t.Fatalf("%+v", got)
	}
}

// "Færdigladet" siges én gang pr. tilslutning og mål.
func TestDoneIsToldOnce(t *testing.T) {
	c := core.NewController()
	if !c.TellDone(80) || c.TellDone(80) || !c.TellDone(100) || c.TellDone(100) {
		t.Fatal("skal siges én gang pr. mål")
	}
}

// Den gemte nøgle til Home Assistant må ikke sendes til en ny adresse.
func TestSavedHAKeyStaysHome(t *testing.T) {
	t.Parallel()
	n := newNight(t, at(28, 20, 0), fakeCar{soc: 40}, nightPrices(1), nil)
	if err := n.eng.TestHA(context.Background(), "http://192.0.2.1:1", ""); err == nil || err.Error() != "skriv også nøglen, når adressen er en ny" {
		t.Fatalf("fik %v", err)
	}
}
