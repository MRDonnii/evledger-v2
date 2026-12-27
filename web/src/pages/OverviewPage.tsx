import { useEffect, useState } from "react";
import {
  BatteryCharging,
  Calendar,
  Car,
  Check,
  CheckCircle2,
  Clock,
  Fan,
  Flame,
  Gauge,
  Loader2,
  Lock,
  LockOpen,
  MapPin,
  Minus,
  Pause,
  Plus,
  RefreshCw,
  Shield,
  SlidersHorizontal,
  Sparkles,
  Square,
  Sun,
  Thermometer,
  Wind,
  X,
  Zap,
} from "lucide-react";
import { api, type ChargeMode, type DashboardState, type VehicleView } from "../api/client";
import { BatteryRing } from "../components/BatteryRing";
import { ModalSheet } from "../components/ModalSheet";
import { PricePlanChart } from "../components/PricePlanChart";
import { fmtKm, fmtKw, fmtKwh, fmtMoney, fmtPrice, fmtTime } from "../lib/format";

interface Props {
  state: DashboardState;
  selectedVehicleId: string;
  onSelectVehicle: (id: string) => void;
  onToast: (msg: string, isError?: boolean) => void;
  onRefresh: () => void;
}

const TONE_MAP: Record<string, { fg: string; bg: string }> = {
  emerald: { fg: "var(--charge)", bg: "var(--charge-soft)" },
  cyan: { fg: "var(--drive)", bg: "var(--drive-soft)" },
  amber: { fg: "var(--warn)", bg: "var(--warn-soft)" },
  danger: { fg: "var(--danger)", bg: "var(--danger-soft)" },
  muted: { fg: "var(--ink-muted)", bg: "var(--surface-2)" },
};

type CmdStatus = "idle" | "sending" | "ok" | "err";

interface OptimisticControls {
  locked?: boolean;
  climate_on?: boolean;
  defrost_on?: boolean;
  sentry_mode?: boolean;
  driver_temp_c?: number;
  charge_limit_soc?: number;
}

