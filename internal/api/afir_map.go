package api

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
)

// AfirMapService leverer offentlige danske AFIR-ladestandere (med operatørernes live kr/kWh-priser),
// Tesla Superchargers samt OpenStreetMap Overpass-supplement og Nominatim by-søgning til ladekortet
// i både iPhone-appen (/api/map/chargers) og Web v2 (/api/v2/map/chargers).
type AfirMapService struct {
	dataDir string
	mu      sync.RWMutex

	loaded        bool
	refreshing    bool
	feeds         map[string]*afirFeed
	superchargers []scSite

	osmMu    sync.Mutex
	osmCache map[string]osmTileCache
	geoCache map[string]geoPoint
	retryAt  map[string]time.Time
}

type afirFeed struct {
	At    string     `json:"at,omitempty"`
	Error string     `json:"error,omitempty"`
	Sites []afirSite `json:"sites"`
}

type afirSite struct {
	ID       string      `json:"id"`
	Name     string      `json:"n"`
	Operator string      `json:"o,omitempty"`
	Lat      float64     `json:"a"`
	Lon      float64     `json:"b"`
	Feed     string      `json:"s"`
	Groups   []afirGroup `json:"g"`
}

type afirGroup struct {
	Kw        float64     `json:"kw,omitempty"`
	Plugs     []string    `json:"t,omitempty"`
	Count     int         `json:"c,omitempty"`
	TariffIdx *int        `json:"k,omitempty"`
	Tariff    *afirTariff `json:"tf,omitempty"`
}

type afirTariff struct {
	Periods  []afirPeriod `json:"p,omitempty"`
	Fallback *float64     `json:"f,omitempty"`
	StartFee *float64     `json:"s,omitempty"`
	MinFees  [][]float64  `json:"m,omitempty"`
}

// afirPeriod repræsenterer [firstDate, lastDate, startMin, endMin, priceDKK] i afir_cache.json.
type afirPeriod struct {
	First    string
	Last     string
	StartMin int
	EndMin   int
	Price    float64
}

func (p *afirPeriod) UnmarshalJSON(b []byte) error {
	var arr []any
	if err := json.Unmarshal(b, &arr); err != nil {
		return err
	}
	if len(arr) < 5 {
		return nil
	}
	p.First, _ = arr[0].(string)
	p.Last, _ = arr[1].(string)
	p.StartMin = anyToInt(arr[2])
	p.EndMin = anyToInt(arr[3])
	p.Price = anyToFloat(arr[4])
	return nil
}

func (p afirPeriod) MarshalJSON() ([]byte, error) {
	return json.Marshal([]any{p.First, p.Last, p.StartMin, p.EndMin, p.Price})
}

type scSite struct {
	Lat  float64
	Lon  float64
	Name string
	Kw   float64
}

type osmTileCache struct {
	at       time.Time
	stations []map[string]any
}

type geoPoint struct {
	lat  float64
	lon  float64
	name string
	ok   bool
}

const (
	afirMaxAge  = 6 * time.Hour
	afirRetry   = 30 * time.Minute
	acMaxKw     = 22.5
	eurToDkk    = 7.46038
	spiriiURL   = "https://api.spirii.com/v2/afir/energy-infrastructure-tables"
	afirUA      = "EVLedger/2.0 (Danish AFIR Charging Map)"
)

var spiriiCPOs = []int{1, 4, 7, 8, 10, 16, 20, 25, 36, 37, 44, 47, 50, 56, 57, 59, 83, 84, 90, 99, 106, 140}

var openXMLFeeds = map[string]string{
	"ok":            "https://ocpi-emobility.okcloud.dk/datex/locations?token=2f917dd0-d3c9-4cbd-b698-343b3df62232",
	"ev-el":         "https://api-ev-el.bluebell.dk/datex2/v3/EVEL/EnergyInfrastructureTablePublication",
	"totalenergies": "https://api-te.bluebell.dk/datex2/v3/TEE/EnergyInfrastructureTablePublication",
}

var feedDisplayNames = map[string]string{
	"spirii":        "Spirii",
	"ok":            "OK",
	"ev-el":         "EV-EL",
	"totalenergies": "TotalEnergies",
	"monta":         "Monta",
	"eco":           "Eco-Movement",
}

var plugDisplayNames = map[string]string{
	"iec62196t2":        "Type 2",
	"iec62196t2combo":   "CCS",
	"chademo":           "CHAdeMO",
	"iec62196t1":        "Type 1",
	"iec62196t1combo":   "CCS1",
	"teslaconnector":    "Tesla",
	"teslar":            "Tesla",
	"teslas":            "Tesla",
	"domesticf":         "Schuko",
	"iec60309x2three32": "CEE",
	"iec62196t3a":       "Type 3",
	"nacs":              "NACS",
}

func newAfirMapService(dataDir string) *AfirMapService {
	return &AfirMapService{
		dataDir:  dataDir,
		feeds:    map[string]*afirFeed{},
		osmCache: map[string]osmTileCache{},
		geoCache: map[string]geoPoint{},
		retryAt:  map[string]time.Time{},
	}
}

func (m *AfirMapService) ensureLoaded() {
	m.mu.RLock()
	if m.loaded {
		m.mu.RUnlock()
		return
	}
	m.mu.RUnlock()

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.loaded {
		return
	}
	m.loaded = true
	m.loadFromDiskLocked()
}

type packedAfirFile struct {
	Feeds map[string]packedAfirFeed `json:"feeds"`
	Data  *struct {
		Feeds map[string]packedAfirFeed `json:"feeds"`
	} `json:"data"`
}

type packedAfirFeed struct {
	At      string       `json:"at,omitempty"`
	Error   string       `json:"error,omitempty"`
	Sites   []afirSite   `json:"sites"`
	Tariffs []afirTariff `json:"tariffs,omitempty"`
}

