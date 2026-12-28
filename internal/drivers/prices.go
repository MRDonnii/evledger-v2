package drivers

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
)

// SharedHTTPClient bruger connection pooling på tværs af alle drivere (slut med nye TLS-handshakes hvert 10s!).
var SharedHTTPClient = &http.Client{
	Timeout: 15 * time.Second,
	Transport: &http.Transport{
		MaxIdleConns:        40,
		MaxIdleConnsPerHost: 10,
		IdleConnTimeout:     90 * time.Second,
	},
}

type PriceFetcher struct {
	Client *http.Client

	mu                sync.Mutex
	cachedSupplierID  string
	cachedSupplierKey string
}

func NewPriceFetcher() *PriceFetcher {
	return &PriceFetcher{Client: SharedHTTPClient}
}

type PriceFetchResult struct {
	Source string
	Slots  []domain.PriceSlot
	CO2    map[int64]float64
}

// Fetch henter live danske elpriser fra Strømligning (via lat/lon -> supplierId -> 15-min priser + forecast)
// med automatisk fallback til Energi Data Service samt CO2-prognose.
func (f *PriceFetcher) Fetch(ctx context.Context, settings map[string]string) (*PriceFetchResult, error) {
	area := strings.ToUpper(strings.TrimSpace(settings["price_area"]))
	if area != "DK2" {
		area = "DK1"
	}

	var res *PriceFetchResult
	var err error

	priceSource := strings.ToLower(strings.TrimSpace(settings["price_source"]))
	company := strings.TrimSpace(settings["stromligning_company_id"])
	latStr := strings.TrimSpace(settings["stromligning_lat"])
	lonStr := strings.TrimSpace(settings["stromligning_lon"])
	wantForecast := settings["stromligning_forecasts"] != "0" && !strings.EqualFold(settings["stromligning_forecasts"], "false")
	if priceSource != "energidataservice" && company != "" && latStr != "" && lonStr != "" {
		if slRes, slErr := f.fetchStromligning(ctx, latStr, lonStr, company, settings["stromligning_supplier"], settings["stromligning_company_name"], settings["stromligning_api_key"], wantForecast); slErr == nil && len(slRes.Slots) >= 8 {
			res = slRes
		}
	}

	if res == nil {
		tariff := parseFloatOr(settings["tariff_dkk"], 0.90)
		vat := parseFloatOr(settings["vat_rate"], 0.25)
		res, err = f.fetchEnergiDataService(ctx, area, tariff, vat)
		if err != nil {
			return nil, err
		}
	}

	// Hent dansk CO2-prognose fra Energi Data Service (best effort)
	if co2 := f.fetchCO2(ctx, area); len(co2) > 0 {
		res.CO2 = co2
		for i := range res.Slots {
			if val, ok := co2[res.Slots[i].Start.Unix()]; ok {
				v := val
				res.Slots[i].CO2 = &v
			}
		}
	}

	return res, nil
}

func (f *PriceFetcher) lookupSupplierID(ctx context.Context, latStr, lonStr, apiKey string) (string, error) {
	key := latStr + "," + lonStr
	f.mu.Lock()
	if f.cachedSupplierID != "" && f.cachedSupplierKey == key {
		id := f.cachedSupplierID
		f.mu.Unlock()
		return id, nil
	}
	f.mu.Unlock()

	u := fmt.Sprintf("https://stromligning.dk/api/suppliers/find?lat=%s&long=%s", url.QueryEscape(latStr), url.QueryEscape(lonStr))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "EVLedger-v2/2.0")
	if strings.TrimSpace(apiKey) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	}
	resp, err := f.Client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("strømligning supplier HTTP %d", resp.StatusCode)
	}
	var list []struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil || len(list) == 0 || list[0].ID == "" {
		return "", fmt.Errorf("intet netselskab fundet på %s,%s", latStr, lonStr)
	}
	f.mu.Lock()
	f.cachedSupplierID = list[0].ID
	f.cachedSupplierKey = key
	f.mu.Unlock()
	return list[0].ID, nil
}

