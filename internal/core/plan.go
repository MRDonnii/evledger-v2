package core

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
)

const (
	SlotDuration   = 15 * time.Minute
	RateMinSamples = 30
	RateAlpha      = 0.05
	ChargeEff      = 0.90
)

var (
	RateBands        = [4][2]float64{{0, 50}, {50, 80}, {80, 90}, {90, 100}}
	DefaultRateShare = [4]float64{0.95, 0.95, 0.90, 0.80}
	// MinRateShare forhindrer at kabineforvarmning i frost (~2 kW) forgifter indlæringen.
	MinRateShare = [4]float64{0.55, 0.55, 0.40, 0.25}
)

func NominalPowerKw(maxCurrentA float64, phases int) float64 {
	if maxCurrentA < 6 {
		maxCurrentA = 16
	}
	if phases < 1 {
		phases = 3
	}
	return math.Round((maxCurrentA*float64(phases)*230.0/1000.0)*100) / 100
}

func RateBandIndex(soc float64) int {
	for i, b := range RateBands {
		if soc < b[1] {
			return i
		}
	}
	return len(RateBands) - 1
}

func MinBandPowerKw(nominalKw float64, band int) float64 {
	if band < 0 {
		band = 0
	}
	if band >= len(MinRateShare) {
		band = len(MinRateShare) - 1
	}
	return math.Max(0.5, nominalKw*MinRateShare[band])
}

// LearnRate opdaterer lærte kW for et bånd — men afviser forvarmning/lave outliers og selv-heler forgiftede bånd.
func LearnRate(existing *domain.RateBand, soc, measuredKw, nominalKw float64, climateOn, activePlannedCharge bool) (*domain.RateBand, bool) {
	if !activePlannedCharge || climateOn {
		return existing, false
	}
	band := RateBandIndex(soc)
	floor := MinBandPowerKw(nominalKw, band)
	if measuredKw < floor || measuredKw > nominalKw*1.15 {
		return existing, false
	}
	if existing == nil || existing.Samples == 0 || existing.Kw < floor {
		// Selv-heling: hvis tidligere bånd var forgiftet, nulstil på første gyldige måling
		return &domain.RateBand{Band: band, Kw: round3(measuredKw), Samples: 1}, true
	}
	n := existing.Samples + 1
	w := math.Max(RateAlpha, 1.0/float64(n))
	nextKw := existing.Kw + (measuredKw-existing.Kw)*w
	return &domain.RateBand{Band: band, Kw: round3(nextKw), Samples: n}, true
}

// BandPowers giver sikker ladeeffekt pr. bånd (ignorerer forgiftede DB-værdier).
func BandPowers(nominalKw float64, learned map[int]domain.RateBand) ([4]float64, bool) {
	var out [4]float64
	usedLearned := false
	for i := 0; i < 4; i++ {
		floor := MinBandPowerKw(nominalKw, i)
		if rb, ok := learned[i]; ok && rb.Samples >= RateMinSamples && rb.Kw >= floor {
			out[i] = math.Min(rb.Kw, nominalKw)
			usedLearned = true
		} else {
			out[i] = nominalKw * DefaultRateShare[i]
		}
	}
	return out, usedLearned
}

// PlanPowerKw beregner den realistiske gennemsnitseffekt fra nuværende SoC til mål-SoC.
func PlanPowerKw(soc, target, nominalKw float64, learned map[int]domain.RateBand) (float64, bool) {
	powers, used := BandPowers(nominalKw, learned)
	if target <= soc {
		return round2(powers[RateBandIndex(soc)]), used
	}
	var energy, hours float64
	for i, b := range RateBands {
		part := math.Max(0, math.Min(target, b[1])-math.Max(soc, b[0]))
		if part > 0 {
			energy += part
			hours += part / powers[i]
		}
	}
	if hours <= 0 {
		return round2(powers[0]), used
	}
	return round2(energy / hours), used
}

// NextDeadline beregner næste afgangstidspunkt ud fra ready_by ("HH:MM") i lokal tidszone.
func NextDeadline(nowLocal time.Time, readyBy string) time.Time {
	h, m := 7, 0
	parts := strings.Split(strings.TrimSpace(readyBy), ":")
	if len(parts) >= 1 {
		if v, err := strconv.Atoi(parts[0]); err == nil && v >= 0 && v <= 23 {
			h = v
		}
	}
	if len(parts) >= 2 {
		if v, err := strconv.Atoi(parts[1]); err == nil && v >= 0 && v <= 59 {
			m = v
		}
	}
	cand := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), h, m, 0, 0, nowLocal.Location())
	if !cand.After(nowLocal.Add(10 * time.Minute)) {
		cand = cand.AddDate(0, 0, 1)
	}
	return cand
}