func (m *AfirMapService) loadFromDiskLocked() {
	afirPath := filepath.Join(m.dataDir, "afir_cache.json")
	if raw, err := os.ReadFile(afirPath); err == nil && len(raw) > 0 {
		var pf packedAfirFile
		if err := json.Unmarshal(raw, &pf); err == nil {
			src := pf.Feeds
			if len(src) == 0 && pf.Data != nil {
				src = pf.Data.Feeds
			}
			for name, f := range src {
				tariffs := make([]*afirTariff, len(f.Tariffs))
				for i := range f.Tariffs {
					t := f.Tariffs[i]
					tariffs[i] = &t
				}
				sites := make([]afirSite, 0, len(f.Sites))
				for _, s := range f.Sites {
					for gi := range s.Groups {
						if idx := s.Groups[gi].TariffIdx; idx != nil && *idx >= 0 && *idx < len(tariffs) {
							s.Groups[gi].Tariff = tariffs[*idx]
						}
						s.Groups[gi].TariffIdx = nil
					}
					sites = append(sites, s)
				}
				m.feeds[name] = &afirFeed{
					At:    f.At,
					Error: f.Error,
					Sites: sites,
				}
			}
		}
	}

	scPath := filepath.Join(m.dataDir, "superchargers_cache.json")
	if raw, err := os.ReadFile(scPath); err == nil && len(raw) > 0 {
		var wrapper struct {
			Sites [][]any `json:"sites"`
			Data  *struct {
				Sites [][]any `json:"sites"`
			} `json:"data"`
		}
		if err := json.Unmarshal(raw, &wrapper); err == nil {
			rows := wrapper.Sites
			if len(rows) == 0 && wrapper.Data != nil {
				rows = wrapper.Data.Sites
			}
			scs := make([]scSite, 0, len(rows))
			for _, r := range rows {
				if len(r) < 3 {
					continue
				}
				lat := anyToFloat(r[0])
				lon := anyToFloat(r[1])
				name, _ := r[2].(string)
				kw := 250.0
				if len(r) >= 4 {
					if v := anyToFloat(r[3]); v > 0 {
						kw = v
					}
				}
				if lat != 0 || lon != 0 {
					scs = append(scs, scSite{Lat: lat, Lon: lon, Name: name, Kw: kw})
				}
			}
			m.superchargers = scs
		}
	}
}

func (m *AfirMapService) saveToDisk() {
	m.mu.RLock()
	outFeeds := make(map[string]packedAfirFeed, len(m.feeds))
	for name, f := range m.feeds {
		if f == nil {
			continue
		}
		tariffs := []afirTariff{}
		tIndex := map[*afirTariff]int{}
		sites := make([]afirSite, 0, len(f.Sites))
		for _, s := range f.Sites {
			cpGroups := make([]afirGroup, len(s.Groups))
			for gi, g := range s.Groups {
				cp := afirGroup{Kw: g.Kw, Plugs: g.Plugs, Count: g.Count}
				if g.Tariff != nil {
					idx, ok := tIndex[g.Tariff]
					if !ok {
						idx = len(tariffs)
						tIndex[g.Tariff] = idx
						tariffs = append(tariffs, *g.Tariff)
					}
					idxCopy := idx
					cp.TariffIdx = &idxCopy
				}
				cpGroups[gi] = cp
			}
			sCopy := s
			sCopy.Groups = cpGroups
			sites = append(sites, sCopy)
		}
		outFeeds[name] = packedAfirFeed{
			At:      f.At,
			Error:   f.Error,
			Sites:   sites,
			Tariffs: tariffs,
		}
	}
	m.mu.RUnlock()

	if err := os.MkdirAll(m.dataDir, 0o755); err != nil {
		return
	}
	payload := map[string]any{"feeds": outFeeds}
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	dst := filepath.Join(m.dataDir, "afir_cache.json")
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err == nil {
		_ = os.Rename(tmp, dst)
	}
}

func (m *AfirMapService) Status() map[string]any {
	m.ensureLoaded()
	m.mu.RLock()
	defer m.mu.RUnlock()
	total := 0
	feedMap := make(map[string]any, len(m.feeds))
	for k, f := range m.feeds {
		cnt := 0
		at := ""
		errStr := ""
		if f != nil {
			cnt = len(f.Sites)
			at = f.At
			errStr = f.Error
		}
		total += cnt
		feedMap[k] = map[string]any{
			"sites": cnt,
			"at":    at,
			"error": errStr,
		}
	}
	return map[string]any{
		"sites":         total,
		"superchargers": len(m.superchargers),
		"loading":       m.refreshing,
		"feeds":         feedMap,
	}
}

func (m *AfirMapService) staleOpenFeeds() []string {
	now := time.Now().UTC()
	candidates := []string{"spirii", "ok", "ev-el", "totalenergies"}
	out := []string{}
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, name := range candidates {
		if retry, ok := m.retryAt[name]; ok && now.Before(retry) {
			continue
		}
		f := m.feeds[name]
		if f == nil || len(f.Sites) == 0 || f.At == "" {
			out = append(out, name)
			continue
		}
		ts, err := time.Parse(time.RFC3339, f.At)
		if err != nil {
			ts, err = time.Parse(time.RFC3339Nano, f.At)
		}
		if err != nil || now.Sub(ts) > afirMaxAge {
			out = append(out, name)
		}
	}
	return out
}

func (m *AfirMapService) TriggerRefresh(force bool) {
	m.ensureLoaded()
	m.mu.Lock()
	if m.refreshing {
		m.mu.Unlock()
		return
	}
	var targets []string
	if force {
		targets = []string{"spirii", "ok", "ev-el", "totalenergies"}
	} else {
		m.mu.Unlock()
		targets = m.staleOpenFeeds()
		m.mu.Lock()
		if m.refreshing || len(targets) == 0 {
			m.mu.Unlock()
			return
		}
	}
	m.refreshing = true
	m.mu.Unlock()

	go func(feedsToFetch []string) {
		defer func() {
			m.mu.Lock()
			m.refreshing = false
			m.mu.Unlock()
		}()
		client := &http.Client{Timeout: 90 * time.Second}
		updated := false
		for _, feed := range feedsToFetch {
			sites, err := fetchOpenAfirFeed(client, feed)
			m.mu.Lock()
			if err != nil || len(sites) == 0 {
				m.retryAt[feed] = time.Now().UTC().Add(afirRetry)
				if prev := m.feeds[feed]; prev != nil {
					if err != nil {
						prev.Error = err.Error()
					}
				}
				m.mu.Unlock()
				continue
			}
			m.feeds[feed] = &afirFeed{
				At:    time.Now().UTC().Format(time.RFC3339),
				Sites: sites,
			}
			updated = true
			m.mu.Unlock()
		}
		if updated {
			m.saveToDisk()
		}
	}(targets)
}

func fetchOpenAfirFeed(client *http.Client, feed string) ([]afirSite, error) {
	if feed == "spirii" {
		var all []afirSite
		for _, cpo := range spiriiCPOs {
			u := fmt.Sprintf("%s?countryIsos=DK&cpoId=%d", spiriiURL, cpo)
			req, _ := http.NewRequest(http.MethodGet, u, nil)
			req.Header.Set("User-Agent", afirUA)
			req.Header.Set("Accept", "application/json")
			resp, err := client.Do(req)
			if err != nil {
				continue
			}
			body, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			if err != nil || resp.StatusCode >= 400 {
				continue
			}
			all = append(all, parseDatexJSONSites(body, "spirii")...)
			time.Sleep(180 * time.Millisecond)
		}
		if len(all) == 0 {
			return nil, fmt.Errorf("ingen sites i Spirii-feed")
		}
		return all, nil
	}
	feedURL, ok := openXMLFeeds[feed]
	if !ok {
		return nil, fmt.Errorf("ukendt feed %s", feed)
	}
	req, err := http.NewRequest(http.MethodGet, feedURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", afirUA)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	return parseDatexXMLSites(raw, feed), nil
}

// parseDatexJSONSites læser DATEX II JSON (fx Spirii) site for site.
func parseDatexJSONSites(raw []byte, feed string) []afirSite {
	marker := []byte(`"energyInfrastructureSite"`)
	idx := bytes.Index(raw, marker)
	if idx < 0 {
		return nil
	}
	sub := raw[idx+len(marker):]
	arrIdx := bytes.IndexByte(sub, '[')
	if arrIdx < 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(sub[arrIdx:]))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('[') {
		return nil
	}
	var out []afirSite
	for dec.More() {
		var node map[string]any
		if err := dec.Decode(&node); err != nil {
			break
		}
		if st, ok := compactSiteFromJSON(node, feed); ok {
			out = append(out, st)
		}
	}
	return out
}