export function OverviewPage({ state, selectedVehicleId, onSelectVehicle, onToast, onRefresh }: Props) {
  const [sendingCmd, setSendingCmd] = useState<string | null>(null);
  const [cmdFeedback, setCmdFeedback] = useState<Record<string, { status: CmdStatus; text?: string }>>({});
  const [armedCmd, setArmedCmd] = useState<string | null>(null);
  const [optimistic, setOptimistic] = useState<OptimisticControls>({});
  const [sendingMode, setSendingMode] = useState<ChargeMode | null>(null);
  const [confirmedMode, setConfirmedMode] = useState<ChargeMode | null>(null);

  const [planOpen, setPlanOpen] = useState(false);
  const [tripOpen, setTripOpen] = useState(false);
  const [limitOpen, setLimitOpen] = useState(false);
  const [tempBarOpen, setTempBarOpen] = useState(false);
  const [tempDraft, setTempDraft] = useState<number>(21);
  const [showUnpluggedModes, setShowUnpluggedModes] = useState(false);

  const view: VehicleView | undefined =
    state.vehicles.find((v) => v.vehicle.id === selectedVehicleId) ?? state.vehicles[0];

  const v = view?.vehicle;
  const tel = view?.telemetry;

  // Ryd optimistiske overrides når bil skiftes eller frisk telemetri lander
  useEffect(() => {
    setOptimistic({});
    setArmedCmd(null);
    setCmdFeedback({});
  }, [v?.id]);

  useEffect(() => {
    if (tel?.driver_temp_c != null) {
      setTempDraft(Math.round(tel.driver_temp_c * 2) / 2);
    }
  }, [tel?.driver_temp_c]);

  if (!view || !v) {
    return (
      <div className="ev-panel p-8 text-center">
        <Car className="w-10 h-10 mx-auto mb-3 text-[var(--ink-muted)]" />
        <p className="font-semibold">Ingen biler opsat endnu</p>
        <p className="text-sm text-[var(--ink-muted)] mt-1">Tilføj en bil under Ladere eller importér din v1-database.</p>
      </div>
    );
  }

  const blocks = view.blocks ?? [];
  const chart = view.chart ?? [];
  const chargerView = state.chargers.find((c) => c.charger.active_vehicle_id === v.id) ?? state.chargers[0];
  const isPlugged =
    v.plugged ||
    v.charging ||
    (chargerView && !["disconnected", "unknown", "offline"].includes(chargerView.telemetry.state));
  const tone = TONE_MAP[view.activity.tone] ?? TONE_MAP.muted;

  // Kombinér rigtig telemetri med øjeblikkelig optimistisk status
  const effLocked = optimistic.locked ?? tel?.locked ?? true;
  const effClimate = optimistic.climate_on ?? tel?.climate_on ?? false;
  const effDefrost = optimistic.defrost_on ?? tel?.defrost_on ?? false;
  const effSentry = optimistic.sentry_mode ?? tel?.sentry_mode ?? false;
  const effDriverTemp = optimistic.driver_temp_c ?? tel?.driver_temp_c ?? tempDraft;
  const effChargeLimit = Math.round(optimistic.charge_limit_soc ?? tel?.charge_limit_soc ?? v.target_soc ?? 80);

  const setTempFeedback = (key: string, status: CmdStatus, text?: string, durationMs = 2400) => {
    setCmdFeedback((prev) => ({ ...prev, [key]: { status, text } }));
    if (status === "ok" || status === "err") {
      window.setTimeout(() => {
        setCmdFeedback((prev) => {
          if (prev[key]?.status !== status) return prev;
          const next = { ...prev };
          delete next[key];
          return next;
        });
      }, durationMs);
    }
  };

  const applyOptimistic = (patch: OptimisticControls) => {
    setOptimistic((prev) => ({ ...prev, ...patch }));
    window.setTimeout(() => {
      setOptimistic((prev) => {
        const next = { ...prev };
        for (const k of Object.keys(patch) as (keyof OptimisticControls)[]) {
          delete next[k];
        }
        return next;
      });
    }, 8000);
  };

  const setMode = async (mode: ChargeMode) => {
    setSendingMode(mode);
    try {
      await api.patchVehicle(v.id, { charge_mode: mode });
      setConfirmedMode(mode);
      window.setTimeout(() => setConfirmedMode((c) => (c === mode ? null : c)), 1800);
      onToast(`${v.name}: ${modeLabel(mode)}`);
      onRefresh();
    } catch (e) {
      onToast((e as Error).message, true);
    } finally {
      setSendingMode(null);
    }
  };

  const runCommand = async (
    tileKey: string,
    cmd: string,
    okText: string,
    options?: {
      sensitive?: boolean;
      params?: Record<string, unknown>;
      optimisticPatch?: OptimisticControls;
    },
  ) => {
    const sensitive = options?.sensitive ?? false;
    if (sensitive && armedCmd !== tileKey) {
      setArmedCmd(tileKey);
      window.setTimeout(() => setArmedCmd((cur) => (cur === tileKey ? null : cur)), 5000);
      return;
    }
    setArmedCmd(null);
    setSendingCmd(tileKey);
    setTempFeedback(tileKey, "sending", "Sender…");

    // Optimistisk skift med det samme (rulles tilbage ved fejl)
    const prevOpt = { ...optimistic };
    if (options?.optimisticPatch && !state.dry_run) {
      applyOptimistic(options.optimisticPatch);
    }

    try {
      const res = await api.vehicleCommand(v.id, cmd, options?.params ?? {});
      setTempFeedback(tileKey, "ok", okText, 2400);
      onToast(res.message || okText);
      onRefresh();
    } catch (e) {
      setOptimistic(prevOpt);
      setTempFeedback(tileKey, "err", "Fejlede", 3000);
      onToast((e as Error).message, true);
    } finally {
      setSendingCmd(null);
    }
  };

  const runWakeSync = async () => {
    setSendingCmd("sync");
    setTempFeedback("sync", "sending", "Vækker…");
    try {
      await api.syncVehicle(v.id, true);
      setTempFeedback("sync", "ok", "Opdateret", 2200);
      onToast(`Henter friske data fra ${v.name}`);
      onRefresh();
    } catch (e) {
      setTempFeedback("sync", "err", "Fejlede", 3000);
      onToast((e as Error).message, true);
    } finally {
      setSendingCmd(null);
    }
  };

  const liveKw = Math.max(tel?.charger_power_kw ?? 0, (chargerView?.telemetry.power_w ?? 0) / 1000);
  const activeSendingLabel = sendingCmd ? "Sender kommando til bilen…" : null;

  return (
    <div className="space-y-4">
      {/* Bilskifter når der er flere biler */}
      {state.vehicles.length > 1 && (
        <div className="flex items-center gap-2 overflow-x-auto pb-1">
          {state.vehicles.map((item) => {
            const active = item.vehicle.id === v.id;
            return (
              <button
                key={item.vehicle.id}
                type="button"
                onClick={() => onSelectVehicle(item.vehicle.id)}
                className={`ev-press px-3.5 py-2 rounded-full text-sm font-semibold whitespace-nowrap border min-h-[40px] flex items-center gap-2 ${
                  active
                    ? "bg-[var(--charge)] text-white border-transparent shadow-sm"
                    : "bg-[var(--surface)] text-[var(--ink)] border-[var(--line)] hover:bg-[var(--surface-2)]"
                }`}
              >
                <Car className="w-4 h-4" />
                <span>{item.vehicle.name}</span>
                {item.vehicle.soc != null && (
                  <span className={`text-xs tabular ${active ? "text-white/90" : "text-[var(--ink-muted)]"}`}>
                    {Math.round(item.vehicle.soc)}%
                  </span>
                )}
              </button>
            );
          })}
        </div>
      )}

      {/* Bil-Hero Cockpit */}
      <section className="ev-panel p-5 relative overflow-x-clip">
        <div className="flex items-start justify-between gap-4">
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-2">
              <h1 className="text-2xl font-bold tracking-tight truncate">{v.name}</h1>
              <span
                className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full text-xs font-semibold"
                style={{ color: tone.fg, background: tone.bg }}
              >
                <span className="w-1.5 h-1.5 rounded-full" style={{ background: tone.fg }} />
                {view.activity.label}
              </span>
            </div>
            <p className="text-sm text-[var(--ink-muted)] mt-1">
              {v.model_name || "Elbil"} ({v.chemistry.toUpperCase()}) · {v.capacity_kwh.toLocaleString("da-DK")} kWh
              {tel?.location_name ? ` · ${tel.location_name}` : tel?.is_home ? " · Hjemme" : ""}
            </p>
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-[var(--ink-faint)] mt-1 tabular">
              {v.last_api_sync && <span>Opdateret {fmtTime(v.last_api_sync)}</span>}
              {tel?.inside_temp_c != null && (
                <span>
                  Kabine {Math.round(tel.inside_temp_c)}°
                  {tel.outside_temp_c != null ? ` · Ude ${Math.round(tel.outside_temp_c)}°` : ""}
                </span>
              )}
            </div>
          </div>

          <BatteryRing
            soc={v.soc ?? 0}
            targetSoc={view.effective_target_soc}
            rangeKm={v.range_km}
            charging={v.charging}
          />
        </div>

        {/* Bilbillede med rolig tilstandsglød */}
        <div className="relative my-4 flex items-center justify-center min-h-[120px]">
          <div
            className="absolute bottom-1 w-3/4 h-8 rounded-full blur-2xl pointer-events-none"
            style={{ background: tone.fg, opacity: 0.18 }}
          />
          {v.image_url ? (
            <img
              src={v.image_url}
              alt={v.name}
              className="relative max-h-[155px] w-auto object-contain rounded-xl"
              loading="eager"
            />
          ) : (
            <Car className="relative w-24 h-24 text-[var(--ink-muted)] opacity-60" strokeWidth={1.3} />
          )}
        </div>

        {/* Nøgletal-række */}
        <div className="grid grid-cols-2 sm:grid-cols-4 gap-2.5 pt-2 border-t border-[var(--line)]">
          <StatCell label="Elpris nu" value={fmtPrice(state.price_now, state.currency)} />
          <StatCell
            label={isPlugged ? "Ladeeffekt" : "Klar senest"}
            value={isPlugged ? fmtKw(liveKw) : v.ready_by}
            accent={isPlugged && liveKw > 0.2 ? "var(--charge)" : undefined}
          />
          <StatCell
            label={blocks.length > 0 ? (isPlugged ? "Næste ladeblok" : "Hvis sat til nu") : "Klar senest"}
            value={blocks.length > 0 ? `${fmtTime(blocks[0].start)}–${fmtTime(blocks[0].end)}` : v.ready_by}
            accent={blocks.length > 0 ? "var(--drive)" : undefined}
          />
          <StatCell
            label={tel?.odometer_km ? "Kilometerstand" : "Planlagt effekt"}
            value={tel?.odometer_km ? fmtKm(tel.odometer_km) : fmtKw(view.plan_power_kw)}
          />
        </div>

        {/* Dry-Run Shadow-beslutning */}
        {state.dry_run && view.shadow_decision && (
          <div className="mt-3 px-3.5 py-2.5 rounded-xl bg-[var(--warn-soft)] border border-[var(--warn)]/30 text-xs text-[var(--ink)] flex items-center gap-2">
            <Shield className="w-4 h-4 shrink-0 text-[var(--warn)]" />
            <span>{view.shadow_decision}</span>
          </div>
        )}
      </section>

      {/* PRO Bilkontrol-panel med øjeblikkelig visuel feedback, per-knap spinner, bekræftelse & temperatur/ladeloft */}
      {v.supports_commands && (
        <section className="ev-panel p-4 sm:p-5 space-y-3.5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <h2 className="text-sm font-semibold">Bilkontrol</h2>
              {activeSendingLabel ? (
                <span className="inline-flex items-center gap-1.5 text-[11px] font-semibold px-2.5 py-0.5 rounded-full bg-[var(--drive-soft)] text-[var(--drive)]">
                  <Loader2 className="w-3 h-3 animate-spin" /> {activeSendingLabel}
                </span>
              ) : (
                <span
                  className="inline-flex items-center gap-1 text-[11px] font-semibold px-2 py-0.5 rounded-full"
                  style={{
                    background: effLocked ? "var(--charge-soft)" : "var(--warn-soft)",
                    color: effLocked ? "var(--charge)" : "var(--warn)",
                  }}
                >
                  {effLocked ? <Lock className="w-3 h-3" /> : <LockOpen className="w-3 h-3" />}
                  {effLocked ? "Låst" : "Ulåst"}
                </span>
              )}
            </div>
            <button
              type="button"
              onClick={() => setTempBarOpen((o) => !o)}
              className="ev-press inline-flex items-center gap-1.5 px-2.5 py-1 rounded-lg bg-[var(--surface-2)] border border-[var(--line)] text-xs font-medium text-[var(--ink-muted)] hover:text-[var(--ink)] tabular"
            >
              <Thermometer className="w-3.5 h-3.5 text-[var(--drive)]" />
              {tel?.inside_temp_c != null ? (
                <span>
                  Kabine {Math.round(tel.inside_temp_c)}°
                  {tel.outside_temp_c != null ? ` · Ude ${Math.round(tel.outside_temp_c)}°` : ""}
                </span>
              ) : (
                <span>Temp {effDriverTemp.toFixed(1).replace(".", ",")}°</span>
              )}
            </button>
          </div>

          {/* 7 symmetriske, taktile kontrolfliser */}
          <div className="grid grid-cols-2 sm:grid-cols-4 lg:grid-cols-7 gap-2.5">
            <ProControlTile
              icon={effLocked ? Lock : LockOpen}
              title={effLocked ? "Lås op" : "Lås bil"}
              subtitle={armedCmd === "lock" ? "Tryk igen!" : effLocked ? "Låst" : "Låst op"}
              active={!effLocked}
              armed={armedCmd === "lock"}
              tone={!effLocked ? "var(--warn)" : "var(--charge)"}
              toneSoft={!effLocked ? "var(--warn-soft)" : "var(--charge-soft)"}
              feedback={cmdFeedback["lock"]}
              busy={sendingCmd !== null && sendingCmd !== "lock"}
              onClick={() =>
                effLocked
                  ? void runCommand("lock", "unlock", "Låst op", {
                      sensitive: true,
                      optimisticPatch: { locked: false },
                    })
                  : void runCommand("lock", "lock", "Låst", {
                      optimisticPatch: { locked: true },
                    })
              }
            />

            <ProControlTile
              icon={Fan}
              title="Klima"
              subtitle={effClimate ? `Tændt · ${Math.round(effDriverTemp)}°` : "Slukket"}
              active={effClimate}
              tone="var(--drive)"
              toneSoft="var(--drive-soft)"
              feedback={cmdFeedback["climate"]}
              busy={sendingCmd !== null && sendingCmd !== "climate"}
              onClick={() =>
                void runCommand("climate", effClimate ? "climate_off" : "climate_on", effClimate ? "Slukket" : "Tændt", {
                  optimisticPatch: { climate_on: !effClimate, ...(effClimate ? { defrost_on: false } : {}) },
                })
              }
            />

            <ProControlTile
              icon={Wind}
              title="Afrim"
              subtitle={effDefrost ? "Aktiv" : "Fra"}
              active={effDefrost}
              tone="var(--warn)"
              toneSoft="var(--warn-soft)"
              feedback={cmdFeedback["defrost"]}
              busy={sendingCmd !== null && sendingCmd !== "defrost"}
              onClick={() =>
                void runCommand("defrost", effDefrost ? "defrost_off" : "defrost_on", effDefrost ? "Slukket" : "Afrimer", {
                  optimisticPatch: { defrost_on: !effDefrost, ...(!effDefrost ? { climate_on: true } : {}) },
                })
              }
            />

            <ProControlTile
              icon={Shield}
              title="Sentry"
              subtitle={effSentry ? "Aktiv" : "Fra"}
              active={effSentry}
              tone="var(--danger)"
              toneSoft="var(--danger-soft)"
              feedback={cmdFeedback["sentry"]}
              busy={sendingCmd !== null && sendingCmd !== "sentry"}
              onClick={() =>
                void runCommand("sentry", effSentry ? "sentry_off" : "sentry_on", effSentry ? "Slukket" : "Aktiveret", {
                  optimisticPatch: { sentry_mode: !effSentry },
                })
              }
            />

            <ProControlTile
              icon={Gauge}
              title="Ladeloft"
              subtitle={`${effChargeLimit} %`}
              active={effChargeLimit >= 95}
              tone="var(--charge)"
              toneSoft="var(--charge-soft)"
              feedback={cmdFeedback["limit"]}
              busy={sendingCmd !== null && sendingCmd !== "limit"}
              onClick={() => setLimitOpen(true)}
            />

            <ProControlTile
              icon={Sun}
              title="Blink lys"
              subtitle="Find bil"
              active={false}
              tone="var(--warn)"
              toneSoft="var(--warn-soft)"
              feedback={cmdFeedback["flash"]}
              busy={sendingCmd !== null && sendingCmd !== "flash"}
              onClick={() => void runCommand("flash", "flash", "Blinkede")}
            />

            <ProControlTile
              icon={RefreshCw}
              title="Opdatér"
              subtitle="Væk bil"
              active={false}
              tone="var(--drive)"
              toneSoft="var(--drive-soft)"
              feedback={cmdFeedback["sync"]}
              busy={sendingCmd !== null && sendingCmd !== "sync"}
              onClick={() => void runWakeSync()}
            />
          </div>

          {/* Direkte kabinetemperatur-styring (vises automatisk når Klima er tændt eller ved tryk på temp-knap) */}
          {(effClimate || tempBarOpen) && (
            <div className="ev-subpanel px-3.5 py-2.5 flex flex-wrap items-center justify-between gap-3">
              <div className="flex items-center gap-2 text-xs">
                <Thermometer className="w-4 h-4 text-[var(--drive)]" />
                <span className="font-semibold">Kabinetemperatur</span>
                {cmdFeedback["temp"]?.status === "ok" && (
                  <span className="text-[var(--charge)] font-semibold inline-flex items-center gap-1">
                    <Check className="w-3.5 h-3.5" /> Sat til {tempDraft.toFixed(1).replace(".", ",")}°
                  </span>
                )}
              </div>
              <div className="flex items-center gap-2">
                <button
                  type="button"
                  aria-label="Sænk temperatur"
                  onClick={() => setTempDraft((t) => Math.max(16, Math.round((t - 0.5) * 2) / 2))}
                  className="ev-press w-9 h-9 rounded-xl bg-[var(--surface)] border border-[var(--line)] flex items-center justify-center"
                >
                  <Minus className="w-4 h-4" />
                </button>
                <span className="w-16 text-center text-sm font-bold tabular">
                  {tempDraft.toFixed(1).replace(".", ",")}°C
                </span>
                <button
                  type="button"
                  aria-label="Hæv temperatur"
                  onClick={() => setTempDraft((t) => Math.min(28, Math.round((t + 0.5) * 2) / 2))}
                  className="ev-press w-9 h-9 rounded-xl bg-[var(--surface)] border border-[var(--line)] flex items-center justify-center"
                >
                  <Plus className="w-4 h-4" />
                </button>
                <button
                  type="button"
                  disabled={sendingCmd === "temp"}
                  onClick={() =>
                    void runCommand("temp", "set_temperature", `${tempDraft.toFixed(1).replace(".", ",")}°`, {
                      params: { temperature: tempDraft },
                      optimisticPatch: { driver_temp_c: tempDraft, climate_on: true },
                    })
                  }
                  className="ev-press px-3.5 py-2 rounded-xl text-xs font-semibold bg-[var(--drive)] text-white min-h-[36px] inline-flex items-center gap-1.5"
                >
                  {sendingCmd === "temp" ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : null}
                  Sæt
                </button>
              </div>
            </div>
          )}
        </section>
      )}

      {/* Kontekstuel ladestyring */}
      <section className="ev-panel p-4 sm:p-5">
        {!isPlugged ? (
          <div className="space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div>
                <h2 className="text-base font-semibold">Ikke tilsluttet lader</h2>
                <p className="text-xs text-[var(--ink-muted)] mt-0.5">
                  Standard når kablet sættes i: <strong className="text-[var(--ink)]">{modeLabel(v.charge_mode)}</strong> · Mål{" "}
                  {Math.round(v.target_soc)} % kl. {v.ready_by}
                </p>
              </div>
              <div className="flex items-center gap-2">
                <button
                  type="button"
                  onClick={() => setPlanOpen(true)}
                  className="ev-press px-3.5 py-2 rounded-xl text-xs font-semibold bg-[var(--surface-2)] border border-[var(--line)] hover:bg-[var(--surface-hover)] min-h-[40px] flex items-center gap-1.5"
                >
                  <SlidersHorizontal className="w-3.5 h-3.5" /> Skema og mål
                </button>
                <button
                  type="button"
                  onClick={() => setTripOpen(true)}
                  className="ev-press px-3.5 py-2 rounded-xl text-xs font-semibold bg-[var(--surface-2)] border border-[var(--line)] hover:bg-[var(--surface-hover)] min-h-[40px] flex items-center gap-1.5"
                >
                  <MapPin className="w-3.5 h-3.5" /> Engangstur
                </button>
              </div>
            </div>

            <button
              type="button"
              onClick={() => setShowUnpluggedModes((s) => !s)}
              className="text-xs font-medium text-[var(--ink-muted)] hover:text-[var(--ink)]"
            >
              {showUnpluggedModes ? "Skjul standard-tilstande" : "Skift standard-tilstand"}
            </button>

            {showUnpluggedModes && (
              <ModeGrid
                current={v.charge_mode}
                oneTimeActive={Boolean(v.one_time_deadline)}
                plugged={false}
                sendingMode={sendingMode}
                confirmedMode={confirmedMode}
                onSelect={setMode}
                onOpenPlan={() => setPlanOpen(true)}
                onOpenTrip={() => setTripOpen(true)}
              />
            )}
          </div>
        ) : (
          <div className="space-y-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h2 className="text-base font-semibold">Ladestyring</h2>
              {view.planned_kwh > 0 && (
                <span className="text-xs font-semibold text-[var(--charge)] tabular">
                  Est. {fmtMoney(view.planned_cost, state.currency)} · {fmtKwh(view.planned_kwh)}
                </span>
              )}
            </div>

            <ModeGrid
              current={v.charge_mode}
              oneTimeActive={Boolean(v.one_time_deadline)}
              plugged={true}
              sendingMode={sendingMode}
              confirmedMode={confirmedMode}
              onSelect={setMode}
              onOpenPlan={() => setPlanOpen(true)}
              onOpenTrip={() => setTripOpen(true)}
            />

            {blocks.length > 0 && (
              <div className="space-y-2 pt-2 border-t border-[var(--line)]">
                <p className="text-xs font-medium text-[var(--ink-muted)]">Planlagte ladevinduer</p>
                {blocks.map((b) => (
                  <div
                    key={`${b.start}-${b.end}`}
                    className="ev-subpanel px-3.5 py-2.5 flex items-center justify-between gap-3 text-sm"
                  >
                    <div className="flex items-center gap-2 tabular font-semibold">
                      <BatteryCharging className="w-4 h-4 text-[var(--charge)]" />
                      <span>
                        {fmtTime(b.start)} – {fmtTime(b.end)}
                      </span>
                    </div>
                    <span className="text-xs text-[var(--ink-muted)] tabular">
                      {fmtKwh(b.kwh)} · {fmtMoney(b.cost, state.currency)} · {b.amps} A
                    </span>
                  </div>
                ))}
              </div>
            )}
          </div>
        )}
      </section>

      {/* Interaktiv Elpris- & Ladeplangraf */}
      <PricePlanChart points={chart} currency={state.currency} />

      {/* Lade-assistent + Seneste færdige ladning */}
      <div className="grid grid-cols-1 lg:grid-cols-2 gap-4">
        {view.assistant && (
          <section className="ev-panel p-4 sm:p-5 space-y-2.5">
            <div className="flex items-center justify-between gap-2">
              <h2 className="text-base font-semibold flex items-center gap-2">
                <Sparkles className="w-4 h-4 text-[var(--drive)]" /> Lade-assistent
              </h2>
              {view.assistant.savings_kr >= 2 && (
                <span className="text-xs font-semibold px-2.5 py-1 rounded-full bg-[var(--charge-soft)] text-[var(--charge)] tabular">
                  Spar ca. {Math.round(view.assistant.savings_kr)} kr
                </span>
              )}
            </div>
            <p className="text-sm font-medium">{view.assistant.headline}</p>
            <p className="text-xs text-[var(--ink-muted)] leading-relaxed">{view.assistant.detail}</p>
            {view.assistant.lfp_tip && <p className="text-xs text-[var(--charge)] pt-0.5">{view.assistant.lfp_tip}</p>}
            {v.charge_mode !== "smart" && (
              <div className="pt-1">
                <button
                  type="button"
                  onClick={() => void setMode("smart")}
                  className="ev-press px-3.5 py-2 rounded-xl text-xs font-semibold bg-[var(--charge-soft)] text-[var(--charge)] min-h-[36px]"
                >
                  Skift til Smart ladning
                </button>
              </div>
            )}
          </section>
        )}

        {view.charge_report && (
          <section className="ev-panel p-4 sm:p-5 space-y-3">
            <div className="flex items-center justify-between gap-2">
              <h2 className="text-base font-semibold flex items-center gap-2">
                <CheckCircle2 className="w-4 h-4 text-[var(--charge)]" /> Seneste hjemmeladning
              </h2>
              {view.charge_report.saved_kr >= 1 && (
                <span className="text-xs font-semibold text-[var(--charge)] tabular">
                  Sparet {fmtMoney(view.charge_report.saved_kr, view.charge_report.currency)}
                </span>
              )}
            </div>
            <div className="grid grid-cols-3 gap-2">
              {view.charge_report.soc_start != null && view.charge_report.soc_end != null && (
                <div className="ev-subpanel p-2.5">
                  <div className="text-[11px] text-[var(--ink-muted)]">Batteri</div>
                  <div className="text-sm font-bold tabular">
                    {Math.round(view.charge_report.soc_start)}% → {Math.round(view.charge_report.soc_end)}%
                  </div>
                </div>
              )}
              <div className="ev-subpanel p-2.5">
                <div className="text-[11px] text-[var(--ink-muted)]">Energi</div>
                <div className="text-sm font-bold tabular">{fmtKwh(view.charge_report.kwh)}</div>
              </div>
              <div className="ev-subpanel p-2.5">
                <div className="text-[11px] text-[var(--ink-muted)]">Pris</div>
                <div className="text-sm font-bold tabular">
                  {fmtMoney(view.charge_report.cost, view.charge_report.currency)}
                </div>
              </div>
            </div>
            <p className="text-xs text-[var(--ink-muted)] tabular">
              Gns. {fmtPrice(view.charge_report.avg_price, view.charge_report.currency)}
              {view.charge_report.finished_at ? ` · Slut ${fmtTime(view.charge_report.finished_at)}` : ""}
            </p>
          </section>
        )}
      </div>

      {/* Sheets til Skema, Engangstur & Ladeloft på bilen */}
      <PlanSheet
        open={planOpen}
        vehicle={v}
        onClose={() => setPlanOpen(false)}
        onSave={async (patch) => {
          await api.patchVehicle(v.id, patch);
          onToast("Ladeplan gemt");
          onRefresh();
          setPlanOpen(false);
        }}
      />
      <OneTimeTripSheet
        open={tripOpen}
        vehicle={v}
        onClose={() => setTripOpen(false)}
        onSave={async (deadline, targetSoc, clear) => {
          if (clear) {
            await api.patchVehicle(v.id, { clear_one_time: true });
            onToast("Engangstur annulleret");
          } else {
            await api.patchVehicle(v.id, { one_time_deadline: deadline, one_time_target_soc: targetSoc });
            onToast("Engangstur gemt");
          }
          onRefresh();
          setTripOpen(false);
        }}
      />
      <ChargeLimitSheet
        open={limitOpen}
        vehicleName={v.name}
        currentLimit={effChargeLimit}
        onClose={() => setLimitOpen(false)}
        onApply={async (pct) => {
          setLimitOpen(false);
          await runCommand("limit", "set_charge_limit", `Sat til ${pct} %`, {
            params: { percent: pct },
            optimisticPatch: { charge_limit_soc: pct },
          });
        }}
      />
    </div>
  );
}

