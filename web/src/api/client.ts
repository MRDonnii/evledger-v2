export type ChargeMode = "smart" | "solar_cheapest" | "solar" | "price_cap" | "now" | "pause" | "off" | "manual";

export interface User {
  id: string;
  username: string;
  role: string;
  display_name: string;
  rfid_tag?: string;
  created_at?: string;
  last_login?: string;
}

export interface AuthMe {
  setup_required: boolean;
  user: User | null;
}

export interface APIKey {
  id: string;
  name: string;
  prefix: string;
  role: string;
  created_at: string;
  last_used?: string;
}

export interface Vehicle {
  id: string;
  name: string;
  model_key: string;
  model_name: string;
  body_style: string;
  capacity_kwh: number;
  chemistry: string;
  vin?: string;
  rfid_tag?: string;
  priority: number;
  charge_mode: ChargeMode;
  default_charge_mode?: string;
  plan_strategy?: string;
  target_soc: number;
  min_soc: number;
  session_target_soc?: number | null;
  ready_by: string;
  price_cap: number;
  cheap_price_limit?: number | null;
  bonus_soc: number;
  lfp_calibration_days: number;
  week_plan_enabled: boolean;
  week_plan_json?: string;
  smart_days_json?: string;
  one_time_deadline?: string;
  one_time_target_soc?: number | null;
  soc: number | null;
  range_km: number | null;
  plugged: boolean;
  charging: boolean;
  image_url?: string;
  api_driver: string;
  ha_config_json?: string;
  commute_config_json?: string;
  notify_morning_receipt: boolean;
  notify_evening_warning: boolean;
  notify_cheap_fill: boolean;
  last_api_sync?: string;
  supports_commands: boolean;
  color?: string;
}

export interface Circuit {
  id: string;
  name: string;
  max_current_a: number;
  max_power_w: number;
  parent_id?: string;
  created_at?: string;
}

export interface SolarSite {
  id: string;
  name: string;
  driver: string;
  template_id?: string;
  config_json?: string;
  battery_priority: string;
  battery_grid_lock: boolean;
  cloud_buffer_s: number;
  export_price: number;
  enabled: boolean;
  created_at?: string;
}

export interface BackupFile {
  name: string;
  size: number;
  mod_time: string;
}

export interface StromligningCompany {
  id: string;
  name: string;
  company: string;
  surcharge_kr: number;
  subscription_kr: number;
  price_area?: string;
}

export interface StromligningDiscoverResult {
  postal: string;
  city: string;
  lat: string;
  lon: string;
  price_area: string;
  supplier: string;
  companies: StromligningCompany[];
}

export interface SelftestResult {
  ok: boolean;
  items: { name: string; ok: boolean; detail: string }[];
}

export interface RemoteAccessStatus {
  tailscale_state_present: boolean;
  enabled: boolean;
  hostname: string;
  public_url: string;
  remote_public_url: string;
}

export interface VehicleDetails {
  door_fl?: boolean;
  door_fr?: boolean;
  door_rl?: boolean;
  door_rr?: boolean;
  frunk_open?: boolean;
  trunk_open?: boolean;
  window_fl?: boolean;
  window_fr?: boolean;
  window_rl?: boolean;
  window_rr?: boolean;
  charge_port_open?: boolean;
  charge_port_latch?: string;

  passenger_temp_c?: number | null;
  climate_keeper?: string; // "off" | "on" | "dog" | "camp"
  preconditioning?: boolean;
  battery_heater?: boolean;
  front_defrost?: boolean;
  rear_defrost?: boolean;
  bioweapon_mode?: boolean;
  cabin_overheat?: string; // "off" | "no_fan" | "on"
  fan_status?: number;
  seat_heater_fl?: number;
  seat_heater_fr?: number;
  seat_heater_rl?: number;
  seat_heater_rc?: number;
  seat_heater_rr?: number;
  auto_seat_fl?: boolean;
  auto_seat_fr?: boolean;
  steering_wheel_heater?: boolean;

  tpms_fl?: number | null;
  tpms_fr?: number | null;
  tpms_rl?: number | null;
  tpms_rr?: number | null;
  tpms_warn_fl?: boolean;
  tpms_warn_fr?: boolean;
  tpms_warn_rl?: boolean;
  tpms_warn_rr?: boolean;