func compactSiteFromJSON(node map[string]any, feed string) (afirSite, bool) {
	lat, lon, ok := findCoordsJSON(node["locationReference"], 0)
	if !ok {
		lat, lon, ok = findCoordsJSON(node["entrance"], 0)
	}
	if !ok {
		return afirSite{}, false
	}
	operator := multiText(findKeyJSON(node["operator"], "name", 0))
	if operator == "" {
		operator = multiText(findKeyJSON(node["energyDistributor"], "name", 0))
	}
	name := multiText(node["name"])
	if name == "" {
		name = multiText(node["brand"])
	}

	type rawPt struct {
		kw     float64
		plugs  map[string]bool
		tariff *afirTariff
	}
	var pts []rawPt
	stations, _ := node["energyInfrastructureStation"].([]any)
	for _, stRaw := range stations {
		stMap, ok := stRaw.(map[string]any)
		if !ok {
			continue
		}
		if operator == "" {
			operator = multiText(findKeyJSON(stMap["energyDistributor"], "name", 0))
		}
		refills, _ := stMap["refillPoint"].([]any)
		for _, rfRaw := range refills {
			rfMap, ok := rfRaw.(map[string]any)
			if !ok {
				continue
			}
			ptMap, ok := rfMap["aegiElectricChargingPoint"].(map[string]any)
			if !ok {
				ptMap = rfMap
			}
			maxW := 0.0
			plugs := map[string]bool{}
			conns, _ := ptMap["connector"].([]any)
			for _, cRaw := range conns {
				cMap, ok := cRaw.(map[string]any)
				if !ok {
					continue
				}
				if w := numVal(cMap["maxPowerAtSocket"]); w > maxW {
					maxW = w
				}
				if p := plugName(enumVal(cMap["connectorType"])); p != "" {
					plugs[p] = true
				}
			}
			var tf *afirTariff
			var energies []any
			if ee, ok := ptMap["electricEnergy"].([]any); ok {
				energies = append(energies, ee...)
			}
			if ep, ok := ptMap["energyProduct"].([]any); ok {
				for _, prod := range ep {
					if pm, ok := prod.(map[string]any); ok {
						energies = append(energies, pm["aegiElectricEnergy"])
					}
				}
			}
			for _, eRaw := range energies {
				eMap, ok := eRaw.(map[string]any)
				if !ok {
					continue
				}
				rates, _ := eMap["energyRate"].([]any)
				for _, rRaw := range rates {
					rMap, ok := rRaw.(map[string]any)
					if !ok {
						continue
					}
					pol := enumVal(rMap["ratePolicy"])
					if pol != "" && pol != "adHoc" {
						continue
					}
					curr := "DKK"
					if ca, ok := rMap["applicableCurrency"].([]any); ok && len(ca) > 0 {
						if s, ok := ca[0].(string); ok && s != "" {
							curr = s
						}
					} else if cs, ok := rMap["applicableCurrency"].(string); ok && cs != "" {
						curr = cs
					}
					tf = parseTariffFromPrices(rMap["energyPrice"], curr)
					if tf != nil {
						break
					}
				}
				if tf != nil {
					break
				}
			}
			kw := math.Round((maxW/1000.0)*10) / 10
			pts = append(pts, rawPt{kw: kw, plugs: plugs, tariff: tf})
		}
	}
	if len(pts) == 0 {
		return afirSite{}, false
	}
	if name == "" {
		addr := findKeyJSON(node["locationReference"], "address", 0)
		street := multiText(findKeyJSON(findKeyJSON(addr, "addressLine", 0), "text", 0))
		var city string
		if am, ok := addr.(map[string]any); ok {
			city = multiText(am["city"])
		}
		parts := []string{}
		if street != "" {
			parts = append(parts, street)
		}
		if city != "" {
			parts = append(parts, city)
		}
		name = strings.Join(parts, ", ")
		if name == "" {
			name = operator
		}
	}
	siteID, _ := node["idG"].(string)
	if siteID == "" {
		siteID, _ = node["id"].(string)
	}
	if siteID == "" {
		siteID = fmt.Sprintf("%.5f,%.5f", lat, lon)
	}

	groupMap := map[string]*afirGroup{}
	for _, p := range pts {
		priceKey := ""
		if p.tariff != nil && p.tariff.Fallback != nil {
			priceKey = fmt.Sprintf("%.3f", *p.tariff.Fallback)
		} else if p.tariff != nil && len(p.tariff.Periods) > 0 {
			priceKey = fmt.Sprintf("%.3f", p.tariff.Periods[0].Price)
		}
		gk := fmt.Sprintf("%.1f|%s", p.kw, priceKey)
		grp, exists := groupMap[gk]
		if !exists {
			grp = &afirGroup{Kw: p.kw, Tariff: p.tariff}
			groupMap[gk] = grp
		}
		grp.Count++
		for pl := range p.plugs {
			if !containsStr(grp.Plugs, pl) {
				grp.Plugs = append(grp.Plugs, pl)
			}
		}
	}
	groups := make([]afirGroup, 0, len(groupMap))
	for _, g := range groupMap {
		sort.Strings(g.Plugs)
		groups = append(groups, *g)
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].Kw > groups[j].Kw })

	return afirSite{
		ID:       feed + ":" + siteID,
		Name:     name,
		Operator: operator,
		Lat:      math.Round(lat*1e6) / 1e6,
		Lon:      math.Round(lon*1e6) / 1e6,
		Feed:     feed,
		Groups:   groups,
	}, true
}

