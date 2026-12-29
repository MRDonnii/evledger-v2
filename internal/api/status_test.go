package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
	"github.com/MRDonnii/evledger-v2/internal/drivers"
	"github.com/MRDonnii/evledger-v2/internal/engine"
	"github.com/MRDonnii/evledger-v2/internal/store"
)

type rig struct {
	t    *testing.T
	db   *store.DB
	srv  *Server
	box  atomic.Value // Zaptecs tal for boksen: 1 tom, 2 bil sat i
	slow atomic.Int64 // Så længe er skyen om at svare
}

func newRig(t *testing.T, change func(*domain.Vehicle)) *rig {
	t.Helper()
	r := &rig{t: t}
	r.box.Store("1")
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if strings.HasSuffix(req.URL.Path, "/oauth/token") {
			_, _ = w.Write([]byte(`{"access_token":"x","expires_in":999999}`))
			return
		}
		time.Sleep(time.Duration(r.slow.Load()))
		ts := time.Now().UTC().Format("2006-01-02T15:04:05")
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"StateId": -2, "ValueAsString": "1", "Timestamp": ts}, {"StateId": 710, "ValueAsString": r.box.Load(), "Timestamp": ts},
		})
	}))
	t.Cleanup(cloud.Close)
	drivers.SetZaptecBaseURL(cloud.URL)
	db, err := store.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	soc := 50.0
	v := domain.Vehicle{ID: "bil", Name: "Bilen", CapacityKwh: 60, ChargeMode: domain.ModeSmart, DefaultChargeMode: "smart",
		TargetSoc: 80, ReadyBy: "07:00", PriceCap: 2, Soc: &soc, APIDriver: "manual"}
	if change != nil {
		change(&v)
	}
	if err := db.SaveVehicle(v); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveCharger(domain.Charger{ID: "boks", Name: "Boks", Driver: "zaptec", ConfigJSON: `{"id":"b","user":"u","password":"p"}`,
		MaxCurrentA: 16, MinCurrentA: 6, Phases: 3, ActiveVehicleID: "bil", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	_ = db.SetSetting("dry_run", "0")
	r.db = db
	r.srv = &Server{db: db, eng: engine.New(db, nil, 0, nil, nil)}
	r.srv.eng.Tick(context.Background())
	return r
}

func (r *rig) patch(body string) (int, string) {
	req := httptest.NewRequest("PATCH", "/api/vehicles/bil", strings.NewReader(body))
	req.SetPathValue("id", "bil")
	rec := httptest.NewRecorder()
	r.srv.handlePatchVehicle(rec, req, &domain.User{Username: "t", Role: "admin"})
	return rec.Code, rec.Body.String()
}

func (r *rig) car() domain.Vehicle {
	vs, err := r.db.ListVehicles()
	if err != nil || len(vs) != 1 {
		r.t.Fatal(err)
	}
	return vs[0]
}

func (r *rig) v1() (car, box map[string]any) {
	rec := httptest.NewRecorder()
	r.srv.handleV1State(rec, httptest.NewRequest("GET", "/api/state", nil), nil)
	var st struct {
		Vehicles, Chargers map[string]map[string]any
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		r.t.Fatal(err)
	}
	return st.Vehicles["bil"], st.Chargers["boks"]
}

func TestPatchCleansChargeMode(t *testing.T) {
	for _, c := range []struct {
		plugged       bool
		def, body     string
		code          int
		mode, defMode string
	}{
		{true, "price_cap", `{"charge_mode":"solar"}`, 200, "smart", "smart"},
		{true, "smart", `{"charge_mode":"solar_cheapest"}`, 200, "smart", "smart"},
		{true, "price_cap", `{"charge_mode":"off"}`, 200, "pause", "price_cap"},
		{true, "smart", `{"charge_mode":"pause"}`, 200, "pause", "smart"},
		{true, "smart", `{"charge_mode":"price_cap"}`, 200, "price_cap", "price_cap"},
		{true, "price_cap", `{"charge_mode":"smart"}`, 200, "smart", "smart"},
		{true, "price_cap", `{"charge_mode":"now"}`, 200, "now", "price_cap"},
		{true, "smart", `{"charge_mode":"manual"}`, 200, "manual", "smart"},
		{true, "smart", `{"charge_mode":"fixed"}`, 400, "smart", "smart"},
		{true, "smart", `{"charge_mode":""}`, 400, "smart", "smart"},
		{true, "smart", `{"default_charge_mode":"price_cap"}`, 200, "smart", "price_cap"},
		{true, "price_cap", `{"default_charge_mode":"solar"}`, 200, "smart", "smart"},
		{true, "price_cap", `{"default_charge_mode":""}`, 200, "smart", "smart"},
		{true, "smart", `{"default_charge_mode":"off"}`, 400, "smart", "smart"},
		{true, "smart", `{"default_charge_mode":"now"}`, 400, "smart", "smart"},
		// Prisgrænsen fra ladeplanen skifter kun planen, aldrig et stop, Lad nu eller Styr selv
		{true, "smart", `{"price_limit":true}`, 200, "price_cap", "price_cap"},
		{true, "price_cap", `{"price_limit":false}`, 200, "smart", "smart"},
		{true, "smart", `{"charge_mode":"off","price_limit":true}`, 200, "pause", "price_cap"},
		{true, "price_cap", `{"charge_mode":"now","price_limit":false}`, 200, "now", "smart"},
		// Kablet er ude: der er intet at stoppe, og Lad nu og Styr selv må gerne vælges på forhånd
		{false, "price_cap", `{"charge_mode":"pause"}`, 200, "price_cap", "price_cap"},
		{false, "smart", `{"charge_mode":"off"}`, 200, "smart", "smart"},
		{false, "smart", `{"charge_mode":"now"}`, 200, "now", "smart"},
		{false, "smart", `{"charge_mode":"manual"}`, 200, "manual", "smart"},
	} {
		t.Run(c.body+c.def, func(t *testing.T) {
			r := newRig(t, func(v *domain.Vehicle) { v.DefaultChargeMode = c.def })
			if c.plugged {
				r.box.Store("2")
				r.srv.eng = engine.New(r.db, nil, 0, nil, nil)
				r.srv.eng.Tick(context.Background())
			}
			code, body := r.patch(c.body)
			v := r.car()
			if code != c.code || string(v.ChargeMode) != c.mode || v.DefaultChargeMode != c.defMode {
				t.Fatalf("svar %d %s, tilstand %s, normal %s", code, body, v.ChargeMode, v.DefaultChargeMode)
			}
			if code == 400 && !strings.Contains(body, "Styr selv") {
				t.Fatalf("mangler en dansk forklaring: %s", body)
			}
		})
	}
}

// Ved vi ikke, om kablet sidder i, gemmes stoppet for en sikkerheds skyld.
func TestPatchStopWithoutAnswerIsKept(t *testing.T) {
	r := newRig(t, nil)
	r.srv.eng = engine.New(r.db, nil, 0, nil, nil) // Lige startet, har ikke spurgt boksen endnu
	if r.patch(`{"charge_mode":"pause"}`); r.car().ChargeMode != domain.ModePause {
		t.Fatalf("stoppet blev glemt: %s", r.car().ChargeMode)
	}
}

// Kablet er sat i, siden boksen sidst blev spurgt: stoppet må ikke gå tabt.
func TestPatchStopRightAfterPlugIn(t *testing.T) {
	r := newRig(t, nil)
	r.box.Store("2")
	if r.patch(`{"charge_mode":"pause"}`); r.car().ChargeMode != domain.ModePause {
		t.Fatalf("stoppet blev glemt: %s", r.car().ChargeMode)
	}
}

func TestPatchTargetAndTrip(t *testing.T) {
	full := 100.0
	r := newRig(t, func(v *domain.Vehicle) { v.SessionTargetSoc = &full })
	if r.patch(`{"target_soc":80}`); r.car().SessionTargetSoc == nil {
		t.Fatal("et uændret mål må ikke slette målet for denne gang")
	}
	if r.patch(`{"target_soc":70}`); r.car().SessionTargetSoc != nil || r.car().TargetSoc != 70 {
		t.Fatalf("%+v", r.car())
	}
	if code, body := r.patch(`{"one_time_deadline":"2020-01-01T09:00:00Z","one_time_target_soc":100}`); code != 400 || !strings.Contains(body, "Tidspunktet er allerede passeret") {
		t.Fatal(code, body)
	}
	if code, _ := r.patch(`{"one_time_deadline":"på fredag"}`); code != 400 || r.car().OneTimeDeadline != "" {
		t.Fatal(code, r.car().OneTimeDeadline)
	}
	trip := time.Now().Add(72 * time.Hour).UTC().Format(time.RFC3339)
	if code, body := r.patch(`{"one_time_deadline":"` + trip + `"}`); code != 200 || r.car().OneTimeDeadline != trip {
		t.Fatal(code, body)
	}
}

// Home Assistant viser alt andet end disse ord som ukendt.
func TestV1StatusCodesAreKnownByHomeAssistant(t *testing.T) {
	known := " idle paused manual target_reached user_started fuse_overload_protection emergency_min_soc charging_now cheap_price_override " +
		"solar_charging waiting_solar scheduled_charging waiting_cheap_or_solar waiting_cheap deadline_guard not_plugged "
	for code, want := range map[string]string{
		"guest_ready": "idle", "guest_charging": "charging_now", "guest_hold": "paused", "disabled": "manual", "offline": "idle",
		"away_charging": "charging_now", "not_plugged": "not_plugged", "manual": "manual", "stopping": "paused", "stopped": "paused",
		"stop_failed": "idle", "target_reached": "target_reached", "starting": "idle", "charging_now": "charging_now",
		"user_started": "user_started", "scheduled_charging": "scheduled_charging", "deadline_guard": "deadline_guard",
		"start_failed": "idle", "start_error": "idle", "outside_plan": "idle", "waiting_cheap": "waiting_cheap",
		"waiting_trip": "waiting_cheap", "price_too_high": "idle", "no_prices": "idle", "no_vehicle": "idle", "idle": "idle", "": "idle",
	} {
		for _, got := range []string{v1Status(code), deriveV1ChargeStatus(domain.VehicleView{Status: domain.Status{Code: code}})} {
			if !strings.Contains(known, " "+got+" ") {
				t.Errorf("%s bliver til %q, som Home Assistant ikke kender", code, got)
			}
		}
		if got := v1Status(code); got != want {
			t.Errorf("%s bliver til %s, ventet %s", code, got, want)
		}
	}
}

func TestV1StateSpeaksLikeTheApp(t *testing.T) {
	r := newRig(t, nil)
	r.box.Store("2")
	r.srv.eng = engine.New(r.db, nil, 0, nil, nil)
	r.srv.eng.Tick(context.Background())
	r.patch(`{"charge_mode":"off"}`)
	r.srv.eng.Tick(context.Background())
	car, box := r.v1()
	if car["charge_mode"] != "off" || car["charge_status"] != "paused" || box["status"] != "paused" || box["active_vehicle_id"] != "bil" || box["guest_active"] != false {
		t.Fatalf("%v %v %v %v", car["charge_mode"], car["charge_status"], box["status"], box["active_vehicle_id"])
	}
	want := r.srv.eng.State().Vehicles[0].Status.Text
	for _, got := range []any{car["status_text"], box["status_text"], box["status_explain"]} {
		if got != want || want == "" {
			t.Fatalf("sætningen er %v, ventet %q", got, want)
		}
	}
	if _, err := r.srv.eng.StartGuestCharge(context.Background(), engine.GuestStartRequest{}, "t"); err != nil {
		t.Fatal(err)
	}
	r.srv.eng.Tick(context.Background())
	if car, box = r.v1(); box["active_vehicle_id"] != "" || box["guest_active"] != true || car["plugged"] != false {
		t.Fatalf("gæstens bil vises som husets egen: %v %v %v", box["active_vehicle_id"], box["guest_active"], car["plugged"])
	}
}

// Home Assistant leder efter dæktrykket yderst i bilens tal, og ikke under detaljerne.
func TestV1TelemetryHasTyrePressure(t *testing.T) {
	bar, km, out := 2.8, 100.0, 5.0
	raw, _ := json.Marshal(flatTelemetry(&domain.VehicleTelemetry{VehicleID: "bil", OdometerKm: &km, OutsideTempC: &out, ShiftState: "P",
		Details: &domain.VehicleDetails{TpmsFL: &bar, DoorFL: true}}))
	var got map[string]any
	_ = json.Unmarshal(raw, &got)
	details, _ := got["details"].(map[string]any)
	if got["tpms_fl"] != 2.8 || got["odometer_km"] != 100.0 || got["shift_state"] != "P" || details["tpms_fl"] != 2.8 {
		t.Fatalf("%s", raw)
	}
	if flatTelemetry(nil) != nil {
		t.Fatal("ingen tal skal være tomt")
	}
}
