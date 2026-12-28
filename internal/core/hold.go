package core

import (
	"math"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
)

const (
	// RunOver: så længe over planens slutning får en igangværende ladning lov at køre færdig.
	RunOver = 3 * time.Hour
	// RunPastDeadline: så længe efter afgangstiden må den køre.
	RunPastDeadline = time.Hour
	// TopUpBelow: er målet nået, begynder en ny ladning først, når bilen er faldet så mange procent under det.
	TopUpBelow = 3.0
	// MaxCapRuns: med prisloft begyndes højst så mange perioder før samme afgang, også når prisen svinger om loftet.
	MaxCapRuns = 3
)

// PlanMemory er den plan, der er valgt for en bil. Den holdes fast, så bilen ikke startes og stoppes,
// hver gang beregningen giver et lidt andet svar. Gemmes, så en genstart fortsætter samme plan.
type PlanMemory struct {
	Mode      domain.ChargeMode  `json:"mode"`
	TargetSoc float64            `json:"target_soc"`
	Deadline  time.Time          `json:"deadline"`
	Blocks    []domain.PlanBlock `json:"blocks"`
	Running   bool               `json:"running"`
	RunStart  time.Time          `json:"run_start"`
	RunEnd    time.Time          `json:"run_end"`
	RunCap    time.Time          `json:"run_cap"`
	Done      bool               `json:"done"`
	Runs      int                `json:"runs"` // Antal perioder begyndt før samme afgang
}

// HoldInput er det, der skal til for at holde fast i en plan.
type HoldInput struct {
	Plan    PlanInput
	Plugged bool
	Reached bool // Målet er nået, eller bilen er selv blevet færdig
	MinKr   float64
	MinPct  float64
}

// HoldPlan beregner planen og holder fast i den, der allerede er valgt:
//   - Er ladningen begyndt, kører den, til målet er nået (eller til blokken slutter, hvis der kommer en billigere senere).
//   - Er den ikke begyndt, skiftes der kun plan, hvis noget er lavet om, eller hvis der reelt er penge at spare.
//
// Det sidste svar er en kort grund, når noget ændrede sig: "new", "switched", "started", "done" eller "ended".
func HoldPlan(prev *PlanMemory, in HoldInput) (PlanResult, *PlanMemory, string) {
	p := in.Plan
	fresh := BuildPlan(p)
	planned := p.Mode == domain.ModeSmart || p.Mode == domain.ModeSolarCheapest || p.Mode == domain.ModeSolar || p.Mode == domain.ModePriceCap
	if !in.Plugged || !planned {
		return fresh, nil, ""
	}
	empty := PlanResult{PowerKw: fresh.PowerKw, PowerLearned: fresh.PowerLearned, Blocks: []domain.PlanBlock{}}

	if in.Reached {
		why := "done"
		if prev != nil && prev.Done {
			why = ""
		}
		return empty, &PlanMemory{Mode: p.Mode, TargetSoc: p.TargetSoc, Deadline: p.Deadline, Done: true}, why
	}
	if prev != nil && prev.Mode != p.Mode {
		prev = nil
	}
	runs := 0
	if prev != nil && prev.Deadline.Equal(p.Deadline) {
		runs = prev.Runs
	}
	if prev != nil && prev.Done {
		if p.TargetSoc <= prev.TargetSoc+0.5 && p.Soc >= p.TargetSoc-TopUpBelow {
			return empty, prev, ""
		}
		prev = nil
	}

	why := ""
	if prev != nil && prev.Running {
		if res, mem, ok := continueRun(prev, p, fresh); ok {
			return res, mem, ""
		}
		why = "ended"
		if len(prev.Blocks) > 0 {
			next := *prev
			next.Running = false
			prev = &next
		} else {
			prev = nil
		}
	}

	if prev != nil {
		if len(prev.Blocks) > 0 && !p.Now.Before(prev.Blocks[0].Start) && p.Now.Before(prev.Blocks[0].End) &&
			sameGoal(prev, p) && allowedNow(p) {
			res, mem := startRun(prev, p, fresh)
			return res, mem, "started"
		}
		if kept, ok := keepWaiting(prev, p, fresh, in.MinKr, in.MinPct); ok {
			mem := *prev
			mem.Blocks = kept.Blocks
			return kept, &mem, why
		}
		if why == "" {
			why = "switched"
		}
	} else if why == "" {
		why = "new"
	}

	mem := &PlanMemory{Mode: p.Mode, TargetSoc: p.TargetSoc, Deadline: p.Deadline, Blocks: fresh.Blocks, Runs: runs}
	goesOn := why == "ended" && fresh.ChargeNow // Ladningen fortsætter uden stop og start, så den tæller ikke som en ny
	if p.Mode == domain.ModePriceCap && runs >= MaxCapRuns && !goesOn {
		mem.Blocks = nil
		return empty, mem, ifNot(ifNot(why, "new"), "switched")
	}
	if len(fresh.Blocks) == 0 {
		return fresh, mem, ifNot(ifNot(why, "new"), "switched")
	}
	if fresh.ChargeNow {
		if goesOn {
			mem.Runs--
		}
		res, run := startRun(mem, p, fresh)
		return res, run, "started"
	}
	return fresh, mem, why
}