func parseTariffFromPrices(raw any, currency string) *afirTariff {
	list, ok := raw.([]any)
	if !ok {
		return nil
	}
	var periods []afirPeriod
	var fallback *float64
	var startFee *float64
	for _, item := range list {
		pm, ok := item.(map[string]any)
		if !ok {
			continue
		}
		val := numVal(pm["value"])
		if val <= 0 {
			continue
		}
		if inc, ok := pm["taxIncluded"].(bool); ok && !inc {
			rate := numVal(pm["taxRate"])
			if rate > 0 {
				if rate <= 1 {
					val *= (1 + rate)
				} else {
					val *= (1 + rate/100.0)
				}
			}
		}
		if strings.EqualFold(currency, "EUR") {
			val *= eurToDkk
		} else if currency != "" && !strings.EqualFold(currency, "DKK") {
			continue
		}
		val = math.Round(val*10000) / 10000
		kind := enumVal(pm["priceType"])
		switch kind {
		case "pricePerKWh":
			period, ok := pm["overallPeriod"].(map[string]any)
			if !ok {
				if fallback == nil {
					v := val
					fallback = &v
				}
				continue
			}
			first := prefixDate(asString(period["overallStartTime"]))
			last := prefixDate(asString(period["overallEndTime"]))
			if last == "" {
				last = "9999-12-31"
			}
			if len(first) != 10 {
				if fallback == nil {
					v := val
					fallback = &v
				}
				continue
			}
			added := false
			if vps, ok := period["validPeriod"].([]any); ok {
				for _, vp := range vps {
					vpm, ok := vp.(map[string]any)
					if !ok {
						continue
					}
					rtps, _ := vpm["recurringTimePeriodOfDay"].([]any)
					for _, rtp := range rtps {
						rtm, ok := rtp.(map[string]any)
						if !ok {
							continue
						}
						sMin, ok1 := parseMinOfDay(asString(rtm["startTimeOfPeriod"]))
						eMin, ok2 := parseMinOfDay(asString(rtm["endTimeOfPeriod"]))
						if ok1 && ok2 && eMin > sMin {
							periods = append(periods, afirPeriod{First: first, Last: last, StartMin: sMin, EndMin: eMin, Price: val})
							added = true
						}
					}
				}
			}
			if !added {
				periods = append(periods, afirPeriod{First: first, Last: last, StartMin: 0, EndMin: 1440, Price: val})
			}
		case "flatRate", "basePrice":
			v := val
			startFee = &v
		}
	}
	if len(periods) == 0 && fallback == nil && startFee == nil {
		return nil
	}
	return &afirTariff{
		Periods:  mergeAfirPeriods(periods),
		Fallback: fallback,
		StartFee: startFee,
	}
}

func mergeAfirPeriods(in []afirPeriod) []afirPeriod {
	if len(in) <= 1 {
		return in
	}
	sort.Slice(in, func(i, j int) bool {
		if in[i].First != in[j].First {
			return in[i].First < in[j].First
		}
		if in[i].Last != in[j].Last {
			return in[i].Last < in[j].Last
		}
		return in[i].StartMin < in[j].StartMin
	})
	out := []afirPeriod{in[0]}
	for _, cur := range in[1:] {
		last := &out[len(out)-1]
		if last.First == cur.First && last.Last == cur.Last && math.Abs(last.Price-cur.Price) < 0.0001 && last.EndMin >= cur.StartMin {
			if cur.EndMin > last.EndMin {
				last.EndMin = cur.EndMin
			}
		} else {
			out = append(out, cur)
		}
	}
	return out
}

// parseDatexXMLSites læser åbne DATEX II XML-feeds (OK, EV-EL, TotalEnergies).
type xmlNode struct {
	XMLName  xml.Name
	Attrs    []xml.Attr `xml:",any,attr"`
	Content  string     `xml:",chardata"`
	Children []xmlNode  `xml:",any"`
}

func parseDatexXMLSites(raw []byte, feed string) []afirSite {
	dec := xml.NewDecoder(bytes.NewReader(raw))
	var out []afirSite
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "energyInfrastructureSite" {
			continue
		}
		var n xmlNode
		if err := dec.DecodeElement(&n, &se); err != nil {
			continue
		}
		if st, ok := compactSiteFromXML(&n, feed); ok {
			out = append(out, st)
		}
	}
	return out
}

func compactSiteFromXML(n *xmlNode, feed string) (afirSite, bool) {
	lat := numStr(xmlDescText(n, "latitude"))
	lon := numStr(xmlDescText(n, "longitude"))
	if lat == 0 && lon == 0 {
		return afirSite{}, false
	}
	name := xmlChildText(n, "name")
	var operator string
	if op := xmlChild(n, "operator"); op != nil {
		operator = xmlChildText(op, "name")
	}
	if name == "" {
		name = operator
	}
	siteID := ""
	for _, a := range n.Attrs {
		if a.Name.Local == "id" {
			siteID = a.Value
			break
		}
	}
	if siteID == "" {
		siteID = fmt.Sprintf("%.5f,%.5f", lat, lon)
	}

	groupMap := map[string]*afirGroup{}
	for _, st := range xmlChildren(n, "energyInfrastructureStation") {
		stPrice := xmlTariffFallback(&st)
		for _, rf := range xmlChildren(&st, "refillPoint") {
			maxW := 0.0
			plugs := []string{}
			for _, c := range xmlChildren(&rf, "connector") {
				if w := numStr(xmlChildText(&c, "maxPowerAtSocket")); w > maxW {
					maxW = w
				}
				if p := plugName(xmlChildText(&c, "connectorType")); p != "" && !containsStr(plugs, p) {
					plugs = append(plugs, p)
				}
			}
			kw := math.Round((maxW/1000.0)*10) / 10
			pr := xmlTariffFallback(&rf)
			if pr == nil {
				pr = stPrice
			}
			gk := fmt.Sprintf("%.1f", kw)
			grp, ok := groupMap[gk]
			if !ok {
				var tf *afirTariff
				if pr != nil {
					v := *pr
					tf = &afirTariff{Fallback: &v}
				}
				grp = &afirGroup{Kw: kw, Tariff: tf}
				groupMap[gk] = grp
			}
			grp.Count++
			for _, pl := range plugs {
				if !containsStr(grp.Plugs, pl) {
					grp.Plugs = append(grp.Plugs, pl)
				}
			}
		}
	}
	if len(groupMap) == 0 {
		return afirSite{}, false
	}
	groups := make([]afirGroup, 0, len(groupMap))
	for _, g := range groupMap {
		sort.Strings(g.Plugs)
		groups = append(groups, *g)
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].Kw > groups[j].Kw })
	return afirSite{
		ID:       feed + ":" + siteID,
		Name:     name,
		Operator: operator,
		Lat:      math.Round(lat*1e6) / 1e6,
		Lon:      math.Round(lon*1e6) / 1e6,
		Feed:     feed,
		Groups:   groups,
	}, true
}

func xmlTariffFallback(n *xmlNode) *float64 {
	var walk func(cur *xmlNode) *float64
	walk = func(cur *xmlNode) *float64 {
		if cur.XMLName.Local == "rateLine" && xmlChildText(cur, "rateLineType") == "perUnit" {
			if v := numStr(xmlChildText(cur, "value")); v > 0 {
				return &v
			}
		}
		if cur.XMLName.Local == "energyPrice" && xmlChildText(cur, "priceType") == "pricePerKWh" {
			if v := numStr(xmlChildText(cur, "value")); v > 0 {
				if strings.EqualFold(xmlChildText(cur, "taxIncluded"), "false") {
					if r := numStr(xmlChildText(cur, "taxRate")); r > 0 {
						if r <= 1 {
							v *= (1 + r)
						} else {
							v *= (1 + r/100.0)
						}
					}
				}
				return &v
			}
		}
		for i := range cur.Children {
			if got := walk(&cur.Children[i]); got != nil {
				return got
			}
		}
		return nil
	}
	return walk(n)
}

