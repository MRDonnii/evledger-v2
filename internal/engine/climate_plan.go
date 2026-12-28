package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
)

var nonAlnumRe = regexp.MustCompile(`[^a-z0-9]+`)

var (
	climateWriteMu    sync.Mutex
	climateLocalWrite = map[string]time.Time{}
)

func defaultClimatePlan() domain.ClimatePlan {
	return domain.ClimatePlan{
		WeeklyEnabled: false,
		WeeklyTime:    "07:00",
		WeeklyDays:    []int{1, 2, 3, 4, 5},
		TempC:         21.0,
		LeadMinutes:   20,
		StopAfterMin:  15,
		MinBatteryPct: 30,
		AllowAway:     false,
		HoldBattery:   false,
		Defrost:       false,
	}
}

func climateSettingKey(vehicleID string) string {
	return "climate_plan:" + vehicleID
}

func vehicleHASlugs(v domain.Vehicle) []string {
	cands := []string{strings.ToLower(v.ID)}
	nameSlug := strings.Trim(nonAlnumRe.ReplaceAllString(strings.ToLower(v.Name), "_"), "_")
	if nameSlug != "" {
		cands = append(cands, nameSlug)
	}
	var haCfg map[string]string
	if json.Unmarshal([]byte(v.HAConfigJSON), &haCfg) == nil {
		if ent := haCfg["soc_entity"]; ent != "" {
			if parts := strings.SplitN(ent, ".", 2); len(parts) == 2 {
				p := strings.TrimSuffix(parts[1], "_battery")
				p = strings.TrimSuffix(p, "_soc")
				p = strings.TrimSuffix(p, "_battery_level")
				p = strings.TrimSuffix(p, "_battery_level_2")
				cands = append(cands, p)
			}
		}
	}
	return cands
}

func (e *Engine) loadStoredClimatePlan(vehicleID string) domain.ClimatePlan {
	cp := defaultClimatePlan()
	settings, err := e.db.GetSettings()
	if err != nil {
		return cp
	}
	raw := settings[climateSettingKey(vehicleID)]
	if raw == "" {
		return cp
	}
	_ = json.Unmarshal([]byte(raw), &cp)
	return normalizeClimatePlan(cp, e.loc)
}

func (e *Engine) saveStoredClimatePlan(vehicleID string, cp domain.ClimatePlan) {
	cp = normalizeClimatePlan(cp, e.loc)
	if b, err := json.Marshal(cp); err == nil {
		_ = e.db.SetSetting(climateSettingKey(vehicleID), string(b))
	}
}

func normalizeClimatePlan(cp domain.ClimatePlan, loc *time.Location) domain.ClimatePlan {
	if loc == nil {
		loc = time.Local
	}
	if cp.TempC < 15.0 || cp.TempC > 28.0 {
		cp.TempC = 21.0
	}
	cp.TempC = math.Round(cp.TempC*2) / 2
	if cp.LeadMinutes < 5 || cp.LeadMinutes > 90 {
		cp.LeadMinutes = 20
	}
	if cp.StopAfterMin < 5 || cp.StopAfterMin > 90 {
		cp.StopAfterMin = 15
	}
	if cp.MinBatteryPct < 5 || cp.MinBatteryPct > 90 {
		cp.MinBatteryPct = 30
	}
	if len(cp.WeeklyTime) < 4 || !strings.Contains(cp.WeeklyTime, ":") {
		cp.WeeklyTime = "07:00"
	} else if len(cp.WeeklyTime) > 5 {
		cp.WeeklyTime = cp.WeeklyTime[:5]
	}
	if len(cp.WeeklyDays) == 0 {
		cp.WeeklyDays = []int{1, 2, 3, 4, 5}
	} else {
		seen := map[int]bool{}
		clean := []int{}
		for _, d := range cp.WeeklyDays {
			if d >= 1 && d <= 7 && !seen[d] {
				seen[d] = true
				clean = append(clean, d)
			}
		}
		sort.Ints(clean)
		if len(clean) == 0 {
			clean = []int{1, 2, 3, 4, 5}
		}
		cp.WeeklyDays = clean
	}
	if cp.OnceUnix > 0 {
		cp.OnceAt = time.Unix(cp.OnceUnix, 0).In(loc).Format(time.RFC3339)
	} else if cp.OnceAt != "" {
		if dt, err := time.Parse(time.RFC3339, cp.OnceAt); err == nil {
			cp.OnceUnix = dt.Unix()
			cp.OnceAt = dt.In(loc).Format(time.RFC3339)
		} else {
			cp.OnceAt = ""
		}
	}
	return cp
}

