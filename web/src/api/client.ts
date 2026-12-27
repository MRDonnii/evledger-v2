export type ChargeMode = "smart" | "solar_cheapest" | "solar" | "price_cap" | "now" | "pause" | "off" | "manual";

export interface User {
  id: string;
  username: string;
  role: string;
  display_name: string;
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
  charge_mode: ChargeMode;
  target_soc: number;
  min_soc: number;
  session_target_soc?: number | null;
  ready_by: string;
  price_cap: number;
  week_plan_enabled: boolean;
  one_time_deadline?: string;
  one_time_target_soc?: number | null;
  soc: number | null;
  range_km: number | null;
  plugged: boolean;
  charging: boolean;
  image_url?: string;
  api_driver: string;
  last_api_sync?: string;
  supports_commands: boolean;
  color?: string;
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
  charge_limit_soc?: number | null;
  charger_power_kw?: number | null;
  is_home?: boolean | null;
  location_name?: string;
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

export interface VehicleView {
  vehicle: Vehicle;
  telemetry?: VehicleTelemetry | null;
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

export interface ChargerView {
  charger: {
    id: string;
    name: string;
    driver: string;
    max_current: number;
    min_current: number;
    phases: number;
    supports_phase_switch: boolean;
    main_fuse_a: number;
    active_vehicle_id?: string;
    enabled: boolean;
  };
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
  patchVehicle: (id: string, body: Record<string, unknown>) =>
    req<Vehicle>(`/api/v2/vehicles/${encodeURIComponent(id)}`, { method: "PATCH", body: JSON.stringify(body) }),
  vehicleCommand: (id: string, command: string, params: Record<string, unknown> = {}) =>
    req<{ ok: boolean; dry_run?: boolean; message?: string }>(`/api/v2/vehicles/${encodeURIComponent(id)}/command`, {
      method: "POST",
      body: JSON.stringify({ command, params }),
    }),
  sessions: (limit = 200) => req<ChargeSession[]>(`/api/v2/sessions?limit=${limit}`),
  trips: (limit = 200) => req<Trip[]>(`/api/v2/trips?limit=${limit}`),
  patchTrip: (id: string, business: boolean, purpose = "") =>
    req<{ ok: boolean }>(`/api/v2/trips/${encodeURIComponent(id)}`, {
      method: "PATCH",
      body: JSON.stringify({ business, purpose }),
    }),
  history: () => req<HistoryOverview>("/api/v2/history"),
  logs: (limit = 150) => req<EventLogEntry[]>(`/api/v2/logs?limit=${limit}`),
  settings: () => req<Record<string, string>>("/api/v2/settings"),
  patchSettings: (body: Record<string, unknown>) =>
    req<{ ok: boolean }>("/api/v2/settings", { method: "PATCH", body: JSON.stringify(body) }),
  apiKeys: () => req<APIKey[]>("/api/v2/api-keys"),
  createApiKey: (name: string, role: string) =>
    req<{ id: string; name: string; prefix: string; role: string; api_key: string }>("/api/v2/api-keys", {
      method: "POST",
      body: JSON.stringify({ name, role }),
    }),
  deleteApiKey: (id: string) => req<{ ok: boolean }>(`/api/v2/api-keys/${encodeURIComponent(id)}`, { method: "DELETE" }),
  backupNow: () => req<{ ok: boolean; file: string }>("/api/v2/backup/now", { method: "POST" }),
};