type PlanInput struct {
	Now            time.Time
	Mode           domain.ChargeMode
	Soc            float64
	TargetSoc      float64
	CapacityKwh    float64
	NominalKw      float64
	FullAmps       int
	Deadline       time.Time
	PriceCap       float64
	MergeGapMin    int
	MergeMaxKr     float64
	LearnedRates   map[int]domain.RateBand
	PriceSlots     []domain.PriceSlot
}

type PlanResult struct {
	PowerKw     float64
	PowerLearned bool
	ChargeNow   bool
	PlannedKwh  float64
	PlannedCost float64
	Blocks      []domain.PlanBlock
}

// BuildPlan finder de billigste 15-min kvarterer før deadline og slår nærliggende vinduer sammen
// til færrest mulige start/stop (AGENTS.md punkt 5).
func BuildPlan(in PlanInput) PlanResult {
	powerKw, learned := PlanPowerKw(in.Soc, in.TargetSoc, in.NominalKw, in.LearnedRates)
	if powerKw < 1.0 {
		powerKw = 3.7
	}
	res := PlanResult{PowerKw: powerKw, PowerLearned: learned, Blocks: []domain.PlanBlock{}}

	if in.Mode == domain.ModeOff || in.Mode == domain.ModePause || in.Mode == domain.ModeManual {
		return res
	}
	if in.TargetSoc <= in.Soc+0.5 {
		return res
	}

	needKwh := ((in.TargetSoc - in.Soc) / 100.0) * math.Max(in.CapacityKwh, 10.0) / ChargeEff
	if needKwh < 0.2 {
		return res
	}
	kwhPerSlot := powerKw * 0.25
	needSlots := int(math.Ceil(needKwh / kwhPerSlot))

	// ModeNow: start med det samme som én sammenhængende blok
	if in.Mode == domain.ModeNow {
		end := in.Now.Add(time.Duration((needKwh / powerKw) * float64(time.Hour)))
		price := currentPrice(in.PriceSlots, in.Now)
		blk := domain.PlanBlock{
			Start: in.Now, End: end, Kwh: round2(needKwh), Cost: round2(needKwh * price),
			Kw: round1(powerKw), Amps: in.FullAmps,
		}
		res.Blocks = []domain.PlanBlock{blk}
		res.ChargeNow = true
		res.PlannedKwh = blk.Kwh
		res.PlannedCost = blk.Cost
		return res
	}

	// Filtrér gyldige kvarterer mellem nu og deadline
	var eligible []domain.PriceSlot
	for _, s := range in.PriceSlots {
		if !s.End.After(in.Now) || !s.Start.Before(in.Deadline) {
			continue
		}
		if in.Mode == domain.ModePriceCap && s.Price > in.PriceCap {
			continue
		}
		eligible = append(eligible, s)
	}
	if len(eligible) == 0 {
		return res
	}

	// Vælg de billigste `needSlots` kvarterer (ved ens pris foretrækkes nyere/senere slots for varmt batteri før afgang)
	idx := make([]int, len(eligible))
	for i := range idx {
		idx[i] = i
	}
	sort.Slice(idx, func(i, j int) bool {
		a, b := eligible[idx[i]], eligible[idx[j]]
		if math.Abs(a.Price-b.Price) > 1e-4 {
			return a.Price < b.Price
		}
		return a.Start.After(b.Start)
	})
	if needSlots > len(idx) {
		needSlots = len(idx)
	}
	chosen := make(map[int]bool, needSlots)
	for _, k := range idx[:needSlots] {
		chosen[k] = true
	}

	// Saml valgte kvarterer til sammenhængende blokke
	blocks := slotsToBlocks(eligible, chosen, powerKw, in.FullAmps, needKwh)

	// Sammenlæg blokke med kort eller billigt hul (AGENTS.md punkt 5)
	mergeGap := in.MergeGapMin
	if mergeGap <= 0 {
		mergeGap = 60
	}
	mergeMaxKr := in.MergeMaxKr
	if mergeMaxKr <= 0 {
		mergeMaxKr = 10.0
	}
	blocks = mergeBlocks(blocks, eligible, powerKw, in.FullAmps, time.Duration(mergeGap)*time.Minute, mergeMaxKr)

	// Hvis planen stadig er opsplittet i 2+ vinduer, men ét sammenhængende vindue koster højst mergeMaxKr ekstra,
	// vælges altid ét sammenhængende vindue (færrest mulige start/stop for bilen).
	if len(blocks) > 1 && needSlots <= len(eligible) {
		splitCost := 0.0
		for _, b := range blocks {
			splitCost += b.Cost
		}
		if contig, contigCost, ok := cheapestContiguousPlanBlock(eligible, needSlots, powerKw, in.FullAmps, needKwh); ok {
			if contigCost-splitCost <= mergeMaxKr {
				blocks = []domain.PlanBlock{contig}
			}
		}
	}

	for _, b := range blocks {
		res.PlannedKwh += b.Kwh
		res.PlannedCost += b.Cost
		if !in.Now.Before(b.Start) && in.Now.Before(b.End) {
			res.ChargeNow = true
		}
	}
	if len(blocks) == 0 {
		blocks = []domain.PlanBlock{}
	}
	res.PlannedKwh = round2(res.PlannedKwh)
	res.PlannedCost = round2(res.PlannedCost)
	res.Blocks = blocks
	return res
}