// ComputeNextClimateGoal beregner næste aktive forvarmnings-mål (engangs-klimaplan har forrang for ugeplan).
func ComputeNextClimateGoal(cp domain.ClimatePlan, now time.Time, loc *time.Location) domain.ClimatePlan {
	if loc == nil {
		loc = time.Local
	}
	cp = normalizeClimatePlan(cp, loc)
	nowLocal := now.In(loc)
	nowUnix := nowLocal.Unix()

	var weekGoal int64
	if cp.WeeklyEnabled {
		parts := strings.Split(cp.WeeklyTime, ":")
		if len(parts) >= 2 {
			hh, _ := strconv.Atoi(parts[0])
			mm, _ := strconv.Atoi(parts[1])
			daySet := map[int]bool{}
			for _, d := range cp.WeeklyDays {
				daySet[d] = true
			}
			for addDays := 0; addDays <= 8; addDays++ {
				candDay := nowLocal.AddDate(0, 0, addDays)
				cand := time.Date(candDay.Year(), candDay.Month(), candDay.Day(), hh, mm, 0, 0, loc)
				isoWD := int(cand.Weekday())
				if isoWD == 0 {
					isoWD = 7
				}
				if !daySet[isoWD] {
					continue
				}
				ts := cand.Unix()
				if ts <= nowUnix {
					continue
				}
				// Undgå at fyre samme mål to gange inden for 3 timer
				if cp.LastGoalUnix > 0 && abs64(ts-cp.LastGoalUnix) < 10800 {
					continue
				}
				weekGoal = ts
				break
			}
		}
	}

	onceGoal := int64(0)
	if cp.OnceUnix > nowUnix {
		onceGoal = cp.OnceUnix
	}

	cp.ActiveKind = ""
	cp.ActiveGoalAt = ""
	cp.ActiveStartAt = ""

	var chosen int64
	if onceGoal > 0 && (weekGoal == 0 || onceGoal <= weekGoal || abs64(weekGoal-onceGoal) < 10800) {
		chosen = onceGoal
		cp.ActiveKind = "once"
	} else if weekGoal > 0 {
		chosen = weekGoal
		cp.ActiveKind = "weekly"
	}

	if chosen > 0 {
		goalTime := time.Unix(chosen, 0).In(loc)
		startTime := goalTime.Add(-time.Duration(cp.LeadMinutes) * time.Minute)
		cp.ActiveGoalAt = goalTime.Format(time.RFC3339)
		cp.ActiveStartAt = startTime.Format(time.RFC3339)
	}
	return cp
}

func abs64(x int64) int64 {
	if x < 0 {
		return -x
	}
	return x
}

// GetClimatePlan returnerer aktuel klimaplan for en bil.
func (e *Engine) GetClimatePlan(vehicleID string) (domain.ClimatePlan, error) {
	vehicles, err := e.db.ListVehicles()
	if err != nil {
		return defaultClimatePlan(), err
	}
	var found bool
	for _, v := range vehicles {
		if v.ID == vehicleID {
			found = true
			break
		}
	}
	if !found {
		return defaultClimatePlan(), fmt.Errorf("bil ikke fundet")
	}
	cp := e.loadStoredClimatePlan(vehicleID)
	return ComputeNextClimateGoal(cp, time.Now().In(e.loc), e.loc), nil
}