func ifNot(s, not string) string {
	if s == not {
		return ""
	}
	return s
}

func sameGoal(m *PlanMemory, p PlanInput) bool {
	return math.Abs(m.TargetSoc-p.TargetSoc) < 0.5 && m.Deadline.Equal(p.Deadline)
}

// Covers er sand, når planen har en kommende ladning, som dækker behovet inden afgang.
func (r PlanResult) Covers(p PlanInput) bool {
	if r.ChargeNow || len(r.Blocks) == 0 {
		return false
	}
	end := r.Blocks[len(r.Blocks)-1].End
	return r.PlannedKwh >= NeedKwh(p.Soc, p.TargetSoc, p.CapacityKwh)*0.9 && !end.After(p.Deadline.Add(5*time.Minute))
}

// allowedNow: med prisloft må der kun lades, mens prisen kendes og er under loftet.
func allowedNow(p PlanInput) bool {
	if p.Mode != domain.ModePriceCap {
		return true
	}
	for _, s := range p.PriceSlots {
		if !p.Now.Before(s.Start) && p.Now.Before(s.End) {
			return s.Price <= p.PriceCap
		}
	}
	return false
}

func startRun(m *PlanMemory, p PlanInput, fresh PlanResult) (PlanResult, *PlanMemory) {
	first := m.Blocks[0]
	run := &PlanMemory{
		Mode: p.Mode, TargetSoc: p.TargetSoc, Deadline: p.Deadline,
		Running: true, RunStart: first.Start, RunEnd: first.End, Runs: m.Runs + 1,
		Blocks: append([]domain.PlanBlock{}, m.Blocks[1:]...),
	}
	run.RunCap = laterOf(first.End.Add(RunOver), p.Deadline.Add(RunPastDeadline))
	return runResult(run, p, fresh), run
}

