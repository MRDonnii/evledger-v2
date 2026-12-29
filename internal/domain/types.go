package domain

import (
	"strings"
	"time"
)

// ChargeMode er bilens aktive ladetilstand.
type ChargeMode string

const (
	ModeSmart         ChargeMode = "smart"
	ModeSolarCheapest ChargeMode = "solar_cheapest"
	ModeSolar         ChargeMode = "solar"
	ModePriceCap      ChargeMode = "price_cap"
	ModeNow           ChargeMode = "now"
	ModePause         ChargeMode = "pause"
	ModeOff           ChargeMode = "off"
	ModeManual        ChargeMode = "manual"
)

// ChargerState er ladeboksens normaliserede fysiske tilstand.
type ChargerState string

const (
	ChargerDisconnected ChargerState = "disconnected"
	ChargerConnected    ChargerState = "connected"
	ChargerReady        ChargerState = "ready"
	ChargerCharging     ChargerState = "charging"
	ChargerPaused       ChargerState = "paused"
	ChargerComplete     ChargerState = "complete"
	ChargerFault        ChargerState = "fault"
	ChargerOffline      ChargerState = "offline"
	ChargerUnknown      ChargerState = "unknown"
)

// Action er den ønskede styrekommando fra tilstandsmaskinen til CommandGovernor.
type Action string

const (
	ActionNone       Action = "none"
	ActionStart      Action = "start"
	ActionStop       Action = "stop"
	ActionSetCurrent Action = "set_current"
	ActionRestart    Action = "restart"
)