  charging_amps?: number | null;
  charging_amps_max?: number | null;
  charger_voltage?: number | null;
  charger_phases?: number | null;
  charge_rate_kmh?: number | null;
  minutes_to_full?: number | null;
  charge_energy_added?: number | null;
  valet_mode?: boolean;
  speed_limit_active?: boolean;
  speed_limit_kmh?: number | null;
  user_present?: boolean;
  car_version?: string;
  sw_update_status?: string;
  sw_update_version?: string;
  sw_update_download_pct?: number;
  sw_update_install_pct?: number;
  fleet_connected?: boolean;
}

export interface VehicleTelemetry {
  vehicle_id: string;
  awake: boolean;
  locked?: boolean | null;
  climate_on?: boolean | null;
  sentry_mode?: boolean | null;
  defrost_on?: boolean | null;
  inside_temp_c?: number | null;
  outside_temp_c?: number | null;
  driver_temp_c?: number | null;
  odometer_km?: number | null;
  shift_state?: string;
  speed_kmh?: number | null;
  latitude?: number | null;
  longitude?: number | null;
  /** Kørselsretning i grader (0 = nord, 90 = øst) */
  heading?: number | null;
  charge_limit_soc?: number | null;
  charger_power_kw?: number | null;
  is_home?: boolean | null;
  location_name?: string;
  details?: VehicleDetails | null;
  updated_at: string;
}

export interface ActivityView {
  code: string;
  label: string;
  short_label: string;
  tone: "emerald" | "cyan" | "amber" | "danger" | "muted";
}

export interface PlanBlock {
  start: string;
  end: string;
  kwh: number;
  cost: number;
  kw: number;
  amps: number;
  throttled: boolean;
}

export interface ChartPoint {
  start: string;
  end: string;
  label: string;
  price: number;
  tier: "cheap" | "mid" | "expensive";
  estimated: boolean;
  is_planned: boolean;
  is_throttled: boolean;
  is_cheapest: boolean;
  is_safe: boolean;
  projected_soc: number;
}

export interface ChargeReport {
  session_id: string;
  vehicle_name: string;
  started_at: string;
  finished_at: string;
  soc_start?: number | null;
  soc_end?: number | null;
  kwh: number;
  cost: number;
  avg_price: number;
  saved_kr: number;
  currency: string;
}

export interface AssistantSuggestion {
  kind: string;
  headline: string;
  detail: string;
  best_window_text: string;
  best_price: number;
  safe_window_text?: string;
  safe_price?: number;
  savings_kr: number;
  can_wait_days: number;
  lfp_tip?: string;
}

export interface ClimatePlan {
  once_at?: string;
  once_unix?: number;
  weekly_enabled: boolean;
  weekly_time: string;
  weekly_days: number[];
  temp_c: number;
  lead_minutes: number;
  stop_after_minutes: number;
  min_battery_pct: number;
  allow_away: boolean;
  hold_battery: boolean;
  defrost: boolean;
  status_text?: string;
  active_kind?: "once" | "weekly" | "";
  active_goal_at?: string;
  active_start_at?: string;
  ha_synced: boolean;
}

export interface VehicleView {
  vehicle: Vehicle;
  telemetry?: VehicleTelemetry | null;
  climate_plan?: ClimatePlan | null;
  /** [lat, lon]-spor for den igangværende tur */
  active_trip_route?: [number, number][];
  activity: ActivityView;
  effective_target_soc: number;
  deadline?: string;
  charge_now: boolean;
  plan_power_kw: number;
  plan_power_learned: boolean;
  planned_kwh: number;
  planned_cost: number;
  blocks: PlanBlock[];
  shadow_decision?: string;
  charge_report?: ChargeReport | null;
  assistant?: AssistantSuggestion | null;
  chart: ChartPoint[];
}

export interface ChargerConfig {
  id: string;
  name: string;
  driver: string;
  max_current: number;
  min_current: number;
  phases: number;
  supports_phase_switch: boolean;
  main_fuse_a: number;
  active_vehicle_id?: string;
  circuit_id?: string;
  enabled: boolean;
}

export interface ChargerView {
  charger: ChargerConfig;
  telemetry: {
    charger_id: string;
    state: string;
    online: boolean;
    power_w: number;
    current_a: number;
    active_phases: number;
    energy_kwh: number;
    rfid_tag?: string;
    fault_message?: string;
    updated_at: string;
  };
  active_vehicle_name?: string;
  status_explain: string;
  shadow_action?: string;
  dry_run: boolean;
}

export interface CheckFinding {
  id: string;
  severity: "ok" | "info" | "warning" | "error";
  title: string;
  detail: string;
  can_fix: boolean;
}

export interface GuestChargeState {
  active: boolean;
  charger_id?: string;
  charger_name?: string;
  guest_name?: string;
  started_at?: string;
  started_by?: string;
  amps?: number;
  max_kwh?: number | null;
  price_override?: number | null;
  auto_stop_on_unplug: boolean;
  kwh_delivered: number;
  cost_accrued: number;
  currency?: string;
  power_kw: number;
}

