import { useEffect, useState } from "react";
import {
  BatteryCharging,
  Calendar,
  Car,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  Clock,
  Flame,
  Loader2,
  MapPin,
  Pause,
  Shield,
  SlidersHorizontal,
  Sparkles,
  Square,
  Users,
  Zap,
} from "lucide-react";
import { api, type ChargeMode, type DashboardState, type VehicleDetails, type VehicleView } from "../api/client";
import { ActiveGuestBanner, GuestChargeModal } from "../components/GuestChargeModal";
import { ModalSheet } from "../components/ModalSheet";
import { PricePlanChart } from "../components/PricePlanChart";
import { TeslaControlCenter, type ControlCmdStatus, type ControlRunOptions } from "../components/TeslaControlCenter";
import { TeslaHeroStage } from "../components/TeslaHeroStage";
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

type CmdStatus = ControlCmdStatus;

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
  const [armedState, setArmedState] = useState<{ key: string; expiresAt: number } | null>(null);
  const [armedSeconds, setArmedSeconds] = useState<number>(0);
  const [optimistic, setOptimistic] = useState<OptimisticControls>({});
  const [optimisticDetails, setOptimisticDetails] = useState<Partial<VehicleDetails>>({});
  const [flashPulse, setFlashPulse] = useState(0);
  const [hornPulse, setHornPulse] = useState(0);
  const [sendingMode, setSendingMode] = useState<ChargeMode | null>(null);
  const [confirmedMode, setConfirmedMode] = useState<ChargeMode | null>(null);

  const [planOpen, setPlanOpen] = useState(false);
  const [tripOpen, setTripOpen] = useState(false);
  const [limitOpen, setLimitOpen] = useState(false);
  const [guestOpen, setGuestOpen] = useState(false);
  const [stoppingGuest, setStoppingGuest] = useState(false);
  const [moreControlsOpen, setMoreControlsOpen] = useState(false);
  const [showUnpluggedModes, setShowUnpluggedModes] = useState(false);
  const [showBatteryKm, setShowBatteryKm] = useState(false);
  const [vehicleMenuOpen, setVehicleMenuOpen] = useState(false);

  const view: VehicleView | undefined =
    state.vehicles.find((v) => v.vehicle.id === selectedVehicleId) ?? state.vehicles[0];

  const v = view?.vehicle;
  const tel = view?.telemetry;

  // Ryd optimistiske overrides når bil skiftes
  useEffect(() => {
    setOptimistic({});
    setOptimisticDetails({});
    setArmedState(null);
    setArmedSeconds(0);
    setCmdFeedback({});
  }, [v?.id]);

  // Live nedtælling for bekræftelsesknapper (5 sekunder -> nulstiller automatisk ved 0)
  useEffect(() => {
    if (!armedState) {
      setArmedSeconds(0);
      return;
    }
    const tick = () => {
      const remMs = armedState.expiresAt - Date.now();
      if (remMs <= 0) {
        setArmedState(null);
        setArmedSeconds(0);
      } else {
        setArmedSeconds(Math.ceil(remMs / 1000));
      }
    };
    tick();
    const id = window.setInterval(tick, 150);
    return () => window.clearInterval(id);
  }, [armedState]);

  const armedCmd = armedState?.key ?? null;
  const armedToken = armedState?.expiresAt ?? 0;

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
  const activeGuest = state.guest?.active ? state.guest : null;
  const guestOnCharger = Boolean(activeGuest && chargerView && activeGuest.charger_id === chargerView.charger.id);
  const latchEngaged = Boolean(tel?.details?.charge_port_open) && (tel?.details?.charge_port_latch || "").toLowerCase() === "engaged";
  const awayFromHome = tel?.is_home === false;
  const isPlugged =
    v.plugged ||
    v.charging ||
    latchEngaged ||
    (!awayFromHome && !guestOnCharger && chargerView && !["disconnected", "unknown", "offline"].includes(chargerView.telemetry.state));
  const tone = TONE_MAP[view.activity.tone] ?? TONE_MAP.muted;

  // Kombinér rigtig telemetri med øjeblikkelig optimistisk status
  const effLocked = optimistic.locked ?? tel?.locked ?? true;
  const effClimate = optimistic.climate_on ?? tel?.climate_on ?? false;
  const effDefrost = optimistic.defrost_on ?? tel?.defrost_on ?? false;
  const effSentry = optimistic.sentry_mode ?? tel?.sentry_mode ?? false;
  const effDriverTemp = optimistic.driver_temp_c ?? tel?.driver_temp_c ?? 21;
  const effChargeLimit = Math.round(optimistic.charge_limit_soc ?? tel?.charge_limit_soc ?? v.target_soc ?? 80);
  const effDetails: VehicleDetails = { ...(tel?.details ?? {}), ...optimisticDetails };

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
    }, 10000);
  };

  const applyOptimisticDetails = (patch: Partial<VehicleDetails>) => {
    setOptimisticDetails((prev) => ({ ...prev, ...patch }));
    window.setTimeout(() => {
      setOptimisticDetails((prev) => {
        const next = { ...prev };
        for (const k of Object.keys(patch) as (keyof VehicleDetails)[]) {
          delete next[k];
        }
        return next;
      });
    }, 10000);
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
    options?: ControlRunOptions & { optimisticPatch?: OptimisticControls },
  ) => {
    const sensitive = options?.sensitive ?? false;
    if (sensitive && armedCmd !== tileKey) {
      setArmedState({ key: tileKey, expiresAt: Date.now() + 5000 });
      return;
    }
    setArmedState(null);
    setSendingCmd(tileKey);
    setTempFeedback(tileKey, "sending", "Sender…");

    // Afspil øjeblikkelig Hero-effekt for blink / horn
    if (cmd === "flash" || cmd === "flash_lights") setFlashPulse((n) => n + 1);
    if (cmd === "honk" || cmd === "honk_horn") setHornPulse((n) => n + 1);

    // Optimistisk skift med det samme (rulles tilbage ved fejl)
    const prevOpt = { ...optimistic };
    const prevDet = { ...optimisticDetails };
    const optPatch = (options?.optimisticPatch ?? options?.optimistic) as OptimisticControls | undefined;
    if (optPatch && !state.dry_run) {
      applyOptimistic(optPatch);
    }
    if (options?.detailPatch && !state.dry_run) {
      applyOptimisticDetails(options.detailPatch);
    }

    try {
      const res = await api.vehicleCommand(v.id, cmd, options?.params ?? {});
      setTempFeedback(tileKey, "ok", okText, 2400);
      onToast(res.message || okText);
      onRefresh();
    } catch (e) {
      setOptimistic(prevOpt);
      setOptimisticDetails(prevDet);
      setTempFeedback(tileKey, "err", "Fejlede", 3000);
      onToast((e as Error).message, true);
    } finally {
      setSendingCmd(null);
    }
  };

  const runWakeSync = async () => {
    if (armedCmd !== "sync") {
      setArmedState({ key: "sync", expiresAt: Date.now() + 5000 });
      return;
    }
    setArmedState(null);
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

  const handleStopGuest = async () => {
    if (armedCmd !== "guest_stop") {
      setArmedState({ key: "guest_stop", expiresAt: Date.now() + 5000 });
      return;
    }
    setArmedState(null);
    setStoppingGuest(true);
    try {
      const res = await api.stopGuestCharge();
      const s = res.session;
      if (s && s.kwh > 0.05) {
        onToast(`Gæsteladning afsluttet · ${fmtKwh(s.kwh)} (${fmtMoney(s.cost, s.currency || state.currency)})`);
      } else {
        onToast("Gæsteladning stoppet");
      }
      onRefresh();
    } catch (e) {
      onToast((e as Error).message, true);
    } finally {
      setStoppingGuest(false);
    }
  };

  const liveKw = guestOnCharger
    ? (tel?.charger_power_kw ?? 0)
    : Math.max(tel?.charger_power_kw ?? 0, (chargerView?.telemetry.power_w ?? 0) / 1000);
  const isActivelyCharging = Boolean(v.charging || liveKw > 0.4);
  const socPct = Math.max(0, Math.min(100, Math.round(v.soc ?? 0)));

  // Rolig Tesla-app undertitel (fx "I dvale · Tilsluttet", "Lader · 11,0 kW", "Venter til kl. 01:00")
  const teslaSubtitleParts: string[] = [];
  if (isActivelyCharging) {
    teslaSubtitleParts.push(`Lader · ${fmtKw(liveKw)}`);
  } else if (isPlugged) {
    if (socPct >= Math.max(1, effChargeLimit - 1)) {
      teslaSubtitleParts.push("Tilsluttet · Færdigladet");
    } else if (blocks.length > 0) {
      teslaSubtitleParts.push(`Tilsluttet · Starter kl. ${fmtTime(blocks[0].start)}`);
    } else {
      teslaSubtitleParts.push("Tilsluttet lader");
    }
  } else {
    teslaSubtitleParts.push(view.activity.label);
  }
  if (tel?.awake === false && !isActivelyCharging) {
    teslaSubtitleParts.push("I dvale");
  } else if (tel?.inside_temp_c != null) {
    teslaSubtitleParts.push(`Kabine ${Math.round(tel.inside_temp_c)}°`);
  }
  const teslaStatusLine = teslaSubtitleParts.join(" · ");

  return (
    <div className="space-y-4">
      {/* Aktiv gæsteladning-banner (vises øverst så man straks ser kW, kWh, pris og Stop) */}
      {activeGuest && (
        <ActiveGuestBanner
          guest={activeGuest}
          armed={armedCmd === "guest_stop"}
          armedSeconds={armedSeconds}
          armedToken={armedToken}
          stopping={stoppingGuest}
          onStopClick={() => void handleStopGuest()}
        />
      )}

      {/* Originalt mørkt Tesla-app Showroom Hero Cockpit */}
      <section
        className="rounded-3xl p-5 relative overflow-x-clip border border-white/[0.08] text-white shadow-2xl"
        style={{
          background:
            "radial-gradient(110% 62% at 52% 54%, #262930 0%, #17191e 56%, #111215 100%)",
        }}
      >
        {/* Toprække: Bilnavn + chevron til venstre (1:1 som Tesla-appen), Elpris + Gæst til højre */}
        <div className="flex items-start justify-between gap-3 relative z-30">
          <div className="min-w-0 relative">
            <button
              type="button"
              onClick={() => {
                if (state.vehicles.length > 1) setVehicleMenuOpen((o) => !o);
              }}
              className={`inline-flex items-center gap-1.5 text-left ${
                state.vehicles.length > 1 ? "ev-press cursor-pointer" : "cursor-default"
              }`}
            >
              <h1 className="text-[26px] sm:text-[28px] leading-tight font-bold tracking-tight text-white truncate">
                {v.name}
              </h1>
              <ChevronDown
                className={`w-5 h-5 text-zinc-400 shrink-0 transition-transform ${
                  vehicleMenuOpen ? "rotate-180" : ""
                } ${state.vehicles.length > 1 ? "opacity-90" : "opacity-55"}`}
              />
            </button>

            {vehicleMenuOpen && state.vehicles.length > 1 && (
              <div className="absolute left-0 top-10 min-w-[210px] rounded-2xl bg-[#1e2025] border border-white/12 shadow-2xl p-1.5 z-40">
                {state.vehicles.map((item) => {
                  const active = item.vehicle.id === v.id;
                  return (
                    <button
                      key={item.vehicle.id}
                      type="button"
                      onClick={() => {
                        onSelectVehicle(item.vehicle.id);
                        setVehicleMenuOpen(false);
                      }}
                      className={`w-full px-3 py-2 rounded-xl text-sm font-semibold flex items-center justify-between gap-3 ${
                        active ? "bg-white/12 text-white" : "text-zinc-300 hover:bg-white/[0.06]"
                      }`}
                    >
                      <span className="truncate">{item.vehicle.name}</span>
                      {item.vehicle.soc != null && (
                        <span className="text-xs tabular text-zinc-400">{Math.round(item.vehicle.soc)}%</span>
                      )}
                    </button>
                  );
                })}
              </div>
            )}

            {/* Horisontalt Tesla-batteri + % / km (tryk skifter mellem % og km ligesom i Tesla-appen) */}
            <div className="mt-1.5 flex items-center gap-2.5">
              <button
                type="button"
                onClick={() => setShowBatteryKm((s) => !s)}
                title="Tryk for at skifte mellem % og km"
                className="ev-press inline-flex items-center gap-2.5 group"
              >
                <span className="relative inline-flex items-center">
                  <span className="w-[34px] h-[15px] rounded-[3.5px] border border-zinc-500/75 bg-white/[0.07] p-[1.5px] flex items-center overflow-hidden">
                    <span
                      className="h-full rounded-[2px] transition-all duration-500"
                      style={{
                        width: `${Math.max(6, socPct)}%`,
                        background: isActivelyCharging
                          ? "#30d158"
                          : socPct <= 18
                            ? "#ef4444"
                            : "#8a8e96",
                      }}
                    />
                  </span>
                  <span className="w-[2px] h-[6px] rounded-r-[1.5px] bg-zinc-500/75 ml-[1px]" />
                </span>
                <span className="text-[15px] font-bold tabular text-zinc-300 group-hover:text-white transition-colors">
                  {showBatteryKm && v.range_km != null ? `${Math.round(v.range_km)} km` : `${socPct}%`}
                </span>
              </button>

              {effChargeLimit < 100 && (
                <button
                  type="button"
                  onClick={() => setLimitOpen(true)}
                  className="text-xs font-medium text-zinc-500 hover:text-zinc-300 tabular"
                >
                  · Mål {effChargeLimit}%
                </button>
              )}
            </div>

            {/* Rolig Tesla-statuslinje under batteriet */}
            <p className="text-[13px] font-medium text-zinc-400 mt-1 truncate">
              {teslaStatusLine}
              {tel?.location_name ? ` · ${tel.location_name}` : ""}
            </p>
          </div>

          {/* Højre top: Elpris nu + hurtig Gæst-knap */}
          <div className="flex items-center gap-2 shrink-0">
            <span className="hidden sm:inline-flex items-center px-2.5 py-1.5 rounded-full text-xs font-semibold tabular bg-white/[0.06] border border-white/[0.09] text-zinc-300">
              {fmtPrice(state.price_now, state.currency)}
            </span>

            {state.chargers.length > 0 && (
              <button
                type="button"
                onClick={() => {
                  if (activeGuest) {
                    onToast("Gæsteladning er aktiv — brug Stop-knappen øverst for at afslutte.");
                  } else {
                    setGuestOpen(true);
                  }
                }}
                className={`ev-press px-3 py-1.5 rounded-full text-xs font-semibold whitespace-nowrap border min-h-[34px] flex items-center gap-1.5 transition-colors ${
                  activeGuest
                    ? "bg-emerald-500/20 text-emerald-300 border-emerald-400/45"
                    : "bg-white/[0.07] text-zinc-200 border-white/[0.11] hover:bg-white/[0.13] hover:text-white"
                }`}
              >
                <Users className="w-3.5 h-3.5" />
                <span>
                  {activeGuest
                    ? activeGuest.guest_name && activeGuest.guest_name.toLowerCase() !== "gæst"
                      ? `Gæst · ${activeGuest.guest_name}`
                      : "Gæst aktiv"
                    : "Gæst"}
                </span>
                {activeGuest && (
                  <span className="w-1.5 h-1.5 rounded-full bg-emerald-400 animate-pulse" />
                )}
              </button>
            )}
          </div>
        </div>

        {/* Live 360° 3D Tesla-scene (med 3D-ladestander, grøn LED og grønt ladekabel når sat til!) */}
        <TeslaHeroStage
          vehicle={v}
          telemetry={tel}
          details={effDetails}
          locked={effLocked}
          climateOn={effClimate}
          defrostOn={effDefrost}
          sentryOn={effSentry}
          driverTemp={effDriverTemp}
          isPlugged={Boolean(isPlugged)}
          isCharging={isActivelyCharging}
          liveKw={liveKw}
          accentColor={tone.fg}
          flashPulse={flashPulse}
          hornPulse={hornPulse}
          armedKey={armedCmd}
          armedSeconds={armedSeconds}
          armedToken={armedToken}
          sendingKey={sendingCmd}
          moreOpen={moreControlsOpen}
          onToggleMore={() => setMoreControlsOpen((o) => !o)}
          onAction={(act) => {
            const detailPatch: Partial<VehicleDetails> | undefined =
              act.cmd === "open_frunk"
                ? { frunk_open: true }
                : act.cmd === "open_trunk"
                  ? { trunk_open: !effDetails.trunk_open }
                  : act.cmd === "open_charge_port"
                    ? { charge_port_open: true }
                    : act.cmd === "close_charge_port"
                      ? { charge_port_open: false }
                      : act.cmd === "climate_off"
                        ? { front_defrost: false, rear_defrost: false, climate_keeper: "off" }
                        : undefined;
            const optimisticPatch: OptimisticControls | undefined =
              act.cmd === "lock"
                ? { locked: true }
                : act.cmd === "unlock"
                  ? { locked: false }
                  : act.cmd === "climate_on"
                    ? { climate_on: true }
                    : act.cmd === "climate_off"
                      ? { climate_on: false, defrost_on: false }
                      : undefined;
            void runCommand(act.tileKey, act.cmd, act.okText, {
              sensitive: act.sensitive,
              params: act.params,
              optimisticPatch,
              detailPatch,
            });
          }}
        />

        {/* Originalt Tesla Opladnings-kort når bilen er sat til lader (1:1 som i Tesla-appen: grænse-slider, < 16 A > og Lås ladeport op) */}
        {isPlugged && (
          <div className="mb-3 rounded-2xl bg-[#1c1d21]/95 border border-white/[0.08] overflow-hidden">
            <div className="p-4 space-y-3.5">
              <div>
                <div className="text-sm font-semibold text-white flex flex-wrap items-center gap-1.5 tabular">
                  <span>Opladningsgrænse: {effChargeLimit}%</span>
                  <span className="text-zinc-500">·</span>
                  <span className={isActivelyCharging ? "text-emerald-400" : "text-zinc-400"}>
                    {isActivelyCharging
                      ? `Lader · ${fmtKw(liveKw)}`
                      : socPct >= Math.max(1, effChargeLimit - 1)
                        ? "Opladning fuldført"
                        : blocks.length > 0
                          ? `Starter kl. ${fmtTime(blocks[0].start)}`
                          : "Tilsluttet"}
                  </span>
                </div>
                {(effDetails.charge_energy_added ?? view.charge_report?.kwh ?? 0) >= 0.1 && (
                  <div className="text-xs text-zinc-400 mt-1 tabular">
                    {Math.round(effDetails.charge_energy_added ?? view.charge_report?.kwh ?? 0)} kWh tilføjet under sidste opladning
                  </div>
                )}
              </div>

              <input
                type="range"
                min={50}
                max={100}
                step={1}
                value={effChargeLimit}
                onChange={(e) => applyOptimistic({ charge_limit_soc: Number(e.target.value) })}
                onMouseUp={(e) => {
                  const pct = Number((e.target as HTMLInputElement).value);
                  void runCommand("inline_limit", "set_charge_limit", `Opladningsgrænse sat til ${pct}%`, {
                    params: { percent: pct },
                    optimisticPatch: { charge_limit_soc: pct },
                  });
                }}
                onTouchEnd={(e) => {
                  const pct = Number((e.target as HTMLInputElement).value);
                  void runCommand("inline_limit", "set_charge_limit", `Opladningsgrænse sat til ${pct}%`, {
                    params: { percent: pct },
                    optimisticPatch: { charge_limit_soc: pct },
                  });
                }}
                className="w-full accent-emerald-500 cursor-pointer"
              />

              {/* <  16 A  > Ampere-vælger */}
              {(() => {
                const maxA = Math.max(6, effDetails.charging_amps_max ?? chargerView?.charger.max_current ?? 16);
                const curA = effDetails.charging_amps ?? maxA;
                return (
                  <div className="flex items-center justify-between rounded-xl bg-white/[0.07] px-2 min-h-[42px]">
                    <button
                      type="button"
                      disabled={curA <= 5 || sendingCmd != null}
                      onClick={() => {
                        const next = Math.max(5, curA - 1);
                        void runCommand("inline_amps", "set_charging_amps", `Ladestrøm sat til ${next} A`, {
                          params: { amps: next },
                          detailPatch: { charging_amps: next },
                        });
                      }}
                      className="ev-press p-2 text-zinc-300 disabled:opacity-30"
                      aria-label="Sænk ladestrøm"
                    >
                      <ChevronLeft className="w-4 h-4" />
                    </button>
                    <span className="text-sm font-bold tabular text-white">{curA} A</span>
                    <button
                      type="button"
                      disabled={curA >= maxA || sendingCmd != null}
                      onClick={() => {
                        const next = Math.min(maxA, curA + 1);
                        void runCommand("inline_amps", "set_charging_amps", `Ladestrøm sat til ${next} A`, {
                          params: { amps: next },
                          detailPatch: { charging_amps: next },
                        });
                      }}
                      className="ev-press p-2 text-zinc-300 disabled:opacity-30"
                      aria-label="Hæv ladestrøm"
                    >
                      <ChevronRight className="w-4 h-4" />
                    </button>
                  </div>
                );
              })()}
            </div>

            <button
              type="button"
              onClick={() =>
                void runCommand(
                  "inline_unlock_port",
                  isActivelyCharging ? "charge_stop" : "open_charge_port",
                  isActivelyCharging ? "Opladning stoppet" : "Ladeport låst op",
                  { sensitive: true },
                )
              }
              className={`ev-press w-full py-3 border-t border-white/[0.07] text-sm font-semibold transition-colors ${
                armedCmd === "inline_unlock_port"
                  ? "text-amber-300 bg-amber-500/15"
                  : "text-zinc-400 hover:text-white hover:bg-white/[0.04]"
              }`}
            >
              {armedCmd === "inline_unlock_port"
                ? `Tryk igen for at bekræfte (${armedSeconds}s)`
                : isActivelyCharging
                  ? "Stop opladning"
                  : "Lås ladeport op"}
            </button>

            <button
              type="button"
              onClick={() =>
                void runCommand("inline_precondition", "climate_on", "Klargøring af bil og batteri startet", {
                  sensitive: true,
                  optimisticPatch: { climate_on: true },
                })
              }
              className={`ev-press w-full py-3 border-t border-white/[0.07] text-sm font-semibold transition-colors ${
                armedCmd === "inline_precondition"
                  ? "text-amber-300 bg-amber-500/15"
                  : "text-zinc-400 hover:text-white hover:bg-white/[0.04]"
              }`}
            >
              {armedCmd === "inline_precondition"
                ? `Bekræft klargøring (${armedSeconds}s)`
                : "Klargør til hurtig opladning"}
            </button>
          </div>
        )}

        {/* Versionsnoter-kort (som i Tesla-appen når car_version kendes) + nøgletal-række */}
        {effDetails.car_version && (
          <button
            type="button"
            onClick={() => setMoreControlsOpen(true)}
            className="ev-press w-full mb-3 px-4 py-3 rounded-2xl bg-white/[0.05] hover:bg-white/[0.08] border border-white/[0.07] flex items-center justify-between gap-3 text-left transition-colors"
          >
            <div>
              <div className="text-sm font-semibold text-white">Softwareversion</div>
              <div className="text-xs text-zinc-400 tabular mt-0.5">{effDetails.car_version}</div>
            </div>
            <ChevronRight className="w-4 h-4 text-zinc-500 shrink-0" />
          </button>
        )}

        {/* Mørke nøgletal-chips i bunden af showroom-kortet */}
        <div className="grid grid-cols-2 sm:grid-cols-4 gap-2 pt-3 border-t border-white/[0.07]">
          <HeroMetricCell label="Elpris nu" value={fmtPrice(state.price_now, state.currency)} />
          <HeroMetricCell
            label={isPlugged ? "Ladeeffekt" : "Klar senest"}
            value={isPlugged ? fmtKw(liveKw) : v.ready_by}
            accent={isPlugged && liveKw > 0.2 ? "#30d158" : undefined}
          />
          <HeroMetricCell
            label={blocks.length > 0 ? (isPlugged ? "Næste ladeblok" : "Hvis sat til nu") : "Klar senest"}
            value={blocks.length > 0 ? `${fmtTime(blocks[0].start)}–${fmtTime(blocks[0].end)}` : v.ready_by}
            accent={blocks.length > 0 ? "#38bdf8" : undefined}
          />
          <HeroMetricCell
            label={tel?.odometer_km ? "Kilometerstand" : "Planlagt effekt"}
            value={tel?.odometer_km ? fmtKm(tel.odometer_km) : fmtKw(view.plan_power_kw)}
          />
        </div>

        {/* Dry-Run Shadow-beslutning */}
        {state.dry_run && view.shadow_decision && (
          <div className="mt-3 px-3.5 py-2.5 rounded-xl bg-amber-500/15 border border-amber-400/30 text-xs text-amber-100 flex items-center gap-2">
            <Shield className="w-4 h-4 shrink-0 text-amber-400" />
            <span>{view.shadow_decision}</span>
          </div>
        )}
      </section>

      {/* Udvidet Tesla Bilkontrol-center — åbnes kun når brugeren trykker "Mere" i knaprækken */}
      {v.supports_commands && moreControlsOpen && (
        <TeslaControlCenter
          vehicle={v}
          telemetry={tel}
          details={effDetails}
          effLocked={effLocked}
          effClimate={effClimate}
          effDefrost={effDefrost}
          effSentry={effSentry}
          effDriverTemp={effDriverTemp}
          effChargeLimit={effChargeLimit}
          sendingCmd={sendingCmd}
          armedCmd={armedCmd}
          armedSeconds={armedSeconds}
          armedToken={armedToken}
          cmdFeedback={cmdFeedback}
          onRunCommand={(tileKey, cmd, okText, opts) => void runCommand(tileKey, cmd, okText, opts)}
          onWakeSync={() => void runWakeSync()}
          onOpenLimitModal={() => setLimitOpen(true)}
          climatePlan={view.climate_plan}
          onClimatePlanSaved={(msg) => {
            onToast(msg);
            onRefresh();
          }}
          onClose={() => setMoreControlsOpen(false)}
        />
      )}

      {/* Kontekstuel ladestyring */}
      <section className="ev-panel p-4 sm:p-5">
        {guestOnCharger && activeGuest && (
          <div className="mb-3 px-3.5 py-2.5 rounded-xl bg-[var(--charge-soft)] border border-[var(--charge)]/30 text-xs text-[var(--ink)] flex items-center gap-2">
            <Users className="w-4 h-4 shrink-0 text-[var(--charge)]" />
            <span>
              <strong>{activeGuest.charger_name || "Ladeboksen"}</strong> lader i Gæstemode for{" "}
              <strong>{activeGuest.guest_name || "Gæst"}</strong>. Din bils ladeplan er midlertidigt sat på pause.
            </span>
          </div>
        )}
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
              <div className="flex flex-wrap items-center gap-2">
                {!activeGuest && state.chargers.length > 0 && (
                  <button
                    type="button"
                    onClick={() => setGuestOpen(true)}
                    className="ev-press px-3.5 py-2 rounded-xl text-xs font-semibold bg-[var(--charge-soft)] text-[var(--charge)] border border-[var(--charge)]/40 hover:bg-[var(--charge)] hover:text-white min-h-[40px] flex items-center gap-1.5"
                  >
                    <Users className="w-3.5 h-3.5" /> Gæsteladning
                  </button>
                )}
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
      <GuestChargeModal
        open={guestOpen}
        chargers={state.chargers}
        priceNow={state.price_now}
        currency={state.currency}
        onClose={() => setGuestOpen(false)}
        onStarted={(msg) => {
          onToast(msg);
          onRefresh();
        }}
        onError={(msg) => onToast(msg, true)}
      />
    </div>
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

function HeroMetricCell({ label, value, accent }: { label: string; value: string; accent?: string }) {
  return (
    <div className="px-3 py-2 rounded-xl bg-white/[0.04] border border-white/[0.07]">
      <div className="text-[11px] font-medium text-zinc-400 truncate">{label}</div>
      <div className="text-sm font-bold tabular mt-0.5 truncate" style={{ color: accent || "#f4f4f5" }}>
        {value}
      </div>
    </div>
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