// User repræsenterer en konto med rolle (admin / family / guest).
type User struct {
	ID           string    `json:"id"`
	Username     string    `json:"username"`
	PasswordHash string    `json:"-"`
	Role         string    `json:"role"`
	DisplayName  string    `json:"display_name"`
	RFIDTag      string    `json:"rfid_tag,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	LastLogin    string    `json:"last_login,omitempty"`
}

// APIKey er en Bearer-nøgle til Home Assistant, iOS-app eller skrivebeskyttede AI-agenter.
type APIKey struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	KeyHash   string `json:"-"`
	Prefix    string `json:"prefix"`
	Role      string `json:"role"`
	CreatedAt string `json:"created_at"`
	LastUsed  string `json:"last_used,omitempty"`
}

// Vehicle er den typede bilkonfiguration + seneste kendte batteristatus.
type Vehicle struct {
	ID                   string     `json:"id"`
	Name                 string     `json:"name"`
	ModelKey             string     `json:"model_key"`
	ModelName            string     `json:"model_name"`
	BodyStyle            string     `json:"body_style"`
	CapacityKwh          float64    `json:"capacity_kwh"`
	Chemistry            string     `json:"chemistry"` // "lfp" | "nmc" | "nca"
	VIN                  string     `json:"vin,omitempty"`
	RFIDTag              string     `json:"rfid_tag,omitempty"`
	Priority             int        `json:"priority"`
	ChargeMode           ChargeMode `json:"charge_mode"`
	DefaultChargeMode    string     `json:"default_charge_mode,omitempty"`
	PlanStrategy         string     `json:"plan_strategy,omitempty"` // "daily" | "week_safe" | "week_cheapest"
	TargetSoc            float64    `json:"target_soc"`
	MinSoc               float64    `json:"min_soc"`
	SessionTargetSoc     *float64   `json:"session_target_soc,omitempty"`
	ReadyBy              string     `json:"ready_by"`
	PriceCap             float64    `json:"price_cap"`
	CheapPriceLimit      *float64   `json:"cheap_price_limit,omitempty"`
	BonusSoc             float64    `json:"bonus_soc"`
	LFPCalibrationDays   int        `json:"lfp_calibration_days"`
	WeekPlanEnabled      bool       `json:"week_plan_enabled"`
	WeekPlanJSON         string     `json:"week_plan_json,omitempty"`
	SmartDaysJSON        string     `json:"smart_days_json,omitempty"`
	OneTimeDeadline      string     `json:"one_time_deadline,omitempty"`
	OneTimeTargetSoc     *float64   `json:"one_time_target_soc,omitempty"`
	Soc                  *float64   `json:"soc"`
	RangeKm              *float64   `json:"range_km"`
	Plugged              bool       `json:"plugged"`
	Charging             bool       `json:"charging"`
	ImageURL             string     `json:"image_url,omitempty"`
	APIDriver            string     `json:"api_driver"`
	HAConfigJSON         string     `json:"ha_config_json,omitempty"`
	CommuteConfigJSON    string     `json:"commute_config_json,omitempty"`
	NotifyMorningReceipt bool       `json:"notify_morning_receipt"`
	NotifyEveningWarning bool       `json:"notify_evening_warning"`
	NotifyCheapFill      bool       `json:"notify_cheap_fill"`
	LastAPISync          string     `json:"last_api_sync,omitempty"`
	SupportsCommands     bool       `json:"supports_commands"`
	Color                string     `json:"color,omitempty"`
}

// Circuit er en sikringsgruppe til dynamisk lastbalancering.
type Circuit struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	MaxCurrentA float64 `json:"max_current_a"`
	MaxPowerW   float64 `json:"max_power_w"`
	ParentID    string  `json:"parent_id,omitempty"`
	CreatedAt   string  `json:"created_at,omitempty"`
}

// SolarSite er en opsat solcelle-/husmåler (fx Shelly Pro 3EM, Fronius, HA-bridge).
type SolarSite struct {
	ID              string  `json:"id"`
	Name            string  `json:"name"`
	Driver          string  `json:"driver"`
	TemplateID      string  `json:"template_id,omitempty"`
	ConfigJSON      string  `json:"config_json,omitempty"`
	BatteryPriority string  `json:"battery_priority"`
	BatteryGridLock bool    `json:"battery_grid_lock"`
	CloudBufferS    int     `json:"cloud_buffer_s"`
	ExportPrice     float64 `json:"export_price"`
	Enabled         bool    `json:"enabled"`
	CreatedAt       string  `json:"created_at,omitempty"`
}

// VehicleDetails indeholder udvidet live-tilstand fra Tesla Owner/Fleet API eller HA (døre, bagagerum, klima, sæder, TPMS, software).
type VehicleDetails struct {
	// Åbninger & karosseri
	DoorFL          bool   `json:"door_fl,omitempty"`
	DoorFR          bool   `json:"door_fr,omitempty"`
	DoorRL          bool   `json:"door_rl,omitempty"`
	DoorRR          bool   `json:"door_rr,omitempty"`
	FrunkOpen       bool   `json:"frunk_open,omitempty"`
	TrunkOpen       bool   `json:"trunk_open,omitempty"`
	WindowFL        bool   `json:"window_fl,omitempty"`
	WindowFR        bool   `json:"window_fr,omitempty"`
	WindowRL        bool   `json:"window_rl,omitempty"`
	WindowRR        bool   `json:"window_rr,omitempty"`
	ChargePortOpen  bool   `json:"charge_port_open,omitempty"`
	ChargePortLatch string `json:"charge_port_latch,omitempty"`

	// Klima, varme & sæder
	PassengerTempC      *float64 `json:"passenger_temp_c,omitempty"`
	ClimateKeeper       string   `json:"climate_keeper,omitempty"` // "off" | "on" | "dog" | "camp"
	Preconditioning     bool     `json:"preconditioning,omitempty"`
	BatteryHeater       bool     `json:"battery_heater,omitempty"`
	FrontDefrost        bool     `json:"front_defrost,omitempty"`
	RearDefrost         bool     `json:"rear_defrost,omitempty"`
	BioweaponMode       bool     `json:"bioweapon_mode,omitempty"`
	CabinOverheat       string   `json:"cabin_overheat,omitempty"` // "off" | "no_fan" | "on"
	FanStatus           int      `json:"fan_status,omitempty"`
	SeatHeaterFL        int      `json:"seat_heater_fl,omitempty"`
	SeatHeaterFR        int      `json:"seat_heater_fr,omitempty"`
	SeatHeaterRL        int      `json:"seat_heater_rl,omitempty"`
	SeatHeaterRC        int      `json:"seat_heater_rc,omitempty"`
	SeatHeaterRR        int      `json:"seat_heater_rr,omitempty"`
	AutoSeatFL          bool     `json:"auto_seat_fl,omitempty"`
	AutoSeatFR          bool     `json:"auto_seat_fr,omitempty"`
	SteeringWheelHeater bool     `json:"steering_wheel_heater,omitempty"`

	// Dæktryk (TPMS i bar)
	TpmsFL     *float64 `json:"tpms_fl,omitempty"`
	TpmsFR     *float64 `json:"tpms_fr,omitempty"`
	TpmsRL     *float64 `json:"tpms_rl,omitempty"`
	TpmsRR     *float64 `json:"tpms_rr,omitempty"`
	TpmsWarnFL bool     `json:"tpms_warn_fl,omitempty"`
	TpmsWarnFR bool     `json:"tpms_warn_fr,omitempty"`
	TpmsWarnRL bool     `json:"tpms_warn_rl,omitempty"`
	TpmsWarnRR bool     `json:"tpms_warn_rr,omitempty"`

	// Opladning, sikkerhed & software
	ChargingAmps      *int     `json:"charging_amps,omitempty"`
	ChargingAmpsMax   *int     `json:"charging_amps_max,omitempty"`
	ChargerVoltage    *int     `json:"charger_voltage,omitempty"`
	ChargerPhases     *int     `json:"charger_phases,omitempty"`
	ChargeRateKmh     *float64 `json:"charge_rate_kmh,omitempty"`
	MinutesToFull     *int     `json:"minutes_to_full,omitempty"`
	ChargingState     string   `json:"charging_state,omitempty"` // Bilens egen melding: Charging, Complete, Stopped ...
	ChargeEnergyAdded *float64 `json:"charge_energy_added,omitempty"`
	ValetMode         bool     `json:"valet_mode,omitempty"`
	SpeedLimitActive  bool     `json:"speed_limit_active,omitempty"`
	SpeedLimitKmh     *float64 `json:"speed_limit_kmh,omitempty"`
	UserPresent       bool     `json:"user_present,omitempty"`
	CarVersion        string   `json:"car_version,omitempty"`
	SwUpdateStatus    string   `json:"sw_update_status,omitempty"`
	SwUpdateVersion   string   `json:"sw_update_version,omitempty"`
	SwUpdateDownload  int      `json:"sw_update_download_pct,omitempty"`
	SwUpdateInstall   int      `json:"sw_update_install_pct,omitempty"`
	FleetConnected    bool     `json:"fleet_connected,omitempty"`
}

// VehicleTelemetry er seneste målte live-telemetri for en bil (ren tabel i v2).
type VehicleTelemetry struct {
	VehicleID      string          `json:"vehicle_id"`
	Awake          bool            `json:"awake"`
	Locked         *bool           `json:"locked,omitempty"`
	ClimateOn      *bool           `json:"climate_on,omitempty"`
	SentryMode     *bool           `json:"sentry_mode,omitempty"`
	DefrostOn      *bool           `json:"defrost_on,omitempty"`
	InsideTempC    *float64        `json:"inside_temp_c,omitempty"`
	OutsideTempC   *float64        `json:"outside_temp_c,omitempty"`
	DriverTempC    *float64        `json:"driver_temp_c,omitempty"`
	OdometerKm     *float64        `json:"odometer_km,omitempty"`
	ShiftState     string          `json:"shift_state,omitempty"`
	SpeedKmh       *float64        `json:"speed_kmh,omitempty"`
	Latitude       *float64        `json:"latitude,omitempty"`
	Longitude      *float64        `json:"longitude,omitempty"`
	Heading        *float64        `json:"heading,omitempty"` // Kørselsretning i grader (0 = nord, 90 = øst)
	ChargeLimitSoc *float64        `json:"charge_limit_soc,omitempty"`
	ChargerPowerKw *float64        `json:"charger_power_kw,omitempty"`
	IsHome         *bool           `json:"is_home,omitempty"`
	LocationName   string          `json:"location_name,omitempty"`
	Details        *VehicleDetails `json:"details,omitempty"`
	UpdatedAt      string          `json:"updated_at"`
}

// IsDriving er sand når en vågen bil er i gear (D/R/N) eller ruller med mindst 2 km/t.
func (t *VehicleTelemetry) IsDriving() bool {
	if t == nil || !t.Awake {
		return false
	}
	switch strings.ToUpper(strings.TrimSpace(t.ShiftState)) {
	case "D", "R", "N":
		return true
	}
	return t.SpeedKmh != nil && *t.SpeedKmh >= 2
}

// Charger er en ladeboks (Zaptec, go-e, OCPP, HA-bridge, Simulator).
type Charger struct {
	ID                  string  `json:"id"`
	Name                string  `json:"name"`
	Driver              string  `json:"driver"`
	ConfigJSON          string  `json:"-"`
	MaxCurrentA         float64 `json:"max_current"`
	MinCurrentA         float64 `json:"min_current"`
	Phases              int     `json:"phases"`
	SupportsPhaseSwitch bool    `json:"supports_phase_switch"`
	MainFuseA           float64 `json:"main_fuse_a"`
	ActiveVehicleID     string  `json:"active_vehicle_id,omitempty"`
	CircuitID           string  `json:"circuit_id,omitempty"`
	Enabled             bool    `json:"enabled"`
}

// ChargerTelemetry er realtidsmåling fra ladeboks-actor.
type ChargerTelemetry struct {
	ChargerID    string       `json:"charger_id"`
	State        ChargerState `json:"state"`
	Online       bool         `json:"online"`
	PowerW       float64      `json:"power_w"`
	CurrentA     float64      `json:"current_a"`
	ActivePhases int          `json:"active_phases"`
	EnergyKwh    float64      `json:"energy_kwh"`
	RFIDTag      string       `json:"rfid_tag,omitempty"`
	FaultCode    string       `json:"fault_code,omitempty"`
	FaultMessage string       `json:"fault_message,omitempty"`
	UpdatedAt    time.Time    `json:"updated_at"`
}

// PriceSlot er ét 15-minutters elpris-interval (inkl. moms og nettarif).
type PriceSlot struct {
	Start     time.Time `json:"start"`
	End       time.Time `json:"end"`
	Price     float64   `json:"price"`
	Estimated bool      `json:"estimated"`
	CO2       *float64  `json:"co2,omitempty"`
}

// PlanBlock er én sammenhængende, planlagt ladeblok (færrest mulige start/stop).
type PlanBlock struct {
	Start     time.Time `json:"start"`
	End       time.Time `json:"end"`
	Kwh       float64   `json:"kwh"`
	Cost      float64   `json:"cost"`
	Kw        float64   `json:"kw"`
	Amps      int       `json:"amps"`
	Throttled bool      `json:"throttled"`
}

// RateBand er den lærte ladeeffekt i ét SoC-bånd (0-50, 50-80, 80-90, 90-100).
type RateBand struct {
	Band    int     `json:"band"`
	Kw      float64 `json:"kw"`
	Samples int     `json:"samples"`
}

// ChargeSession er en afsluttet (eller igangværende) opladning i regnskabet.
type ChargeSession struct {
	ID            string   `json:"id"`
	VehicleID     string   `json:"vehicle_id"`
	VehicleName   string   `json:"vehicle_name"`
	ChargerID     string   `json:"charger_id,omitempty"`
	ChargerName   string   `json:"charger_name,omitempty"`
	Kind          string   `json:"kind"` // "home" | "public" | "guest"
	StartedAt     string   `json:"started_at"`
	EndedAt       string   `json:"ended_at,omitempty"`
	Kwh           float64  `json:"kwh"`
	Cost          float64  `json:"cost"`
	Currency      string   `json:"currency"`
	SolarSharePct float64  `json:"solar_share_pct"`
	StartSoc      *float64 `json:"start_soc,omitempty"`
	EndSoc        *float64 `json:"end_soc,omitempty"`
	LocationName  string   `json:"location_name,omitempty"`
	Note          string   `json:"note,omitempty"`
}

// Trip er en registreret køretur i kørebogen.
type Trip struct {
	ID              string   `json:"id"`
	VehicleID       string   `json:"vehicle_id"`
	VehicleName     string   `json:"vehicle_name"`
	StartedAt       string   `json:"started_at"`
	EndedAt         string   `json:"ended_at,omitempty"`
	DistanceKm      float64  `json:"distance_km"`
	StartOdometerKm *float64 `json:"start_odometer_km,omitempty"`
	EndOdometerKm   *float64 `json:"end_odometer_km,omitempty"`
	StartSoc        *float64 `json:"start_soc,omitempty"`
	EndSoc          *float64 `json:"end_soc,omitempty"`
	OutsideTempC    *float64 `json:"outside_temp_c,omitempty"`
	Business        bool     `json:"business"`
	Purpose         string   `json:"purpose,omitempty"`
	StartLat        *float64 `json:"start_lat,omitempty"`
	StartLon        *float64 `json:"start_lon,omitempty"`
	EndLat          *float64 `json:"end_lat,omitempty"`
	EndLon          *float64 `json:"end_lon,omitempty"`
	// Route er kørt vej som [lat, lon]. Hentes kun til kortet og findes kun for ture, serveren selv har fulgt.
	Route [][]float64 `json:"route,omitempty"`
}

// EventLogEntry er én revisionslinje i hændelsesloggen (kommando, grund, resultat, dry-run).
type EventLogEntry struct {
	ID        int64  `json:"id"`
	Timestamp string `json:"timestamp"`
	Category  string `json:"category"` // "charge" | "governor" | "dry_run" | "ocpp" | "system" | "vehicle"
	Severity  string `json:"severity"` // "info" | "warn" | "error"
	EntityID  string `json:"entity_id,omitempty"`
	Message   string `json:"message"`
	Reason    string `json:"reason,omitempty"`
	Result    string `json:"result,omitempty"`
}

// ActivityView er server-beregnet status til alle klienter (Web, iOS, HA) — nul duplikering!
type ActivityView struct {
	Code       string `json:"code"`  // driving | charging | waiting_cheap | finished | plugged_idle | parked_home | parked_away | sleeping | offline
	Label      string `json:"label"` // Fuld dansk tekst, fx "Venter · kl. 03:00"
	ShortLabel string `json:"short_label"`
	Tone       string `json:"tone"` // emerald | cyan | amber | danger | muted
}

// ChartPoint er ét server-beregnet grafpunkt (pris + farve + planlagt + Tryg/Billigst + SoC-kurve).
type ChartPoint struct {
	Start        time.Time `json:"start"`
	End          time.Time `json:"end"`
	Label        string    `json:"label"`
	Price        float64   `json:"price"`
	Tier         string    `json:"tier"` // "cheap" | "mid" | "expensive"
	Estimated    bool      `json:"estimated"`
	IsPlanned    bool      `json:"is_planned"`
	IsThrottled  bool      `json:"is_throttled"`
	IsCheapest   bool      `json:"is_cheapest"`
	IsSafe       bool      `json:"is_safe"`
	ProjectedSoc float64   `json:"projected_soc"`
}

// ChargeReport er "Bilen er færdig"-kvitteringen for seneste ladning.
type ChargeReport struct {
	SessionID   string   `json:"session_id"`
	VehicleName string   `json:"vehicle_name"`
	StartedAt   string   `json:"started_at"`
	FinishedAt  string   `json:"finished_at"`
	SocStart    *float64 `json:"soc_start,omitempty"`
	SocEnd      *float64 `json:"soc_end,omitempty"`
	Kwh         float64  `json:"kwh"`
	Cost        float64  `json:"cost"`
	AvgPrice    float64  `json:"avg_price"`
	SavedKr     float64  `json:"saved_kr"`
	Currency    string   `json:"currency"`
}

// AssistantSuggestion er Lade-assistentens forslag (sammenhængende billigste vindue / Tryg vs Billigst).
type AssistantSuggestion struct {
	Kind           string  `json:"kind"` // "wait_cheap" | "cheap_fill" | "charge_tonight"
	Headline       string  `json:"headline"`
	Detail         string  `json:"detail"`
	BestWindowText string  `json:"best_window_text"`
	BestPrice      float64 `json:"best_price"`
	SafeWindowText string  `json:"safe_window_text,omitempty"`
	SafePrice      float64 `json:"safe_price,omitempty"`
	SavingsKr      float64 `json:"savings_kr"`
	CanWaitDays    int     `json:"can_wait_days"`
	LFPTip         string  `json:"lfp_tip,omitempty"`
	NightKey       string  `json:"night_key,omitempty"`
}

// CheckFinding er et sundhedstjek-punkt med klar forklaring og evt. auto-fix.
type CheckFinding struct {
	ID       string `json:"id"`
	Severity string `json:"severity"` // "ok" | "info" | "warning" | "error"
	Title    string `json:"title"`
	Detail   string `json:"detail"`
	CanFix   bool   `json:"can_fix"`
}

// ClimatePlan beskriver bilens engangs- og uge-klimaplan (forvarmning/afkøling før afgang,
// synkroniseret 2-vejs med Home Assistant input_*.*_klar_kl_* og udført direkte via EV Ledger).
type ClimatePlan struct {
	OnceAt        string  `json:"once_at,omitempty"`
	OnceUnix      int64   `json:"once_unix,omitempty"`
	WeeklyEnabled bool    `json:"weekly_enabled"`
	WeeklyTime    string  `json:"weekly_time"`
	WeeklyDays    []int   `json:"weekly_days"`
	TempC         float64 `json:"temp_c"`
	LeadMinutes   int     `json:"lead_minutes"`
	StopAfterMin  int     `json:"stop_after_minutes"`
	MinBatteryPct int     `json:"min_battery_pct"`
	AllowAway     bool    `json:"allow_away"`
	HoldBattery   bool    `json:"hold_battery"`
	Defrost       bool    `json:"defrost"`
	StatusText    string  `json:"status_text,omitempty"`
	ActiveKind    string  `json:"active_kind,omitempty"` // "once" | "weekly" | ""
	ActiveGoalAt  string  `json:"active_goal_at,omitempty"`
	ActiveStartAt string  `json:"active_start_at,omitempty"`
	HASynced      bool    `json:"ha_synced"`
	LastGoalUnix  int64   `json:"last_goal_unix,omitempty"`
	StopAtUnix    int64   `json:"stop_at_unix,omitempty"`
}

// Status er den ene sætning om ladningen, som web, telefon og Home Assistant alle viser.
type Status struct {
	Code   string `json:"code"`
	Text   string `json:"text"`   // Færdig dansk sætning
	Button string `json:"button"` // Den knap, der lyser: smart | now | stop | manual | "" (ingen)
}

// VehicleView samler bil + telemetri + plan + server-beregnet aktivitet + graf i én skarp kontrakt.
type VehicleView struct {
	Vehicle          Vehicle              `json:"vehicle"`
	Telemetry        *VehicleTelemetry    `json:"telemetry,omitempty"`
	ClimatePlan      *ClimatePlan         `json:"climate_plan,omitempty"`
	ActiveTripRoute  [][]float64          `json:"active_trip_route,omitempty"` // [lat, lon] for den igangværende tur
	Activity         ActivityView         `json:"activity"`
	Status           Status               `json:"status"`
	EffectiveTarget  float64              `json:"effective_target_soc"`
	Deadline         string               `json:"deadline,omitempty"`
	ChargeNow        bool                 `json:"charge_now"`
	PlanPowerKw      float64              `json:"plan_power_kw"`
	PlanPowerLearned bool                 `json:"plan_power_learned"`
	PlannedKwh       float64              `json:"planned_kwh"`
	PlannedCost      float64              `json:"planned_cost"`
	Blocks           []PlanBlock          `json:"blocks"`
	ShadowDecision   string               `json:"shadow_decision,omitempty"`
	ChargeReport     *ChargeReport        `json:"charge_report,omitempty"`
	Assistant        *AssistantSuggestion `json:"assistant,omitempty"`
	Chart            []ChartPoint         `json:"chart"`
}

// ChargerView er live status for en ladeboks.
type ChargerView struct {
	Charger           Charger          `json:"charger"`
	Telemetry         ChargerTelemetry `json:"telemetry"`
	ActiveVehicleName string           `json:"active_vehicle_name,omitempty"`
	Status            Status           `json:"status"`
	StatusExplain     string           `json:"status_explain"`
	ShadowAction      string           `json:"shadow_action,omitempty"`
	DryRun            bool             `json:"dry_run"`
}

// SiteSummary er live hus-/net-/sol-overblik.
type SiteSummary struct {
	Online        bool    `json:"online"`
	HasSolar      bool    `json:"has_solar"`
	HasBattery    bool    `json:"has_battery"`
	GridW         float64 `json:"grid_w"`
	PVW           float64 `json:"pv_w"`
	HouseW        float64 `json:"house_w"`
	ChargerTotalW float64 `json:"charger_total_w"`
	SurplusW      float64 `json:"surplus_w"`
}

// GuestChargeState beskriver en aktiv gæsteladning på en ladeboks (separat fra ejerens biler og regnskab).
type GuestChargeState struct {
	Active           bool     `json:"active"`
	ChargerID        string   `json:"charger_id,omitempty"`
	ChargerName      string   `json:"charger_name,omitempty"`
	GuestName        string   `json:"guest_name,omitempty"`
	StartedAt        string   `json:"started_at,omitempty"`
	StartedBy        string   `json:"started_by,omitempty"`
	Amps             int      `json:"amps,omitempty"`
	MaxKwh           *float64 `json:"max_kwh,omitempty"`
	PriceOverride    *float64 `json:"price_override,omitempty"`
	AutoStopOnUnplug bool     `json:"auto_stop_on_unplug"`
	KwhDelivered     float64  `json:"kwh_delivered"`
	CostAccrued      float64  `json:"cost_accrued"`
	Currency         string   `json:"currency,omitempty"`
	PowerKw          float64  `json:"power_kw"`
	SeenPlugged      bool     `json:"-"`
}

// DashboardState er den komplette, versionsstyrede v2 API-kontrakt (/api/v2/state).
type DashboardState struct {
	Version       string            `json:"version"`
	UpdatedAt     string            `json:"updated_at"`
	DryRun        bool              `json:"dry_run"`
	Currency      string            `json:"currency"`
	PriceSource   string            `json:"price_source"`
	PriceNow      *float64          `json:"price_now"`
	PriceMin24h   *float64          `json:"price_min_24h"`
	PriceMax24h   *float64          `json:"price_max_24h"`
	PriceAvg24h   *float64          `json:"price_avg_24h"`
	HAConnected   bool              `json:"ha_connected"`
	OCPPPort      int               `json:"ocpp_port"`
	OCPPConnected []string          `json:"ocpp_connected"`
	Site          SiteSummary       `json:"site"`
	Guest         *GuestChargeState `json:"guest,omitempty"`
	Vehicles      []VehicleView     `json:"vehicles"`
	Chargers      []ChargerView     `json:"chargers"`
	Checks        []CheckFinding    `json:"checks"`
}

// MonthSummary bruges i Regnskab-oversigten.
type MonthSummary struct {
	Month      string  `json:"month"`
	Sessions   int     `json:"sessions"`
	Kwh        float64 `json:"kwh"`
	Cost       float64 `json:"cost"`
	AvgPrice   float64 `json:"avg_price"`
	DistanceKm float64 `json:"distance_km"`
}

// HistoryOverview er samlet statistik over alle sessioner & ture.
type HistoryOverview struct {
	SessionsCount  int            `json:"sessions_count"`
	TotalKwh       float64        `json:"total_kwh"`
	TotalCost      float64        `json:"total_cost"`
	AvgPricePerKwh float64        `json:"avg_price_per_kwh"`
	TripsCount     int            `json:"trips_count"`
	TotalKm        float64        `json:"total_km"`
	RefundEnabled  bool           `json:"refund_enabled"`
	RefundRateKr   float64        `json:"refund_rate_kr"`
	Months         []MonthSummary `json:"months"`
}