func slotsToBlocks(eligible []domain.PriceSlot, chosen map[int]bool, powerKw float64, amps int, totalNeedKwh float64) []domain.PlanBlock {
	var indices []int
	for k := range chosen {
		indices = append(indices, k)
	}
	sort.Ints(indices)

	var blocks []domain.PlanBlock
	remKwh := totalNeedKwh
	var cur *domain.PlanBlock
	for _, i := range indices {
		if remKwh <= 0.01 {
			break
		}
		s := eligible[i]
		slotKwh := math.Min(remKwh, powerKw*0.25)
		slotDur := time.Duration((slotKwh / powerKw) * float64(time.Hour))
		slotEnd := s.Start.Add(slotDur)
		slotCost := slotKwh * s.Price
		remKwh -= slotKwh

		if cur != nil && s.Start.Sub(cur.End) <= time.Minute {
			cur.End = slotEnd
			cur.Kwh = round2(cur.Kwh + slotKwh)
			cur.Cost = round2(cur.Cost + slotCost)
		} else {
			if cur != nil {
				blocks = append(blocks, *cur)
			}
			cur = &domain.PlanBlock{
				Start: s.Start, End: slotEnd, Kwh: round2(slotKwh), Cost: round2(slotCost),
				Kw: round1(powerKw), Amps: amps,
			}
		}
	}
	if cur != nil {
		blocks = append(blocks, *cur)
	}
	return blocks
}

func mergeBlocks(blocks []domain.PlanBlock, eligible []domain.PriceSlot, powerKw float64, amps int, maxGap time.Duration, maxExtraKr float64) []domain.PlanBlock {
	if len(blocks) <= 1 {
		return blocks
	}
	for len(blocks) > 1 {
		mergedAny := false
		for i := 0; i < len(blocks)-1; i++ {
			a, b := blocks[i], blocks[i+1]
			gap := b.Start.Sub(a.End)
			if gap > maxGap {
				continue
			}
			// Beregn ekstra pris ved at lade sammenhængende hen over hullet (flytter slut-tidspunktet frem)
			gapHours := gap.Hours()
			gapKwh := gapHours * powerKw
			gapAvg := avgPriceBetween(eligible, a.End, b.Start)
			tailAvg := avgPriceBetween(eligible, b.End.Add(-gap), b.End)
			extraKr := math.Max(0, (gapAvg-tailAvg)*gapKwh)
			if extraKr <= maxExtraKr {
				combKwh := round2(a.Kwh + b.Kwh)
				combEnd := a.Start.Add(time.Duration((combKwh / powerKw) * float64(time.Hour)))
				combCost := round2(a.Cost + b.Cost + extraKr)
				blocks[i] = domain.PlanBlock{
					Start: a.Start, End: combEnd, Kwh: combKwh, Cost: combCost,
					Kw: round1(powerKw), Amps: amps,
				}
				blocks = append(blocks[:i+1], blocks[i+2:]...)
				mergedAny = true
				break
			}
		}
		if !mergedAny {
			break
		}
	}
	return blocks
}