// StationsAround returnerer offentlige ladestandere (AFIR + Tesla Superchargers + evt. OSM fallback)
// omkring (lat, lon). Hvis brugeren søger på et bynavn i q, geocodes byen automatisk og kortet centreres.
func (m *AfirMapService) StationsAround(ctx context.Context, lat, lon, radiusKm float64, fastOnly bool, search string, limit int, flt stationFilter) map[string]any {
	m.ensureLoaded()
	m.TriggerRefresh(false)

	if limit < 10 {
		limit = 10
	} else if limit > 400 {
		limit = 400
	}
	if radiusKm < 1 {
		radiusKm = 25
	} else if radiusKm > 200 {
		radiusKm = 200
	}

	q := strings.TrimSpace(search)
	qLower := strings.ToLower(q)
	centerLat, centerLon := lat, lon
	resolvedPlace := ""

	// Hvis der er skrevet en søgning (fx et bynavn som "Aarhus" eller "Randers"), tjek først om vi har lokale træffere;
	// hvis ikke, prøv hurtig Nominatim by-opslag så kortet flytter sig til byen og viser alle ladere dér!
	effectiveSearch := qLower
	when := copenhagenNow()
	collect := func() []map[string]any {
		return flt.apply(m.collectStations(centerLat, centerLon, radiusKm, fastOnly, effectiveSearch, when))
	}
	found := collect()
	if qLower != "" {
		if len(found) == 0 {
			if gp := m.geocodePlace(ctx, q); gp.ok {
				centerLat = gp.lat
				centerLon = gp.lon
				resolvedPlace = gp.name
				effectiveSearch = "" // Vis alle ladestandere omkring den søgte by
			} else {
				// Søg i hele landet på operatør-/stationsnavn (fx "Ionity" eller "Supercharger")
				radiusKm = 350
			}
			found = collect()
		}
	}

	// Hvis området (fx i udlandet eller før første AFIR-download) har 0 stationer, supplér fra OpenStreetMap Overpass
	if len(found) == 0 && effectiveSearch == "" && flt.Kind != "supercharger" {
		found = flt.apply(m.fetchOverpassFallback(ctx, centerLat, centerLon, math.Min(radiusKm, 20), fastOnly))
	}

	totalInRadius := len(found)
	if len(found) > limit {
		found = found[:limit]
	}

	resp := map[string]any{
		"stations":        found,
		"total_in_radius": totalInRadius,
		"center_lat":      centerLat,
		"center_lon":      centerLon,
		"currency":        "DKK",
		"afir":            m.Status(),
	}
	if resolvedPlace != "" {
		resp["resolved_place"] = resolvedPlace
	}
	return resp
}

type scoredStation struct {
	meters float64
	data   map[string]any
}

// stationFilter afgrænser hvilke ladestandere kortet viser.
type stationFilter struct {
	Kind  string  // "" = alle, "supercharger" = kun Tesla, "other" = alt andet end Tesla
	MinKw float64 // 0 = ingen nedre grænse
}

func isTeslaStation(st map[string]any) bool {
	return asString(st["kind"]) == "supercharger" ||
		strings.HasPrefix(strings.ToLower(strings.TrimSpace(asString(st["operator"]))), "tesla")
}

func (f stationFilter) apply(in []map[string]any) []map[string]any {
	if f.Kind == "" && f.MinKw <= 0 {
		return in
	}
	out := make([]map[string]any, 0, len(in))
	for _, st := range in {
		if f.Kind != "" && isTeslaStation(st) != (f.Kind == "supercharger") {
			continue
		}
		if f.MinKw > 0 && anyToFloat(st["max_kw"]) < f.MinKw {
			continue
		}
		out = append(out, st)
	}
	return out
}

func (m *AfirMapService) collectStations(lat, lon, radiusKm float64, fastOnly bool, qLower string, when time.Time) []map[string]any {
	maxM := radiusKm * 1000.0
	dLat := maxM / 111000.0
	dLon := maxM / (111000.0 * math.Max(0.2, math.Cos(lat*math.Pi/180.0)))

	m.mu.RLock()
	var items []scoredStation

	// 1. Tesla Superchargers
	for _, sc := range m.superchargers {
		if math.Abs(sc.Lat-lat) > dLat || math.Abs(sc.Lon-lon) > dLon {
			continue
		}
		distM := haversineM(lat, lon, sc.Lat, sc.Lon)
		if distM > maxM {
			continue
		}
		fullName := "Tesla Supercharger " + sc.Name
		if qLower != "" && !strings.Contains(strings.ToLower(fullName), qLower) {
			continue
		}
		distKm := math.Round((distM/1000.0)*100) / 100
		items = append(items, scoredStation{
			meters: distM,
			data: map[string]any{
				"id":               fmt.Sprintf("sc:%.4f,%.4f", sc.Lat, sc.Lon),
				"kind":             "supercharger",
				"name":             fullName,
				"operator":         "Tesla",
				"address":          fmt.Sprintf("Supercharger · Op til %.0f kW · CCS", sc.Kw),
				"lat":              sc.Lat,
				"lon":              sc.Lon,
				"latitude":         sc.Lat,
				"longitude":        sc.Lon,
				"max_kw":           sc.Kw,
				"fast":             true,
				"points":           8,
				"connectors":       8,
				"plugs":            []string{"CCS", "Tesla"},
				"connector_groups": []map[string]any{{"type": "CCS / Tesla", "kw": sc.Kw, "count": 8}},
				"price":            nil,
				"price_source":     "operator",
				"feed":             "Tesla Supercharger",
				"distance_m":       int(math.Round(distM)),
				"distance_km":      distKm,
			},
		})
	}

	// 2. Danske AFIR-ladestandere med live operatørpriser
	for _, f := range m.feeds {
		if f == nil {
			continue
		}
		for _, site := range f.Sites {
			if math.Abs(site.Lat-lat) > dLat || math.Abs(site.Lon-lon) > dLon {
				continue
			}
			distM := haversineM(lat, lon, site.Lat, site.Lon)
			if distM > maxM {
				continue
			}
			maxKw := maxGroupKw(site.Groups)
			isFast := maxKw > acMaxKw
			if fastOnly && !isFast {
				continue
			}
			dispName := site.Name
			if dispName == "" {
				dispName = site.Operator
			}
			if qLower != "" && !strings.Contains(strings.ToLower(dispName), qLower) && !strings.Contains(strings.ToLower(site.Operator), qLower) {
				continue
			}
			items = append(items, scoredStation{
				meters: distM,
				data:   buildAfirStationPayload(site, dispName, maxKw, isFast, distM, when),
			})
		}
	}
	m.mu.RUnlock()

	sort.Slice(items, func(i, j int) bool { return items[i].meters < items[j].meters })
	out := make([]map[string]any, len(items))
	for i := range items {
		out[i] = items[i].data
	}
	return out
}

