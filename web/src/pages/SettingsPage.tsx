import { useCallback, useEffect, useMemo, useState } from "react";
import {
  Bell,
  Calendar,
  CheckCircle2,
  Coins,
  Copy,
  Database,
  Download,
  Globe,
  Home,
  KeyRound,
  Moon,
  Plus,
  Search,
  Shield,
  ShieldAlert,
  Sliders,
  Sun,
  Trash2,
  Users,
  Zap,
} from "lucide-react";
import {
  api,
  type APIKey,
  type BackupFile,
  type Circuit,
  type DashboardState,
  type RemoteAccessStatus,
  type SelftestResult,
  type SolarSite,
  type StromligningDiscoverResult,
  type User,
} from "../api/client";
import { ModalSheet } from "../components/ModalSheet";

interface Props {
  state: DashboardState;
  user: User;
  theme: "dark" | "light";
  onThemeChange: (t: "dark" | "light") => void;
  onToast: (msg: string, isError?: boolean) => void;
  onRefresh: () => void;
  onLogout: () => void;
}

type SubTab = "prices" | "schedule" | "control" | "economy" | "ha" | "users" | "system";

const INPUT_CLS =
  "w-full px-3.5 py-2.5 rounded-xl bg-[var(--surface-2)] border border-[var(--line)] text-sm min-h-[42px]";

const DAY_LABELS = ["Mandag", "Tirsdag", "Onsdag", "Torsdag", "Fredag", "Lørdag", "Søndag"];
const DAY_SHORT = ["Man", "Tir", "Ons", "Tor", "Fre", "Lør", "Søn"];

interface DayPlan {
  enabled: boolean;
  ready_by: string;
  target_soc: number;
}

interface CommuteConfig {
  enabled?: boolean;
  home_label?: string;
  home_address?: string;
  dest_label?: string;
  dest_address?: string;
  round_trip_km?: number;
  wh_per_km?: number;
  comfort_soc?: number;
  preheat_enabled?: boolean;
  rotation_mode?: string;
  days?: number[];
  [key: string]: unknown;
}

function asBool(v: string | undefined, fallback = false): boolean {
  if (v === undefined || v === "") return fallback;
  return v === "1" || v.toLowerCase() === "true";
}