export interface DashboardState {
  version: string;
  updated_at: string;
  dry_run: boolean;
  currency: string;
  price_source: string;
  price_now: number | null;
  price_min_24h: number | null;
  price_max_24h: number | null;
  price_avg_24h: number | null;
  ha_connected: boolean;
  ocpp_port: number;
  ocpp_connected: string[];
  site: {
    online: boolean;
    has_solar: boolean;
    has_battery: boolean;
    grid_w: number;
    pv_w: number;
    house_w: number;
    charger_total_w: number;
    surplus_w: number;
  };
  guest?: GuestChargeState | null;
  vehicles: VehicleView[];
  chargers: ChargerView[];
  checks: CheckFinding[];
}

export interface ChargeSession {
  id: string;
  vehicle_id: string;
  vehicle_name: string;
  charger_name?: string;
  kind: string;
  started_at: string;
  ended_at?: string;
  kwh: number;
  cost: number;
  currency: string;
  solar_share_pct: number;
  start_soc?: number | null;
  end_soc?: number | null;
  location_name?: string;
}

export interface Trip {
  id: string;
  vehicle_id: string;
  vehicle_name: string;
  started_at: string;
  ended_at?: string;
  distance_km: number;
  start_soc?: number | null;
  end_soc?: number | null;
  outside_temp_c?: number | null;
  business: boolean;
  purpose?: string;
}

export interface HistoryOverview {
  sessions_count: number;
  total_kwh: number;
  total_cost: number;
  avg_price_per_kwh: number;
  trips_count: number;
  total_km: number;
  refund_enabled: boolean;
  refund_rate_kr: number;
  months: {
    month: string;
    sessions: number;
    kwh: number;
    cost: number;
    avg_price: number;
    distance_km: number;
  }[];
}

export interface EventLogEntry {
  id: number;
  timestamp: string;
  category: string;
  severity: string;
  entity_id?: string;
  message: string;
  reason?: string;
  result?: string;
}

async function req<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, {
    credentials: "same-origin",
    headers: { "Content-Type": "application/json", ...(init?.headers || {}) },
    ...init,
  });
  const text = await res.text();
  let parsed: unknown = null;
  try {
    parsed = text ? JSON.parse(text) : null;
  } catch {
    parsed = null;
  }
  if (!res.ok) {
    const errMsg =
      (parsed as { detail?: string; error?: string } | null)?.detail ||
      (parsed as { error?: string } | null)?.error ||
      `HTTP ${res.status}`;
    throw new Error(errMsg);
  }
  return parsed as T;
}