// UpdateClimatePlan gemmer engangs- eller uge-klimaplan for en bil og synkroniserer straks 2-vejs med Home Assistant.
func (e *Engine) UpdateClimatePlan(ctx context.Context, vehicleID string, patch map[string]any, actor string) (domain.ClimatePlan, error) {
	vehicles, err := e.db.ListVehicles()
	if err != nil {
		return defaultClimatePlan(), err
	}
	var veh *domain.Vehicle
	for i := range vehicles {
		if vehicles[i].ID == vehicleID {
			veh = &vehicles[i]
			break
		}
	}
	if veh == nil {
		return defaultClimatePlan(), fmt.Errorf("bil ikke fundet")
	}

	cp := e.loadStoredClimatePlan(vehicleID)
	nowLocal := time.Now().In(e.loc)

	if clearOnce, ok := patch["clear_once"].(bool); ok && clearOnce {
		cp.OnceUnix = 0
		cp.OnceAt = ""
	}
	if rawUnix, ok := patch["once_unix"]; ok {
		ts := anyInt64(rawUnix)
		if ts <= 0 {
			cp.OnceUnix = 0
			cp.OnceAt = ""
		} else {
			cp.OnceUnix = ts
			cp.OnceAt = time.Unix(ts, 0).In(e.loc).Format(time.RFC3339)
		}
	}
	if rawOnce, ok := patch["once_at"]; ok {
		s, _ := rawOnce.(string)
		s = strings.TrimSpace(s)
		if s == "" {
			cp.OnceUnix = 0
			cp.OnceAt = ""
		} else if dt, err := time.Parse(time.RFC3339, s); err == nil {
			cp.OnceUnix = dt.Unix()
			cp.OnceAt = dt.In(e.loc).Format(time.RFC3339)
		} else if len(s) == 5 && s[2] == ':' {
			// Praktisk genvej: "07:15" -> næste forekomst af kl. 07:15 (i dag hvis i fremtiden, ellers i morgen!)
			hh, _ := strconv.Atoi(s[:2])
			mm, _ := strconv.Atoi(s[3:5])
			cand := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), hh, mm, 0, 0, e.loc)
			if !cand.After(nowLocal) {
				cand = cand.AddDate(0, 0, 1)
			}
			cp.OnceUnix = cand.Unix()
			cp.OnceAt = cand.Format(time.RFC3339)
		}
	}

	if v, ok := patch["temp_c"]; ok {
		if f := anyFloat64(v); f >= 15 && f <= 28 {
			cp.TempC = f
		}
	}
	if v, ok := patch["lead_minutes"]; ok {
		if n := int(anyInt64(v)); n >= 5 && n <= 90 {
			cp.LeadMinutes = n
		}
	}
	if v, ok := patch["stop_after_minutes"]; ok {
		if n := int(anyInt64(v)); n >= 5 && n <= 90 {
			cp.StopAfterMin = n
		}
	}
	if v, ok := patch["min_battery_pct"]; ok {
		if n := int(anyInt64(v)); n >= 5 && n <= 90 {
			cp.MinBatteryPct = n
		}
	}
	if v, ok := patch["allow_away"].(bool); ok {
		cp.AllowAway = v
	}
	if v, ok := patch["hold_battery"].(bool); ok {
		cp.HoldBattery = v
	}
	if v, ok := patch["defrost"].(bool); ok {
		cp.Defrost = v
	}
	if v, ok := patch["weekly_enabled"].(bool); ok {
		cp.WeeklyEnabled = v
	}
	if v, ok := patch["weekly_time"].(string); ok && len(strings.TrimSpace(v)) >= 4 {
		cp.WeeklyTime = strings.TrimSpace(v)
	}
	if rawDays, ok := patch["weekly_days"].([]any); ok {
		days := []int{}
		for _, item := range rawDays {
			if d := int(anyInt64(item)); d >= 1 && d <= 7 {
				days = append(days, d)
			}
		}
		if len(days) > 0 {
			cp.WeeklyDays = days
		}
	}

	cp = ComputeNextClimateGoal(cp, nowLocal, e.loc)
	if cp.OnceUnix > nowLocal.Unix() {
		gt := time.Unix(cp.OnceUnix, 0).In(e.loc)
		cp.StatusText = fmt.Sprintf("Engangs-klimaplan aktiv: Klar %s kl. %s (%.1f°C)",
			danishDayPrefix(gt, nowLocal), gt.Format("15:04"), cp.TempC)
	} else if !cp.WeeklyEnabled {
		cp.StatusText = "Ingen aktiv klimaplan"
	}

	climateWriteMu.Lock()
	climateLocalWrite[vehicleID] = time.Now()
	climateWriteMu.Unlock()

	if e.ha.Load() != nil && e.ha.Load().Configured() {
		cp.HASynced = e.ha.Load().WriteClimatePlanHA(ctx, vehicleHASlugs(*veh), cp)
	}
	e.saveStoredClimatePlan(vehicleID, cp)
	e.db.AppendEvent("climate_plan", "info", vehicleID, fmt.Sprintf("Klimaplan opdateret for %s af %s", veh.Name, actor), cp.StatusText, "ok")
	e.TriggerTick()
	return cp, nil
}