func (f *PriceFetcher) fetchStromligning(ctx context.Context, latStr, lonStr, productID, supplierLabel, companyName, apiKey string, forecast bool) (*PriceFetchResult, error) {
	supplierID, err := f.lookupSupplierID(ctx, latStr, lonStr, apiKey)
	if err != nil {
		return nil, err
	}

	nowUTC := time.Now().UTC()
	midnight := time.Date(nowUTC.Year(), nowUTC.Month(), nowUTC.Day(), 0, 0, 0, 0, time.UTC)

	q := url.Values{}
	q.Set("productId", productID)
	q.Set("supplierId", supplierID)
	q.Set("from", midnight.Format("2006-01-02T15:04:05.000Z"))
	if forecast {
		q.Set("forecast", "true")
	} else {
		q.Set("forecast", "false")
	}
	u := "https://stromligning.dk/api/prices?" + q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "EVLedger-v2/2.0")
	if strings.TrimSpace(apiKey) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	}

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
			Date  string `json:"date"`
			Price struct {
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
		pts = append(pts, rawPt{t: t.UTC(), p: math.Round(item.Price.Total*10000) / 10000, est: item.Forecast})
	}
	sort.Slice(pts, func(i, j int) bool { return pts[i].t.Before(pts[j].t) })

	slotMap := make(map[int64]domain.PriceSlot, len(pts)*4)
	for i, pt := range pts {
		dur := 15 * time.Minute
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
	if supplierLabel != "" && companyName != "" {
		srcLabel = fmt.Sprintf("Strømligning (%s · %s)", supplierLabel, companyName)
	} else if companyName != "" {
		srcLabel = fmt.Sprintf("Strømligning (%s)", companyName)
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
		total := math.Round((spotKwh*(1.0+vatRate)+tariffDkk)*10000) / 10000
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
		total := math.Round((((*r.SpotPriceDKK)/1000.0)*(1.0+vatRate)+tariffDkk)*10000) / 10000
		for q := 0; q < 4; q++ {
			st := t.Add(time.Duration(q) * 15 * time.Minute)
			slots = append(slots, domain.PriceSlot{Start: st, End: st.Add(15 * time.Minute), Price: total})
		}
	}
	sort.Slice(slots, func(i, j int) bool { return slots[i].Start.Before(slots[j].Start) })
	return &PriceFetchResult{Source: fmt.Sprintf("Energi Data Service (%s)", area), Slots: slots}, nil
}