func buildAfirStationPayload(site afirSite, dispName string, maxKw float64, isFast bool, distM float64, when time.Time) map[string]any {
	totalPoints := 0
	plugSet := map[string]bool{}
	type plugKey struct {
		plug string
		kw   float64
	}
	plugCounts := map[plugKey]int{}

	var acPrice, dcPrice, startFee *float64
	var minSpan, maxSpan *float64

	for _, g := range site.Groups {
		c := g.Count
		if c <= 0 {
			c = 1
		}
		totalPoints += c
		pList := g.Plugs
		if len(pList) == 0 {
			pList = []string{"Type 2"}
		}
		for _, pl := range pList {
			plugSet[pl] = true
			plugCounts[plugKey{plug: pl, kw: g.Kw}] += c
		}

		if g.Tariff != nil {
			if p := tariffPriceAt(g.Tariff, when); p != nil {
				if g.Kw > acMaxKw {
					if dcPrice == nil || *p < *dcPrice {
						v := *p
						dcPrice = &v
					}
				} else {
					if acPrice == nil || *p < *acPrice {
						v := *p
						acPrice = &v
					}
				}
			}
			if g.Tariff.StartFee != nil {
				if startFee == nil || *g.Tariff.StartFee < *startFee {
					v := *g.Tariff.StartFee
					startFee = &v
				}
			}
			if lo, hi, ok := tariffDayRange(g.Tariff, when); ok {
				if minSpan == nil || lo < *minSpan {
					v := lo
					minSpan = &v
				}
				if maxSpan == nil || hi > *maxSpan {
					v := hi
					maxSpan = &v
				}
			}
		}
	}

	var bestPrice *float64
	if isFast && dcPrice != nil {
		bestPrice = dcPrice
	} else if acPrice != nil {
		bestPrice = acPrice
	} else {
		bestPrice = dcPrice
	}

	plugs := make([]string, 0, len(plugSet))
	for pl := range plugSet {
		plugs = append(plugs, pl)
	}
	sort.Strings(plugs)

	connGroups := make([]map[string]any, 0, len(plugCounts))
	for pk, cnt := range plugCounts {
		connGroups = append(connGroups, map[string]any{
			"type":  pk.plug,
			"kw":    pk.kw,
			"count": cnt,
		})
	}
	sort.Slice(connGroups, func(i, j int) bool {
		return anyToFloat(connGroups[i]["kw"]) > anyToFloat(connGroups[j]["kw"])
	})

	summaryParts := []string{}
	if bestPrice != nil {
		summaryParts = append(summaryParts, strings.ReplaceAll(fmt.Sprintf("%.2f kr/kWh", *bestPrice), ".", ","))
	}
	if len(plugs) > 0 {
		summaryParts = append(summaryParts, strings.Join(plugs, " · "))
	}
	distKm := math.Round((distM/1000.0)*100) / 100
	summaryParts = append(summaryParts, strings.ReplaceAll(fmt.Sprintf("%.1f km", distKm), ".", ","))

	var dayRange any
	if minSpan != nil && maxSpan != nil && math.Abs(*maxSpan-*minSpan) >= 0.01 {
		dayRange = []float64{round2(*minSpan), round2(*maxSpan)}
	}

	feedLabel := feedDisplayNames[site.Feed]
	if feedLabel == "" {
		feedLabel = site.Feed
	}

	res := map[string]any{
		"id":               "afir:" + site.ID,
		"kind":             "afir",
		"name":             dispName,
		"operator":         site.Operator,
		"address":          strings.Join(summaryParts, " · "),
		"lat":              site.Lat,
		"lon":              site.Lon,
		"latitude":         site.Lat,
		"longitude":        site.Lon,
		"max_kw":           maxKw,
		"fast":             isFast,
		"points":           totalPoints,
		"connectors":       totalPoints,
		"plugs":            plugs,
		"connector_groups": connGroups,
		"price_source":     "default",
		"feed":             feedLabel,
		"start_fee":        startFee,
		"day_range":        dayRange,
		"distance_m":       int(math.Round(distM)),
		"distance_km":      distKm,
	}
	if bestPrice != nil {
		res["price"] = round2(*bestPrice)
		res["price_source"] = "station"
	} else {
		res["price"] = nil
	}
	if acPrice != nil {
		res["price_normal"] = round2(*acPrice)
	}
	if dcPrice != nil {
		res["price_fast"] = round2(*dcPrice)
	}
	return res
}

func tariffPriceAt(tf *afirTariff, when time.Time) *float64 {
	if tf == nil {
		return nil
	}
	day := when.Format("2006-01-02")
	minute := when.Hour()*60 + when.Minute()
	var bestFirst string
	var bestVal *float64
	var staleFirst string
	var staleVal *float64

	for _, p := range tf.Periods {
		if minute < p.StartMin || minute >= p.EndMin {
			continue
		}
		if p.First <= day && day <= p.Last {
			if bestVal == nil || p.First > bestFirst {
				v := p.Price
				bestFirst = p.First
				bestVal = &v
			}
		} else if p.First <= day {
			if staleVal == nil || p.First > staleFirst {
				v := p.Price
				staleFirst = p.First
				staleVal = &v
			}
		}
	}
	if bestVal != nil {
		return bestVal
	}
	if tf.Fallback != nil {
		return tf.Fallback
	}
	return staleVal
}

func tariffDayRange(tf *afirTariff, when time.Time) (float64, float64, bool) {
	if tf == nil {
		return 0, 0, false
	}
	day := when.Format("2006-01-02")
	var lo, hi float64
	has := false
	add := func(v float64) {
		if !has {
			lo, hi, has = v, v, true
			return
		}
		if v < lo {
			lo = v
		}
		if v > hi {
			hi = v
		}
	}
	for _, p := range tf.Periods {
		if p.First <= day && day <= p.Last {
			add(p.Price)
		}
	}
	if tf.Fallback != nil {
		add(*tf.Fallback)
	}
	return lo, hi, has
}