func cheapestContiguousPlanBlock(eligible []domain.PriceSlot, needSlots int, powerKw float64, amps int, totalNeedKwh float64) (domain.PlanBlock, float64, bool) {
	if needSlots <= 0 || needSlots > len(eligible) {
		return domain.PlanBlock{}, 0, false
	}
	bestIdx := -1
	bestCost := math.MaxFloat64
	for i := 0; i <= len(eligible)-needSlots; i++ {
		// Kontrollér at kvartererne er sammenhængende uden huller
		contiguous := true
		for j := i; j < i+needSlots-1; j++ {
			if eligible[j+1].Start.Sub(eligible[j].End) > time.Minute {
				contiguous = false
				break
			}
		}
		if !contiguous {
			continue
		}
		rem := totalNeedKwh
		cost := 0.0
		for j := i; j < i+needSlots && rem > 0.01; j++ {
			sk := math.Min(rem, powerKw*0.25)
			cost += sk * eligible[j].Price
			rem -= sk
		}
		// Ved ens pris foretrækkes senere start (varmt batteri før afgang)
		if cost < bestCost-1e-4 || (math.Abs(cost-bestCost) <= 1e-4 && i > bestIdx) {
			bestCost = cost
			bestIdx = i
		}
	}
	if bestIdx < 0 {
		return domain.PlanBlock{}, 0, false
	}
	start := eligible[bestIdx].Start
	end := start.Add(time.Duration((totalNeedKwh / powerKw) * float64(time.Hour)))
	blk := domain.PlanBlock{
		Start: start, End: end, Kwh: round2(totalNeedKwh), Cost: round2(bestCost),
		Kw: round1(powerKw), Amps: amps,
	}
	return blk, bestCost, true
}

// CheapestContiguousWindow finder det absolut billigste SAMMENHÆNGENDE vindue (fx 3 timer = 12 kvarterer).
// Eliminerer permanent fejlen hvor spredte kvarterer + min(start) lagde "⭐ Billigst" flere timer for tidligt.
func CheapestContiguousWindow(slots []domain.PriceSlot, window time.Duration) (start, end time.Time, avgPrice float64, ok bool) {
	if len(slots) == 0 {
		return time.Time{}, time.Time{}, 0, false
	}
	byTime := make([]domain.PriceSlot, len(slots))
	copy(byTime, slots)
	sort.Slice(byTime, func(i, j int) bool { return byTime[i].Start.Before(byTime[j].Start) })

	step := SlotDuration
	if len(byTime) >= 2 {
		if d := byTime[1].Start.Sub(byTime[0].Start); d >= 15*time.Minute && d <= time.Hour {
			step = d
		}
	}
	winLen := int(window / step)
	if winLen < 1 {
		winLen = 1
	}
	if winLen > len(byTime) {
		winLen = len(byTime)
	}

	bestIdx := 0
	bestSum := 0.0
	for i := 0; i < winLen; i++ {
		bestSum += byTime[i].Price
	}
	curSum := bestSum
	for i := winLen; i < len(byTime); i++ {
		curSum += byTime[i].Price - byTime[i-winLen].Price
		if curSum < bestSum-1e-9 {
			bestSum = curSum
			bestIdx = i - winLen + 1
		}
	}
	return byTime[bestIdx].Start, byTime[bestIdx+winLen-1].End, bestSum / float64(winLen), true
}