export const api = {
  authMe: () => req<AuthMe>("/api/v2/auth/me"),
  login: (username: string, password: string) =>
    req<{ ok: boolean; user: User }>("/api/v2/auth/login", { method: "POST", body: JSON.stringify({ username, password }) }),
  setup: (username: string, password: string, display_name: string) =>
    req<{ ok: boolean; user: User }>("/api/v2/auth/setup", {
      method: "POST",
      body: JSON.stringify({ username, password, display_name }),
    }),
  logout: () => req<{ ok: boolean }>("/api/v2/auth/logout", { method: "POST" }),
  state: () => req<DashboardState>("/api/v2/state"),

  // Biler
  vehicles: () => req<Vehicle[]>("/api/v2/vehicles"),
  createVehicle: (body: Record<string, unknown>) =>
    req<Vehicle>("/api/v2/vehicles", { method: "POST", body: JSON.stringify(body) }),
  patchVehicle: (id: string, body: Record<string, unknown>) =>
    req<Vehicle>(`/api/v2/vehicles/${encodeURIComponent(id)}`, { method: "PATCH", body: JSON.stringify(body) }),
  deleteVehicle: (id: string) =>
    req<{ ok: boolean }>(`/api/v2/vehicles/${encodeURIComponent(id)}`, { method: "DELETE" }),
  syncVehicle: (id: string, wake = false) =>
    req<{ ok: boolean }>(`/api/v2/vehicles/${encodeURIComponent(id)}/sync`, {
      method: "POST",
      body: JSON.stringify({ wake }),
    }),
  vehicleCommand: (id: string, command: string, params: Record<string, unknown> = {}) =>
    req<{ ok: boolean; dry_run?: boolean; message?: string }>(`/api/v2/vehicles/${encodeURIComponent(id)}/command`, {
      method: "POST",
      body: JSON.stringify({ command, params }),
    }),
  getVehicleModel3D: (id: string) =>
    req<{
      exists: boolean;
      size?: number;
      updated_at?: string;
      model_url?: string;
      has_meta?: boolean;
      meta_url?: string;
      has_studio?: boolean;
      studio_url?: string;
    }>(`/api/v2/vehicles/${encodeURIComponent(id)}/model3d`),
  uploadVehicleModel3D: async (
    id: string,
    file: File,
  ): Promise<{
    ok: boolean;
    model_url: string;
    size: number;
    has_meta?: boolean;
    meta_url?: string;
    has_studio?: boolean;
    studio_url?: string;
  }> => {
    const fd = new FormData();
    fd.append("file", file);
    const res = await fetch(`/api/v2/vehicles/${encodeURIComponent(id)}/model3d`, {
      method: "POST",
      credentials: "include",
      body: fd,
    });
    const text = await res.text();
    const data = text ? JSON.parse(text) : {};
    if (!res.ok) throw new Error(data.error || `HTTP ${res.status}`);
    return data;
  },
  deleteVehicleModel3D: (id: string) =>
    req<{ ok: boolean }>(`/api/v2/vehicles/${encodeURIComponent(id)}/model3d`, { method: "DELETE" }),

  // Ladebokse
  chargers: () => req<ChargerConfig[]>("/api/v2/chargers"),
  createCharger: (body: Record<string, unknown>) =>
    req<ChargerConfig>("/api/v2/chargers", { method: "POST", body: JSON.stringify(body) }),
  patchCharger: (id: string, body: Record<string, unknown>) =>
    req<ChargerConfig>(`/api/v2/chargers/${encodeURIComponent(id)}`, { method: "PATCH", body: JSON.stringify(body) }),
  deleteCharger: (id: string) =>
    req<{ ok: boolean }>(`/api/v2/chargers/${encodeURIComponent(id)}`, { method: "DELETE" }),
  zaptecCommand: (id: string, command: string, value?: number) =>
    req<{ ok: boolean; message?: string }>(`/api/v2/chargers/${encodeURIComponent(id)}/zaptec/command`, {
      method: "POST",
      body: JSON.stringify(value !== undefined ? { command, value } : { command }),
    }),
  startGuestCharge: (body: {
    charger_id?: string;
    guest_name: string;
    amps?: number;
    max_kwh?: number | null;
    price_override?: number | null;
    auto_stop_on_unplug?: boolean;
  }) =>
    req<{ ok: boolean; guest: GuestChargeState }>("/api/v2/guest/start", {
      method: "POST",
      body: JSON.stringify(body),
    }),
  stopGuestCharge: () =>
    req<{ ok: boolean; session?: ChargeSession | null }>("/api/v2/guest/stop", {
      method: "POST",
    }),

  // Sikringsgrupper & Solceller/Målere
  circuits: () => req<Circuit[]>("/api/v2/circuits"),
  createCircuit: (body: { name: string; max_current_a: number; max_power_w?: number }) =>
    req<Circuit>("/api/v2/circuits", { method: "POST", body: JSON.stringify(body) }),
  deleteCircuit: (id: string) =>
    req<{ ok: boolean }>(`/api/v2/circuits/${encodeURIComponent(id)}`, { method: "DELETE" }),

  solarSites: () => req<SolarSite[]>("/api/v2/solar"),
  createSolarSite: (body: Record<string, unknown>) =>
    req<SolarSite>("/api/v2/solar", { method: "POST", body: JSON.stringify(body) }),
  patchSolarSite: (id: string, body: Record<string, unknown>) =>
    req<SolarSite>(`/api/v2/solar/${encodeURIComponent(id)}`, { method: "PATCH", body: JSON.stringify(body) }),
  deleteSolarSite: (id: string) =>
    req<{ ok: boolean }>(`/api/v2/solar/${encodeURIComponent(id)}`, { method: "DELETE" }),

  // Brugere
  users: () => req<User[]>("/api/v2/users"),
  createUser: (body: { username: string; password: string; role: string; display_name?: string; rfid_tag?: string }) =>
    req<User>("/api/v2/users", { method: "POST", body: JSON.stringify(body) }),
  patchUser: (id: string, body: { display_name?: string; role?: string; rfid_tag?: string; password?: string }) =>
    req<{ ok: boolean }>(`/api/v2/users/${encodeURIComponent(id)}`, { method: "PATCH", body: JSON.stringify(body) }),
  deleteUser: (id: string) =>
    req<{ ok: boolean }>(`/api/v2/users/${encodeURIComponent(id)}`, { method: "DELETE" }),

  // Regnskab, log & eksport
  sessions: (limit = 200) => req<ChargeSession[]>(`/api/v2/sessions?limit=${limit}`),
  trips: (limit = 200) => req<Trip[]>(`/api/v2/trips?limit=${limit}`),
  patchTrip: (id: string, business: boolean, purpose = "") =>
    req<{ ok: boolean }>(`/api/v2/trips/${encodeURIComponent(id)}`, {
      method: "PATCH",
      body: JSON.stringify({ business, purpose }),
    }),
  history: () => req<HistoryOverview>("/api/v2/history"),
  logs: (limit = 150) => req<EventLogEntry[]>(`/api/v2/logs?limit=${limit}`),

  // Indstillinger, Strømligning, HA, Notify, Selvtjek, Fjernadgang & Backup
  settings: () => req<Record<string, string>>("/api/v2/settings"),
  patchSettings: (body: Record<string, unknown>) =>
    req<Record<string, string>>("/api/v2/settings", { method: "PATCH", body: JSON.stringify(body) }),
  discoverStromligning: (postal: string) =>
    req<StromligningDiscoverResult>("/api/v2/prices/stromligning/discover", {
      method: "POST",
      body: JSON.stringify({ postal }),
    }),
  testHA: (ha_url: string, ha_token: string) =>
    req<{ ok: boolean; message: string }>("/api/v2/ha/test", {
      method: "POST",
      body: JSON.stringify({ ha_url, ha_token }),
    }),
  testNotify: (notify_targets: string) =>
    req<{ ok: boolean; sent: number; message: string }>("/api/v2/notify/test", {
      method: "POST",
      body: JSON.stringify({ notify_targets }),
    }),
  selftest: () => req<SelftestResult>("/api/v2/selftest", { method: "POST" }),
  remoteAccessStatus: () => req<RemoteAccessStatus>("/api/v2/remote-access/status"),

  apiKeys: () => req<APIKey[]>("/api/v2/api-keys"),
  createApiKey: (name: string, role: string) =>
    req<{ id: string; name: string; prefix: string; role: string; api_key: string }>("/api/v2/api-keys", {
      method: "POST",
      body: JSON.stringify({ name, role }),
    }),
  deleteApiKey: (id: string) => req<{ ok: boolean }>(`/api/v2/api-keys/${encodeURIComponent(id)}`, { method: "DELETE" }),

  backupList: () => req<BackupFile[]>("/api/v2/backup/list"),
  backupNow: () => req<{ ok: boolean; file: string }>("/api/v2/backup/now", { method: "POST" }),

  mapChargers: (params: {
    lat: number;
    lon: number;
    radius_km?: number;
    kind?: "all" | "supercharger" | "other";
    min_kw?: number;
    q?: string;
    limit?: number;
  }) => {
    const sp = new URLSearchParams({
      lat: params.lat.toFixed(5),
      lon: params.lon.toFixed(5),
      radius_km: String(params.radius_km ?? 25),
      kind: params.kind ?? "all",
      min_kw: String(params.min_kw ?? 0),
      q: params.q ?? "",
      limit: String(params.limit ?? 180),
    });
    return req<MapChargersResponse>(`/api/v2/map/chargers?${sp.toString()}`);
  },
  refreshMapChargers: () =>
    req<{ ok: boolean }>("/api/v2/map/chargers/refresh", { method: "POST" }),

  updateClimatePlan: (vehicleId: string, patch: Record<string, unknown>) =>
    req<{ ok: boolean; climate_plan: ClimatePlan }>(`/api/v2/vehicles/${encodeURIComponent(vehicleId)}/climate-plan`, {
      method: "POST",
      body: JSON.stringify(patch),
    }),
};

export interface MapChargerStation {
  id: string;
  kind: "supercharger" | "afir" | "osm" | string;
  name: string;
  operator?: string;
  address?: string;
  lat: number;
  lon: number;
  max_kw?: number | null;
  fast?: boolean;
  points?: number | null;
  connectors?: number | null;
  plugs?: string[];
  connector_groups?: { type: string; kw?: number; count: number }[];
  price?: number | null;
  price_normal?: number | null;
  price_fast?: number | null;
  start_fee?: number | null;
  day_range?: [number, number] | null;
  feed?: string;
  distance_km?: number;
}

export interface MapChargersResponse {
  stations: MapChargerStation[];
  total_in_radius: number;
  center_lat: number;
  center_lon: number;
  resolved_place?: string;
  currency: string;
  afir?: {
    sites: number;
    superchargers: number;
    loading: boolean;
  };
}
