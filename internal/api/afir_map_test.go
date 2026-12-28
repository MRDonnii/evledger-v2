package api

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestAfirMapStationsAroundAndTariffs(t *testing.T) {
	dir := t.TempDir()
	afirJSON := `{
	  "feeds": {
	    "spirii": {
	      "at": "2099-01-01T00:00:00Z",
	      "sites": [
	        {"id": "spirii:s1", "n": "Lynlader Nord", "o": "Spirii", "a": 55.6800, "b": 12.5713, "s": "spirii", "g": [{"kw": 150.0, "t": ["CCS"], "c": 4, "k": 0}]},
	        {"id": "spirii:s2", "n": "By-lader Syd", "o": "Spirii", "a": 55.6880, "b": 12.5773, "s": "spirii", "g": [{"kw": 22.0, "t": ["Type 2"], "c": 6, "k": 1}]}
	      ],
	      "tariffs": [
	        {"p": [["2020-01-01", "9999-12-31", 0, 1440, 2.79]]},
	        {"p": [], "f": 2.15}
	      ]
	    },
	    "monta": {
	      "at": "2099-01-01T00:00:00Z",
	      "sites": [
	        {"id": "monta:m1", "n": "Norlys Hurtiglader", "o": "Norlys", "a": 55.6840, "b": 12.5743, "s": "monta", "g": [{"kw": 300.0, "t": ["CCS"], "c": 8, "k": 0}]}
	      ],
	      "tariffs": [
	        {"p": [], "f": 2.49}
	      ]
	    }
	  }
	}`
	scJSON := `{"data": {"sites": [[55.6920, 12.5803, "Testby", 250.0]]}}`
	if err := os.WriteFile(filepath.Join(dir, "afir_cache.json"), []byte(afirJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "superchargers_cache.json"), []byte(scJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	svc := newAfirMapService(dir)
	res := svc.StationsAround(context.Background(), 55.6760, 12.5683, 25, false, "", 50, stationFilter{})
	stations, ok := res["stations"].([]map[string]any)
	if !ok || len(stations) != 4 {
		t.Fatalf("forventede 4 ladestandere, fik %d", len(stations))
	}
	// Første station skal have både lat/lon OG latitude/longitude samt connectors (int) + price
	first := stations[0]
	if first["lat"] == nil || first["lon"] == nil || first["latitude"] == nil || first["longitude"] == nil {
		t.Fatalf("mangler lat/lon felter: %+v", first)
	}
	if _, ok := first["connectors"].(int); !ok {
		t.Fatalf("connectors skal være int af hensyn til iOS EVMapStation: %T", first["connectors"])
	}
	if first["price"] == nil {
		t.Fatalf("forventede live AFIR-pris på nærmeste Monta-station: %+v", first)
	}

	// Kun lynladere (>22.5 kW) skal filtrere 22 kW Type 2 fra
	fastRes := svc.StationsAround(context.Background(), 55.6760, 12.5683, 25, true, "", 50, stationFilter{})
	fastStations := fastRes["stations"].([]map[string]any)
	if len(fastStations) != 3 {
		t.Fatalf("forventede 3 lynladere, fik %d", len(fastStations))
	}

	// Supercharger + Andre skal tilsammen give alle, og ≥100 kW skal skære langsomme ladere fra
	for _, tc := range []struct {
		name string
		flt  stationFilter
		want int
	}{
		{"kun supercharger", stationFilter{Kind: "supercharger"}, 1},
		{"andre", stationFilter{Kind: "other"}, 3},
		{"mindst 100 kW", stationFilter{MinKw: 100}, 3},
		{"andre mindst 200 kW", stationFilter{Kind: "other", MinKw: 200}, 1},
	} {
		got := svc.StationsAround(context.Background(), 55.6760, 12.5683, 25, false, "", 50, tc.flt)["stations"].([]map[string]any)
		if len(got) != tc.want {
			t.Errorf("%s: forventede %d, fik %d", tc.name, tc.want, len(got))
		}
	}
}