// BuildChart leverer færdigberegnede grafpunkter (inkl. farve-tier, planlagt, Billigst, Tryg og SoC-kurve)
// direkte fra backend, så Web, iOS og HA altid tegner 100 % det samme billede.
func BuildChart(now time.Time, loc *time.Location, slots []domain.PriceSlot, blocks []domain.PlanBlock, startSoc, targetSoc, capKwh, powerKw float64) ([]domain.ChartPoint, *domain.AssistantSuggestion) {
	if loc == nil {
		loc = time.Local
	}
	nowLocal := now.In(loc)
	hourFloor := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), nowLocal.Hour(), 0, 0, 0, loc)
	horizonEnd := hourFloor.Add(36 * time.Hour)

	var future []domain.PriceSlot
	for _, s := range slots {
		if s.End.After(now) && s.Start.Before(horizonEnd) {
			future = append(future, s)
		}
	}
	if len(future) == 0 {
		return nil, nil
	}

	// Find min/max til ensartet farve-tier (cheap/mid/expensive)
	minP, maxP := future[0].Price, future[0].Price
	for _, s := range future {
		if s.Price < minP {
			minP = s.Price
		}
		if s.Price > maxP {
			maxP = s.Price
		}
	}

	// Find sammenhængende 3t "Billigst" (over hele vinduet) og "Tryg" (i dag, hvis forskelligt fra Billigst)
	cheapStart, cheapEnd, cheapAvg, hasCheap := CheapestContiguousWindow(future, 3*time.Hour)
	var todaySlots []domain.PriceSlot
	todayStr := nowLocal.Format("2006-01-02")
	for _, s := range future {
		if s.Start.In(loc).Format("2006-01-02") == todayStr {
			todaySlots = append(todaySlots, s)
		}
	}
	safeStart, safeEnd, safeAvg, hasSafe := CheapestContiguousWindow(todaySlots, 3*time.Hour)
	if hasSafe && hasCheap && safeStart.Equal(cheapStart) {
		hasSafe = false
	}

	// Aggregér til 15-min punkter i første 18 timer eller 30-min/1-times hvis meget lang horisont; vi holder 15-min for maks præcision i 24t!
	simSoc := startSoc
	if capKwh < 10 {
		capKwh = 60
	}
	if powerKw < 1 {
		powerKw = 11
	}

	points := make([]domain.ChartPoint, 0, len(future))
	for _, s := range future {
		inBlock := false
		throttled := false
		for _, b := range blocks {
			if b.Start.Before(s.End) && b.End.After(s.Start) {
				inBlock = true
				throttled = b.Throttled
				break
			}
		}
		if inBlock {
			hours := s.End.Sub(s.Start).Hours()
			simSoc = math.Min(targetSoc, simSoc+(powerKw*hours*ChargeEff/capKwh)*100.0)
		}

		tier := "mid"
		if maxP-minP > 0.15 {
			ratio := (s.Price - minP) / (maxP - minP)
			if ratio < 0.35 {
				tier = "cheap"
			} else if ratio >= 0.72 {
				tier = "expensive"
			}
		} else if s.Price <= 1.2 {
			tier = "cheap"
		} else if s.Price > 2.2 {
			tier = "expensive"
		}

		isCheapest := hasCheap && s.Start.Before(cheapEnd) && s.End.After(cheapStart)
		isSafe := hasSafe && s.Start.Before(safeEnd) && s.End.After(safeStart)

		points = append(points, domain.ChartPoint{
			Start:        s.Start.In(loc),
			End:          s.End.In(loc),
			Label:        s.Start.In(loc).Format("15:04"),
			Price:        round4(s.Price),
			Tier:         tier,
			Estimated:    s.Estimated,
			IsPlanned:    inBlock,
			IsThrottled:  throttled,
			IsCheapest:   isCheapest,
			IsSafe:       isSafe,
			ProjectedSoc: math.Round(simSoc),
		})
	}

	var assistant *domain.AssistantSuggestion
	if hasCheap {
		curP := currentPrice(future, now)
		needKwh := math.Max(0, ((targetSoc-startSoc)/100.0)*capKwh/ChargeEff)
		saved := math.Max(0, (curP-cheapAvg)*needKwh)
		headline := fmt.Sprintf("Billigste 3 timer er kl. %s–%s (%s kr/kWh)",
			cheapStart.In(loc).Format("15:04"), cheapEnd.In(loc).Format("15:04"), formatDK(cheapAvg))
		detail := fmt.Sprintf("Ved at vente til det billigste vindue sparer du ca. %.0f kr sammenlignet med straks-ladning nu.", math.Round(saved))
		if saved < 1.5 {
			detail = "Strømmen er allerede tæt på sit laveste niveau i det planlagte vindue."
		}
		assistant = &domain.AssistantSuggestion{
			Kind:           "wait_cheap",
			Headline:       headline,
			Detail:         detail,
			BestWindowText: fmt.Sprintf("%s–%s", cheapStart.In(loc).Format("15:04"), cheapEnd.In(loc).Format("15:04")),
			BestPrice:      round2(cheapAvg),
			SavingsKr:      round1(saved),
			CanWaitDays:    1,
		}
		if hasSafe {
			assistant.SafeWindowText = fmt.Sprintf("%s–%s", safeStart.In(loc).Format("15:04"), safeEnd.In(loc).Format("15:04"))
			assistant.SafePrice = round2(safeAvg)
		}
	}

	return points, assistant
}

