package drivers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
)

// V1MirrorClient læser 100 % read-only live telemetri fra en eksisterende EV Ledger v1-instans
// (bruges i Shadow / Dry-Run test, så v2 får ægte live bil- og laderdata uden at røre v1 eller dobbelt-polle cloud-API'er!).
type V1MirrorClient struct {
	BaseURL string
	APIKey  string
	Client  *http.Client
}

type V1MirrorSnapshot struct {
	Vehicles map[string]V1MirrorVehicle `json:"vehicles"`
	Chargers map[string]V1MirrorCharger `json:"chargers"`
	Site     struct {
		GridW         float64 `json:"grid_w"`
		PVW           float64 `json:"pv_w"`
		HouseW        float64 `json:"house_w"`
		HasSolar      bool    `json:"has_solar"`
		HasBattery    bool    `json:"has_battery"`
		SurplusW      float64 `json:"surplus_w"`
		ChargerTotalW float64 `json:"charger_total_w"`
		Online        bool    `json:"online"`
	} `json:"site"`
	HA struct {
		Connected bool `json:"connected"`
	} `json:"ha"`
}

type V1MirrorVehicle struct {
	ID          string   `json:"id"`
	Soc         *float64 `json:"soc"`
	RangeKm     *float64 `json:"range_km"`
	Plugged     bool     `json:"plugged"`
	Charging    bool     `json:"charging"`
	LastAPISync string   `json:"last_api_sync"`
	Telemetry   struct {
		Awake          bool     `json:"awake"`
		Locked         *bool    `json:"locked"`
		ClimateOn      *bool    `json:"climate_on"`
		SentryMode     *bool    `json:"sentry_mode"`
		DefrostOn      *bool    `json:"defrost_on"`
		InsideTempC    *float64 `json:"inside_temp_c"`
		OutsideTempC   *float64 `json:"outside_temp_c"`
		DriverTempC    *float64 `json:"driver_temp_c"`
		OdometerKm     *float64 `json:"odometer_km"`
		ShiftState     string   `json:"shift_state"`
		SpeedKmh       *float64 `json:"speed_kmh"`
		Latitude       *float64 `json:"latitude"`
		Longitude      *float64 `json:"longitude"`
		Heading        *float64 `json:"heading"`
		ChargeLimitSoc *float64 `json:"charge_limit_soc"`
		ChargerPowerKw *float64 `json:"charger_power_kw"`
		IsHome         *bool    `json:"is_home"`
		LocationName   string   `json:"location_name"`
	} `json:"telemetry"`
}

type V1MirrorCharger struct {
	ID           string  `json:"id"`
	State        string  `json:"state"`
	Online       bool    `json:"online"`
	PowerW       float64 `json:"power_w"`
	CurrentA     float64 `json:"current_a"`
	ActivePhases int     `json:"active_phases"`
	EnergyKwh    float64 `json:"energy_kwh"`
	RFIDTag      string  `json:"rfid_tag"`
}

func NewV1MirrorClient(baseURL, apiKey string) *V1MirrorClient {
	u := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if u == "" || strings.TrimSpace(apiKey) == "" {
		return nil
	}
	return &V1MirrorClient{
		BaseURL: u,
		APIKey:  strings.TrimSpace(apiKey),
		Client:  SharedHTTPClient,
	}
}

func (m *V1MirrorClient) Fetch(ctx context.Context) (*V1MirrorSnapshot, error) {
	if m == nil {
		return nil, fmt.Errorf("mirror ikke konfigureret")
	}
	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, m.BaseURL+"/api/state", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+m.APIKey)
	req.Header.Set("Accept", "application/json")
	resp, err := m.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("v1 mirror HTTP %d", resp.StatusCode)
	}
	var snap V1MirrorSnapshot
	if err := json.NewDecoder(resp.Body).Decode(&snap); err != nil {
		return nil, err
	}
	return &snap, nil
}

// GoeChargerClient styrer en lokal go-e Charger (API v2 HTTP over LAN/Ethernet, 100 % uden sky!).
type GoeChargerClient struct {
	Host   string
	Client *http.Client
}

func (g *GoeChargerClient) Poll(ctx context.Context, chargerID string) (domain.ChargerTelemetry, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	u := fmt.Sprintf("http://%s/api/status?filter=car,amp,nrg,wh,psm,err", strings.TrimSpace(g.Host))
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u, nil)
	if err != nil {
		return domain.ChargerTelemetry{ChargerID: chargerID, State: domain.ChargerOffline}, err
	}
	resp, err := g.Client.Do(req)
	if err != nil {
		return domain.ChargerTelemetry{ChargerID: chargerID, State: domain.ChargerOffline}, err
	}
	defer resp.Body.Close()
	var data struct {
		Car int       `json:"car"`
		Amp float64   `json:"amp"`
		Nrg []float64 `json:"nrg"`
		Wh  float64   `json:"wh"`
		PSM int       `json:"psm"`
		Err int       `json:"err"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return domain.ChargerTelemetry{ChargerID: chargerID, State: domain.ChargerOffline}, err
	}
	st := domain.ChargerReady
	switch data.Car {
	case 1:
		st = domain.ChargerDisconnected
	case 2:
		st = domain.ChargerCharging
	case 3:
		st = domain.ChargerPaused
	case 4:
		st = domain.ChargerComplete
	}
	if data.Err != 0 {
		st = domain.ChargerFault
	}
	powerW := 0.0
	if len(data.Nrg) > 11 {
		powerW = data.Nrg[11]
	}
	phases := 3
	if data.PSM == 1 {
		phases = 1
	}
	return domain.ChargerTelemetry{
		ChargerID:    chargerID,
		State:        st,
		Online:       true,
		PowerW:       powerW,
		CurrentA:     data.Amp,
		ActivePhases: phases,
		EnergyKwh:    data.Wh / 1000.0,
		UpdatedAt:    time.Now().UTC(),
	}, nil
}

func (g *GoeChargerClient) SetAllow(ctx context.Context, allow bool) error {
	frc := "1" // Force off
	if allow {
		frc = "2" // Force on
	}
	return g.setParam(ctx, "frc="+frc)
}

func (g *GoeChargerClient) SetCurrent(ctx context.Context, amps int) error {
	return g.setParam(ctx, fmt.Sprintf("amp=%d", amps))
}

func (g *GoeChargerClient) setParam(ctx context.Context, query string) error {
	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	u := fmt.Sprintf("http://%s/api/set?%s", strings.TrimSpace(g.Host), query)
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	resp, err := g.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("go-e HTTP %d", resp.StatusCode)
	}
	return nil
}