func laterOf(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// continueRun holder en begyndt ladning i gang. ok er falsk, når den er slut.
func continueRun(m *PlanMemory, p PlanInput, fresh PlanResult) (PlanResult, *PlanMemory, bool) {
	run := *m
	if !allowedNow(p) {
		return PlanResult{}, nil, false
	}
	if p.TargetSoc > run.TargetSoc+0.5 {
		// Målet er hævet undervejs: giv tid til resten i samme ombæring
		need := kwhDuration(NeedKwh(p.Soc, p.TargetSoc, p.CapacityKwh), fresh.PowerKw)
		run.RunCap = laterOf(run.RunCap, p.Now.Add(need+time.Hour))
	}
	run.TargetSoc = p.TargetSoc
	if len(run.Blocks) > 0 {
		if !p.Now.Before(run.RunEnd) {
			return PlanResult{}, nil, false
		}
		// Kommende blokke er kun værd at vente på, hvis de stadig ligger før afgang
		if !p.Now.Before(run.Blocks[0].Start) {
			run.Blocks = nil
		}
	} else if !p.Now.Before(run.RunCap) {
		return PlanResult{}, nil, false
	}
	return runResult(&run, p, fresh), &run, true
}

// runResult viser den igangværende blok med det, der mangler, og et realistisk sluttidspunkt.
func runResult(run *PlanMemory, p PlanInput, fresh PlanResult) PlanResult {
	res := PlanResult{PowerKw: fresh.PowerKw, PowerLearned: fresh.PowerLearned, ChargeNow: true}
	need := NeedKwh(p.Soc, p.TargetSoc, p.CapacityKwh)
	later := 0.0
	for _, b := range run.Blocks {
		later += b.Kwh
	}
	kwh, end := need, p.Now.Add(kwhDuration(need, fresh.PowerKw))
	if len(run.Blocks) > 0 {
		end = run.RunEnd
		kwh = math.Max(0, math.Min(need, fresh.PowerKw*end.Sub(p.Now).Hours()))
	}
	if !end.After(run.RunStart) {
		end = run.RunStart.Add(time.Minute)
	}
	cost, ok := costFrom(p.PriceSlots, p.Now, kwh, fresh.PowerKw)
	if !ok {
		cost = kwh * currentPrice(p.PriceSlots, p.Now)
	}
	res.Blocks = append([]domain.PlanBlock{{
		Start: run.RunStart, End: end, Kwh: round2(kwh), Cost: round2(cost), Kw: round1(fresh.PowerKw), Amps: p.FullAmps,
	}}, run.Blocks...)
	for _, b := range res.Blocks {
		res.PlannedKwh += b.Kwh
		res.PlannedCost += b.Cost
	}
	res.PlannedKwh, res.PlannedCost = round2(res.PlannedKwh), round2(res.PlannedCost)
	return res
}

// keepWaiting beholder en plan, der ikke er begyndt, medmindre den ikke længere passer, eller en ny er klart billigere.
func keepWaiting(m *PlanMemory, p PlanInput, fresh PlanResult, minKr, minPct float64) (PlanResult, bool) {
	if len(m.Blocks) == 0 || !sameGoal(m, p) || !m.Blocks[0].Start.After(p.Now) {
		return PlanResult{}, false
	}
	need := NeedKwh(p.Soc, p.TargetSoc, p.CapacityKwh)
	if p.Mode == domain.ModePriceCap && len(fresh.Blocks) > 0 {
		need = math.Min(need, fresh.PlannedKwh) // Mere er der ikke plads til under loftet
	}
	if len(fresh.Blocks) == 0 {
		if need < 0.2 || p.Mode == domain.ModePriceCap {
			return PlanResult{}, false
		}
		// Priserne mangler lige nu. Så er den gamle plan bedre end ingen.
		res := PlanResult{PowerKw: fresh.PowerKw, PowerLearned: fresh.PowerLearned, Blocks: m.Blocks}
		for _, b := range m.Blocks {
			res.PlannedKwh = round2(res.PlannedKwh + b.Kwh)
			res.PlannedCost = round2(res.PlannedCost + b.Cost)
		}
		return res, true
	}
	have := 0.0
	for _, b := range m.Blocks {
		have += b.Kwh
	}
	if need > have*1.03+0.2 || need < have*0.9-0.2 || len(fresh.Blocks) < len(m.Blocks) {
		return PlanResult{}, false
	}
	res := PlanResult{PowerKw: fresh.PowerKw, PowerLearned: fresh.PowerLearned}
	slots := eligibleSlots(p)
	left := need
	for i, b := range m.Blocks {
		kwh := math.Min(left, b.Kwh)
		if i == len(m.Blocks)-1 {
			kwh = left
		}
		cost, ok := costFrom(slots, b.Start, kwh, fresh.PowerKw)
		if !ok {
			return PlanResult{}, false
		}
		left -= kwh
		b.Kwh, b.Cost, b.Kw, b.Amps = round2(kwh), round2(cost), round1(fresh.PowerKw), p.FullAmps
		b.End = b.Start.Add(kwhDuration(kwh, fresh.PowerKw))
		res.Blocks = append(res.Blocks, b)
		res.PlannedKwh += b.Kwh
		res.PlannedCost += b.Cost
	}
	res.PlannedKwh, res.PlannedCost = round2(res.PlannedKwh), round2(res.PlannedCost)
	saving := res.PlannedCost - fresh.PlannedCost
	if saving > minKr && saving > math.Abs(res.PlannedCost)*minPct/100 {
		return PlanResult{}, false
	}
	return res, true
}