function fmtBytes(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / (1024 * 1024)).toFixed(2)} MB`;
}

export function SettingsPage({ state, user, theme, onThemeChange, onToast, onRefresh, onLogout }: Props) {
  const isAdmin = user.role === "admin";
  const [sub, setSub] = useState<SubTab>(isAdmin ? "prices" : "system");

  // Globale indstillinger fra DB
  const [s, setS] = useState<Record<string, string>>({});
  const [loaded, setLoaded] = useState(false);
  const [saving, setSaving] = useState(false);

  // Strømligning opslag
  const [discovering, setDiscovering] = useState(false);
  const [discovered, setDiscovered] = useState<StromligningDiscoverResult | null>(null);
  const [companyFilter, setCompanyFilter] = useState("");

  // Ugeplan & Pendling pr. bil
  const [schedVehId, setSchedVehId] = useState(state.vehicles[0]?.vehicle.id || "");
  const [wpEnabled, setWpEnabled] = useState(false);
  const [wpDays, setWpDays] = useState<Record<string, DayPlan>>({});
  const [commute, setCommute] = useState<CommuteConfig>({});

  // Sikringsgrupper, Solceller, Selvtjek, Dry-Run modal
  const [circuits, setCircuits] = useState<Circuit[]>([]);
  const [newCirName, setNewCirName] = useState("");
  const [newCirAmps, setNewCirAmps] = useState("25");
  const [solarSites, setSolarSites] = useState<SolarSite[]>([]);
  const [newSolName, setNewSolName] = useState("");
  const [newSolDriver, setNewSolDriver] = useState("shelly_3em");
  const [newSolHost, setNewSolHost] = useState("");
  const [selftest, setSelftest] = useState<SelftestResult | null>(null);
  const [testingSelf, setTestingSelf] = useState(false);
  const [confirmLiveOpen, setConfirmLiveOpen] = useState(false);

  // HA & API-nøgler
  const [haTokenInput, setHaTokenInput] = useState("");
  const [slKeyInput, setSlKeyInput] = useState("");
  const [keys, setKeys] = useState<APIKey[]>([]);
  const [newKeyName, setNewKeyName] = useState("");
  const [newKeyRole, setNewKeyRole] = useState("admin");
  const [createdRawKey, setCreatedRawKey] = useState<string | null>(null);

  // Brugere & Fjernadgang
  const [users, setUsers] = useState<User[]>([]);
  const [newUName, setNewUName] = useState("");
  const [newUPass, setNewUPass] = useState("");
  const [newURole, setNewURole] = useState("family");
  const [newURfid, setNewURfid] = useState("");
  const [editUser, setEditUser] = useState<User | null>(null);
  const [remoteStatus, setRemoteStatus] = useState<RemoteAccessStatus | null>(null);

  // Backups
  const [backups, setBackups] = useState<BackupFile[]>([]);
  const [backingUp, setBackingUp] = useState(false);

  const loadAll = useCallback(async () => {
    if (!isAdmin) {
      setLoaded(true);
      return;
    }
    try {
      const [settings, apiKeys, cirs, sols, usrs, bks, rem] = await Promise.all([
        api.settings().catch(() => ({})),
        api.apiKeys().catch(() => []),
        api.circuits().catch(() => []),
        api.solarSites().catch(() => []),
        api.users().catch(() => []),
        api.backupList().catch(() => []),
        api.remoteAccessStatus().catch(() => null),
      ]);
      setS(settings);
      setKeys(apiKeys);
      setCircuits(cirs);
      setSolarSites(sols);
      setUsers(usrs);
      setBackups(bks);
      setRemoteStatus(rem);
    } finally {
      setLoaded(true);
    }
  }, [isAdmin]);

  useEffect(() => {
    void loadAll();
  }, [loadAll]);

  // Synk ugeplan + pendling når valgt bil ændres
  const activeSchedVehicle = useMemo(
    () => state.vehicles.find((vv) => vv.vehicle.id === schedVehId)?.vehicle ?? state.vehicles[0]?.vehicle,
    [state.vehicles, schedVehId],
  );

  useEffect(() => {
    if (!activeSchedVehicle) return;
    setSchedVehId(activeSchedVehicle.id);
    setWpEnabled(Boolean(activeSchedVehicle.week_plan_enabled));
    let parsedWp: Record<string, DayPlan> = {};
    try {
      parsedWp = JSON.parse(activeSchedVehicle.week_plan_json || "{}") as Record<string, DayPlan>;
    } catch {
      parsedWp = {};
    }
    const normalized: Record<string, DayPlan> = {};
    for (let i = 0; i < 7; i++) {
      const k = String(i);
      const cur = parsedWp[k];
      normalized[k] = {
        enabled: cur?.enabled ?? i < 5,
        ready_by: cur?.ready_by || activeSchedVehicle.ready_by || "07:00",
        target_soc: cur?.target_soc ?? Math.round(activeSchedVehicle.target_soc || 80),
      };
    }
    setWpDays(normalized);

    let parsedCm: CommuteConfig = {};
    try {
      parsedCm = JSON.parse(activeSchedVehicle.commute_config_json || "{}") as CommuteConfig;
    } catch {
      parsedCm = {};
    }
    setCommute({
      enabled: Boolean(parsedCm.enabled),
      home_label: parsedCm.home_label || parsedCm.home_address || "",
      dest_label: parsedCm.dest_label || parsedCm.dest_address || "",
      round_trip_km: parsedCm.round_trip_km ?? 50,
      wh_per_km: parsedCm.wh_per_km ?? 175,
      comfort_soc: parsedCm.comfort_soc ?? 35,
      preheat_enabled: Boolean(parsedCm.preheat_enabled),
      rotation_mode: parsedCm.rotation_mode || "auto_week",
      days: Array.isArray(parsedCm.days) ? parsedCm.days : [0, 1, 2, 3, 4],
      ...parsedCm,
    });
  }, [activeSchedVehicle]);

  const setField = (key: string, val: string) => setS((prev) => ({ ...prev, [key]: val }));

  const savePatch = async (patch: Record<string, unknown>, msg = "Indstillinger gemt") => {
    setSaving(true);
    try {
      const updated = await api.patchSettings(patch);
      setS(updated);
      onToast(msg);
      onRefresh();
    } catch (e) {
      onToast((e as Error).message, true);
    } finally {
      setSaving(false);
    }
  };

  const toggleDryRun = async (enableDryRun: boolean) => {
    if (!enableDryRun) {
      setConfirmLiveOpen(true);
      return;
    }
    await savePatch({ dry_run: true }, "Prøvekørsel (Dry-Run) aktiveret");
  };

  const confirmGoLive = async () => {
    setConfirmLiveOpen(false);
    await savePatch({ dry_run: false }, "Live styring aktiveret i EV Ledger v2");
  };

  const tabs: { id: SubTab; label: string; icon: typeof Zap; adminOnly?: boolean }[] = [
    { id: "prices", label: "Elpriser", icon: Zap, adminOnly: true },
    { id: "schedule", label: "Ugeplan & Pendling", icon: Calendar, adminOnly: true },
    { id: "control", label: "Styring & Sikringer", icon: Sliders, adminOnly: true },
    { id: "economy", label: "Økonomi & Beskeder", icon: Coins, adminOnly: true },
    { id: "ha", label: "HA & API", icon: Home, adminOnly: true },
    { id: "users", label: "Brugere & Sikkerhed", icon: Users, adminOnly: true },
    { id: "system", label: "Udseende & Backup", icon: Database },
  ];

  const visibleTabs = tabs.filter((t) => !t.adminOnly || isAdmin);

  const filteredCompanies = useMemo(() => {
    if (!discovered) return [];
    const q = companyFilter.trim().toLowerCase();
    return discovered.companies
      .filter((c) => !q || c.name.toLowerCase().includes(q) || c.company.toLowerCase().includes(q))
      .slice(0, 40);
  }, [discovered, companyFilter]);

  const applyWeekPreset = (preset: "weekdays" | "early" | "all" | "sunday100" | "copyMon") => {
    setWpDays((prev) => {
      const next = { ...prev };
      if (preset === "copyMon") {
        const mon = prev["0"] || { enabled: true, ready_by: "07:00", target_soc: 80 };
        for (let i = 1; i < 5; i++) next[String(i)] = { ...mon };
        return next;
      }
      for (let i = 0; i < 7; i++) {
        const k = String(i);
        if (preset === "weekdays") next[k] = { enabled: i < 5, ready_by: "07:00", target_soc: 80 };
        if (preset === "early") next[k] = { enabled: i < 5, ready_by: "06:30", target_soc: 80 };
        if (preset === "all") next[k] = { enabled: true, ready_by: "07:00", target_soc: 80 };
        if (preset === "sunday100") {
          next[k] = i === 6 ? { enabled: true, ready_by: "09:00", target_soc: 100 } : prev[k] || { enabled: i < 5, ready_by: "07:00", target_soc: 80 };
        }
      }
      return next;
    });
  };

  return (
    <div className="space-y-5">
      <div>
        <h1 className="text-2xl font-bold tracking-tight">Indstillinger</h1>
        <p className="text-sm text-[var(--ink-muted)]">
          Alle indstillinger for elpriser, ugeplan, pendling, styring, sikringer, økonomi, HA, brugere og backup
        </p>
      </div>

      {/* Underfaner */}
      <div className="flex items-center gap-1.5 overflow-x-auto pb-1">
        {visibleTabs.map((t) => {
          const Icon = t.icon;
          const active = sub === t.id;
          return (
            <button
              key={t.id}
              type="button"
              onClick={() => setSub(t.id)}
              className={`px-3.5 py-2 rounded-xl text-xs font-semibold whitespace-nowrap border min-h-[40px] inline-flex items-center gap-1.5 transition-colors ${
                active
                  ? "bg-[var(--charge-soft)] border-[var(--charge)] text-[var(--charge)]"
                  : "bg-[var(--surface)] border-[var(--line)] text-[var(--ink-muted)] hover:text-[var(--ink)]"
              }`}
            >
              <Icon className="w-3.5 h-3.5" />
              <span>{t.label}</span>
            </button>
          );
        })}
      </div>

      {!loaded && isAdmin ? (
        <div className="ev-panel p-6 text-sm text-[var(--ink-muted)]">Indlæser indstillinger...</div>
      ) : null}

      {/* 1. ELPRISER & STRØMLIGNING */}
      {sub === "prices" && isAdmin && (
        <div className="space-y-4">
          <section className="ev-panel p-4 sm:p-5 space-y-4">
            <div>
              <h2 className="text-base font-semibold">Elpriser & Strømligning</h2>
              <p className="text-xs text-[var(--ink-muted)] mt-0.5">
                Aktiv priskilde lige nu: <strong>{state.price_source || "–"}</strong>
              </p>
            </div>

            <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
              <Field label="Priskilde">
                <select
                  className={INPUT_CLS}
                  value={s.price_source || "stromligning"}
                  onChange={(e) => setField("price_source", e.target.value)}
                >
                  <option value="stromligning">Strømligning.dk (inkl. tariffer)</option>
                  <option value="energidataservice">Energi Data Service (spot + fast tarif)</option>
                </select>
              </Field>
              <Field label="Prisområde (fallback)">
                <select
                  className={INPUT_CLS}
                  value={s.price_area || "DK1"}
                  onChange={(e) => setField("price_area", e.target.value)}
                >
                  <option value="DK1">DK1 (Vest for Storebælt)</option>
                  <option value="DK2">DK2 (Øst for Storebælt)</option>
                </select>
              </Field>
              <Field label="Valuta">
                <input className={INPUT_CLS} value={s.currency || "DKK"} onChange={(e) => setField("currency", e.target.value)} />
              </Field>
            </div>

            {/* Strømligning opslag */}
            <div className="ev-subpanel p-3.5 space-y-3">
              <div className="flex flex-wrap items-end gap-2.5">
                <div className="w-36">
                  <Field label="Postnummer">
                    <input
                      className={INPUT_CLS}
                      placeholder="fx 8000"
                      value={s.stromligning_postal || ""}
                      onChange={(e) => setField("stromligning_postal", e.target.value)}
                    />
                  </Field>
                </div>
                <button
                  type="button"
                  disabled={discovering}
                  onClick={async () => {
                    setDiscovering(true);
                    try {
                      const res = await api.discoverStromligning(s.stromligning_postal || "");
                      setDiscovered(res);
                      setS((prev) => ({
                        ...prev,
                        stromligning_postal: res.postal,
                        stromligning_lat: res.lat,
                        stromligning_lon: res.lon,
                        stromligning_supplier: res.supplier || prev.stromligning_supplier || "",
                        price_area: res.price_area || prev.price_area || "DK1",
                      }));
                      onToast(`Fandt ${res.city}${res.supplier ? ` (${res.supplier})` : ""} · ${res.companies.length} elprodukter`);
                    } catch (e) {
                      onToast((e as Error).message, true);
                    } finally {
                      setDiscovering(false);
                    }
                  }}
                  className="px-4 py-2.5 rounded-xl text-xs font-semibold bg-[var(--drive)] text-white min-h-[42px] inline-flex items-center gap-1.5"
                >
                  <Search className="w-3.5 h-3.5" /> {discovering ? "Søger..." : "Find netselskab & udbydere"}
                </button>
              </div>

              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3 text-xs">
                <Field label="Netselskab">
                  <input
                    className={INPUT_CLS}
                    value={s.stromligning_supplier || ""}
                    onChange={(e) => setField("stromligning_supplier", e.target.value)}
                  />
                </Field>
                <Field label="Valgt elselskab / produkt">
                  <input
                    className={INPUT_CLS}
                    value={s.stromligning_company_name || ""}
                    onChange={(e) => setField("stromligning_company_name", e.target.value)}
                  />
                </Field>
                <Field label="Produkt-ID (Strømligning)">
                  <input
                    className={INPUT_CLS}
                    value={s.stromligning_company_id || ""}
                    onChange={(e) => setField("stromligning_company_id", e.target.value)}
                  />
                </Field>
                <div className="grid grid-cols-2 gap-2">
                  <Field label="Breddegrad (lat)">
                    <input
                      className={INPUT_CLS}
                      value={s.stromligning_lat || ""}
                      onChange={(e) => setField("stromligning_lat", e.target.value)}
                    />
                  </Field>
                  <Field label="Længdegrad (lon)">
                    <input
                      className={INPUT_CLS}
                      value={s.stromligning_lon || ""}
                      onChange={(e) => setField("stromligning_lon", e.target.value)}
                    />
                  </Field>
                </div>
              </div>

              {discovered && (
                <div className="space-y-2 pt-2 border-t border-[var(--line)]">
                  <input
                    className={INPUT_CLS}
                    placeholder="Filtrér elselskaber (fx OK, Norlys, Andel, Ewii...)"
                    value={companyFilter}
                    onChange={(e) => setCompanyFilter(e.target.value)}
                  />
                  <div className="max-h-52 overflow-y-auto space-y-1">
                    {filteredCompanies.map((c) => {
                      const sel = s.stromligning_company_id === c.id;
                      return (
                        <button
                          key={c.id}
                          type="button"
                          onClick={() => {
                            setS((prev) => ({
                              ...prev,
                              stromligning_company_id: c.id,
                              stromligning_company_name: c.name,
                            }));
                            onToast(`Valgte ${c.name} — tryk Gem elpriser`);
                          }}
                          className={`w-full text-left px-3 py-2 rounded-xl text-xs flex items-center justify-between gap-2 border ${
                            sel
                              ? "bg-[var(--charge-soft)] border-[var(--charge)]"
                              : "bg-[var(--surface)] border-[var(--line)] hover:bg-[var(--surface-2)]"
                          }`}
                        >
                          <span className="font-semibold truncate">{c.name}</span>
                          <span className="text-[var(--ink-muted)] tabular shrink-0">
                            +{c.surcharge_kr.toFixed(2)} kr · {Math.round(c.subscription_kr)} kr/md
                          </span>
                        </button>
                      );
                    })}
                  </div>
                </div>
              )}

              <ToggleRow
                label="Inkludér Strømligning prisprognoser (flere dage frem)"
                checked={asBool(s.stromligning_forecasts, true)}
                onChange={(v) => setField("stromligning_forecasts", v ? "1" : "0")}
              />
            </div>

            <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
              <Field label="Moms (fx 0.25)">
                <input className={INPUT_CLS} value={s.vat_rate || "0.25"} onChange={(e) => setField("vat_rate", e.target.value)} />
              </Field>
              <Field label="Fallback nettarif (kr/kWh)">
                <input className={INPUT_CLS} value={s.tariff_dkk || "0.90"} onChange={(e) => setField("tariff_dkk", e.target.value)} />
              </Field>
              <Field label={`Strømligning API-nøgle (${s.stromligning_api_key_set === "true" ? "gemt" : "valgfri"})`}>
                <input
                  className={INPUT_CLS}
                  type="password"
                  placeholder={s.stromligning_api_key_set === "true" ? "Gemt (lad tom for uændret)" : "Valgfri"}
                  value={slKeyInput}
                  onChange={(e) => setSlKeyInput(e.target.value)}
                />
              </Field>
            </div>

            <button
              type="button"
              disabled={saving}
              onClick={async () => {
                await savePatch(
                  {
                    price_source: s.price_source || "stromligning",
                    price_area: s.price_area || "DK1",
                    currency: s.currency || "DKK",
                    vat_rate: s.vat_rate || "0.25",
                    tariff_dkk: s.tariff_dkk || "0.90",
                    stromligning_postal: s.stromligning_postal || "",
                    stromligning_lat: s.stromligning_lat || "",
                    stromligning_lon: s.stromligning_lon || "",
                    stromligning_supplier: s.stromligning_supplier || "",
                    stromligning_company_id: s.stromligning_company_id || "",
                    stromligning_company_name: s.stromligning_company_name || "",
                    stromligning_forecasts: asBool(s.stromligning_forecasts, true),
                    ...(slKeyInput.trim() ? { stromligning_api_key: slKeyInput.trim() } : {}),
                  },
                  "Elprisindstillinger gemt – opdaterer priser",
                );
                setSlKeyInput("");
              }}
              className="px-5 py-2.5 rounded-xl text-sm font-semibold bg-[var(--charge)] text-white min-h-[42px]"
            >
              {saving ? "Gemmer..." : "Gem elpriser"}
            </button>
          </section>

          {/* Plan-sammenlægning & Billig opfyldning */}
          <section className="ev-panel p-4 sm:p-5 space-y-4">
            <div>
              <h2 className="text-base font-semibold">Ladeplan-stabilitet & Billig opfyldning</h2>
              <p className="text-xs text-[var(--ink-muted)] mt-0.5">
                Undgå korte stop/start i ladeplanen og bestem hvornår Lade-assistenten foreslår ekstra opfyldning.
              </p>
            </div>
            <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
              <Field label="Saml ladeblokke med pause ≤ (min)">
                <input
                  className={INPUT_CLS}
                  type="number"
                  value={s.plan_merge_gap_min || "60"}
                  onChange={(e) => setField("plan_merge_gap_min", e.target.value)}
                />
              </Field>
              <Field label="Maks. merpris ved sammenlægning (kr)">
                <input
                  className={INPUT_CLS}
                  type="number"
                  step="0.5"
                  value={s.plan_merge_max_kr || "10"}
                  onChange={(e) => setField("plan_merge_max_kr", e.target.value)}
                />
              </Field>
              <Field label="Skift kun plan ved besparelse ≥ (kr)">
                <input
                  className={INPUT_CLS}
                  type="number"
                  step="0.1"
                  value={s.plan_keep_min_kr || "0.50"}
                  onChange={(e) => setField("plan_keep_min_kr", e.target.value)}
                />
              </Field>
              <Field label="Skift kun plan ved besparelse ≥ (%)">
                <input
                  className={INPUT_CLS}
                  type="number"
                  value={s.plan_keep_min_pct || "2"}
                  onChange={(e) => setField("plan_keep_min_pct", e.target.value)}
                />
              </Field>
              <Field label="Billig opfyldning · min. besparelse (kr)">
                <input
                  className={INPUT_CLS}
                  type="number"
                  value={s.cheap_fill_min_kr || "10"}
                  onChange={(e) => setField("cheap_fill_min_kr", e.target.value)}
                />
              </Field>
              <Field label="Billig opfyldning · min. besparelse (%)">
                <input
                  className={INPUT_CLS}
                  type="number"
                  value={s.cheap_fill_min_pct || "20"}
                  onChange={(e) => setField("cheap_fill_min_pct", e.target.value)}
                />
              </Field>
            </div>
            <button
              type="button"
              disabled={saving}
              onClick={() =>
                void savePatch(
                  {
                    plan_merge_gap_min: s.plan_merge_gap_min || "60",
                    plan_merge_max_kr: s.plan_merge_max_kr || "10",
                    plan_keep_min_kr: s.plan_keep_min_kr || "0.50",
                    plan_keep_min_pct: s.plan_keep_min_pct || "2",
                    cheap_fill_min_kr: s.cheap_fill_min_kr || "10",
                    cheap_fill_min_pct: s.cheap_fill_min_pct || "20",
                  },
                  "Planregler gemt",
                )
              }
              className="px-5 py-2.5 rounded-xl text-sm font-semibold bg-[var(--charge)] text-white min-h-[42px]"
            >
              Gem planregler
            </button>
          </section>
        </div>
      )}

      {/* 2. UGEPLAN & PENDLING */}
      {sub === "schedule" && isAdmin && (
        <div className="space-y-4">
          {state.vehicles.length > 0 && (
            <div className="ev-panel p-4 flex flex-wrap items-center justify-between gap-3">
              <span className="text-sm font-semibold">Vælg bil</span>
              <select
                className="px-3.5 py-2 rounded-xl bg-[var(--surface-2)] border border-[var(--line)] text-sm min-h-[40px]"
                value={schedVehId}
                onChange={(e) => setSchedVehId(e.target.value)}
              >
                {state.vehicles.map((vv) => (
                  <option key={vv.vehicle.id} value={vv.vehicle.id}>
                    {vv.vehicle.name}
                  </option>
                ))}
              </select>
            </div>
          )}

          {activeSchedVehicle && (
            <>
              <section className="ev-panel p-4 sm:p-5 space-y-4">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div>
                    <h2 className="text-base font-semibold">Ugeplan for {activeSchedVehicle.name}</h2>
                    <p className="text-xs text-[var(--ink-muted)]">
                      Bestem forskellig afgangstid og mål-procent for hver ugedag.
                    </p>
                  </div>
                  <label className="inline-flex items-center gap-2 text-sm font-semibold cursor-pointer">
                    <input
                      type="checkbox"
                      checked={wpEnabled}
                      onChange={(e) => setWpEnabled(e.target.checked)}
                      className="w-4 h-4 accent-[var(--charge)]"
                    />
                    Aktivér ugeplan
                  </label>
                </div>

                <div className="flex flex-wrap gap-1.5">
                  <PresetBtn label="Hverdage 07:00 · 80%" onClick={() => applyWeekPreset("weekdays")} />
                  <PresetBtn label="Tidlig 06:30 · 80%" onClick={() => applyWeekPreset("early")} />
                  <PresetBtn label="Alle dage" onClick={() => applyWeekPreset("all")} />
                  <PresetBtn label="Søndag 100%" onClick={() => applyWeekPreset("sunday100")} />
                  <PresetBtn label="Kopiér Man → Fre" onClick={() => applyWeekPreset("copyMon")} />
                </div>

                <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-2.5">
                  {DAY_LABELS.map((label, idx) => {
                    const k = String(idx);
                    const d = wpDays[k] || { enabled: false, ready_by: "07:00", target_soc: 80 };
                    return (
                      <div key={k} className="ev-subpanel p-3 space-y-2">
                        <label className="flex items-center justify-between text-xs font-semibold cursor-pointer">
                          <span>{label}</span>
                          <input
                            type="checkbox"
                            checked={d.enabled}
                            onChange={(e) =>
                              setWpDays((prev) => ({ ...prev, [k]: { ...d, enabled: e.target.checked } }))
                            }
                            className="w-4 h-4 accent-[var(--charge)]"
                          />
                        </label>
                        <div className="grid grid-cols-2 gap-1.5">
                          <input
                            type="time"
                            disabled={!d.enabled}
                            value={d.ready_by}
                            onChange={(e) =>
                              setWpDays((prev) => ({ ...prev, [k]: { ...d, ready_by: e.target.value } }))
                            }
                            className="px-2 py-1.5 rounded-lg bg-[var(--surface)] border border-[var(--line)] text-xs tabular disabled:opacity-40"
                          />
                          <div className="flex items-center gap-1">
                            <input
                              type="number"
                              min={30}
                              max={100}
                              step={5}
                              disabled={!d.enabled}
                              value={d.target_soc}
                              onChange={(e) =>
                                setWpDays((prev) => ({
                                  ...prev,
                                  [k]: { ...d, target_soc: Number(e.target.value) || 80 },
                                }))
                              }
                              className="w-full px-2 py-1.5 rounded-lg bg-[var(--surface)] border border-[var(--line)] text-xs tabular disabled:opacity-40"
                            />
                            <span className="text-[11px] text-[var(--ink-muted)]">%</span>
                          </div>
                        </div>
                      </div>
                    );
                  })}
                </div>

                <button
                  type="button"
                  disabled={saving}
                  onClick={async () => {
                    setSaving(true);
                    try {
                      await api.patchVehicle(activeSchedVehicle.id, {
                        week_plan_enabled: wpEnabled,
                        week_plan: wpDays,
                      });
                      onToast(`Ugeplan gemt for ${activeSchedVehicle.name}`);
                      onRefresh();
                    } catch (e) {
                      onToast((e as Error).message, true);
                    } finally {
                      setSaving(false);
                    }
                  }}
                  className="px-5 py-2.5 rounded-xl text-sm font-semibold bg-[var(--charge)] text-white min-h-[42px]"
                >
                  Gem ugeplan
                </button>
              </section>

              {/* Daglig pendling & Lade-rådgiver */}
              <section className="ev-panel p-4 sm:p-5 space-y-4">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div>
                    <h2 className="text-base font-semibold">Daglig pendling & Lade-rådgiver</h2>
                    <p className="text-xs text-[var(--ink-muted)]">
                      Bruges til at beregne hvor mange dage bilen kan vente på billigere strøm.
                    </p>
                  </div>
                  <label className="inline-flex items-center gap-2 text-sm font-semibold cursor-pointer">
                    <input
                      type="checkbox"
                      checked={Boolean(commute.enabled)}
                      onChange={(e) => setCommute((c) => ({ ...c, enabled: e.target.checked }))}
                      className="w-4 h-4 accent-[var(--charge)]"
                    />
                    Aktivér pendling
                  </label>
                </div>

                <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                  <Field label="Hjemmeadresse / start">
                    <input
                      className={INPUT_CLS}
                      value={String(commute.home_label || "")}
                      onChange={(e) => setCommute((c) => ({ ...c, home_label: e.target.value, home_address: e.target.value }))}
                    />
                  </Field>
                  <Field label="Destination (arbejde m.m.)">
                    <input
                      className={INPUT_CLS}
                      value={String(commute.dest_label || "")}
                      onChange={(e) => setCommute((c) => ({ ...c, dest_label: e.target.value, dest_address: e.target.value }))}
                    />
                  </Field>
                  <Field label="Daglig strækning tur/retur (km)">
                    <input
                      className={INPUT_CLS}
                      type="number"
                      step="1"
                      value={String(commute.round_trip_km ?? 50)}
                      onChange={(e) => setCommute((c) => ({ ...c, round_trip_km: Number(e.target.value) || 0 }))}
                    />
                  </Field>
                  <Field label="Basis-forbrug ved 18 °C (Wh/km)">
                    <input
                      className={INPUT_CLS}
                      type="number"
                      value={String(commute.wh_per_km ?? 175)}
                      onChange={(e) => setCommute((c) => ({ ...c, wh_per_km: Number(e.target.value) || 175 }))}
                    />
                  </Field>
                  <Field label="Tryg komfort-buffer (%)">
                    <input
                      className={INPUT_CLS}
                      type="number"
                      min={15}
                      max={60}
                      value={String(commute.comfort_soc ?? 35)}
                      onChange={(e) => setCommute((c) => ({ ...c, comfort_soc: Number(e.target.value) || 35 }))}
                    />
                  </Field>
                  <Field label="Rotation mellem planer">
                    <select
                      className={INPUT_CLS}
                      value={String(commute.rotation_mode || "auto_week")}
                      onChange={(e) => setCommute((c) => ({ ...c, rotation_mode: e.target.value }))}
                    >
                      <option value="auto_week">Automatisk (lige / ulige uger)</option>
                      <option value="manual">Manuel</option>
                    </select>
                  </Field>
                </div>

                <div className="space-y-1.5">
                  <span className="block text-xs font-medium text-[var(--ink-muted)]">Kørselsdage</span>
                  <div className="flex flex-wrap gap-1.5">
                    {DAY_SHORT.map((lbl, idx) => {
                      const days = Array.isArray(commute.days) ? commute.days : [];
                      const on = days.includes(idx);
                      return (
                        <button
                          key={lbl}
                          type="button"
                          onClick={() => {
                            const next = on ? days.filter((d) => d !== idx) : [...days, idx].sort((a, b) => a - b);
                            setCommute((c) => ({ ...c, days: next }));
                          }}
                          className={`px-3 py-1.5 rounded-xl text-xs font-semibold border min-h-[36px] ${
                            on
                              ? "bg-[var(--drive-soft)] border-[var(--drive)] text-[var(--drive)]"
                              : "bg-[var(--surface-2)] border-[var(--line)] text-[var(--ink-muted)]"
                          }`}
                        >
                          {lbl}
                        </button>
                      );
                    })}
                  </div>
                </div>

                <ToggleRow
                  label="Indregn kabine- og batteriforvarmning ved frost (< 7 °C)"
                  checked={Boolean(commute.preheat_enabled)}
                  onChange={(v) => setCommute((c) => ({ ...c, preheat_enabled: v }))}
                />

                <button
                  type="button"
                  disabled={saving}
                  onClick={async () => {
                    setSaving(true);
                    try {
                      await api.patchVehicle(activeSchedVehicle.id, { commute_config: commute });
                      onToast(`Pendleropsætning gemt for ${activeSchedVehicle.name}`);
                      onRefresh();
                    } catch (e) {
                      onToast((e as Error).message, true);
                    } finally {
                      setSaving(false);
                    }
                  }}
                  className="px-5 py-2.5 rounded-xl text-sm font-semibold bg-[var(--charge)] text-white min-h-[42px]"
                >
                  Gem pendleropsætning
                </button>
              </section>
            </>
          )}
        </div>
      )}

      {/* 3. STYRING, SIKRINGER & SOLCELLER */}
      {sub === "control" && isAdmin && (
        <div className="space-y-4">
          {/* Dry-Run */}
          <section className="ev-panel p-4 sm:p-5 flex flex-wrap items-center justify-between gap-3">
            <div>
              <h2 className="text-base font-semibold">Prøvekørsel (Dry-Run)</h2>
              <p className="text-xs text-[var(--ink-muted)] max-w-xl mt-0.5 leading-relaxed">
                Mens prøvekørsel er slået til, beregner EV Ledger v2 alle ladeplaner og logger sine beslutninger, men sender
                ingen kommandoer til ladeboks eller bil.
              </p>
            </div>
            <button
              type="button"
              onClick={() => void toggleDryRun(!state.dry_run)}
              className="px-4 py-2.5 rounded-xl text-xs font-semibold min-h-[42px]"
              style={{
                background: state.dry_run ? "var(--warn-soft)" : "var(--charge-soft)",
                color: state.dry_run ? "var(--warn)" : "var(--charge)",
              }}
            >
              {state.dry_run ? "Prøvekørsel aktiv · Skift til live" : "Live styring aktiv · Slå prøvekørsel til"}
            </button>
          </section>

          {/* Faseskift, sikring, fejl & sol */}
          <section className="ev-panel p-4 sm:p-5 space-y-4">
            <h2 className="text-base font-semibold">Faseskift, hovedsikring, sol & OCPP</h2>
            <div className="space-y-1">
              <ToggleRow
                label="Automatisk 1P ↔ 3P faseskift"
                checked={asBool(s.phase_switch_enabled, true)}
                onChange={(v) => setField("phase_switch_enabled", v ? "1" : "0")}
              />
              <ToggleRow
                label="Beskyt hovedsikringen (sænk automatisk strøm ved høj huslast)"
                checked={asBool(s.fuse_protection_enabled, false)}
                onChange={(v) => setField("fuse_protection_enabled", v ? "1" : "0")}
              />
              <ToggleRow
                label="Genstart ladeboks automatisk ved laderfejl (højst 1 gang pr. tilslutning)"
                checked={asBool(s.auto_restart_charger_fault, false)}
                onChange={(v) => setField("auto_restart_charger_fault", v ? "1" : "0")}
              />
              <ToggleRow
                label="Lås husbatteri mod afladning under netladning"
                checked={asBool(s.battery_grid_lock, false)}
                onChange={(v) => setField("battery_grid_lock", v ? "1" : "0")}
              />
            </div>

            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <Field label="Faseskift-forsinkelse (sekunder)">
                <input
                  className={INPUT_CLS}
                  type="number"
                  min={30}
                  max={900}
                  value={s.phase_switch_delay_s || "180"}
                  onChange={(e) => setField("phase_switch_delay_s", e.target.value)}
                />
              </Field>
              <Field label="Skybuffer ved solladning (sekunder)">
                <input
                  className={INPUT_CLS}
                  type="number"
                  min={0}
                  max={600}
                  value={s.solar_cloud_buffer_s || "180"}
                  onChange={(e) => setField("solar_cloud_buffer_s", e.target.value)}
                />
              </Field>
              <Field label="OCPP-Proxy cloud-spejling (WebSocket URL, valgfri)">
                <input
                  className={INPUT_CLS}
                  placeholder="wss://..."
                  value={s.ocpp_upstream_url || ""}
                  onChange={(e) => setField("ocpp_upstream_url", e.target.value)}
                />
              </Field>
              <Field label="Aktiv OCPP-port (container-env)">
                <input className={INPUT_CLS} value={String(state.ocpp_port)} disabled />
              </Field>
            </div>

            <button
              type="button"
              disabled={saving}
              onClick={() =>
                void savePatch(
                  {
                    phase_switch_enabled: asBool(s.phase_switch_enabled, true),
                    phase_switch_delay_s: s.phase_switch_delay_s || "180",
                    fuse_protection_enabled: asBool(s.fuse_protection_enabled, false),
                    auto_restart_charger_fault: asBool(s.auto_restart_charger_fault, false),
                    battery_grid_lock: asBool(s.battery_grid_lock, false),
                    solar_cloud_buffer_s: s.solar_cloud_buffer_s || "180",
                    ocpp_upstream_url: s.ocpp_upstream_url || "",
                  },
                  "Styringsindstillinger gemt",
                )
              }
              className="px-5 py-2.5 rounded-xl text-sm font-semibold bg-[var(--charge)] text-white min-h-[42px]"
            >
              Gem styring
            </button>
          </section>

          {/* Sikringsgrupper */}
          <section className="ev-panel p-4 sm:p-5 space-y-3">
            <h2 className="text-base font-semibold">Sikringsgrupper (lastbalancering)</h2>
            <div className="flex flex-wrap gap-2">
              <input
                className={`${INPUT_CLS} flex-1 min-w-[160px]`}
                placeholder="Navn (fx Hovedsikring eller Carport)"
                value={newCirName}
                onChange={(e) => setNewCirName(e.target.value)}
              />
              <input
                className={`${INPUT_CLS} w-28`}
                type="number"
                min={6}
                max={200}
                placeholder="Max A"
                value={newCirAmps}
                onChange={(e) => setNewCirAmps(e.target.value)}
              />
              <button
                type="button"
                onClick={async () => {
                  if (!newCirName.trim()) return;
                  try {
                    const c = await api.createCircuit({ name: newCirName.trim(), max_current_a: Number(newCirAmps) || 25 });
                    setCircuits((prev) => [...prev, c]);
                    setNewCirName("");
                    onToast(`Sikringsgruppe "${c.name}" oprettet`);
                  } catch (e) {
                    onToast((e as Error).message, true);
                  }
                }}
                className="px-4 py-2.5 rounded-xl text-sm font-semibold bg-[var(--charge)] text-white min-h-[42px] inline-flex items-center gap-1"
              >
                <Plus className="w-4 h-4" /> Tilføj
              </button>
            </div>
            {circuits.length === 0 ? (
              <p className="text-xs text-[var(--ink-muted)]">Ingen sikringsgrupper oprettet endnu.</p>
            ) : (
              <div className="space-y-2">
                {circuits.map((c) => (
                  <div key={c.id} className="ev-subpanel px-3.5 py-2.5 flex items-center justify-between text-sm">
                    <div>
                      <span className="font-semibold">{c.name}</span>
                      <span className="ml-2 text-xs text-[var(--ink-muted)] tabular">Maks {c.max_current_a} A</span>
                    </div>
                    <button
                      type="button"
                      onClick={async () => {
                        await api.deleteCircuit(c.id);
                        setCircuits((prev) => prev.filter((x) => x.id !== c.id));
                        onToast("Sikringsgruppe slettet");
                      }}
                      className="p-2 text-[var(--ink-muted)] hover:text-[var(--danger)]"
                    >
                      <Trash2 className="w-4 h-4" />
                    </button>
                  </div>
                ))}
              </div>
            )}
          </section>

          {/* Solceller & Elmålere */}
          <section className="ev-panel p-4 sm:p-5 space-y-3">
            <h2 className="text-base font-semibold">Solceller & Elmålere</h2>
            <div className="grid grid-cols-1 sm:grid-cols-4 gap-2">
              <input
                className={INPUT_CLS}
                placeholder="Navn (fx Shelly Pro 3EM)"
                value={newSolName}
                onChange={(e) => setNewSolName(e.target.value)}
              />
              <select className={INPUT_CLS} value={newSolDriver} onChange={(e) => setNewSolDriver(e.target.value)}>
                <option value="shelly_3em">Shelly Pro 3EM / 3EM</option>
                <option value="ha_bridge">Home Assistant sensorer</option>
                <option value="fronius">Fronius</option>
                <option value="homewizard">HomeWizard P1</option>
                <option value="modbus">Modbus TCP</option>
              </select>
              <input
                className={INPUT_CLS}
                placeholder="IP / værtsnavn (valgfri)"
                value={newSolHost}
                onChange={(e) => setNewSolHost(e.target.value)}
              />
              <button
                type="button"
                onClick={async () => {
                  if (!newSolName.trim()) return;
                  try {
                    const created = await api.createSolarSite({
                      name: newSolName.trim(),
                      driver: newSolDriver,
                      config: newSolHost.trim() ? { host: newSolHost.trim() } : {},
                      battery_grid_lock: asBool(s.battery_grid_lock, false),
                      cloud_buffer_s: Number(s.solar_cloud_buffer_s) || 180,
                    });
                    setSolarSites((prev) => [...prev, created]);
                    setNewSolName("");
                    setNewSolHost("");
                    onToast(`Måler "${created.name}" oprettet`);
                  } catch (e) {
                    onToast((e as Error).message, true);
                  }
                }}
                className="px-4 py-2.5 rounded-xl text-sm font-semibold bg-[var(--charge)] text-white min-h-[42px] inline-flex items-center justify-center gap-1"
              >
                <Plus className="w-4 h-4" /> Tilføj
              </button>
            </div>
            {solarSites.length === 0 ? (
              <p className="text-xs text-[var(--ink-muted)]">Ingen elmålere eller solcelleanlæg opsat endnu.</p>
            ) : (
              <div className="space-y-2">
                {solarSites.map((sol) => (
                  <div key={sol.id} className="ev-subpanel px-3.5 py-2.5 flex items-center justify-between gap-2 text-sm">
                    <div>
                      <span className="font-semibold">{sol.name}</span>
                      <span className="ml-2 text-xs text-[var(--ink-muted)]">
                        {sol.driver} · skybuffer {sol.cloud_buffer_s}s · {sol.enabled ? "Aktiv" : "Slået fra"}
                      </span>
                    </div>
                    <div className="flex items-center gap-1">
                      <button
                        type="button"
                        onClick={async () => {
                          const upd = await api.patchSolarSite(sol.id, { enabled: !sol.enabled });
                          setSolarSites((prev) => prev.map((x) => (x.id === sol.id ? upd : x)));
                          onToast(`${sol.name} ${upd.enabled ? "aktiveret" : "deaktiveret"}`);
                        }}
                        className="px-2.5 py-1.5 rounded-lg text-xs font-semibold bg-[var(--surface)] border border-[var(--line)]"
                      >
                        {sol.enabled ? "Slå fra" : "Slå til"}
                      </button>
                      <button
                        type="button"
                        onClick={async () => {
                          await api.deleteSolarSite(sol.id);
                          setSolarSites((prev) => prev.filter((x) => x.id !== sol.id));
                          onToast("Måler slettet");
                        }}
                        className="p-2 text-[var(--ink-muted)] hover:text-[var(--danger)]"
                      >
                        <Trash2 className="w-4 h-4" />
                      </button>
                    </div>
                  </div>
                ))}
              </div>
            )}
          </section>

          {/* Selvtjek */}
          <section className="ev-panel p-4 sm:p-5 space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div>
                <h2 className="text-base font-semibold">Test opsætning (Selvtjek)</h2>
                <p className="text-xs text-[var(--ink-muted)]">Kontrollér elpriser, Home Assistant, ladebokse og biler på én gang.</p>
              </div>
              <button
                type="button"
                disabled={testingSelf}
                onClick={async () => {
                  setTestingSelf(true);
                  try {
                    setSelftest(await api.selftest());
                  } catch (e) {
                    onToast((e as Error).message, true);
                  } finally {
                    setTestingSelf(false);
                  }
                }}
                className="px-4 py-2.5 rounded-xl text-xs font-semibold bg-[var(--drive)] text-white min-h-[40px]"
              >
                {testingSelf ? "Tester..." : "Kør selvtjek"}
              </button>
            </div>
            {selftest && (
              <div className="space-y-1.5">
                {selftest.items.map((it) => (
                  <div key={it.name} className="ev-subpanel px-3 py-2 flex items-center justify-between gap-2 text-xs">
                    <span className="font-semibold flex items-center gap-1.5">
                      <CheckCircle2
                        className="w-4 h-4 shrink-0"
                        style={{ color: it.ok ? "var(--charge)" : "var(--danger)" }}
                      />
                      {it.name}
                    </span>
                    <span className="text-[var(--ink-muted)] text-right">{it.detail}</span>
                  </div>
                ))}
              </div>
            )}
          </section>
        </div>
      )}

      {/* 4. ØKONOMI & BESKEDER */}
      {sub === "economy" && isAdmin && (
        <div className="space-y-4">
          <section className="ev-panel p-4 sm:p-5 space-y-4">
            <h2 className="text-base font-semibold">Dansk elrefusion & Firmakørsel</h2>
            <ToggleRow
              label="Aktivér dansk elrefusion i regnskabet"
              checked={asBool(s.refund_enabled, false)}
              onChange={(v) => setField("refund_enabled", v ? "1" : "0")}
            />
            <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
              <Field label="Elrefusionssats (kr/kWh)">
                <input
                  className={INPUT_CLS}
                  type="number"
                  step="0.01"
                  value={s.refund_rate_kr || "0.89"}
                  onChange={(e) => setField("refund_rate_kr", e.target.value)}
                />
              </Field>
              <Field label="Firmakørsel sats (kr/km)">
                <input
                  className={INPUT_CLS}
                  type="number"
                  step="0.01"
                  value={s.business_rate_kr || "3.81"}
                  onChange={(e) => setField("business_rate_kr", e.target.value)}
                />
              </Field>
              <Field label="Skæringsdag i måneden (0 = kalendermåned)">
                <input
                  className={INPUT_CLS}
                  type="number"
                  min={0}
                  max={28}
                  value={s.business_cutoff_day || "0"}
                  onChange={(e) => setField("business_cutoff_day", e.target.value)}
                />
              </Field>
            </div>
            <Field label="Anlægsnavn (site_name)">
              <input className={INPUT_CLS} value={s.site_name || "EV Ledger"} onChange={(e) => setField("site_name", e.target.value)} />
            </Field>
            <button
              type="button"
              disabled={saving}
              onClick={() =>
                void savePatch(
                  {
                    refund_enabled: asBool(s.refund_enabled, false),
                    refund_rate_kr: s.refund_rate_kr || "0.89",
                    business_rate_kr: s.business_rate_kr || "3.81",
                    business_cutoff_day: s.business_cutoff_day || "0",
                    site_name: s.site_name || "EV Ledger",
                  },
                  "Økonomiindstillinger gemt",
                )
              }
              className="px-5 py-2.5 rounded-xl text-sm font-semibold bg-[var(--charge)] text-white min-h-[42px]"
            >
              Gem økonomi
            </button>
          </section>

          <section className="ev-panel p-4 sm:p-5 space-y-4">
            <div className="flex items-center gap-2">
              <Bell className="w-4 h-4 text-[var(--drive)]" />
              <h2 className="text-base font-semibold">Telefonbeskeder (Home Assistant Notify)</h2>
            </div>
            <Field label="Modtagere (kommasepareret, fx mobile_app_min_iphone)">
              <input
                className={INPUT_CLS}
                placeholder="mobile_app_min_iphone"
                value={s.notify_targets || ""}
                onChange={(e) => setField("notify_targets", e.target.value)}
              />
            </Field>
            <div className="flex flex-wrap gap-2">
              <button
                type="button"
                disabled={saving}
                onClick={() => void savePatch({ notify_targets: s.notify_targets || "" }, "Beskedmodtagere gemt")}
                className="px-5 py-2.5 rounded-xl text-sm font-semibold bg-[var(--charge)] text-white min-h-[42px]"
              >
                Gem modtagere
              </button>
              <button
                type="button"
                onClick={async () => {
                  try {
                    const res = await api.testNotify(s.notify_targets || "");
                    onToast(res.message);
                  } catch (e) {
                    onToast((e as Error).message, true);
                  }
                }}
                className="px-4 py-2.5 rounded-xl text-sm font-semibold bg-[var(--surface-2)] border border-[var(--line)] min-h-[42px]"
              >
                Send testbesked
              </button>
            </div>
          </section>
        </div>
      )}

      {/* 5. HOME ASSISTANT & API-NØGLER */}
      {sub === "ha" && isAdmin && (
        <div className="space-y-4">
          <section className="ev-panel p-4 sm:p-5 space-y-4">
            <div className="flex items-center justify-between gap-2">
              <div>
                <h2 className="text-base font-semibold">Home Assistant-forbindelse</h2>
                <p className="text-xs text-[var(--ink-muted)] mt-0.5">
                  Bruges til bilkommandoer, fallback-telemetri og telefonbeskeder.
                </p>
              </div>
              <span
                className="text-xs font-semibold px-2.5 py-1 rounded-full"
                style={{
                  background: state.ha_connected ? "var(--charge-soft)" : "var(--warn-soft)",
                  color: state.ha_connected ? "var(--charge)" : "var(--warn)",
                }}
              >
                {state.ha_connected ? "Forbundet" : "Ikke forbundet"}
              </span>
            </div>

            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <Field label="Home Assistant URL">
                <input
                  className={INPUT_CLS}
                  placeholder="http://192.168.1.10:8123"
                  value={s.ha_url || ""}
                  onChange={(e) => setField("ha_url", e.target.value)}
                />
              </Field>
              <Field label={`Long-Lived Access Token (${s.ha_token_set === "true" ? "gemt" : "ikke sat"})`}>
                <input
                  className={INPUT_CLS}
                  type="password"
                  placeholder={s.ha_token_set === "true" ? "Gemt i secrets.json (lad tom for uændret)" : "Indsæt HA-token"}
                  value={haTokenInput}
                  onChange={(e) => setHaTokenInput(e.target.value)}
                />
              </Field>
            </div>

            <div className="flex flex-wrap gap-2">
              <button
                type="button"
                disabled={saving}
                onClick={async () => {
                  await savePatch(
                    {
                      ha_url: s.ha_url || "",
                      ...(haTokenInput.trim() ? { ha_token: haTokenInput.trim() } : {}),
                    },
                    "Home Assistant-forbindelse gemt",
                  );
                  setHaTokenInput("");
                }}
                className="px-5 py-2.5 rounded-xl text-sm font-semibold bg-[var(--charge)] text-white min-h-[42px]"
              >
                Gem forbindelse
              </button>
              <button
                type="button"
                onClick={async () => {
                  try {
                    const res = await api.testHA(s.ha_url || "", haTokenInput.trim());
                    onToast(res.message);
                  } catch (e) {
                    onToast((e as Error).message, true);
                  }
                }}
                className="px-4 py-2.5 rounded-xl text-sm font-semibold bg-[var(--surface-2)] border border-[var(--line)] min-h-[42px]"
              >
                Test forbindelse
              </button>
              {s.ha_url && (
                <button
                  type="button"
                  onClick={async () => {
                    if (!window.confirm("Afbryd forbindelsen til Home Assistant?")) return;
                    await savePatch({ ha_url: "", ha_token: "" }, "Home Assistant afbrudt");
                  }}
                  className="ml-auto px-4 py-2.5 rounded-xl text-xs font-semibold text-[var(--danger)] bg-[var(--danger-soft)] min-h-[42px]"
                >
                  Afbryd HA
                </button>
              )}
            </div>
          </section>

          {/* API-nøgler */}
          <section className="ev-panel p-4 sm:p-5 space-y-4">
            <div>
              <h2 className="text-base font-semibold flex items-center gap-2">
                <KeyRound className="w-4 h-4 text-[var(--drive)]" /> API-nøgler
              </h2>
              <p className="text-xs text-[var(--ink-muted)] mt-0.5">
                Bruges af iOS-appen, Home Assistant-integrationen og skrivebeskyttede AI-agenter.
              </p>
            </div>

            <div className="flex flex-wrap gap-2">
              <input
                type="text"
                placeholder="Navn (fx iPhone App eller Home Assistant)"
                value={newKeyName}
                onChange={(e) => setNewKeyName(e.target.value)}
                className="flex-1 min-w-[180px] px-3.5 py-2.5 rounded-xl bg-[var(--surface-2)] border border-[var(--line)] text-sm min-h-[42px]"
              />
              <select
                value={newKeyRole}
                onChange={(e) => setNewKeyRole(e.target.value)}
                className="px-3 py-2.5 rounded-xl bg-[var(--surface-2)] border border-[var(--line)] text-sm min-h-[42px]"
              >
                <option value="admin">Admin</option>
                <option value="family">Familie</option>
                <option value="guest">Gæst</option>
                <option value="agent">AI-agent (kun læs)</option>
              </select>
              <button
                type="button"
                onClick={async () => {
                  try {
                    const res = await api.createApiKey(newKeyName || "EV Ledger Nøgle", newKeyRole);
                    setCreatedRawKey(res.api_key);
                    setNewKeyName("");
                    setKeys(await api.apiKeys());
                    onToast("Ny API-nøgle oprettet");
                  } catch (e) {
                    onToast((e as Error).message, true);
                  }
                }}
                className="px-4 py-2.5 rounded-xl text-sm font-semibold bg-[var(--charge)] text-white min-h-[42px]"
              >
                Opret nøgle
              </button>
            </div>

            {createdRawKey && (
              <div className="ev-subpanel p-3.5 space-y-2 border-[var(--charge)]">
                <div className="text-xs font-semibold text-[var(--charge)]">
                  Kopiér nøglen nu (vises kun denne ene gang):
                </div>
                <div className="flex items-center gap-2">
                  <code className="text-xs font-mono break-all flex-1">{createdRawKey}</code>
                  <button
                    type="button"
                    onClick={() => {
                      void navigator.clipboard.writeText(createdRawKey);
                      onToast("API-nøgle kopieret");
                    }}
                    className="px-3 py-2 rounded-lg bg-[var(--surface)] border border-[var(--line)] text-xs font-semibold inline-flex items-center gap-1"
                  >
                    <Copy className="w-3.5 h-3.5" /> Kopiér
                  </button>
                </div>
              </div>
            )}

            <div className="space-y-2">
              {keys.map((k) => (
                <div key={k.id} className="ev-subpanel px-3.5 py-2.5 flex items-center justify-between gap-2 text-sm">
                  <div>
                    <span className="font-semibold">{k.name}</span>
                    <span className="ml-2 text-xs font-mono text-[var(--ink-muted)]">{k.prefix}…</span>
                    <span className="ml-2 text-xs text-[var(--ink-faint)]">({k.role})</span>
                  </div>
                  <button
                    type="button"
                    aria-label={`Slet ${k.name}`}
                    onClick={async () => {
                      await api.deleteApiKey(k.id);
                      setKeys((prev) => prev.filter((x) => x.id !== k.id));
                      onToast("API-nøgle slettet");
                    }}
                    className="p-2 text-[var(--ink-muted)] hover:text-[var(--danger)]"
                  >
                    <Trash2 className="w-4 h-4" />
                  </button>
                </div>
              ))}
            </div>
          </section>
        </div>
      )}

      {/* 6. BRUGERE, SIKKERHED & FJERNADGANG */}
      {sub === "users" && isAdmin && (
        <div className="space-y-4">
          <section className="ev-panel p-4 sm:p-5 space-y-4">
            <h2 className="text-base font-semibold">Brugere & Roller</h2>
            <div className="space-y-2">
              {users.map((u) => (
                <div key={u.id} className="ev-subpanel px-3.5 py-2.5 flex flex-wrap items-center justify-between gap-2 text-sm">
                  <div>
                    <span className="font-semibold">{u.display_name || u.username}</span>
                    <span className="ml-2 text-xs text-[var(--ink-muted)]">@{u.username} · {u.role}</span>
                    {u.rfid_tag && <span className="ml-2 text-xs font-mono text-[var(--ink-faint)]">RFID: {u.rfid_tag}</span>}
                  </div>
                  <div className="flex items-center gap-1.5">
                    <button
                      type="button"
                      onClick={() => setEditUser(u)}
                      className="px-3 py-1.5 rounded-lg text-xs font-semibold bg-[var(--surface)] border border-[var(--line)]"
                    >
                      Redigér
                    </button>
                    {u.id !== user.id && (
                      <button
                        type="button"
                        onClick={async () => {
                          if (!window.confirm(`Slet brugeren "${u.username}"?`)) return;
                          try {
                            await api.deleteUser(u.id);
                            setUsers((prev) => prev.filter((x) => x.id !== u.id));
                            onToast("Bruger slettet");
                          } catch (e) {
                            onToast((e as Error).message, true);
                          }
                        }}
                        className="p-2 text-[var(--ink-muted)] hover:text-[var(--danger)]"
                      >
                        <Trash2 className="w-4 h-4" />
                      </button>
                    )}
                  </div>
                </div>
              ))}
            </div>

            <div className="pt-3 border-t border-[var(--line)] space-y-2.5">
              <div className="text-xs font-semibold text-[var(--ink-muted)]">Opret ny bruger</div>
              <div className="grid grid-cols-1 sm:grid-cols-4 gap-2">
                <input
                  className={INPUT_CLS}
                  placeholder="Brugernavn"
                  value={newUName}
                  onChange={(e) => setNewUName(e.target.value)}
                />
                <input
                  className={INPUT_CLS}
                  type="password"
                  placeholder="Adgangskode (min. 6 tegn)"
                  value={newUPass}
                  onChange={(e) => setNewUPass(e.target.value)}
                />
                <select className={INPUT_CLS} value={newURole} onChange={(e) => setNewURole(e.target.value)}>
                  <option value="family">Familie</option>
                  <option value="guest">Gæst (kun læs)</option>
                  <option value="admin">Administrator</option>
                </select>
                <input
                  className={INPUT_CLS}
                  placeholder="RFID-brik (valgfri)"
                  value={newURfid}
                  onChange={(e) => setNewURfid(e.target.value)}
                />
              </div>
              <button
                type="button"
                onClick={async () => {
                  try {
                    const created = await api.createUser({
                      username: newUName.trim(),
                      password: newUPass,
                      role: newURole,
                      rfid_tag: newURfid.trim(),
                    });
                    setUsers((prev) => [...prev, created]);
                    setNewUName("");
                    setNewUPass("");
                    setNewURfid("");
                    onToast(`Bruger "${created.username}" oprettet`);
                  } catch (e) {
                    onToast((e as Error).message, true);
                  }
                }}
                className="px-4 py-2.5 rounded-xl text-sm font-semibold bg-[var(--charge)] text-white min-h-[42px]"
              >
                Opret bruger
              </button>
            </div>
          </section>

          {/* Sikkerhed & Fjernadgang */}
          <section className="ev-panel p-4 sm:p-5 space-y-4">
            <div className="flex items-center gap-2">
              <Globe className="w-4 h-4 text-[var(--drive)]" />
              <h2 className="text-base font-semibold">Sikkerhed & Fjernadgang (Tailscale)</h2>
            </div>

            {remoteStatus && (
              <div className="ev-subpanel p-3.5 text-xs space-y-1">
                <div className="flex items-center justify-between">
                  <span className="text-[var(--ink-muted)]">Indbygget Tailscale HTTPS</span>
                  <strong style={{ color: remoteStatus.tailscale_state_present ? "var(--charge)" : "var(--ink-muted)" }}>
                    {remoteStatus.tailscale_state_present ? "Aktiv" : "Ikke konfigureret"}
                  </strong>
                </div>
                {remoteStatus.public_url && (
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-[var(--ink-muted)]">Adresse udefra</span>
                    <code className="font-mono text-[var(--ink)]">{remoteStatus.public_url}</code>
                  </div>
                )}
              </div>
            )}

            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <Field label="Offentlig HTTPS-adresse (public_base_url)">
                <input
                  className={INPUT_CLS}
                  placeholder="https://evledger.dit-tailnet.ts.net"
                  value={s.public_base_url || ""}
                  onChange={(e) => setField("public_base_url", e.target.value)}
                />
              </Field>
              <Field label="Tailscale værtsnavn">
                <input
                  className={INPUT_CLS}
                  placeholder="evledger"
                  value={s.remote_access_hostname || ""}
                  onChange={(e) => setField("remote_access_hostname", e.target.value)}
                />
              </Field>
            </div>

            <ToggleRow
              label="Kræv tofaktor (2FA) ved login udefra"
              checked={asBool(s.require_2fa_external, false)}
              onChange={(v) => setField("require_2fa_external", v ? "1" : "0")}
            />

            <button
              type="button"
              disabled={saving}
              onClick={() =>
                void savePatch(
                  {
                    public_base_url: s.public_base_url || "",
                    remote_access_hostname: s.remote_access_hostname || "",
                    require_2fa_external: asBool(s.require_2fa_external, false),
                  },
                  "Sikkerhed & fjernadgang gemt",
                )
              }
              className="px-5 py-2.5 rounded-xl text-sm font-semibold bg-[var(--charge)] text-white min-h-[42px] inline-flex items-center gap-1.5"
            >
              <Shield className="w-4 h-4" /> Gem sikkerhed
            </button>
          </section>
        </div>
      )}

      {/* 7. UDSEENDE, BACKUP & EKSPORT */}
      {sub === "system" && (
        <div className="space-y-4">
          <section className="ev-panel p-4 sm:p-5 flex items-center justify-between gap-4">
            <div>
              <h2 className="text-base font-semibold">Udseende</h2>
              <p className="text-xs text-[var(--ink-muted)]">Skift mellem mørk og lys farveskala</p>
            </div>
            <div className="flex items-center gap-1 p-1 rounded-xl bg-[var(--surface-2)] border border-[var(--line)]">
              <button
                type="button"
                onClick={() => onThemeChange("dark")}
                className={`px-3 py-2 rounded-lg text-xs font-semibold flex items-center gap-1.5 min-h-[38px] ${
                  theme === "dark" ? "bg-[var(--surface)] text-[var(--ink)]" : "text-[var(--ink-muted)]"
                }`}
              >
                <Moon className="w-3.5 h-3.5" /> Mørk
              </button>
              <button
                type="button"
                onClick={() => onThemeChange("light")}
                className={`px-3 py-2 rounded-lg text-xs font-semibold flex items-center gap-1.5 min-h-[38px] ${
                  theme === "light" ? "bg-[var(--surface)] text-[var(--ink)]" : "text-[var(--ink-muted)]"
                }`}
              >
                <Sun className="w-3.5 h-3.5" /> Lys
              </button>
            </div>
          </section>

          <section className="ev-panel p-4 sm:p-5 space-y-4">
            <h2 className="text-base font-semibold">Server, backup og eksport</h2>
            <div className="grid grid-cols-1 sm:grid-cols-3 gap-2.5 text-sm">
              <div className="ev-subpanel p-3">
                <div className="text-xs text-[var(--ink-muted)]">Version</div>
                <div className="font-semibold tabular mt-0.5">v{state.version} (Go)</div>
              </div>
              <div className="ev-subpanel p-3">
                <div className="text-xs text-[var(--ink-muted)]">Priskilde</div>
                <div className="font-semibold truncate mt-0.5">{state.price_source || "–"}</div>
              </div>
              <div className="ev-subpanel p-3">
                <div className="text-xs text-[var(--ink-muted)]">Logget ind som</div>
                <div className="font-semibold mt-0.5">
                  {user.display_name || user.username} ({user.role})
                </div>
              </div>
            </div>

            <div className="flex flex-wrap items-center gap-2">
              {isAdmin && (
                <button
                  type="button"
                  disabled={backingUp}
                  onClick={async () => {
                    setBackingUp(true);
                    try {
                      const res = await api.backupNow();
                      setBackups(await api.backupList());
                      onToast(`Backup gemt: ${res.file}`);
                    } catch (e) {
                      onToast((e as Error).message, true);
                    } finally {
                      setBackingUp(false);
                    }
                  }}
                  className="px-4 py-2.5 rounded-xl text-xs font-semibold bg-[var(--charge)] text-white min-h-[42px] inline-flex items-center gap-1.5"
                >
                  <Database className="w-4 h-4" /> {backingUp ? "Gemmer backup..." : "Tag backup nu"}
                </button>
              )}
              <a
                href="/api/v2/export/sessions.csv"
                className="px-4 py-2.5 rounded-xl text-xs font-semibold bg-[var(--surface-2)] border border-[var(--line)] min-h-[42px] inline-flex items-center gap-1.5"
              >
                <Download className="w-3.5 h-3.5" /> Ladesessioner CSV
              </a>
              <a
                href="/api/v2/export/trips.csv"
                className="px-4 py-2.5 rounded-xl text-xs font-semibold bg-[var(--surface-2)] border border-[var(--line)] min-h-[42px] inline-flex items-center gap-1.5"
              >
                <Download className="w-3.5 h-3.5" /> Kørebog CSV
              </a>
              <a
                href="/openapi.json"
                target="_blank"
                rel="noreferrer"
                className="px-4 py-2.5 rounded-xl text-xs font-semibold bg-[var(--surface-2)] border border-[var(--line)] min-h-[42px] inline-flex items-center"
              >
                OpenAPI 3.1
              </a>
              <button
                type="button"
                onClick={onLogout}
                className="ml-auto px-4 py-2.5 rounded-xl text-xs font-semibold text-[var(--danger)] bg-[var(--danger-soft)] min-h-[42px]"
              >
                Log ud
              </button>
            </div>

            {isAdmin && backups.length > 0 && (
              <div className="pt-3 border-t border-[var(--line)] space-y-2">
                <div className="text-xs font-semibold text-[var(--ink-muted)]">Gemte backups</div>
                {backups.slice(0, 10).map((b) => (
                  <div key={b.name} className="ev-subpanel px-3.5 py-2 flex items-center justify-between gap-2 text-xs">
                    <div className="min-w-0">
                      <div className="font-mono font-semibold truncate">{b.name}</div>
                      <div className="text-[var(--ink-muted)] tabular">{fmtBytes(b.size)}</div>
                    </div>
                    <a
                      href={`/api/v2/backup/download?file=${encodeURIComponent(b.name)}`}
                      className="px-3 py-1.5 rounded-lg bg-[var(--surface)] border border-[var(--line)] font-semibold inline-flex items-center gap-1 shrink-0"
                    >
                      <Download className="w-3.5 h-3.5" /> Hent
                    </a>
                  </div>
                ))}
              </div>
            )}
          </section>
        </div>
      )}

      {/* Bekræft Live-styring modal */}
      <ModalSheet open={confirmLiveOpen} title="Aktivér live styring i v2?" onClose={() => setConfirmLiveOpen(false)}>
        <div className="space-y-4">
          <div className="flex items-start gap-3 p-3 rounded-xl bg-[var(--danger-soft)] text-sm">
            <ShieldAlert className="w-5 h-5 text-[var(--danger)] shrink-0 mt-0.5" />
            <p className="leading-relaxed">
              Sørg for at din gamle EV Ledger v1 er stoppet eller sat i Dry-Run først, så v1 og v2 aldrig sender modstridende
              kommandoer til den samme ladeboks.
            </p>
          </div>
          <div className="flex gap-2">
            <button
              type="button"
              onClick={() => setConfirmLiveOpen(false)}
              className="flex-1 py-2.5 rounded-xl text-sm font-semibold bg-[var(--surface-2)] min-h-[44px]"
            >
              Behold prøvekørsel
            </button>
            <button
              type="button"
              onClick={() => void confirmGoLive()}
              className="flex-1 py-2.5 rounded-xl text-sm font-semibold bg-[var(--danger)] text-white min-h-[44px]"
            >
              Aktivér live styring
            </button>
          </div>
        </div>
      </ModalSheet>

      {/* Redigér bruger modal */}
      {editUser && (
        <EditUserModal
          u={editUser}
          onClose={() => setEditUser(null)}
          onSaved={async () => {
            setEditUser(null);
            setUsers(await api.users());
          }}
          onToast={onToast}
        />
      )}
    </div>
  );
}

function EditUserModal({
  u,
  onClose,
  onSaved,
  onToast,
}: {
  u: User;
  onClose: () => void;
  onSaved: () => Promise<void>;
  onToast: (msg: string, isError?: boolean) => void;
}) {
  const [displayName, setDisplayName] = useState(u.display_name || "");
  const [role, setRole] = useState(u.role);
  const [rfid, setRfid] = useState(u.rfid_tag || "");
  const [password, setPassword] = useState("");
  const [saving, setSaving] = useState(false);

  return (
    <ModalSheet open title={`Redigér bruger · ${u.username}`} onClose={onClose}>
      <div className="space-y-3">
        <Field label="Visningsnavn">
          <input className={INPUT_CLS} value={displayName} onChange={(e) => setDisplayName(e.target.value)} />
        </Field>
        <Field label="Rolle">
          <select className={INPUT_CLS} value={role} onChange={(e) => setRole(e.target.value)}>
            <option value="admin">Administrator</option>
            <option value="family">Familie</option>
            <option value="guest">Gæst (kun læs)</option>
          </select>
        </Field>
        <Field label="RFID-brik">
          <input className={INPUT_CLS} value={rfid} onChange={(e) => setRfid(e.target.value)} />
        </Field>
        <Field label="Ny adgangskode (lad tom for uændret)">
          <input
            className={INPUT_CLS}
            type="password"
            placeholder="Min. 6 tegn"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
        </Field>
        <button
          type="button"
          disabled={saving}
          onClick={async () => {
            setSaving(true);
            try {
              await api.patchUser(u.id, {
                display_name: displayName.trim(),
                role,
                rfid_tag: rfid.trim(),
                ...(password ? { password } : {}),
              });
              onToast(`Bruger "${u.username}" opdateret`);
              await onSaved();
            } catch (e) {
              onToast((e as Error).message, true);
            } finally {
              setSaving(false);
            }
          }}
          className="w-full py-3 rounded-xl font-semibold text-sm bg-[var(--charge)] text-white min-h-[44px]"
        >
          {saving ? "Gemmer..." : "Gem bruger"}
        </button>
      </div>
    </ModalSheet>
  );
}

function Field({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <label className="block space-y-1">
      <span className="block text-xs font-medium text-[var(--ink-muted)]">{label}</span>
      {children}
    </label>
  );
}

function ToggleRow({
  label,
  checked,
  onChange,
}: {
  label: string;
  checked: boolean;
  onChange: (v: boolean) => void;
}) {
  return (
    <label className="flex items-center justify-between gap-3 py-1.5 cursor-pointer text-sm">
      <span>{label}</span>
      <input
        type="checkbox"
        checked={checked}
        onChange={(e) => onChange(e.target.checked)}
        className="w-4 h-4 accent-[var(--charge)] shrink-0"
      />
    </label>
  );
}

function PresetBtn({ label, onClick }: { label: string; onClick: () => void }) {
  return (
    <button
      type="button"
      onClick={onClick}
      className="px-2.5 py-1.5 rounded-lg text-xs font-semibold bg-[var(--surface-2)] border border-[var(--line)] hover:border-[var(--charge)]"
    >
      {label}
    </button>
  );
}