function StatCell({ label, value, accent }: { label: string; value: string; accent?: string }) {
  return (
    <div className="ev-subpanel px-3 py-2.5">
      <div className="text-[11px] text-[var(--ink-muted)]">{label}</div>
      <div className="text-sm font-semibold tabular mt-0.5 truncate" style={accent ? { color: accent } : undefined}>
        {value}
      </div>
    </div>
  );
}

function ProControlTile({
  icon: Icon,
  title,
  subtitle,
  active,
  armed = false,
  tone,
  toneSoft,
  feedback,
  busy,
  onClick,
}: {
  icon: typeof Lock;
  title: string;
  subtitle: string;
  active: boolean;
  armed?: boolean;
  tone: string;
  toneSoft: string;
  feedback?: { status: CmdStatus; text?: string };
  busy: boolean;
  onClick: () => void;
}) {
  const st = feedback?.status ?? "idle";
  const isSending = st === "sending";
  const isOk = st === "ok";
  const isErr = st === "err";

  const borderColor = isErr
    ? "var(--danger)"
    : isOk
    ? "var(--charge)"
    : armed
    ? "var(--warn)"
    : isSending || active
    ? tone
    : "var(--line)";

  const bg = isErr
    ? "var(--danger-soft)"
    : isOk
    ? "var(--charge-soft)"
    : armed
    ? "var(--warn-soft)"
    : active
    ? toneSoft
    : "var(--surface-2)";

  const badgeBg = isErr
    ? "var(--danger)"
    : isOk
    ? "var(--charge)"
    : armed
    ? "var(--warn)"
    : active || isSending
    ? tone
    : "var(--surface)";

  const badgeFg = isErr || isOk || armed || active || isSending ? "#ffffff" : "var(--ink-muted)";

  const subText = isSending
    ? feedback?.text || "Sender…"
    : isOk
    ? feedback?.text || "Udført"
    : isErr
    ? feedback?.text || "Fejlede"
    : subtitle;

  return (
    <button
      type="button"
      disabled={busy || isSending}
      onClick={onClick}
      className={`ev-press p-3 rounded-2xl border text-left flex flex-col justify-between gap-2.5 min-h-[92px] relative ${
        armed ? "ev-armed" : ""
      } ${busy ? "opacity-60" : ""}`}
      style={{
        background: bg,
        borderColor,
        boxShadow: active || isOk ? `0 0 0 1px ${borderColor}30` : undefined,
      }}
    >
      <div className="flex items-center justify-between w-full">
        <span
          className="w-9 h-9 rounded-xl flex items-center justify-center transition-colors shrink-0"
          style={{ background: badgeBg, color: badgeFg }}
        >
          {isSending ? (
            <Loader2 className="w-4 h-4 animate-spin" />
          ) : isOk ? (
            <Check className="w-4 h-4" strokeWidth={2.6} />
          ) : isErr ? (
            <X className="w-4 h-4" strokeWidth={2.6} />
          ) : (
            <Icon className="w-4 h-4" />
          )}
        </span>
        {active && !isSending && !isOk && !isErr && (
          <span className="w-2 h-2 rounded-full shrink-0" style={{ background: tone }} />
        )}
      </div>

      <div className="min-w-0">
        <div className="text-xs sm:text-[13px] font-semibold leading-tight truncate text-[var(--ink)]">{title}</div>
        <div
          className="text-[11px] font-medium leading-tight mt-0.5 truncate tabular"
          style={{
            color: isErr
              ? "var(--danger)"
              : isOk
              ? "var(--charge)"
              : armed
              ? "var(--warn)"
              : active || isSending
              ? tone
              : "var(--ink-muted)",
          }}
        >
          {subText}
        </div>
      </div>
    </button>
  );
}

