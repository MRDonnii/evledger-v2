package drivers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
)

// SharedHTTPClient bruger connection pooling på tværs af alle drivere (slut med 56 nye TLS-handshakes hvert 10s!).
var SharedHTTPClient = &http.Client{
	Timeout: 12 * time.Second,
	Transport: &http.Transport{
		MaxIdleConns:        40,
		MaxIdleConnsPerHost: 10,
		IdleConnTimeout:     90 * time.Second,
	},
}

type PriceFetcher struct {
	Client *http.Client
}

func NewPriceFetcher() *PriceFetcher {
	return &PriceFetcher{Client: SharedHTTPClient}
}

type PriceFetchResult struct {
	Source string
	Slots  []domain.PriceSlot
}

// Fetch henter live danske elpriser fra Strømligning (hvis opsat) med automatisk fallback til Energi Data Service.
func (f *PriceFetcher) Fetch(ctx context.Context, settings map[string]string) (*PriceFetchResult, error) {
	supplier := strings.TrimSpace(settings["stromligning_supplier"])
	company := strings.TrimSpace(settings["stromligning_company_id"])
	if supplier != "" && company != "" {
		if res, err := f.fetchStromligning(ctx, supplier, company, settings["stromligning_company_name"]); err == nil && len(res.Slots) >= 8 {
			return res, nil
		}
	}
	area := strings.ToUpper(strings.TrimSpace(settings["price_area"]))
	if area != "DK2" {
		area = "DK1"
	}
	tariff := parseFloatOr(settings["tariff_dkk"], 0.90)
	vat := parseFloatOr(settings["vat_rate"], 0.25)
	return f.fetchEnergiDataService(ctx, area, tariff, vat)
}

func (f *PriceFetcher) fetchStromligning(ctx context.Context, supplierID, productID, displayName string) (*PriceFetchResult, error) {
	q := url.Values{}
	q.Set("productId", productID)
	q.Set("supplierId", supplierID)
	q.Set("forecast", "true")
	u := "https://stromligning.dk/api/prices?" + q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "EVLedger-v2/2.0")

	resp, err := f.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("strømligning HTTP %d", resp.StatusCode)
	}

	var payload struct {
		Prices []struct {
			Date     string `json:"date"`
			Price    struct {
				Total float64 `json:"total"`
			} `json:"price"`
			Forecast bool `json:"forecast"`
		} `json:"prices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	if len(payload.Prices) == 0 {
		return nil, fmt.Errorf("ingen priser fra strømligning")
	}

	// Normalisér og opdel i rene 15-minutters slots
	type rawPt struct {
		t   time.Time
		p   float64
		est bool
	}
	pts := make([]rawPt, 0, len(payload.Prices))
	for _, item := range payload.Prices {
		t, err := time.Parse(time.RFC3339, item.Date)
		if err != nil {
			continue
		}
		pts = append(pts, rawPt{t: t.UTC(), p: item.Price.Total, est: item.Forecast})
	}
	sort.Slice(pts, func(i, j int) bool { return pts[i].t.Before(pts[j].t) })

	slotMap := make(map[int64]domain.PriceSlot, len(pts)*4)
	for i, pt := range pts {
		dur := time.Hour
		if i+1 < len(pts) {
			if diff := pts[i+1].t.Sub(pt.t); diff >= 15*time.Minute && diff <= time.Hour {
				dur = diff
			}
		}
		for cur := pt.t; cur.Before(pt.t.Add(dur)); cur = cur.Add(15 * time.Minute) {
			slotMap[cur.Unix()] = domain.PriceSlot{
				Start: cur, End: cur.Add(15 * time.Minute), Price: pt.p, Estimated: pt.est,
			}
		}
	}

	slots := make([]domain.PriceSlot, 0, len(slotMap))
	for _, s := range slotMap {
		slots = append(slots, s)
	}
	sort.Slice(slots, func(i, j int) bool { return slots[i].Start.Before(slots[j].Start) })

	srcLabel := "Strømligning"
	if displayName != "" {
		srcLabel = fmt.Sprintf("Strømligning (%s)", displayName)
	}
	return &PriceFetchResult{Source: srcLabel, Slots: slots}, nil
}

func (f *PriceFetcher) fetchEnergiDataService(ctx context.Context, area string, tariffDkk, vatRate float64) (*PriceFetchResult, error) {
	start := time.Now().UTC().Add(-6 * time.Hour).Format("2006-01-02T15:04")
	filter := fmt.Sprintf(`{"PriceArea":["%s"]}`, area)
	u := fmt.Sprintf("https://api.energidataservice.dk/dataset/DayAheadPrices?start=%s&filter=%s&sort=TimeUTC%%20ASC&limit=400",
		url.QueryEscape(start), url.QueryEscape(filter))

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := f.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// Fallback til Elspotprices hvis DayAheadPrices ikke svarer
		return f.fetchElspotFallback(ctx, area, tariffDkk, vatRate)
	}

	var body struct {
		Records []struct {
			TimeUTC          string   `json:"TimeUTC"`
			DayAheadPriceDKK *float64 `json:"DayAheadPriceDKK"`
			SpotPriceDKK     *float64 `json:"SpotPriceDKK"`
		} `json:"records"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil || len(body.Records) == 0 {
		return f.fetchElspotFallback(ctx, area, tariffDkk, vatRate)
	}

	slots := make([]domain.PriceSlot, 0, len(body.Records))
	for _, r := range body.Records {
		pMwh := r.DayAheadPriceDKK
		if pMwh == nil {
			pMwh = r.SpotPriceDKK
		}
		if pMwh == nil {
			continue
		}
		t, err := parseEDSTime(r.TimeUTC)
		if err != nil {
			continue
		}
		spotKwh := (*pMwh) / 1000.0
		total := spotKwh*(1.0+vatRate) + tariffDkk
		slots = append(slots, domain.PriceSlot{
			Start: t, End: t.Add(15 * time.Minute), Price: total, Estimated: false,
		})
	}
	sort.Slice(slots, func(i, j int) bool { return slots[i].Start.Before(slots[j].Start) })
	return &PriceFetchResult{
		Source: fmt.Sprintf("Energi Data Service (%s + tarif)", area),
		Slots:  slots,
	}, nil
}

