package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
	"github.com/MRDonnii/evledger-v2/internal/engine"
)

// Telefonen annullerer en engangstur ved at sende tomme felter.
func TestPhoneCanCancelTrip(t *testing.T) {
	r := newRig(t, nil)
	trip := time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339)
	if code, body := r.patch(`{"ready_by":"07:00","one_time_deadline":"` + trip + `","one_time_target_soc":100}`); code != 200 || r.car().OneTimeDeadline != trip {
		t.Fatal(code, body)
	}
	if code, body := r.patch(`{"ready_by":"07:00","target_soc":80}`); code != 200 || r.car().OneTimeDeadline != trip {
		t.Fatal("andre ændringer må ikke røre turen", code, body)
	}
	if code, body := r.patch(`{"ready_by":"07:00","one_time_deadline":null,"one_time_target_soc":null}`); code != 200 {
		t.Fatal(code, body)
	}
	if v := r.car(); v.OneTimeDeadline != "" || v.OneTimeTargetSoc != nil {
		t.Fatalf("turen står der stadig: %q %v", v.OneTimeDeadline, v.OneTimeTargetSoc)
	}
}

func TestPatchRejectsNonsense(t *testing.T) {
	r := newRig(t, nil)
	for _, body := range []string{
		`{"target_soc":0}`, `{"session_target_soc":-20}`, `{"session_target_soc":500}`, `{"one_time_target_soc":5}`,
		`{"ready_by":"24:00"}`, `{"ready_by":"abc:de"}`, `{"ready_by":":"}`, `{"ready_by":"07:75"}`,
		`{"week_plan":{"0":{"enabled":true,"ready_by":"07:00","target_soc":900}}}`,
		`{"week_plan":{"0":{"enabled":true,"ready_by":"25:00","target_soc":80}}}`, `{"week_plan":[1,2]}`, `{"one_time_deadline":5}`,
	} {
		if code, msg := r.patch(body); code != 400 || !strings.Contains(msg, "detail") {
			t.Errorf("%s gav %d %s", body, code, msg)
		}
	}
	if v := r.car(); v.TargetSoc != 80 || v.ReadyBy != "07:00" || v.SessionTargetSoc != nil || v.WeekPlanJSON != "" && v.WeekPlanJSON != "{}" {
		t.Fatalf("noget blev gemt: %+v", v)
	}
	for _, body := range []string{
		`{"ready_by":"06:15"}`, `{"ready_by":"06:15:00"}`, `{"ready_by":""}`, `{"session_target_soc":100}`, `{"week_plan":null}`,
		`{"week_plan":{"0":{"enabled":false},"1":{"enabled":true,"ready_by":"06:30","target_soc":90}}}`,
	} {
		if code, msg := r.patch(body); code != 200 {
			t.Errorf("%s gav %d %s", body, code, msg)
		}
	}
}

// Stop venter på ladeboksen, og imens trykkes Smart. Det sidste tryk gælder.
func TestLastPressWins(t *testing.T) {
	r := newRig(t, nil)
	r.box.Store("2") // Kablet er lige sat i, men motoren har ikke set det endnu
	r.slow.Store(int64(700 * time.Millisecond))
	stopped := make(chan int)
	go func() { code, _ := r.patch(`{"charge_mode":"pause"}`); stopped <- code }()
	time.Sleep(150 * time.Millisecond)
	if code, body := r.patch(`{"charge_mode":"smart"}`); code != 200 {
		t.Fatal(code, body)
	}
	if code := <-stopped; code != 200 || r.car().ChargeMode != domain.ModeSmart {
		t.Fatalf("stop gav %d, bilen står på %s", code, r.car().ChargeMode)
	}
	r.slow.Store(int64(0))
	r.srv.eng = engine.New(r.db, nil, 0, nil, nil)
	r.srv.eng.Tick(context.Background())
}

func TestClientIP(t *testing.T) {
	for _, c := range []struct{ remote, cf, fwd, want string }{
		{"203.0.113.9:5555", "198.51.100.1", "", "203.0.113.9"}, // Udefra kan man ikke selv vælge sin adresse
		{"172.18.0.2:41000", "198.51.100.1", "", "198.51.100.1"},
		{"172.18.0.2:41000", "", "198.51.100.7, 198.51.100.8", "198.51.100.8"},
		{"10.1.2.3:41000", "", "", "10.1.2.3"},
		{"10.1.2.3:41000", "vrøvl", "vrøvl", "10.1.2.3"},
		{"[2001:db8::1]:99", "", "", "2001:db8::1"},
	} {
		req := httptest.NewRequest("GET", "/", nil)
		req.RemoteAddr = c.remote
		req.Header.Set("CF-Connecting-IP", c.cf)
		req.Header.Set("X-Forwarded-For", c.fwd)
		if got := clientIP(req); got != c.want {
			t.Errorf("%+v gav %s", c, got)
		}
	}
}

// Uden login må netselskab og elselskab ikke stå der.
func TestHealthHidesCompany(t *testing.T) {
	r := newRig(t, nil)
	rec := httptest.NewRecorder()
	r.srv.handleHealth(rec, httptest.NewRequest("GET", "/api/health", nil))
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || strings.Contains(rec.Body.String(), "(") {
		t.Fatal(err, rec.Body.String())
	}
}

// Rådet til Home Assistant: hvor længe rækker batteriet med den kørsel, bilen plejer at have?
func TestChargeNeed(t *testing.T) {
	r := newRig(t, nil)
	v := r.car()
	now := time.Now()
	if on, _, _ := r.srv.chargeNeed(v, now); on {
		t.Fatal("uden opsætning skal rådet være slået fra")
	}
	v.CommuteConfigJSON = `{"enabled":true,"comfort_soc":35,"round_trip_km":20,"wh_per_km":180}` // 6 % om dagen
	check := func(soc float64, action string, days int) {
		t.Helper()
		v.Soc = &soc
		if on, a, d := r.srv.chargeNeed(v, now); !on || a != action || d != days {
			t.Fatalf("%.0f %%: %v %s %d, ventet %s %d", soc, on, a, d, action, days)
		}
	}
	check(96, "wait", 7)
	check(50, "wait", 2)
	check(40, "charge_tonight", 0)
	check(34, "charge_now", 0)
	for i := 1; i <= 6; i++ { // Bilen bruger i virkeligheden 20 % om dagen
		at := now.UTC().AddDate(0, 0, -i)
		a, b := 80.0, 60.0
		if err := r.db.SaveTrip(domain.Trip{ID: "t" + at.Format("0102"), VehicleID: "bil", VehicleName: "Bilen", StartedAt: at.Format(time.RFC3339),
			EndedAt: at.Add(time.Hour).Format(time.RFC3339), DistanceKm: 80, StartSoc: &a, EndSoc: &b}); err != nil {
			t.Fatal(err)
		}
	}
	check(96, "wait", 3)
	check(50, "charge_tonight", 0)
	r.db.SaveVehicle(v)
	r.srv.eng.Tick(context.Background())
	if car, _ := r.v1(); car["commute_advice"] != nil && car["commute_advice"].(map[string]any)["enabled"] != true {
		t.Fatalf("%v", car["commute_advice"])
	}
}

func TestDanishNumbers(t *testing.T) {
	for in, want := range map[string]string{"1,25": "1.25", "0.9": "0.9", "-2,5": "-2.5", "a,b": "a,b", "notify.a,notify.b": "notify.a,notify.b", "1,2,3": "1,2,3", "": ""} {
		if got := dotNumber(in); got != want {
			t.Errorf("%q gav %q", in, got)
		}
	}
}