function ModeGrid({
  current,
  oneTimeActive,
  plugged,
  sendingMode,
  confirmedMode,
  onSelect,
  onOpenPlan,
  onOpenTrip,
}: {
  current: ChargeMode;
  oneTimeActive: boolean;
  plugged: boolean;
  sendingMode: ChargeMode | null;
  confirmedMode: ChargeMode | null;
  onSelect: (m: ChargeMode) => void;
  onOpenPlan: () => void;
  onOpenTrip: () => void;
}) {
  const tiles = [
    {
      id: "smart",
      mode: "smart" as ChargeMode | null,
      title: "Smart",
      sub: "Billigste timer",
      icon: Zap,
      active: current === "smart",
      color: "var(--charge)",
      soft: "var(--charge-soft)",
      action: () => onSelect("smart"),
    },
    {
      id: "plan",
      mode: null,
      title: "Skema og mål",
      sub: "Klar-tid, % & pris",
      icon: Calendar,
      active: false,
      color: "var(--drive)",
      soft: "var(--drive-soft)",
      action: onOpenPlan,
    },
    {
      id: "trip",
      mode: null,
      title: "Engangstur",
      sub: oneTimeActive ? "Planlagt" : "Enkelt afgang",
      icon: Clock,
      active: oneTimeActive,
      color: "var(--drive)",
      soft: "var(--drive-soft)",
      action: onOpenTrip,
    },
    ...(plugged
      ? [
          {
            id: "now",
            mode: "now" as ChargeMode | null,
            title: "Lad nu",
            sub: "Fuld styrke straks",
            icon: Flame,
            active: current === "now",
            color: "var(--warn)",
            soft: "var(--warn-soft)",
            action: () => onSelect("now"),
          },
          {
            id: "pause",
            mode: "pause" as ChargeMode | null,
            title: "Pause",
            sub: "Sæt på hold",
            icon: Pause,
            active: current === "pause",
            color: "var(--ink-muted)",
            soft: "var(--surface-2)",
            action: () => onSelect("pause"),
          },
          {
            id: "off",
            mode: "off" as ChargeMode | null,
            title: "Fra",
            sub: "Ingen opladning",
            icon: Square,
            active: current === "off",
            color: "var(--danger)",
            soft: "var(--danger-soft)",
            action: () => onSelect("off"),
          },
        ]
      : []),
  ];

  const extraModes: { id: ChargeMode; label: string }[] = [
    { id: "solar_cheapest", label: "Sol + billigst" },
    { id: "solar", label: "Kun sol" },
    { id: "price_cap", label: "Prisloft" },
    { id: "manual", label: "Manuel" },
  ];

  return (
    <div className="space-y-2.5">
      <div className="grid grid-cols-3 gap-2.5">
        {tiles.map((t) => {
          const Icon = t.icon;
          const isSending = t.mode != null && sendingMode === t.mode;
          const isConfirmed = t.mode != null && confirmedMode === t.mode;
          return (
            <button
              key={t.id}
              type="button"
              disabled={sendingMode !== null}
              onClick={t.action}
              className="ev-press p-3 rounded-2xl border text-left min-h-[80px] flex flex-col justify-between"
              style={{
                background: t.active ? t.soft : "var(--surface-2)",
                borderColor: t.active || isSending ? t.color : "var(--line)",
              }}
            >
              <div className="flex items-center justify-between w-full">
                {isSending ? (
                  <Loader2 className="w-4 h-4 animate-spin" style={{ color: t.color }} />
                ) : isConfirmed ? (
                  <Check className="w-4 h-4 text-[var(--charge)]" strokeWidth={2.6} />
                ) : (
                  <Icon className="w-4 h-4" style={{ color: t.active ? t.color : "var(--ink-muted)" }} />
                )}
                {t.active && !isSending && <span className="w-2 h-2 rounded-full" style={{ background: t.color }} />}
              </div>
              <div>
                <div className="text-xs sm:text-sm font-semibold">{t.title}</div>
                <div className="text-[11px] text-[var(--ink-muted)] truncate">{isSending ? "Skifter…" : t.sub}</div>
              </div>
            </button>
          );
        })}
      </div>
      <div className="flex flex-wrap gap-1.5">
        {extraModes.map((em) => {
          const active = current === em.id;
          const isSending = sendingMode === em.id;
          return (
            <button
              key={em.id}
              type="button"
              disabled={sendingMode !== null}
              onClick={() => onSelect(em.id)}
              className={`ev-press px-3 py-1.5 rounded-xl text-xs font-semibold border min-h-[36px] inline-flex items-center gap-1.5 ${
                active
                  ? "bg-[var(--drive-soft)] border-[var(--drive)] text-[var(--drive)]"
                  : "bg-[var(--surface-2)] border-[var(--line)] text-[var(--ink-muted)] hover:text-[var(--ink)]"
              }`}
            >
              {isSending && <Loader2 className="w-3 h-3 animate-spin" />}
              {em.label}
            </button>
          );
        })}
      </div>
    </div>
  );
}