func (m *AfirMapService) geocodePlace(ctx context.Context, query string) geoPoint {
	key := strings.ToLower(strings.TrimSpace(query))
	m.osmMu.Lock()
	if cached, ok := m.geoCache[key]; ok {
		m.osmMu.Unlock()
		return cached
	}
	m.osmMu.Unlock()

	cctx, cancel := context.WithTimeout(ctx, 3500*time.Millisecond)
	defer cancel()
	u := "https://nominatim.openstreetmap.org/search?format=json&limit=1&countrycodes=dk,de,se,no&q=" + url.QueryEscape(query)
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, u, nil)
	if err != nil {
		return geoPoint{}
	}
	req.Header.Set("User-Agent", afirUA)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return geoPoint{}
	}
	defer resp.Body.Close()
	var rows []struct {
		Lat         string `json:"lat"`
		Lon         string `json:"lon"`
		DisplayName string `json:"display_name"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rows); err != nil || len(rows) == 0 {
		m.osmMu.Lock()
		m.geoCache[key] = geoPoint{ok: false}
		m.osmMu.Unlock()
		return geoPoint{}
	}
	lat, err1 := strconv.ParseFloat(rows[0].Lat, 64)
	lon, err2 := strconv.ParseFloat(rows[0].Lon, 64)
	if err1 != nil || err2 != nil {
		return geoPoint{}
	}
	gp := geoPoint{lat: lat, lon: lon, name: strings.Split(rows[0].DisplayName, ",")[0], ok: true}
	m.osmMu.Lock()
	m.geoCache[key] = gp
	m.osmMu.Unlock()
	return gp
}

func (m *AfirMapService) fetchOverpassFallback(ctx context.Context, lat, lon, radiusKm float64, fastOnly bool) []map[string]any {
	tileKey := fmt.Sprintf("%.1f,%.1f,%.0f", lat, lon, radiusKm)
	m.osmMu.Lock()
	if c, ok := m.osmCache[tileKey]; ok && time.Since(c.at) < 2*time.Hour {
		m.osmMu.Unlock()
		return filterFastStations(c.stations, fastOnly)
	}
	m.osmMu.Unlock()

	cctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	radM := int(radiusKm * 1000)
	ql := fmt.Sprintf(`[out:json][timeout:5];nwr["amenity"="charging_station"](around:%d,%.4f,%.4f);out center 120;`, radM, lat, lon)
	req, err := http.NewRequestWithContext(cctx, http.MethodPost, "https://overpass-api.de/api/interpreter", strings.NewReader("data="+url.QueryEscape(ql)))
	if err != nil {
		return nil
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", afirUA)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	var parsed struct {
		Elements []struct {
			ID     int64             `json:"id"`
			Lat    *float64          `json:"lat"`
			Lon    *float64          `json:"lon"`
			Center *struct {
				Lat float64 `json:"lat"`
				Lon float64 `json:"lon"`
			} `json:"center"`
			Tags map[string]string `json:"tags"`
		} `json:"elements"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil
	}
	var stations []map[string]any
	for _, el := range parsed.Elements {
		var slat, slon float64
		if el.Lat != nil && el.Lon != nil {
			slat, slon = *el.Lat, *el.Lon
		} else if el.Center != nil {
			slat, slon = el.Center.Lat, el.Center.Lon
		} else {
			continue
		}
		op := el.Tags["operator"]
		if op == "" {
			op = el.Tags["brand"]
		}
		name := el.Tags["name"]
		if name == "" {
			name = op
		}
		if name == "" {
			name = "Ladestander"
		}
		kw := parseOSMKw(el.Tags)
		cnt, _ := strconv.Atoi(el.Tags["capacity"])
		if cnt <= 0 {
			cnt = 2
		}
		distM := haversineM(lat, lon, slat, slon)
		distKm := math.Round((distM/1000.0)*100) / 100
		isFast := kw > acMaxKw
		stations = append(stations, map[string]any{
			"id":          fmt.Sprintf("osm:%d", el.ID),
			"kind":        "osm",
			"name":        name,
			"operator":    op,
			"address":     fmt.Sprintf("%.1f km", distKm),
			"lat":         slat,
			"lon":         slon,
			"latitude":    slat,
			"longitude":   slon,
			"max_kw":      kw,
			"fast":        isFast,
			"points":      cnt,
			"connectors":  cnt,
			"plugs":       []string{"CCS", "Type 2"},
			"feed":        "OpenStreetMap",
			"distance_m":  int(math.Round(distM)),
			"distance_km": distKm,
		})
	}
	sort.Slice(stations, func(i, j int) bool {
		return anyToFloat(stations[i]["distance_km"]) < anyToFloat(stations[j]["distance_km"])
	})
	m.osmMu.Lock()
	m.osmCache[tileKey] = osmTileCache{at: time.Now(), stations: stations}
	m.osmMu.Unlock()
	return filterFastStations(stations, fastOnly)
}

func filterFastStations(in []map[string]any, fastOnly bool) []map[string]any {
	if !fastOnly {
		return in
	}
	out := make([]map[string]any, 0, len(in))
	for _, st := range in {
		if f, _ := st["fast"].(bool); f {
			out = append(out, st)
		}
	}
	return out
}

func parseOSMKw(tags map[string]string) float64 {
	for _, k := range []string{"socket:type2_combo:output", "socket:ccs:output", "charging_station:output", "socket:type2:output"} {
		if raw := tags[k]; raw != "" {
			clean := strings.TrimSpace(strings.TrimSuffix(strings.ToLower(raw), "kw"))
			if v, err := strconv.ParseFloat(strings.TrimSpace(clean), 64); err == nil && v > 0 {
				return v
			}
		}
	}
	return 22.0
}

// HTTP-handlere til /api/map/chargers, /api/v2/map/chargers, /api/map/chargers/refresh og /api/map/trips

func (s *Server) handleMapChargers(w http.ResponseWriter, r *http.Request, _ *domain.User) {
	q := r.URL.Query()
	lat := parseFloatQuery(q.Get("lat"), 56.15)
	lon := parseFloatQuery(q.Get("lon"), 10.20)
	// Hvis klienten sender 0,0, fald tilbage på første bils kendte GPS-position
	if math.Abs(lat) < 0.05 && math.Abs(lon) < 0.05 {
		st := s.eng.State()
		for _, vv := range st.Vehicles {
			if vv.Telemetry != nil && vv.Telemetry.Latitude != nil && vv.Telemetry.Longitude != nil {
				if math.Abs(*vv.Telemetry.Latitude) > 0.1 || math.Abs(*vv.Telemetry.Longitude) > 0.1 {
					lat = *vv.Telemetry.Latitude
					lon = *vv.Telemetry.Longitude
					break
				}
			}
		}
		if math.Abs(lat) < 0.05 && math.Abs(lon) < 0.05 {
			lat, lon = 56.15, 10.20
		}
	}
	radiusKm := parseFloatQuery(q.Get("radius_km"), 25.0)
	fastOnly := strings.EqualFold(q.Get("fast_only"), "true") || q.Get("fast_only") == "1"
	search := q.Get("q")
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 {
		limit = 180
	}
	flt := stationFilter{MinKw: parseFloatQuery(q.Get("min_kw"), 0)}
	switch kind := strings.ToLower(q.Get("kind")); kind {
	case "supercharger", "other":
		flt.Kind = kind
	}
	res := s.afirMap.StationsAround(r.Context(), lat, lon, radiusKm, fastOnly, search, limit, flt)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleMapChargersRefresh(w http.ResponseWriter, _ *http.Request, _ *domain.User) {
	s.afirMap.TriggerRefresh(true)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"afir": s.afirMap.Status(),
	})
}

