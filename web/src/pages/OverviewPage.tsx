import { useState } from "react";
import {
  BatteryCharging,
  Calendar,
  Car,
  CheckCircle2,
  Clock,
  Fan,
  Flame,
  Lock,
  LockOpen,
  MapPin,
  Pause,
  Shield,
  SlidersHorizontal,
  Sparkles,
  Square,
  Wind,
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

export function OverviewPage({ state, selectedVehicleId, onSelectVehicle, onToast, onRefresh }: Props) {
  const [busy, setBusy] = useState(false);
  const [armedCmd, setArmedCmd] = useState<string | null>(null);
  const [planOpen, setPlanOpen] = useState(false);
  const [tripOpen, setTripOpen] = useState(false);
  const [showUnpluggedModes, setShowUnpluggedModes] = useState(false);

  const view: VehicleView | undefined =
    state.vehicles.find((v) => v.vehicle.id === selectedVehicleId) ?? state.vehicles[0];

  if (!view) {
    return (
      <div className="ev-panel p-8 text-center">
        <Car className="w-10 h-10 mx-auto mb-3 text-[var(--ink-muted)]" />
        <p className="font-semibold">Ingen biler opsat endnu</p>
        <p className="text-sm text-[var(--ink-muted)] mt-1">Tilføj en bil eller importér din v1-database.</p>
      </div>
    );
  }

  const v = view.vehicle;
  const tel = view.telemetry;
  const blocks = view.blocks ?? [];
  const chart = view.chart ?? [];
  const chargerView = state.chargers.find((c) => c.charger.active_vehicle_id === v.id) ?? state.chargers[0];
  const isPlugged = v.plugged || v.charging || (chargerView && !["disconnected", "unknown", "offline"].includes(chargerView.telemetry.state));
  const tone = TONE_MAP[view.activity.tone] ?? TONE_MAP.muted;

  const setMode = async (mode: ChargeMode) => {
    setBusy(true);
    try {
      await api.patchVehicle(v.id, { charge_mode: mode });
      onToast(`${v.name}: tilstand ændret`);
      onRefresh();
    } catch (e) {
      onToast((e as Error).message, true);
    } finally {
      setBusy(false);
    }
  };

  const runCommand = async (cmd: string, label: string, sensitive = false) => {
    if (sensitive && armedCmd !== cmd) {
      setArmedCmd(cmd);
      window.setTimeout(() => setArmedCmd((cur) => (cur === cmd ? null : cur)), 5000);
      return;
    }
    setArmedCmd(null);
    setBusy(true);
    try {
      const res = await api.vehicleCommand(v.id, cmd);
      onToast(res.message || label);
    } catch (e) {
      onToast((e as Error).message, true);
    } finally {
      setBusy(false);
    }
  };

  const liveKw = Math.max(tel?.charger_power_kw ?? 0, (chargerView?.telemetry.power_w ?? 0) / 1000);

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
                className={`px-3.5 py-2 rounded-full text-sm font-semibold whitespace-nowrap border transition-colors min-h-[40px] flex items-center gap-2 ${
                  active
                    ? "bg-[var(--charge)] text-white border-transparent"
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
            </p>
            {v.last_api_sync && (
              <p className="text-xs text-[var(--ink-faint)] mt-0.5 tabular">
                Sidst opdateret {fmtTime(v.last_api_sync)}
              </p>
            )}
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
            value={
              blocks.length > 0
                ? `${fmtTime(blocks[0].start)}–${fmtTime(blocks[0].end)}`
                : v.ready_by
            }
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

      {/* Bilkommandoer (2-trins sikkerhed på følsomme handlinger) */}
      {v.supports_commands && (
        <section className="ev-panel p-3 space-y-2.5 sm:space-y-0 sm:flex sm:items-center sm:gap-2">
          <div className="grid grid-cols-2 sm:flex sm:items-center gap-2">
            <CmdButton
              icon={tel?.locked === false ? LockOpen : Lock}
              label={armedCmd === "unlock" ? "Tryk igen" : tel?.locked === false ? "Lås bil" : "Lås op"}
              active={tel?.locked === false || armedCmd === "unlock"}
              tone={armedCmd === "unlock" ? "var(--warn)" : undefined}
              disabled={busy}
              onClick={() =>
                tel?.locked === false
                  ? runCommand("lock", "Bilen låses")
                  : runCommand("unlock", "Bilen låses op", true)
              }
            />
            <CmdButton
              icon={Fan}
              label={tel?.climate_on ? "Klima til" : "Klima"}
              active={Boolean(tel?.climate_on)}
              tone="var(--drive)"
              disabled={busy}
              onClick={() => runCommand(tel?.climate_on ? "climate_off" : "climate_on", "Klima skiftet")}
            />
            <CmdButton
              icon={Wind}
              label="Afrimning"
              active={Boolean(tel?.defrost_on)}
              tone="var(--warn)"
              disabled={busy}
              onClick={() => runCommand(tel?.defrost_on ? "defrost_off" : "defrost_on", "Afrimning skiftet")}
            />
            <CmdButton
              icon={Shield}
              label="Sentry"
              active={Boolean(tel?.sentry_mode)}
              tone="var(--danger)"
              disabled={busy}
              onClick={() => runCommand(tel?.sentry_mode ? "sentry_off" : "sentry_on", "Sentry skiftet")}
            />
          </div>
          {tel?.inside_temp_c != null && (
            <div className="sm:ml-auto flex items-center justify-between sm:justify-end gap-2 px-1 sm:pl-2">
              <span className="text-xs text-[var(--ink-muted)] tabular whitespace-nowrap">
                Kabine {Math.round(tel.inside_temp_c)}°
                {tel.outside_temp_c != null ? ` · Ude ${Math.round(tel.outside_temp_c)}°` : ""}
              </span>
            </div>
          )}
        </section>
      )}

      {/* Kontekstuel ladestyring (skjuler plug-in-knapper når bilen ikke er tilsluttet) */}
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
                  className="px-3.5 py-2 rounded-xl text-xs font-semibold bg-[var(--surface-2)] border border-[var(--line)] hover:bg-[var(--surface-hover)] min-h-[40px] flex items-center gap-1.5"
                >
                  <SlidersHorizontal className="w-3.5 h-3.5" /> Skema og mål
                </button>
                <button
                  type="button"
                  onClick={() => setTripOpen(true)}
                  className="px-3.5 py-2 rounded-xl text-xs font-semibold bg-[var(--surface-2)] border border-[var(--line)] hover:bg-[var(--surface-hover)] min-h-[40px] flex items-center gap-1.5"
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
                busy={busy}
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
              busy={busy}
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
          <section className="ev-panel p-4 sm:p-5 space-y-2">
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
            {view.assistant.lfp_tip && (
              <p className="text-xs text-[var(--charge)] pt-1">{view.assistant.lfp_tip}</p>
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

      {/* Sheets til Skema & Engangstur */}
      <PlanSheet
        open={planOpen}
        vehicle={v}
        onClose={() => setPlanOpen(false)}
        onSave={async (targetSoc, readyBy, minSoc) => {
          await api.patchVehicle(v.id, { target_soc: targetSoc, ready_by: readyBy, min_soc: minSoc });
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

function CmdButton({
  icon: Icon,
  label,
  active,
  tone,
  disabled,
  onClick,
}: {
  icon: typeof Lock;
  label: string;
  active: boolean;
  tone?: string;
  disabled: boolean;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      disabled={disabled}
      onClick={onClick}
      className="px-3.5 py-2.5 rounded-xl min-h-[42px] text-xs font-semibold flex items-center gap-2 whitespace-nowrap border transition-colors"
      style={{
        background: active ? "var(--surface-2)" : "transparent",
        borderColor: active && tone ? tone : "var(--line)",
        color: active && tone ? tone : "var(--ink)",
      }}
    >
      <Icon className="w-4 h-4" />
      <span>{label}</span>
    </button>
  );
}

function ModeGrid({
  current,
  oneTimeActive,
  plugged,
  busy,
  onSelect,
  onOpenPlan,
  onOpenTrip,
}: {
  current: ChargeMode;
  oneTimeActive: boolean;
  plugged: boolean;
  busy: boolean;
  onSelect: (m: ChargeMode) => void;
  onOpenPlan: () => void;
  onOpenTrip: () => void;
}) {
  const tiles = [
    { id: "smart", title: "Smart", sub: "Billigste timer", icon: Zap, active: current === "smart", color: "var(--charge)", action: () => onSelect("smart") },
    { id: "plan", title: "Skema og mål", sub: "Klar-tid, % & pris", icon: Calendar, active: false, color: "var(--drive)", action: onOpenPlan },
    { id: "trip", title: "Engangstur", sub: oneTimeActive ? "Planlagt" : "Enkelt afgang", icon: Clock, active: oneTimeActive, color: "var(--drive)", action: onOpenTrip },
    ...(plugged
      ? [
          { id: "now", title: "Lad nu", sub: "Fuld styrke straks", icon: Flame, active: current === "now", color: "var(--warn)", action: () => onSelect("now") },
          { id: "pause", title: "Pause", sub: "Sæt på hold", icon: Pause, active: current === "pause", color: "var(--ink-muted)", action: () => onSelect("pause") },
          { id: "off", title: "Fra", sub: "Ingen opladning", icon: Square, active: current === "off", color: "var(--danger)", action: () => onSelect("off") },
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
          return (
            <button
              key={t.id}
              type="button"
              disabled={busy}
              onClick={t.action}
              className="p-3 rounded-2xl border text-left transition-colors min-h-[76px] flex flex-col justify-between"
              style={{
                background: t.active ? "var(--surface-2)" : "transparent",
                borderColor: t.active ? t.color : "var(--line)",
              }}
            >
              <Icon className="w-4 h-4" style={{ color: t.active ? t.color : "var(--ink-muted)" }} />
              <div>
                <div className="text-xs sm:text-sm font-semibold">{t.title}</div>
                <div className="text-[11px] text-[var(--ink-muted)] truncate">{t.sub}</div>
              </div>
            </button>
          );
        })}
      </div>
      <div className="flex flex-wrap gap-1.5">
        {extraModes.map((em) => {
          const active = current === em.id;
          return (
            <button
              key={em.id}
              type="button"
              disabled={busy}
              onClick={() => onSelect(em.id)}
              className={`px-3 py-1.5 rounded-xl text-xs font-semibold border transition-colors min-h-[34px] ${
                active
                  ? "bg-[var(--drive-soft)] border-[var(--drive)] text-[var(--drive)]"
                  : "bg-[var(--surface-2)] border-[var(--line)] text-[var(--ink-muted)] hover:text-[var(--ink)]"
              }`}
            >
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
  onSave: (targetSoc: number, readyBy: string, minSoc: number) => Promise<void>;
}) {
  const [target, setTarget] = useState(Math.round(vehicle.target_soc));
  const [minSoc, setMinSoc] = useState(Math.round(vehicle.min_soc));
  const [readyBy, setReadyBy] = useState(vehicle.ready_by || "07:00");
  const [saving, setSaving] = useState(false);

  return (
    <ModalSheet open={open} title={`Ladeplan for ${vehicle.name}`} onClose={onClose}>
      <div className="space-y-4">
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
        <div>
          <label className="block text-sm font-medium mb-1.5">Klar senest</label>
          <input
            type="time"
            value={readyBy}
            onChange={(e) => setReadyBy(e.target.value)}
            className="w-full px-3.5 py-2.5 rounded-xl bg-[var(--surface-2)] border border-[var(--line)] text-sm tabular"
          />
        </div>
        <button
          type="button"
          disabled={saving}
          onClick={async () => {
            setSaving(true);
            try {
              await onSave(target, readyBy, minSoc);
            } finally {
              setSaving(false);
            }
          }}
          className="w-full py-3 rounded-xl font-semibold text-sm bg-[var(--charge)] text-white min-h-[44px]"
        >
          {saving ? "Gemmer..." : "Gem plan"}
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
          className="w-full py-3 rounded-xl font-semibold text-sm bg-[var(--drive)] text-white min-h-[44px]"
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
            className="w-full py-2.5 rounded-xl font-semibold text-sm text-[var(--danger)] bg-[var(--danger-soft)] min-h-[44px]"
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