function PlanSheet({
  open,
  vehicle,
  onClose,
  onSave,
}: {
  open: boolean;
  vehicle: VehicleView["vehicle"];
  onClose: () => void;
  onSave: (patch: Record<string, unknown>) => Promise<void>;
}) {
  const [target, setTarget] = useState(Math.round(vehicle.target_soc));
  const [minSoc, setMinSoc] = useState(Math.round(vehicle.min_soc));
  const [readyBy, setReadyBy] = useState(vehicle.ready_by || "07:00");
  const [strategy, setStrategy] = useState(vehicle.plan_strategy || "daily");
  const [priceCap, setPriceCap] = useState(String(vehicle.price_cap ?? 2.0));
  const [cheapLimit, setCheapLimit] = useState(vehicle.cheap_price_limit != null ? String(vehicle.cheap_price_limit) : "");
  const [bonusSoc, setBonusSoc] = useState(Math.round(vehicle.bonus_soc || 90));
  const [saving, setSaving] = useState(false);

  return (
    <ModalSheet open={open} title={`Ladeplan for ${vehicle.name}`} onClose={onClose}>
      <div className="space-y-4 max-h-[75dvh] overflow-y-auto pr-1">
        <div>
          <div className="flex justify-between text-sm font-medium mb-1.5">
            <span>Mål-batteri</span>
            <span className="tabular font-bold text-[var(--charge)]">{target} %</span>
          </div>
          <input
            type="range"
            min={50}
            max={100}
            step={5}
            value={target}
            onChange={(e) => setTarget(Number(e.target.value))}
            className="w-full accent-[var(--charge)]"
          />
          <div className="flex gap-1.5 mt-1.5">
            {[60, 80, 90, 100].map((p) => (
              <button
                key={p}
                type="button"
                onClick={() => setTarget(p)}
                className={`ev-press flex-1 py-1.5 rounded-lg text-xs font-semibold border ${
                  target === p
                    ? "bg-[var(--charge-soft)] border-[var(--charge)] text-[var(--charge)]"
                    : "bg-[var(--surface-2)] border-[var(--line)] text-[var(--ink-muted)]"
                }`}
              >
                {p}%
              </button>
            ))}
          </div>
        </div>

        <div>
          <div className="flex justify-between text-sm font-medium mb-1.5">
            <span>Nød-minimum (lades straks under)</span>
            <span className="tabular font-semibold">{minSoc} %</span>
          </div>
          <input
            type="range"
            min={10}
            max={50}
            step={5}
            value={minSoc}
            onChange={(e) => setMinSoc(Number(e.target.value))}
            className="w-full accent-[var(--drive)]"
          />
        </div>

        <div className="grid grid-cols-2 gap-3">
          <div>
            <label className="block text-xs font-medium text-[var(--ink-muted)] mb-1">Klar senest</label>
            <input
              type="time"
              value={readyBy}
              onChange={(e) => setReadyBy(e.target.value)}
              className="w-full px-3 py-2.5 rounded-xl bg-[var(--surface-2)] border border-[var(--line)] text-sm tabular"
            />
          </div>
          <div>
            <label className="block text-xs font-medium text-[var(--ink-muted)] mb-1">Strategi</label>
            <select
              value={strategy}
              onChange={(e) => setStrategy(e.target.value)}
              className="w-full px-3 py-2.5 rounded-xl bg-[var(--surface-2)] border border-[var(--line)] text-sm"
            >
              <option value="daily">Hver nat</option>
              <option value="week_safe">Uge · Tryg</option>
              <option value="week_cheapest">Uge · Billigst</option>
            </select>
          </div>
        </div>

        <div className="grid grid-cols-2 gap-3 pt-2 border-t border-[var(--line)]">
          <div>
            <label className="block text-xs font-medium text-[var(--ink-muted)] mb-1">Prisloft (kr/kWh)</label>
            <input
              type="number"
              step="0.05"
              value={priceCap}
              onChange={(e) => setPriceCap(e.target.value)}
              className="w-full px-3 py-2.5 rounded-xl bg-[var(--surface-2)] border border-[var(--line)] text-sm tabular"
            />
          </div>
          <div>
            <label className="block text-xs font-medium text-[var(--ink-muted)] mb-1">Lad altid under (kr)</label>
            <input
              type="text"
              placeholder="Fra (tom)"
              value={cheapLimit}
              onChange={(e) => setCheapLimit(e.target.value)}
              className="w-full px-3 py-2.5 rounded-xl bg-[var(--surface-2)] border border-[var(--line)] text-sm tabular"
            />
          </div>
        </div>

        {cheapLimit.trim() !== "" && (
          <div>
            <div className="flex justify-between text-xs font-medium mb-1">
              <span className="text-[var(--ink-muted)]">Bonus-mål ved ekstra billig strøm</span>
              <span className="tabular font-semibold">{bonusSoc} %</span>
            </div>
            <input
              type="range"
              min={80}
              max={100}
              step={5}
              value={bonusSoc}
              onChange={(e) => setBonusSoc(Number(e.target.value))}
              className="w-full accent-[var(--charge)]"
            />
          </div>
        )}

        <button
          type="button"
          disabled={saving}
          onClick={async () => {
            setSaving(true);
            try {
              const patch: Record<string, unknown> = {
                target_soc: target,
                ready_by: readyBy,
                min_soc: minSoc,
                plan_strategy: strategy,
                price_cap: Number(priceCap) || 2.0,
                bonus_soc: bonusSoc,
              };
              if (cheapLimit.trim() === "") {
                patch.clear_cheap_price_limit = true;
              } else {
                patch.cheap_price_limit = Number(cheapLimit.replace(",", "."));
              }
              await onSave(patch);
            } finally {
              setSaving(false);
            }
          }}
          className="ev-press w-full py-3 rounded-xl font-semibold text-sm bg-[var(--charge)] text-white min-h-[44px]"
        >
          {saving ? "Gemmer..." : "Gem ladeplan"}
        </button>
      </div>
    </ModalSheet>
  );
}