func (f *PriceFetcher) fetchCO2(ctx context.Context, area string) map[int64]float64 {
	start := time.Now().UTC().Add(-1 * time.Hour).Format("2006-01-02T15:04")
	filter := fmt.Sprintf(`{"PriceArea":["%s"]}`, area)
	u := fmt.Sprintf("https://api.energidataservice.dk/dataset/CO2EmisProg?start=%s&filter=%s&limit=400&sort=Minutes5UTC%%20ASC",
		url.QueryEscape(start), url.QueryEscape(filter))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil
	}
	resp, err := f.Client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	var body struct {
		Records []struct {
			Minutes5UTC string   `json:"Minutes5UTC"`
			CO2Emission *float64 `json:"CO2Emission"`
		} `json:"records"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil
	}
	sums := map[int64]float64{}
	cnts := map[int64]int{}
	for _, r := range body.Records {
		if r.CO2Emission == nil {
			continue
		}
		t, err := parseEDSTime(r.Minutes5UTC)
		if err != nil {
			continue
		}
		q := t.Truncate(15 * time.Minute).Unix()
		sums[q] += *r.CO2Emission
		cnts[q]++
	}
	out := make(map[int64]float64, len(sums))
	for k, s := range sums {
		out[k] = math.Round((s/float64(cnts[k]))*10) / 10
	}
	return out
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

// StromligningCompany repræsenterer et elprodukt fra Strømligning.dk.
type StromligningCompany struct {
	ID           string  `json:"id"`
	Name         string  `json:"name"`
	Company      string  `json:"company"`
	Surcharge    float64 `json:"surcharge_kr"`
	Subscription float64 `json:"subscription_kr"`
	PriceArea    string  `json:"price_area,omitempty"`
}

// StromligningDiscoverResult er svaret fra postnummer-opslaget (DAWA + Strømligning).
type StromligningDiscoverResult struct {
	Postal    string                `json:"postal"`
	City      string                `json:"city"`
	Lat       string                `json:"lat"`
	Lon       string                `json:"lon"`
	Area      string                `json:"price_area"`
	Supplier  string                `json:"supplier"`
	Companies []StromligningCompany `json:"companies"`
}

// DiscoverStromligning slår dansk postnummer op via DAWA og henter netselskab + elprodukter fra Strømligning.
func (f *PriceFetcher) DiscoverStromligning(ctx context.Context, postal, apiKey string) (*StromligningDiscoverResult, error) {
	postal = strings.TrimSpace(postal)
	if len(postal) != 4 {
		return nil, fmt.Errorf("indtast et 4-cifret dansk postnummer")
	}

	// 1. Slå koordinater op via DAWA
	dawaURL := "https://api.dataforsyningen.dk/postnumre/" + url.PathEscape(postal)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dawaURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := f.Client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("kunne ikke slå postnummer op: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ukendt dansk postnummer %s", postal)
	}
	var dawa struct {
		Navn          string    `json:"navn"`
		VisueltCenter []float64 `json:"visueltcenter"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&dawa); err != nil || len(dawa.VisueltCenter) < 2 {
		return nil, fmt.Errorf("kunne ikke læse koordinater for postnummer %s", postal)
	}
	lonStr := fmt.Sprintf("%.4f", dawa.VisueltCenter[0])
	latStr := fmt.Sprintf("%.4f", dawa.VisueltCenter[1])
	area := "DK1"
	if pNum, err := strconv.Atoi(postal); err == nil && pNum < 5000 {
		area = "DK2"
	}

	// 2. Find netselskab via Strømligning
	supURL := fmt.Sprintf("https://stromligning.dk/api/suppliers/find?lat=%s&long=%s", url.QueryEscape(latStr), url.QueryEscape(lonStr))
	sReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, supURL, nil)
	sReq.Header.Set("Accept", "application/json")
	sReq.Header.Set("User-Agent", "EVLedger-v2/2.0")
	if strings.TrimSpace(apiKey) != "" {
		sReq.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	}
	supplierName := ""
	if sResp, err := f.Client.Do(sReq); err == nil {
		defer sResp.Body.Close()
		var list []struct {
			ID          string `json:"id"`
			CompanyName string `json:"companyName"`
			Name        string `json:"name"`
		}
		if json.NewDecoder(sResp.Body).Decode(&list) == nil && len(list) > 0 {
			if list[0].CompanyName != "" {
				supplierName = list[0].CompanyName
			} else {
				supplierName = list[0].Name
			}
		}
	}

	// 3. Hent elprodukter fra Strømligning
	cReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://stromligning.dk/api/companies", nil)
	cReq.Header.Set("Accept", "application/json")
	cReq.Header.Set("User-Agent", "EVLedger-v2/2.0")
	if strings.TrimSpace(apiKey) != "" {
		cReq.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	}
	companies := []StromligningCompany{}
	if cResp, err := f.Client.Do(cReq); err == nil {
		defer cResp.Body.Close()
		var raw []struct {
			ID       string `json:"id"`
			Name     string `json:"name"`
			Products []struct {
				ID           string  `json:"id"`
				Name         string  `json:"name"`
				Surcharge    float64 `json:"surcharge"`
				Subscription float64 `json:"subscriptionMonthly"`
				PriceArea    string  `json:"priceArea"`
			} `json:"products"`
		}
		if json.NewDecoder(cResp.Body).Decode(&raw) == nil {
			for _, co := range raw {
				for _, p := range co.Products {
					if p.ID == "" {
						continue
					}
					label := co.Name
					if p.Name != "" && !strings.EqualFold(p.Name, co.Name) {
						label = co.Name + " - " + p.Name
					}
					companies = append(companies, StromligningCompany{
						ID:           p.ID,
						Name:         label,
						Company:      co.Name,
						Surcharge:    p.Surcharge,
						Subscription: p.Subscription,
						PriceArea:    p.PriceArea,
					})
				}
			}
		}
	}
	sort.Slice(companies, func(i, j int) bool { return strings.ToLower(companies[i].Name) < strings.ToLower(companies[j].Name) })

	return &StromligningDiscoverResult{
		Postal:    postal,
		City:      dawa.Navn,
		Lat:       latStr,
		Lon:       lonStr,
		Area:      area,
		Supplier:  supplierName,
		Companies: companies,
	}, nil
}