func danishDayPrefix(target, now time.Time) string {
	tDay := time.Date(target.Year(), target.Month(), target.Day(), 0, 0, 0, 0, target.Location())
	nDay := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	diff := int(math.Round(tDay.Sub(nDay).Hours() / 24))
	switch diff {
	case 0:
		return "i dag"
	case 1:
		return "i morgen"
	default:
		names := []string{"søn", "man", "tir", "ons", "tor", "fre", "lør"}
		return fmt.Sprintf("%s %d/%d", names[int(target.Weekday())], target.Day(), int(target.Month()))
	}
}

// evalAndSyncClimatePlan læser evt. ændringer fra Home Assistants klar_kl-hjælpere og styrer start/stop af forvarmning.
func (e *Engine) evalAndSyncClimatePlan(ctx context.Context, nowLocal time.Time, v domain.Vehicle, tel *domain.VehicleTelemetry, dryRun bool) *domain.ClimatePlan {
	cp := e.loadStoredClimatePlan(v.ID)
	slugs := vehicleHASlugs(v)
	haSlug := ""

	climateWriteMu.Lock()
	recentLocal := time.Since(climateLocalWrite[v.ID]) < 45*time.Second
	climateWriteMu.Unlock()

	if e.ha.Load() != nil && e.ha.Load().Configured() {
		if snap, ok := e.ha.Load().ReadClimatePlanHA(ctx, slugs); ok && snap != nil {
			haSlug = snap.Slug
			cp.HASynced = true
			if !recentLocal {
				cp.OnceUnix = snap.OnceUnix
				if snap.OnceUnix == 0 {
					cp.OnceAt = ""
				}
				cp.WeeklyEnabled = snap.WeeklyEnabled
				cp.WeeklyTime = snap.WeeklyTime
				cp.WeeklyDays = snap.WeeklyDays
				cp.TempC = snap.TempC
				cp.LeadMinutes = snap.LeadMinutes
				cp.StopAfterMin = snap.StopAfterMin
				cp.MinBatteryPct = snap.MinBatteryPct
				cp.AllowAway = snap.AllowAway
				cp.HoldBattery = snap.HoldBattery
				if snap.StatusText != "" {
					cp.StatusText = snap.StatusText
				}
				if snap.LastGoalUnix > cp.LastGoalUnix {
					cp.LastGoalUnix = snap.LastGoalUnix
				}
				if snap.StopAtUnix > 0 {
					cp.StopAtUnix = snap.StopAtUnix
				}
			}
		}
	}

	nowUnix := nowLocal.Unix()
	changed := false

	// Ryd udløbet engangstid hvis målet er passeret og vi ikke er midt i en efter-periode
	if cp.OnceUnix > 0 && cp.OnceUnix <= nowUnix && cp.StopAtUnix == 0 {
		cp.OnceUnix = 0
		cp.OnceAt = ""
		changed = true
		if haSlug != "" && e.ha.Load() != nil {
			e.ha.Load().WriteClimateRuntimeHA(ctx, haSlug, cp.LastGoalUnix, 0, 0, "")
		}
	}

	cp = ComputeNextClimateGoal(cp, nowLocal, e.loc)

	isDriving := false
	isHome := true
	climateOn := false
	if tel != nil {
		sh := strings.ToUpper(strings.TrimSpace(tel.ShiftState))
		isDriving = sh == "D" || sh == "R" || sh == "N"
		if tel.IsHome != nil {
			isHome = *tel.IsHome
		}
		if tel.ClimateOn != nil {
			climateOn = *tel.ClimateOn
		}
	}

	// 1. Overvåg aktiv efter-periode (sluk hvis ingen kører, eller slip hvis bilen kører)
	if cp.StopAtUnix > 0 {
		if isDriving {
			cp.StopAtUnix = 0
			cp.StatusText = fmt.Sprintf("Kørt kl. %s – klimaet fortsætter", nowLocal.Format("15:04"))
			changed = true
			if haSlug != "" && e.ha.Load() != nil {
				e.ha.Load().WriteClimateRuntimeHA(ctx, haSlug, cp.LastGoalUnix, 0, cp.OnceUnix, cp.StatusText)
			}
		} else if nowUnix >= cp.StopAtUnix {
			cp.StopAtUnix = 0
			if cp.OnceUnix <= nowUnix {
				cp.OnceUnix = 0
				cp.OnceAt = ""
			}
			cp.StatusText = fmt.Sprintf("Stoppet kl. %s – ingen kørte", nowLocal.Format("15:04"))
			changed = true
			if !dryRun && climateOn {
				go func(vid string, useDefrost bool) {
					cctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
					defer cancel()
					if useDefrost {
						_, _ = e.SendVehicleCommand(cctx, vid, "defrost_off", nil, "klimaplan")
					}
					_, _ = e.SendVehicleCommand(cctx, vid, "climate_off", nil, "klimaplan")
				}(v.ID, cp.Defrost)
			}
			if haSlug != "" && e.ha.Load() != nil {
				e.ha.Load().WriteClimateRuntimeHA(ctx, haSlug, cp.LastGoalUnix, 0, cp.OnceUnix, cp.StatusText)
			}
		}
	}

	// 2. Start forvarmning når vi rammer [start, goal)
	if cp.ActiveGoalAt != "" && cp.ActiveStartAt != "" {
		goalT, err1 := time.Parse(time.RFC3339, cp.ActiveGoalAt)
		startT, err2 := time.Parse(time.RFC3339, cp.ActiveStartAt)
		if err1 == nil && err2 == nil {
			goalUnix := goalT.Unix()
			if nowUnix >= startT.Unix() && nowUnix < goalUnix && abs64(cp.LastGoalUnix-goalUnix) >= 60 {
				socVal := 100.0
				if v.Soc != nil {
					socVal = *v.Soc
				}
				skipReason := ""
				if isDriving {
					skipReason = "bilen kører allerede"
				} else if !isHome && !cp.AllowAway {
					skipReason = "bilen er ikke hjemme"
				} else if !v.Plugged && socVal < float64(cp.MinBatteryPct) {
					skipReason = fmt.Sprintf("batteri %.0f%% er under grænsen (%d%%)", socVal, cp.MinBatteryPct)
				}

				cp.LastGoalUnix = goalUnix
				changed = true
				if skipReason != "" {
					cp.StatusText = fmt.Sprintf("Sprang over kl. %s – %s", nowLocal.Format("15:04"), skipReason)
					if haSlug != "" && e.ha.Load() != nil {
						e.ha.Load().WriteClimateRuntimeHA(ctx, haSlug, cp.LastGoalUnix, 0, cp.OnceUnix, cp.StatusText)
					}
				} else {
					cp.StopAtUnix = goalUnix + int64(cp.StopAfterMin)*60
					if cp.ActiveKind == "once" {
						cp.OnceUnix = 0
						cp.OnceAt = ""
					}
					cp.StatusText = fmt.Sprintf("Forvarmer til %.1f°C (klar kl. %s)", cp.TempC, goalT.In(e.loc).Format("15:04"))
					if !dryRun {
						go func(vid string, temp float64, defrost bool) {
							cctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
							defer cancel()
							_, _ = e.SendVehicleCommand(cctx, vid, "set_temps", map[string]any{"temp": temp}, "klimaplan")
							if defrost {
								_, _ = e.SendVehicleCommand(cctx, vid, "defrost_on", nil, "klimaplan")
							} else {
								_, _ = e.SendVehicleCommand(cctx, vid, "climate_on", nil, "klimaplan")
							}
						}(v.ID, cp.TempC, cp.Defrost)
					}
					if haSlug != "" && e.ha.Load() != nil {
						e.ha.Load().WriteClimateRuntimeHA(ctx, haSlug, cp.LastGoalUnix, cp.StopAtUnix, cp.OnceUnix, cp.StatusText)
					}
				}
			}
		}
	}

	if changed || !recentLocal {
		e.saveStoredClimatePlan(v.ID, cp)
	}
	cp = ComputeNextClimateGoal(cp, nowLocal, e.loc)
	return &cp
}

func anyInt64(v any) int64 {
	switch x := v.(type) {
	case int:
		return int64(x)
	case int64:
		return x
	case float64:
		return int64(math.Round(x))
	case json.Number:
		n, _ := x.Int64()
		return n
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n
	default:
		return 0
	}
}

func anyFloat64(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case json.Number:
		f, _ := x.Float64()
		return f
	case string:
		f, _ := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(x), ",", "."), 64)
		return f
	default:
		return 0
	}
}
