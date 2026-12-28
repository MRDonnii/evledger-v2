package drivers

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
)

// fakeTesla svarer som Teslas API og tæller kald pr. endpoint. Rammer aldrig nettet.
type fakeTesla struct {
	state    string // "online" | "asleep"
	drive    string // JSON for drive_state
	status   int    // HTTP-status på vehicle_data (0 = 200)
	err      error
	products int
	data     int
}

func (f *fakeTesla) RoundTrip(r *http.Request) (*http.Response, error) {
	if f.err != nil {
		return nil, f.err
	}
	body, status := `{"address":{"road":"Testvej","town":"Testby"}}`, http.StatusOK
	switch {
	case strings.HasSuffix(r.URL.Path, "/products"):
		f.products++
		body = `{"response":[{"id_s":"1","vin":"TEST","state":"` + f.state + `"}]}`
	case strings.HasSuffix(r.URL.Path, "/vehicle_data"):
		f.data++
		body = `{"response":{"drive_state":` + f.drive + `}}`
		if f.status != 0 {
			status = f.status
		}
	}
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

func newFakeClient(f *fakeTesla) *TeslaOwnerClient {
	c := NewTeslaOwnerClient("v1", map[string]any{"accessToken": "test"}, nil)
	c.client = &http.Client{Transport: f}
	return c
}

// age lader som om seneste kald ligger d tilbage i tiden.
func (t *TeslaOwnerClient) age(d time.Duration) {
	t.lastPoll = t.lastPoll.Add(-d)
	t.cached.ReadAt = t.cached.ReadAt.Add(-d)
}

const drivingJSON = `{"shift_state":"D","speed":50,"latitude":55.5,"longitude":10.5,"heading":271}`

func TestPollDecodesHeadingAndPollsFastWhileDriving(t *testing.T) {
	f := &fakeTesla{state: "online", drive: drivingJSON}
	c := newFakeClient(f)

	res := c.Poll(context.Background(), 0, 0, false)
	if res == nil || res.Telemetry.Heading == nil || *res.Telemetry.Heading != 271 {
		t.Fatalf("forventede heading 271, fik %+v", res)
	}
	if got := c.ttlLocked(); got != 5*time.Second {
		t.Fatalf("TTL under kørsel: %v", got)
	}

	c.Poll(context.Background(), 0, 0, false)
	if f.data != 1 {
		t.Fatalf("frisk måling skal genbruges, men der blev hentet %d gange", f.data)
	}
	c.age(5 * time.Second)
	c.Poll(context.Background(), 0, 0, false)
	if f.data != 2 || f.products != 1 {
		t.Fatalf("forventede 2 målinger og 1 opslag i /products, fik %d og %d", f.data, f.products)
	}
}

func TestParkedAndSleepingCarsKeepSlowPolling(t *testing.T) {
	parked := &fakeTesla{state: "online", drive: `{"shift_state":null,"speed":null,"latitude":55.5,"longitude":10.5,"heading":90}`}
	c := newFakeClient(parked)
	c.Poll(context.Background(), 0, 0, false)
	if got := c.ttlLocked(); got != 5*time.Minute {
		t.Fatalf("TTL for parkeret bil: %v", got)
	}

	asleep := &fakeTesla{state: "asleep", drive: `{}`}
	c = newFakeClient(asleep)
	c.Poll(context.Background(), 0, 0, false)
	if asleep.data != 0 {
		t.Fatal("vehicle_data må aldrig kaldes på en sovende bil")
	}
	if got := c.ttlLocked(); got != 5*time.Minute {
		t.Fatalf("TTL for sovende bil: %v", got)
	}
}

func TestShortSignalLossDoesNotEndTheDrive(t *testing.T) {
	f := &fakeTesla{state: "online", drive: drivingJSON}
	c := newFakeClient(f)
	c.Poll(context.Background(), 0, 0, false)

	f.status = http.StatusRequestTimeout
	c.age(10 * time.Second)
	if res := c.Poll(context.Background(), 0, 0, false); !res.Telemetry.IsDriving() {
		t.Fatal("et kort udfald skal beholde seneste kørselsmåling")
	}
	c.age(3 * time.Minute)
	f.state = "asleep"
	if res := c.Poll(context.Background(), 0, 0, false); res.Awake || res.Telemetry.IsDriving() {
		t.Fatal("efter et langt udfald skal bilen regnes som parkeret")
	}
	if got := c.ttlLocked(); got != 5*time.Minute {
		t.Fatalf("TTL efter langt udfald: %v", got)
	}
}

func TestBackoffWhileDriving(t *testing.T) {
	for _, tc := range []struct {
		name     string
		err      error
		status   int
		min, max time.Duration
	}{
		{"netværksfejl", errors.New("forbindelsen røg"), 0, 5 * time.Second, 10 * time.Second},
		{"for mange kald", nil, http.StatusTooManyRequests, 50 * time.Second, 60 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeTesla{state: "online", drive: drivingJSON}
			c := newFakeClient(f)
			c.Poll(context.Background(), 0, 0, false)
			f.err, f.status = tc.err, tc.status
			c.age(10 * time.Second)
			c.Poll(context.Background(), 0, 0, false)
			if wait := time.Until(c.backoffUntil); wait < tc.min || wait > tc.max {
				t.Fatalf("pause %v, forventede %v-%v", wait, tc.min, tc.max)
			}
		})
	}
}

func TestIsDriving(t *testing.T) {
	speed := func(v float64) *float64 { return &v }
	for _, tc := range []struct {
		tel  *domain.VehicleTelemetry
		want bool
	}{
		{nil, false},
		{&domain.VehicleTelemetry{Awake: true, ShiftState: "D"}, true},
		{&domain.VehicleTelemetry{Awake: true, ShiftState: "P", SpeedKmh: speed(1)}, false},
		{&domain.VehicleTelemetry{Awake: true, SpeedKmh: speed(2)}, true},
		{&domain.VehicleTelemetry{Awake: false, ShiftState: "D"}, false},
	} {
		if got := tc.tel.IsDriving(); got != tc.want {
			t.Errorf("%+v: fik %v", tc.tel, got)
		}
	}
}