// DeriveActivity giver én konsistent live-status for bilen til Web, iOS og HA.
func DeriveActivity(v domain.Vehicle, tel *domain.VehicleTelemetry, ch *domain.ChargerTelemetry, blocks []domain.PlanBlock, loc *time.Location) domain.ActivityView {
	if loc == nil {
		loc = time.Local
	}
	if tel != nil {
		sh := strings.ToUpper(strings.TrimSpace(tel.ShiftState))
		if sh == "D" || sh == "R" || sh == "N" {
			lbl := "Ude at køre"
			if tel.SpeedKmh != nil && *tel.SpeedKmh >= 2 {
				lbl = fmt.Sprintf("Ude at køre · %.0f km/t", math.Round(*tel.SpeedKmh))
			}
			return domain.ActivityView{Code: "driving", Label: lbl, ShortLabel: "Ude at køre", Tone: "cyan"}
		}
	}
	liveKw := 0.0
	if tel != nil && tel.ChargerPowerKw != nil {
		liveKw = *tel.ChargerPowerKw
	}
	if ch != nil && ch.PowerW/1000.0 > liveKw {
		liveKw = ch.PowerW / 1000.0
	}
	if v.Charging || (ch != nil && ch.State == domain.ChargerCharging) {
		lbl := "Lader nu"
		if liveKw >= 0.2 {
			lbl = fmt.Sprintf("Lader nu · %.1f kW", liveKw)
		}
		return domain.ActivityView{Code: "charging", Label: lbl, ShortLabel: fmt.Sprintf("Lader %.1f kW", liveKw), Tone: "emerald"}
	}

	homeChargerPlugged := (tel == nil || tel.IsHome == nil || *tel.IsHome) &&
		ch != nil && ch.State != domain.ChargerDisconnected && ch.State != domain.ChargerUnknown && ch.State != domain.ChargerOffline
	plugged := v.Plugged || homeChargerPlugged
	if plugged {
		if v.Soc != nil && *v.Soc >= v.TargetSoc-0.5 {
			return domain.ActivityView{Code: "finished", Label: "Færdigladet · Klar til afgang", ShortLabel: "Færdig", Tone: "emerald"}
		}
		if len(blocks) > 0 {
			st := blocks[0].Start.In(loc).Format("15:04")
			return domain.ActivityView{Code: "waiting_cheap", Label: "Venter på billig strøm · kl. " + st, ShortLabel: "Kl. " + st, Tone: "amber"}
		}
		return domain.ActivityView{Code: "plugged_idle", Label: "Tilsluttet lader", ShortLabel: "Tilsluttet", Tone: "cyan"}
	}

	if tel != nil && !tel.Awake {
		return domain.ActivityView{Code: "sleeping", Label: "Parkeret · Sover", ShortLabel: "Sover", Tone: "muted"}
	}
	if tel != nil && tel.IsHome != nil && !*tel.IsHome {
		lbl := "Parkeret ude"
		if tel.LocationName != "" {
			lbl = "Parkeret · " + tel.LocationName
		}
		return domain.ActivityView{Code: "parked_away", Label: lbl, ShortLabel: "Parkeret ude", Tone: "muted"}
	}
	return domain.ActivityView{Code: "parked_home", Label: "Hjemme · Parkeret", ShortLabel: "Hjemme", Tone: "muted"}
}

func currentPrice(slots []domain.PriceSlot, now time.Time) float64 {
	for _, s := range slots {
		if !now.Before(s.Start) && now.Before(s.End) {
			return s.Price
		}
	}
	if len(slots) > 0 {
		return slots[0].Price
	}
	return 1.50
}

func avgPriceBetween(slots []domain.PriceSlot, start, end time.Time) float64 {
	sum, n := 0.0, 0
	for _, s := range slots {
		if s.End.After(start) && s.Start.Before(end) {
			sum += s.Price
			n++
		}
	}
	if n == 0 {
		return 1.5
	}
	return sum / float64(n)
}

func formatDK(v float64) string {
	return strings.ReplaceAll(fmt.Sprintf("%.2f", v), ".", ",")
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }
func round2(v float64) float64 { return math.Round(v*100) / 100 }
func round3(v float64) float64 { return math.Round(v*1000) / 1000 }
func round4(v float64) float64 { return math.Round(v*10000) / 10000 }