func (s *Server) handleMapTrips(w http.ResponseWriter, r *http.Request, _ *domain.User) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	trips, _ := s.db.ListTrips(limit)
	_ = s.db.AttachTripRoutes(trips)
	st := s.eng.State()
	vehicles := make([]map[string]any, 0, len(st.Vehicles))
	for _, vv := range st.Vehicles {
		v := vv.Vehicle
		var lat, lon, inside, outside any
		var shift any
		if vv.Telemetry != nil {
			lat = vv.Telemetry.Latitude
			lon = vv.Telemetry.Longitude
			inside = vv.Telemetry.InsideTempC
			outside = vv.Telemetry.OutsideTempC
			shift = vv.Telemetry.ShiftState
		}
		vehicles = append(vehicles, map[string]any{
			"id":                v.ID,
			"name":              v.Name,
			"soc":               v.Soc,
			"range_km":          v.RangeKm,
			"charging":          v.Charging,
			"plugged":           v.Plugged,
			"shift_state":       shift,
			"latitude":          lat,
			"longitude":         lon,
			"inside_temp_c":     inside,
			"outside_temp_c":    outside,
			"last_api_sync":     v.LastAPISync,
			"active_trip_route": routeOrEmpty(vv.ActiveTripRoute),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"vehicles": vehicles,
		"trips":    trips,
		"afir":     s.afirMap.Status(),
	})
}

// Små hjælpere til AFIR-parsing og matematik

func haversineM(lat1, lon1, lat2, lon2 float64) float64 {
	const r = 6371000.0
	p1 := lat1 * math.Pi / 180.0
	p2 := lat2 * math.Pi / 180.0
	dp := (lat2 - lat1) * math.Pi / 180.0
	dl := (lon2 - lon1) * math.Pi / 180.0
	a := math.Sin(dp/2)*math.Sin(dp/2) + math.Cos(p1)*math.Cos(p2)*math.Sin(dl/2)*math.Sin(dl/2)
	return 2 * r * math.Asin(math.Min(1.0, math.Sqrt(a)))
}

func maxGroupKw(groups []afirGroup) float64 {
	m := 0.0
	for _, g := range groups {
		if g.Kw > m {
			m = g.Kw
		}
	}
	return m
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func parseFloatQuery(raw string, def float64) float64 {
	if raw == "" {
		return def
	}
	v, err := strconv.ParseFloat(strings.ReplaceAll(raw, ",", "."), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return def
	}
	return v
}

func anyToFloat(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case float32:
		return float64(x)
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case json.Number:
		f, _ := x.Float64()
		return f
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f
	default:
		return 0
	}
}

func anyToInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case float64:
		return int(math.Round(x))
	case json.Number:
		i, _ := x.Int64()
		return int(i)
	case string:
		i, _ := strconv.Atoi(strings.TrimSpace(x))
		return i
	default:
		return 0
	}
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}

func enumVal(v any) string {
	if m, ok := v.(map[string]any); ok {
		v = m["value"]
	}
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

func numVal(v any) float64 {
	if m, ok := v.(map[string]any); ok {
		v = m["value"]
	}
	if _, isBool := v.(bool); isBool {
		return 0
	}
	return anyToFloat(v)
}

func numStr(s string) float64 {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

func multiText(v any) string {
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	m, ok := v.(map[string]any)
	if !ok {
		return ""
	}
	if vals, ok := m["values"].([]any); ok {
		fallback := ""
		for _, item := range vals {
			im, ok := item.(map[string]any)
			if !ok {
				continue
			}
			txt := strings.TrimSpace(asString(im["value"]))
			if txt == "" {
				continue
			}
			if strings.EqualFold(asString(im["lang"]), "da") {
				return txt
			}
			if fallback == "" {
				fallback = txt
			}
		}
		if fallback != "" {
			return fallback
		}
	}
	return strings.TrimSpace(asString(m["value"]))
}

func findKeyJSON(node any, key string, depth int) any {
	if depth > 12 || node == nil {
		return nil
	}
	switch x := node.(type) {
	case map[string]any:
		if val, ok := x[key]; ok {
			return val
		}
		for _, val := range x {
			if got := findKeyJSON(val, key, depth+1); got != nil {
				return got
			}
		}
	case []any:
		for _, item := range x {
			if got := findKeyJSON(item, key, depth+1); got != nil {
				return got
			}
		}
	}
	return nil
}

func findCoordsJSON(node any, depth int) (float64, float64, bool) {
	if depth > 12 || node == nil {
		return 0, 0, false
	}
	switch x := node.(type) {
	case map[string]any:
		_, hasLat := x["latitude"]
		_, hasLon := x["longitude"]
		if hasLat && hasLon {
			lat := numVal(x["latitude"])
			lon := numVal(x["longitude"])
			if (lat != 0 || lon != 0) && lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180 {
				return lat, lon, true
			}
		}
		for _, val := range x {
			if la, lo, ok := findCoordsJSON(val, depth+1); ok {
				return la, lo, true
			}
		}
	case []any:
		for _, item := range x {
			if la, lo, ok := findCoordsJSON(item, depth+1); ok {
				return la, lo, true
			}
		}
	}
	return 0, 0, false
}

func plugName(raw string) string {
	k := strings.ToLower(strings.TrimSpace(raw))
	if k == "" {
		return ""
	}
	if mapped, ok := plugDisplayNames[k]; ok {
		return mapped
	}
	return raw
}

func prefixDate(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 10 {
		return s[:10]
	}
	return ""
}

func parseMinOfDay(s string) (int, bool) {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) < 2 {
		return 0, false
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return 0, false
	}
	tot := h*60 + m
	if tot > 1440 {
		tot = 1440
	}
	return tot, true
}

func containsStr(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

func xmlChild(n *xmlNode, local string) *xmlNode {
	for i := range n.Children {
		if n.Children[i].XMLName.Local == local {
			return &n.Children[i]
		}
	}
	return nil
}

func xmlChildren(n *xmlNode, local string) []xmlNode {
	var out []xmlNode
	for _, c := range n.Children {
		if c.XMLName.Local == local {
			out = append(out, c)
		}
	}
	return out
}

func xmlDesc(n *xmlNode, local string) *xmlNode {
	if n.XMLName.Local == local {
		return n
	}
	for i := range n.Children {
		if got := xmlDesc(&n.Children[i], local); got != nil {
			return got
		}
	}
	return nil
}

func xmlChildText(n *xmlNode, local string) string {
	c := xmlChild(n, local)
	if c == nil {
		return ""
	}
	if v := xmlDesc(c, "value"); v != nil && strings.TrimSpace(v.Content) != "" {
		return strings.TrimSpace(v.Content)
	}
	return strings.TrimSpace(c.Content)
}

func xmlDescText(n *xmlNode, local string) string {
	d := xmlDesc(n, local)
	if d == nil {
		return ""
	}
	if v := xmlDesc(d, "value"); v != nil && strings.TrimSpace(v.Content) != "" {
		return strings.TrimSpace(v.Content)
	}
	return strings.TrimSpace(d.Content)
}