function ChargeLimitSheet({
  open,
  vehicleName,
  currentLimit,
  onClose,
  onApply,
}: {
  open: boolean;
  vehicleName: string;
  currentLimit: number;
  onClose: () => void;
  onApply: (pct: number) => Promise<void>;
}) {
  const [pct, setPct] = useState(currentLimit);
  useEffect(() => {
    setPct(currentLimit);
  }, [currentLimit, open]);

  return (
    <ModalSheet open={open} title={`Ladeloft på ${vehicleName}`} onClose={onClose}>
      <div className="space-y-4">
        <div className="text-center">
          <div className="text-4xl font-bold tabular text-[var(--charge)]">{pct} %</div>
          <p className="text-xs text-[var(--ink-muted)] mt-1">Sendes direkte til bilens indbyggede ladegrænse</p>
        </div>
        <input
          type="range"
          min={50}
          max={100}
          step={5}
          value={pct}
          onChange={(e) => setPct(Number(e.target.value))}
          className="w-full accent-[var(--charge)]"
        />
        <div className="grid grid-cols-4 gap-2">
          {[60, 80, 90, 100].map((v) => (
            <button
              key={v}
              type="button"
              onClick={() => setPct(v)}
              className={`ev-press py-2.5 rounded-xl text-sm font-semibold border ${
                pct === v
                  ? "bg-[var(--charge-soft)] border-[var(--charge)] text-[var(--charge)]"
                  : "bg-[var(--surface-2)] border-[var(--line)]"
              }`}
            >
              {v}%
            </button>
          ))}
        </div>
        <button
          type="button"
          onClick={() => void onApply(pct)}
          className="ev-press w-full py-3 rounded-xl font-semibold text-sm bg-[var(--charge)] text-white min-h-[44px]"
        >
          Send {pct} % til bilen
        </button>
      </div>
    </ModalSheet>
  );
}

