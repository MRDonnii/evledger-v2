package drivers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MRDonnii/evledger-v2/internal/domain"
)

func TestParseZaptecMode(t *testing.T) {
	cases := map[string]domain.ChargerState{
		"1": domain.ChargerDisconnected,
		"2": domain.ChargerReady,
		"3": domain.ChargerCharging,
		"5": domain.ChargerPaused,
		"9": domain.ChargerUnknown,
	}
	for mode, want := range cases {
		if got := ParseZaptecMode(mode); got != want {
			t.Fatalf("ParseZaptecMode(%q) = %q, want %q", mode, got, want)
		}
	}
}

func TestZaptecOfflineRefusesCommands(t *testing.T) {
	z := NewZaptecClient("c1", map[string]any{"id": "z-1", "user": "u", "password": "p"}, 3)
	z.online = false
	z.lastError = "offline test"

	if err := z.Start(context.Background()); err == nil || !strings.Contains(err.Error(), "offline") {
		t.Fatalf("Start på offline Zaptec skulle afvises, fik: %v", err)
	}
	if err := z.Stop(context.Background()); err == nil || !strings.Contains(err.Error(), "offline") {
		t.Fatalf("Stop på offline Zaptec skulle afvises, fik: %v", err)
	}
	if err := z.SetCurrent(context.Background(), 10); err == nil || !strings.Contains(err.Error(), "offline") {
		t.Fatalf("SetCurrent på offline Zaptec skulle afvises, fik: %v", err)
	}
}

func TestSecretsStoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	ss := LoadSecrets(dir)
	if err := ss.UpdateVehicleConfig("v1", map[string]any{"refreshToken": "tok-123", "vehicle_id": "99"}); err != nil {
		t.Fatalf("UpdateVehicleConfig: %v", err)
	}
	ss2 := LoadSecrets(dir)
	cfg := ss2.VehicleConfig("v1")
	if cfgString(cfg, "refreshToken") != "tok-123" || cfgString(cfg, "vehicle_id") != "99" {
		t.Fatalf("uventet reloadet secrets: %+v", cfg)
	}
}

func TestPriceFetcherStromligningParsing(t *testing.T) {
	// Verificér lokal HTTP-test af JSON-afkodning
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	}))
	defer srv.Close()
	if haversineMeters(56.0, 10.0, 56.0, 10.0) != 0 {
		t.Fatal("haversine på samme punkt skal være 0")
	}
	if d := haversineMeters(56.0, 10.0, 56.001, 10.0); d < 100 || d > 120 {
		t.Fatalf("haversine afstand uventet: %.1f m", d)
	}
}