func (f *PriceFetcher) fetchElspotFallback(ctx context.Context, area string, tariffDkk, vatRate float64) (*PriceFetchResult, error) {
	start := time.Now().UTC().Add(-6 * time.Hour).Format("2006-01-02T15:04")
	filter := fmt.Sprintf(`{"PriceArea":["%s"]}`, area)
	u := fmt.Sprintf("https://api.energidataservice.dk/dataset/Elspotprices?start=%s&filter=%s&sort=HourUTC%%20ASC&limit=100",
		url.QueryEscape(start), url.QueryEscape(filter))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := f.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("EDS HTTP %d", resp.StatusCode)
	}
	var body struct {
		Records []struct {
			HourUTC      string   `json:"HourUTC"`
			SpotPriceDKK *float64 `json:"SpotPriceDKK"`
		} `json:"records"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, err
	}
	slots := make([]domain.PriceSlot, 0, len(body.Records)*4)
	for _, r := range body.Records {
		if r.SpotPriceDKK == nil {
			continue
		}
		t, err := parseEDSTime(r.HourUTC)
		if err != nil {
			continue
		}
		total := ((*r.SpotPriceDKK)/1000.0)*(1.0+vatRate) + tariffDkk
		for q := 0; q < 4; q++ {
			st := t.Add(time.Duration(q) * 15 * time.Minute)
			slots = append(slots, domain.PriceSlot{Start: st, End: st.Add(15 * time.Minute), Price: total})
		}
	}
	sort.Slice(slots, func(i, j int) bool { return slots[i].Start.Before(slots[j].Start) })
	return &PriceFetchResult{Source: fmt.Sprintf("Energi Data Service (%s)", area), Slots: slots}, nil
}

func parseEDSTime(raw string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("ukendt tidspunkt: %s", raw)
}

func parseFloatOr(s string, def float64) float64 {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return def
	}
	return v
}