function OneTimeTripSheet({
  open,
  vehicle,
  onClose,
  onSave,
}: {
  open: boolean;
  vehicle: VehicleView["vehicle"];
  onClose: () => void;
  onSave: (deadlineIso: string, targetSoc: number, clear: boolean) => Promise<void>;
}) {
  const defDt = new Date(Date.now() + 14 * 3600 * 1000);
  const localVal = new Date(defDt.getTime() - defDt.getTimezoneOffset() * 60000).toISOString().slice(0, 16);
  const [dtLocal, setDtLocal] = useState(localVal);
  const [target, setTarget] = useState(Math.round(vehicle.one_time_target_soc ?? 100));
  const [saving, setSaving] = useState(false);

  return (
    <ModalSheet open={open} title="Planlæg engangstur" onClose={onClose}>
      <div className="space-y-4">
        <div>
          <label className="block text-sm font-medium mb-1.5">Afgangstidspunkt</label>
          <input
            type="datetime-local"
            value={dtLocal}
            onChange={(e) => setDtLocal(e.target.value)}
            className="w-full px-3.5 py-2.5 rounded-xl bg-[var(--surface-2)] border border-[var(--line)] text-sm tabular"
          />
        </div>
        <div>
          <div className="flex justify-between text-sm font-medium mb-1.5">
            <span>Ønsket batteri</span>
            <span className="tabular font-bold text-[var(--drive)]">{target} %</span>
          </div>
          <input
            type="range"
            min={50}
            max={100}
            step={5}
            value={target}
            onChange={(e) => setTarget(Number(e.target.value))}
            className="w-full accent-[var(--drive)]"
          />
        </div>
        <button
          type="button"
          disabled={saving}
          onClick={async () => {
            setSaving(true);
            try {
              await onSave(new Date(dtLocal).toISOString(), target, false);
            } finally {
              setSaving(false);
            }
          }}
          className="ev-press w-full py-3 rounded-xl font-semibold text-sm bg-[var(--drive)] text-white min-h-[44px]"
        >
          Gem engangstur
        </button>
        {vehicle.one_time_deadline && (
          <button
            type="button"
            disabled={saving}
            onClick={async () => {
              setSaving(true);
              try {
                await onSave("", target, true);
              } finally {
                setSaving(false);
              }
            }}
            className="ev-press w-full py-2.5 rounded-xl font-semibold text-sm text-[var(--danger)] bg-[var(--danger-soft)] min-h-[44px]"
          >
            Annullér aktiv engangstur
          </button>
        )}
      </div>
    </ModalSheet>
  );
}

function modeLabel(m: ChargeMode): string {
  switch (m) {
    case "smart":
      return "Smart (billigst)";
    case "solar_cheapest":
      return "Sol + billigst";
    case "solar":
      return "Kun sol";
    case "price_cap":
      return "Prisloft";
    case "now":
      return "Lad nu";
    case "pause":
      return "Pause";
    case "off":
      return "Fra";
    default:
      return "Manuel";
  }
}
