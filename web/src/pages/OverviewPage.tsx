import { useEffect, useRef, useState } from "react";
import {
  Car,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Users,
} from "lucide-react";
import { api, type DashboardState, type VehicleDetails, type VehicleView } from "../api/client";
import { ChargeCard, type ChargeButton } from "../components/ChargeCard";
import { ActiveGuestBanner, GuestChargeModal } from "../components/GuestChargeModal";
import { OneTimeTripSheet, PlanSheet, priceLimitOn } from "../components/PlanSheets";
import { PricePlanChart } from "../components/PricePlanChart";
import { TeslaControlCenter, type ControlCmdStatus, type ControlRunOptions } from "../components/TeslaControlCenter";
import { TeslaHeroStage } from "../components/TeslaHeroStage";
import { fmtDayTime, fmtKm, fmtKw, fmtKwh, fmtMoney, fmtPrice, fmtTime } from "../lib/format";

interface Props {
  state: DashboardState;
  selectedVehicleId: string;
  onSelectVehicle: (id: string) => void;
  onToast: (msg: string, isError?: boolean) => void;
  onRefresh: () => void;
  /** Kun sat for administratorer, som kan rette ugeplanen. */
  onOpenWeekPlan?: () => void;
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

export function OverviewPage({ state, selectedVehicleId, onSelectVehicle, onToast, onRefresh, onOpenWeekPlan }: Props) {
  const [sendingCmd, setSendingCmd] = useState<string | null>(null);
  const [cmdFeedback, setCmdFeedback] = useState<Record<string, { status: CmdStatus; text?: string }>>({});
  const [armedState, setArmedState] = useState<{ key: string; expiresAt: number } | null>(null);
  const [armedSeconds, setArmedSeconds] = useState<number>(0);
  const [optimistic, setOptimistic] = useState<OptimisticControls>({});
  const [optimisticDetails, setOptimisticDetails] = useState<Partial<VehicleDetails>>({});
  const [flashPulse, setFlashPulse] = useState(0);
  const [hornPulse, setHornPulse] = useState(0);
  const [sendingButton, setSendingButton] = useState<ChargeButton | null>(null);
  const [chargeMessage, setChargeMessage] = useState<{ car: string; text: string; error: boolean } | null>(null);
  // Sættes straks, så to tryk lige efter hinanden aldrig giver to kald.
  const chargeBusy = useRef(false);
  const [guestError, setGuestError] = useState("");

  const [planOpen, setPlanOpen] = useState(false);
  const [tripOpen, setTripOpen] = useState(false);
  const [guestOpen, setGuestOpen] = useState(false);
  const [stoppingGuest, setStoppingGuest] = useState(false);
  const [moreControlsOpen, setMoreControlsOpen] = useState(false);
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
    setChargeMessage(null);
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

  const chart = view.chart ?? [];
  // Med flere biler må en anden bils ladeboks ikke vises som denne bils.
  const chargerView =
    state.chargers.find((c) => c.charger.active_vehicle_id === v.id) ??
    (state.vehicles.length === 1 ? state.chargers[0] : undefined);
  const activeGuest = state.guest?.active ? state.guest : null;
  // Lader en gæst, eller sidder gæstens kabel stadig i, er ladeboksen ikke din bil.
  const statusCode = view.status?.code ?? "";
  const guestOnCharger =
    statusCode === "guest_charging" ||
    statusCode === "guest_hold" ||
    Boolean(activeGuest && chargerView && activeGuest.charger_id === chargerView.charger.id);
  const latchEngaged = Boolean(tel?.details?.charge_port_open) && (tel?.details?.charge_port_latch || "").toLowerCase() === "engaged";
  const awayFromHome = tel?.is_home === false;
  const isPlugged =
    v.plugged ||
    v.charging ||
    latchEngaged ||
    (!awayFromHome && !guestOnCharger && chargerView && !["disconnected", "unknown", "offline"].includes(chargerView.telemetry.state));
  // Serveren ved, om kablet er ude, eller bilen lader et andet sted.
  const pluggedHome =
    Boolean(isPlugged) && !["not_plugged", "away_charging"].includes(statusCode) && !statusCode.startsWith("guest_");
  const tone = TONE_MAP[view.activity.tone] ?? TONE_MAP.muted;

  // Kombinér rigtig telemetri med øjeblikkelig optimistisk status
  const effLocked = optimistic.locked ?? tel?.locked ?? true;
  const effClimate = optimistic.climate_on ?? tel?.climate_on ?? false;
  const effDefrost = optimistic.defrost_on ?? tel?.defrost_on ?? false;
  const effSentry = optimistic.sentry_mode ?? tel?.sentry_mode ?? false;
  const effDriverTemp = optimistic.driver_temp_c ?? tel?.driver_temp_c ?? 21;
  const effChargeLimit = Math.round(optimistic.charge_limit_soc ?? tel?.charge_limit_soc ?? view.effective_target_soc ?? 80);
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

  const pressCharge = async (button: ChargeButton) => {
    if (chargeBusy.current) return;
    setChargeMessage(null);
    const target = Math.round(view.effective_target_soc);
    if (button === "now" && (statusCode === "target_reached" || (v.soc != null && Math.round(v.soc) >= target))) {
      setChargeMessage({ car: v.id, text: `Bilen er allerede på ${target} %. Hæv målet i Ladeplan for at lade mere`, error: false });
      return;
    }
    const normal = priceLimitOn(v) ? "price_cap" : "smart";
    const mode = button === "smart" ? normal : button === "now" ? "now" : "pause";
    const done =
      button === "smart"
        ? "Smart: følger planen igen"
        : button === "now"
          ? `Lader nu til ${target} %`
          : "Stopper. Tryk Smart for at følge planen igen";
    chargeBusy.current = true;
    setSendingButton(button);
    try {
      await api.patchVehicle(v.id, { charge_mode: mode });
      // Styrer EV Ledger ikke ladeboksen, må kvitteringen ikke love, at der sker noget.
      const said =
        statusCode === "disabled" || statusCode === "no_vehicle"
          ? "Valget er gemt, men EV Ledger styrer ikke laderen lige nu"
          : done;
      onToast(state.dry_run ? `${said}. Intet er sendt` : said);
      onRefresh();
    } catch (e) {
      setChargeMessage({ car: v.id, text: `Det lykkedes ikke: ${(e as Error).message}`, error: true });
    } finally {
      chargeBusy.current = false;
      setSendingButton(null);
    }
  };

  const savePlan = async (patch: Record<string, unknown>, done: string) => {
    await api.patchVehicle(v.id, patch);
    setChargeMessage(null);
    onToast(state.dry_run && patch.charge_mode ? `${done}. Intet er sendt` : done);
    onRefresh();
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
    setGuestError("");
    try {
      const res = await api.stopGuestCharge();
      const sess = res.session;
      const sum =
        sess && sess.kwh > 0.05 ? ` · ${fmtKwh(sess.kwh)} (${fmtMoney(sess.cost, sess.currency || state.currency)})` : "";
      onToast(`Gæst er slået fra${sum}. Din plan begynder igen, når gæstens kabel er ude`);
      onRefresh();
    } catch (e) {
      setGuestError(`Det lykkedes ikke: ${(e as Error).message}`);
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

  // Rolig undertitel: status fra serveren og kabinen
  const subtitleParts: string[] = [
    isActivelyCharging ? `Lader · ${fmtKw(liveKw)}` : view.activity.short_label || view.activity.label,
  ];
  if (tel?.awake === false && !isActivelyCharging) {
    subtitleParts.push("I dvale");
  } else if (tel?.inside_temp_c != null) {
    subtitleParts.push(`Kabine ${Math.round(tel.inside_temp_c)}°`);
  }
  const teslaStatusLine = subtitleParts.join(" · ");

  const planHidden =
    view.status?.button === "stop" ||
    view.status?.button === "manual" ||
    statusCode === "disabled" ||
    statusCode.startsWith("guest_");
  // Klokkeslæt hvis det er inden for et døgn, ellers med ugedag
  const deadlineText = !view.deadline
    ? v.ready_by
    : new Date(view.deadline).getTime() - Date.now() < 24 * 3600 * 1000
      ? fmtTime(view.deadline)
      : fmtDayTime(view.deadline);

  const openGuest = () => {
    if (activeGuest) {
      onToast("Gæst er slået til. Stop den øverst på siden.");
    } else {
      setGuestOpen(true);
    }
  };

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
          statusText={state.chargers.find((c) => c.charger.id === activeGuest.charger_id)?.status?.text}
          error={guestError}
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

              <button
                type="button"
                onClick={() => setPlanOpen(true)}
                className="ev-press min-h-[44px] -my-3 px-1 text-xs font-medium text-zinc-400 hover:text-zinc-200 tabular"
              >
                · Mål {Math.round(view.effective_target_soc)} %
              </button>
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
                onClick={openGuest}
                className={`ev-press px-3 py-1.5 rounded-full text-xs font-semibold whitespace-nowrap border min-h-[44px] flex items-center gap-1.5 transition-colors ${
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
          <HeroMetricCell label="Mål" value={`${Math.round(view.effective_target_soc)} %`} />
          <HeroMetricCell label="Klar senest" value={deadlineText} />
          <HeroMetricCell
            label={isActivelyCharging ? "Ladeeffekt" : tel?.odometer_km ? "Kilometerstand" : "Planlagt effekt"}
            value={isActivelyCharging ? fmtKw(liveKw) : tel?.odometer_km ? fmtKm(tel.odometer_km) : fmtKw(view.plan_power_kw)}
            accent={isActivelyCharging ? "#30d158" : undefined}
          />
        </div>
      </section>

      {/* Udvidet Tesla Bilkontrol-center — åbnes kun når brugeren trykker "Mere" i knaprækken */}
      {v.supports_commands && moreControlsOpen && (
        <TeslaControlCenter
          // Skiftes bil, starter felterne forfra, så den ene bils tal aldrig sendes til den anden.
          key={v.id}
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
          isPlugged={Boolean(isPlugged)}
          isCharging={isActivelyCharging}
          climatePlan={view.climate_plan}
          onClimatePlanSaved={(msg) => {
            onToast(msg);
            onRefresh();
          }}
          onClose={() => setMoreControlsOpen(false)}
        />
      )}

      <ChargeCard
        view={view}
        currency={state.currency}
        plugged={pluggedHome}
        guestActive={Boolean(activeGuest)}
        sending={sendingButton}
        message={chargeMessage?.car === v.id ? chargeMessage : null}
        onPress={(b) => void pressCharge(b)}
        onOpenPlan={() => setPlanOpen(true)}
        onOpenTrip={() => setTripOpen(true)}
        onOpenGuest={state.chargers.length > 0 ? openGuest : undefined}
      />

      {/* Interaktiv Elpris- & Ladeplangraf */}
      <PricePlanChart
        points={planHidden ? chart.map((p) => ({ ...p, is_planned: false })) : chart}
        currency={state.currency}
      />

      {/* Seneste færdige ladning */}
      <div>
        {view.charge_report && (
          <section className="ev-panel p-4 sm:p-5 space-y-3">
            <div className="flex items-center justify-between gap-2">
              <h2 className="text-base font-semibold flex items-center gap-2">
                <CheckCircle2 className="w-4 h-4 text-[var(--charge)]" /> Seneste hjemmeladning
              </h2>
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

      <PlanSheet
        open={planOpen}
        view={view}
        onClose={() => setPlanOpen(false)}
        onSave={savePlan}
        onOpenWeekPlan={onOpenWeekPlan}
      />
      <OneTimeTripSheet open={tripOpen} view={view} onClose={() => setTripOpen(false)} onSave={savePlan} />
      <GuestChargeModal
        open={guestOpen}
        chargers={state.chargers}
        priceNow={state.price_now}
        currency={state.currency}
        onClose={() => setGuestOpen(false)}
        onStarted={(msg) => {
          onToast(state.dry_run ? `${msg}. Intet er sendt` : msg);
          onRefresh();
        }}
        onError={(msg) => onToast(msg, true)}
      />
    </div>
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
