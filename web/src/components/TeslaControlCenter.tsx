import { useEffect, useState } from "react";
import {
  BatteryCharging,
  Car,
  Check,
  ChevronDown,
  ChevronUp,
  Dog,
  DoorOpen,
  Download,
  Fan,
  Flame,
  Gauge,
  KeyRound,
  Loader2,
  Lock,
  LockOpen,
  Minus,
  Music,
  Play,
  PlugZap,
  Plus,
  Power,
  Radio,
  RefreshCw,
  Shield,
  ShieldAlert,
  SkipBack,
  SkipForward,
  Sparkles,
  Sun,
  Tent,
  Thermometer,
  Volume1,
  Volume2,
  Wind,
  X,
  Zap,
} from "lucide-react";
import type { Vehicle, VehicleDetails, VehicleTelemetry } from "../api/client";

export type ControlCmdStatus = "idle" | "sending" | "ok" | "err";

export interface ControlRunOptions {
  sensitive?: boolean;
  params?: Record<string, unknown>;
  optimistic?: Record<string, unknown>;
  detailPatch?: Partial<VehicleDetails>;
}

interface Props {
  vehicle: Vehicle;
  telemetry?: VehicleTelemetry | null;
  details: VehicleDetails;
  effLocked: boolean;
  effClimate: boolean;
  effDefrost: boolean;
  effSentry: boolean;
  effDriverTemp: number;
  effChargeLimit: number;
  sendingCmd: string | null;
  armedCmd: string | null;
  armedSeconds: number;
  armedToken: number;
  cmdFeedback: Record<string, { status: ControlCmdStatus; text?: string }>;
  onRunCommand: (tileKey: string, cmd: string, okText: string, opts?: ControlRunOptions) => void;
  onWakeSync: () => void;
  onOpenLimitModal: () => void;
  onClose?: () => void;
}

type ControlTab = "climate" | "access" | "charging" | "security";

const SEAT_LABELS: { key: "fl" | "fr" | "rl" | "rc" | "rr"; label: string; field: keyof VehicleDetails }[] = [
  { key: "fl", label: "Fører", field: "seat_heater_fl" },
  { key: "fr", label: "Passager", field: "seat_heater_fr" },
  { key: "rl", label: "Bag V", field: "seat_heater_rl" },
  { key: "rc", label: "Bag M", field: "seat_heater_rc" },
  { key: "rr", label: "Bag H", field: "seat_heater_rr" },
];

export function TeslaControlCenter({
  vehicle,
  telemetry,
  details,
  effLocked,
  effClimate,
  effDefrost,
  effSentry,
  effDriverTemp,
  effChargeLimit,
  sendingCmd,
  armedCmd,
  armedSeconds,
  armedToken,
  cmdFeedback,
  onRunCommand,
  onWakeSync,
  onOpenLimitModal,
  onClose,
}: Props) {
  const [expanded, setExpanded] = useState(true);
  const [activeTab, setActiveTab] = useState<ControlTab>("climate");

  const [driverDraft, setDriverDraft] = useState<number>(effDriverTemp);
  const [passDraft, setPassDraft] = useState<number>(details.passenger_temp_c ?? effDriverTemp);
  const [syncTemps, setSyncTemps] = useState<boolean>(true);
  const [ampsDraft, setAmpsDraft] = useState<number>(details.charging_amps ?? 16);
  const [limitDraft, setLimitDraft] = useState<number>(effChargeLimit);
  const [valetPin, setValetPin] = useState<string>("");
  const [speedPin, setSpeedPin] = useState<string>("");
  const [speedDraft, setSpeedDraft] = useState<number>(Math.round(details.speed_limit_kmh ?? 130));

  useEffect(() => {
    setDriverDraft(Math.round(effDriverTemp * 2) / 2);
  }, [effDriverTemp]);

  useEffect(() => {
    if (details.passenger_temp_c != null) {
      setPassDraft(Math.round(details.passenger_temp_c * 2) / 2);
    }
  }, [details.passenger_temp_c]);

  useEffect(() => {
    if (details.charging_amps != null) setAmpsDraft(details.charging_amps);
  }, [details.charging_amps]);

  useEffect(() => {
    setLimitDraft(effChargeLimit);
  }, [effChargeLimit]);

  useEffect(() => {
    if (details.speed_limit_kmh != null) setSpeedDraft(Math.round(details.speed_limit_kmh));
  }, [details.speed_limit_kmh]);

  const activeSendingLabel = sendingCmd ? "Sender signeret kommando til bilen…" : null;
  const maxAmps = details.charging_amps_max ?? 16;

  const adjustDriverTemp = (delta: number) => {
    const next = Math.min(28, Math.max(15, Math.round((driverDraft + delta) * 2) / 2));
    setDriverDraft(next);
    if (syncTemps) setPassDraft(next);
  };

  const adjustPassTemp = (delta: number) => {
    setSyncTemps(false);
    setPassDraft((t) => Math.min(28, Math.max(15, Math.round((t + delta) * 2) / 2)));
  };

  return (
    <section className="ev-panel p-4 sm:p-5 space-y-4">
      {/* Header med Fleet-status, lås, softwareversion og fold-ud */}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <h2 className="text-sm font-semibold">Bilkontrol</h2>
          {details.fleet_connected && (
            <span className="inline-flex items-center gap-1 text-[10px] font-semibold px-2 py-0.5 rounded-full bg-[var(--charge-soft)] text-[var(--charge)] border border-[var(--charge)]/30">
              <Radio className="w-2.5 h-2.5" /> Tesla Fleet · Direkte
            </span>
          )}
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

        <div className="flex items-center gap-2">
          {details.car_version && (
            <span className="hidden sm:inline-flex items-center px-2 py-0.5 rounded-lg bg-[var(--surface-2)] text-[10px] font-mono text-[var(--ink-faint)]">
              v{details.car_version}
            </span>
          )}
          {onClose ? (
            <button
              type="button"
              onClick={onClose}
              className="ev-press inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-[var(--surface-2)] border border-[var(--line)] text-xs font-semibold text-[var(--ink-muted)] hover:text-[var(--ink)]"
            >
              <X className="w-3.5 h-3.5" />
              <span>Luk</span>
            </button>
          ) : (
            <button
              type="button"
              onClick={() => setExpanded((e) => !e)}
              className="ev-press inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-[var(--surface-2)] border border-[var(--line)] text-xs font-semibold text-[var(--ink-muted)] hover:text-[var(--ink)]"
            >
              <span>{expanded ? "Skjul fuld styring" : "Fuld Tesla-styring"}</span>
              {expanded ? <ChevronUp className="w-3.5 h-3.5" /> : <ChevronDown className="w-3.5 h-3.5" />}
            </button>
          )}
        </div>
      </div>

      {/* 7 primære hurtigfliser — alle aktive bil-kommandoer med 2-trins bekræftelse & live 5s nedtælling */}
      <div className="grid grid-cols-2 sm:grid-cols-4 lg:grid-cols-7 gap-2.5">
        <ProControlTile
          icon={effLocked ? Lock : LockOpen}
          title={effLocked ? "Lås op" : "Lås bil"}
          subtitle={effLocked ? "Låst" : "Låst op"}
          active={!effLocked}
          armed={armedCmd === "lock"}
          armedSeconds={armedSeconds}
          armedToken={armedToken}
          tone={!effLocked ? "var(--warn)" : "var(--charge)"}
          toneSoft={!effLocked ? "var(--warn-soft)" : "var(--charge-soft)"}
          feedback={cmdFeedback["lock"]}
          busy={sendingCmd !== null && sendingCmd !== "lock"}
          onClick={() =>
            effLocked
              ? onRunCommand("lock", "unlock", "Låst op", { sensitive: true, optimistic: { locked: false } })
              : onRunCommand("lock", "lock", "Låst", { sensitive: true, optimistic: { locked: true } })
          }
        />

        <ProControlTile
          icon={Fan}
          title="Klima"
          subtitle={effClimate ? `Tændt · ${effDriverTemp.toFixed(0)}°` : "Slukket"}
          active={effClimate}
          armed={armedCmd === "climate"}
          armedSeconds={armedSeconds}
          armedToken={armedToken}
          tone="var(--drive)"
          toneSoft="var(--drive-soft)"
          feedback={cmdFeedback["climate"]}
          busy={sendingCmd !== null && sendingCmd !== "climate"}
          onClick={() =>
            onRunCommand("climate", effClimate ? "climate_off" : "climate_on", effClimate ? "Slukket" : "Tændt", {
              sensitive: true,
              optimistic: { climate_on: !effClimate, ...(effClimate ? { defrost_on: false } : {}) },
              detailPatch: effClimate ? { front_defrost: false, rear_defrost: false, climate_keeper: "off" } : undefined,
            })
          }
        />

        <ProControlTile
          icon={Wind}
          title="Afrim"
          subtitle={effDefrost ? "Aktiv" : "Fra"}
          active={effDefrost}
          armed={armedCmd === "defrost"}
          armedSeconds={armedSeconds}
          armedToken={armedToken}
          tone="var(--warn)"
          toneSoft="var(--warn-soft)"
          feedback={cmdFeedback["defrost"]}
          busy={sendingCmd !== null && sendingCmd !== "defrost"}
          onClick={() =>
            onRunCommand("defrost", effDefrost ? "defrost_off" : "defrost_on", effDefrost ? "Slukket" : "Afrimer", {
              sensitive: true,
              optimistic: { defrost_on: !effDefrost, ...(!effDefrost ? { climate_on: true } : {}) },
              detailPatch: { front_defrost: !effDefrost, rear_defrost: !effDefrost },
            })
          }
        />

        <ProControlTile
          icon={Shield}
          title="Sentry"
          subtitle={effSentry ? "Aktiv" : "Fra"}
          active={effSentry}
          armed={armedCmd === "sentry"}
          armedSeconds={armedSeconds}
          armedToken={armedToken}
          tone="var(--danger)"
          toneSoft="var(--danger-soft)"
          feedback={cmdFeedback["sentry"]}
          busy={sendingCmd !== null && sendingCmd !== "sentry"}
          onClick={() =>
            onRunCommand("sentry", effSentry ? "sentry_off" : "sentry_on", effSentry ? "Slukket" : "Aktiveret", {
              sensitive: true,
              optimistic: { sentry_mode: !effSentry },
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
          onClick={onOpenLimitModal}
        />

        <ProControlTile
          icon={Sun}
          title="Blink lys"
          subtitle="Find bil"
          active={false}
          armed={armedCmd === "flash"}
          armedSeconds={armedSeconds}
          armedToken={armedToken}
          tone="var(--warn)"
          toneSoft="var(--warn-soft)"
          feedback={cmdFeedback["flash"]}
          busy={sendingCmd !== null && sendingCmd !== "flash"}
          onClick={() => onRunCommand("flash", "flash", "Blinkede", { sensitive: true })}
        />

        <ProControlTile
          icon={RefreshCw}
          title="Opdatér"
          subtitle={telemetry?.awake ? "Vågen" : "Væk bil"}
          active={Boolean(telemetry?.awake)}
          armed={armedCmd === "sync"}
          armedSeconds={armedSeconds}
          armedToken={armedToken}
          tone="var(--drive)"
          toneSoft="var(--drive-soft)"
          feedback={cmdFeedback["sync"]}
          busy={sendingCmd !== null && sendingCmd !== "sync"}
          onClick={onWakeSync}
        />
      </div>

      {/* === FULD TESLA-APP STYRING (4 overskuelige faner) === */}
      {expanded && (
        <div className="pt-3 border-t border-[var(--line)] space-y-3.5">
          {/* Fanebjælke */}
          <div className="flex items-center gap-1.5 overflow-x-auto pb-0.5">
            {(
              [
                { id: "climate", label: "Klima & Sæder", icon: Thermometer },
                { id: "access", label: "Døre & Karosseri", icon: DoorOpen },
                { id: "charging", label: "Bilens opladning", icon: BatteryCharging },
                { id: "security", label: "Sikkerhed, Medie & SW", icon: ShieldAlert },
              ] as { id: ControlTab; label: string; icon: typeof Thermometer }[]
            ).map((tab) => {
              const Icon = tab.icon;
              const active = activeTab === tab.id;
              return (
                <button
                  key={tab.id}
                  type="button"
                  onClick={() => setActiveTab(tab.id)}
                  className={`ev-press px-3 py-2 rounded-xl text-xs font-semibold whitespace-nowrap border inline-flex items-center gap-1.5 min-h-[38px] transition-colors ${
                    active
                      ? "bg-[var(--drive-soft)] text-[var(--drive)] border-[var(--drive)]/45"
                      : "bg-[var(--surface-2)] text-[var(--ink-muted)] border-[var(--line)] hover:text-[var(--ink)]"
                  }`}
                >
                  <Icon className="w-3.5 h-3.5" />
                  <span>{tab.label}</span>
                </button>
              );
            })}
          </div>

          {/* FANE 1: KLIMA, SÆDEVARME, RATVARME, KEEPER & OVEROPHEDNING */}
          {activeTab === "climate" && (
            <div className="space-y-3">
              {/* Dual-zone temperatur */}
              <div className="ev-subpanel p-3.5 space-y-3">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center gap-2 text-xs font-semibold">
                    <Thermometer className="w-4 h-4 text-[var(--drive)]" />
                    <span>Kabinetemperatur</span>
                    {telemetry?.inside_temp_c != null && (
                      <span className="text-[var(--ink-muted)] font-normal tabular">
                        Nu {telemetry.inside_temp_c.toFixed(1).replace(".", ",")}° · Ude{" "}
                        {telemetry.outside_temp_c != null ? `${telemetry.outside_temp_c.toFixed(1).replace(".", ",")}°` : "–"}
                      </span>
                    )}
                  </div>
                  <label className="inline-flex items-center gap-1.5 text-[11px] text-[var(--ink-muted)] cursor-pointer">
                    <input
                      type="checkbox"
                      checked={syncTemps}
                      onChange={(e) => {
                        setSyncTemps(e.target.checked);
                        if (e.target.checked) setPassDraft(driverDraft);
                      }}
                    />
                    Synk fører/passager
                  </label>
                </div>

                <div className="flex flex-wrap items-center justify-between gap-3">
                  <div className="flex flex-wrap items-center gap-3">
                    <TempStepper
                      label={syncTemps ? "Begge sider" : "Fører"}
                      value={driverDraft}
                      onDec={() => adjustDriverTemp(-0.5)}
                      onInc={() => adjustDriverTemp(0.5)}
                    />
                    {!syncTemps && (
                      <TempStepper
                        label="Passager"
                        value={passDraft}
                        onDec={() => adjustPassTemp(-0.5)}
                        onInc={() => adjustPassTemp(0.5)}
                      />
                    )}
                  </div>

                  <ActionChipButton
                    busy={sendingCmd === "set_temps"}
                    feedback={cmdFeedback["set_temps"]}
                    label="Sæt temperatur"
                    primary
                    onClick={() =>
                      onRunCommand("set_temps", "set_temperature", `${driverDraft.toFixed(1).replace(".", ",")}°`, {
                        params: {
                          driver_temp: driverDraft,
                          passenger_temp: syncTemps ? driverDraft : passDraft,
                        },
                        optimistic: { driver_temp_c: driverDraft, climate_on: true },
                        detailPatch: { passenger_temp_c: syncTemps ? driverDraft : passDraft },
                      })
                    }
                  />
                </div>
              </div>

              {/* Sædevarme (alle 5 sæder) + Ratvarme + Auto sædeklima */}
              <div className="ev-subpanel p-3.5 space-y-2.5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="text-xs font-semibold flex items-center gap-1.5">
                    <Flame className="w-3.5 h-3.5 text-[var(--warn)]" /> Sædevarme &amp; Ratvarme
                  </span>
                  <div className="flex flex-wrap items-center gap-1.5">
                    <TogglePill
                      label="Ratvarme"
                      active={Boolean(details.steering_wheel_heater)}
                      armed={armedCmd === "steer"}
                      armedSeconds={armedSeconds}
                      armedToken={armedToken}
                      busy={sendingCmd === "steer"}
                      feedback={cmdFeedback["steer"]}
                      tone="var(--warn)"
                      onClick={() => {
                        const next = !details.steering_wheel_heater;
                        onRunCommand("steer", next ? "steering_heater_on" : "steering_heater_off", next ? "Ratvarme til" : "Ratvarme fra", {
                          sensitive: true,
                          detailPatch: { steering_wheel_heater: next },
                        });
                      }}
                    />
                    <TogglePill
                      label="Auto sæder"
                      active={Boolean(details.auto_seat_fl || details.auto_seat_fr)}
                      armed={armedCmd === "auto_seat"}
                      armedSeconds={armedSeconds}
                      armedToken={armedToken}
                      busy={sendingCmd === "auto_seat"}
                      feedback={cmdFeedback["auto_seat"]}
                      tone="var(--drive)"
                      onClick={() => {
                        const next = !(details.auto_seat_fl || details.auto_seat_fr);
                        onRunCommand("auto_seat", "set_auto_seat", next ? "Auto sædevarme til" : "Auto fra", {
                          sensitive: true,
                          params: { seat: "all", on: next },
                          detailPatch: { auto_seat_fl: next, auto_seat_fr: next },
                        });
                      }}
                    />
                  </div>
                </div>

                <div className="grid grid-cols-2 sm:grid-cols-5 gap-2">
                  {SEAT_LABELS.map((s) => {
                    const lvl = Number(details[s.field] ?? 0);
                    const next = (lvl + 1) % 4;
                    const key = `seat_${s.key}`;
                    const fb = cmdFeedback[key];
                    const isBusy = fb?.status === "sending";
                    return (
                      <button
                        key={s.key}
                        type="button"
                        disabled={sendingCmd !== null && sendingCmd !== key}
                        onClick={() =>
                          onRunCommand(key, "set_seat_heater", next === 0 ? `${s.label} fra` : `${s.label} trin ${next}`, {
                            params: { seat: s.key, level: next },
                            detailPatch: { [s.field]: next } as Partial<VehicleDetails>,
                          })
                        }
                        className="ev-press p-2.5 rounded-xl border text-left flex flex-col justify-between gap-1.5 min-h-[64px] transition-colors disabled:opacity-55"
                        style={{
                          background: lvl > 0 ? "color-mix(in srgb, var(--warn) 16%, var(--surface))" : "var(--surface)",
                          borderColor: lvl > 0 ? "color-mix(in srgb, var(--warn) 50%, transparent)" : "var(--line)",
                        }}
                      >
                        <div className="flex items-center justify-between">
                          <span className="text-xs font-semibold">{s.label}</span>
                          {isBusy ? (
                            <Loader2 className="w-3.5 h-3.5 animate-spin text-[var(--drive)]" />
                          ) : fb?.status === "ok" ? (
                            <Check className="w-3.5 h-3.5 text-[var(--charge)]" />
                          ) : (
                            <span className="text-[11px] font-bold tabular" style={{ color: lvl > 0 ? "var(--warn)" : "var(--ink-faint)" }}>
                              {lvl > 0 ? `Trin ${lvl}` : "Fra"}
                            </span>
                          )}
                        </div>
                        {/* 3 varme-bjælker præcis som i Tesla */}
                        <div className="flex items-center gap-1">
                          {[1, 2, 3].map((bar) => (
                            <span
                              key={bar}
                              className="h-1.5 flex-1 rounded-full transition-colors"
                              style={{
                                background:
                                  lvl >= bar
                                    ? lvl === 3
                                      ? "#ef4444"
                                      : lvl === 2
                                        ? "#f97316"
                                        : "#f59e0b"
                                    : "var(--line)",
                              }}
                            />
                          ))}
                        </div>
                      </button>
                    );
                  })}
                </div>
              </div>

              {/* Climate Keeper (Hold / Hund / Camping) + Overophedning + Bioweapon */}
              <div className="grid grid-cols-1 md:grid-cols-2 gap-3">
                <div className="ev-subpanel p-3.5 space-y-2">
                  <div className="text-xs font-semibold">Klima-tilstand (Climate Keeper)</div>
                  <div className="grid grid-cols-4 gap-1.5">
                    {(
                      [
                        { id: "off", label: "Fra", icon: Power },
                        { id: "on", label: "Hold", icon: Thermometer },
                        { id: "dog", label: "Hund", icon: Dog },
                        { id: "camp", label: "Camp", icon: Tent },
                      ] as const
                    ).map((m) => {
                      const Icon = m.icon;
                      const active = (details.climate_keeper || "off") === m.id;
                      const key = `keeper_${m.id}`;
                      const isArmed = armedCmd === key;
                      return (
                        <button
                          key={m.id}
                          type="button"
                          disabled={sendingCmd !== null && sendingCmd !== key}
                          onClick={() =>
                            onRunCommand(key, "set_climate_keeper", `Klima: ${m.label}`, {
                              sensitive: true,
                              params: { mode: m.id },
                              optimistic: m.id !== "off" ? { climate_on: true } : undefined,
                              detailPatch: { climate_keeper: m.id },
                            })
                          }
                          className={`ev-press relative overflow-hidden py-2 px-1.5 rounded-xl border text-[11px] font-semibold flex flex-col items-center gap-1 min-h-[54px] transition-colors ${
                            isArmed
                              ? "ev-armed bg-[var(--warn-soft)] text-[var(--warn)] border-[var(--warn)]"
                              : active
                                ? "bg-[var(--drive-soft)] text-[var(--drive)] border-[var(--drive)]/50"
                                : "bg-[var(--surface)] text-[var(--ink-muted)] border-[var(--line)]"
                          }`}
                        >
                          {sendingCmd === key ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Icon className="w-3.5 h-3.5" />}
                          <span>{isArmed ? `Bekræft ${armedSeconds}s` : m.label}</span>
                          {isArmed && (
                            <span
                              key={armedToken}
                              className="ev-countdown-bar absolute left-0 right-0 bottom-0 h-[2.5px] bg-[var(--warn)] pointer-events-none"
                            />
                          )}
                        </button>
                      );
                    })}
                  </div>
                </div>

                <div className="ev-subpanel p-3.5 space-y-2">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-xs font-semibold">Kabine-overophedning &amp; luft</span>
                    <TogglePill
                      label="Bioweapon"
                      active={Boolean(details.bioweapon_mode)}
                      armed={armedCmd === "bioweapon"}
                      armedSeconds={armedSeconds}
                      armedToken={armedToken}
                      busy={sendingCmd === "bioweapon"}
                      feedback={cmdFeedback["bioweapon"]}
                      tone="var(--charge)"
                      onClick={() => {
                        const next = !details.bioweapon_mode;
                        onRunCommand("bioweapon", "set_bioweapon", next ? "Bioweapon aktiv" : "Bioweapon fra", {
                          sensitive: true,
                          params: { on: next },
                          optimistic: next ? { climate_on: true } : undefined,
                          detailPatch: { bioweapon_mode: next },
                        });
                      }}
                    />
                  </div>
                  <div className="grid grid-cols-3 gap-1.5">
                    {(
                      [
                        { id: "off", label: "Fra" },
                        { id: "no_fan", label: "Kun blæser" },
                        { id: "on", label: "Med A/C" },
                      ] as const
                    ).map((m) => {
                      const active = (details.cabin_overheat || "off") === m.id;
                      const key = `cop_${m.id}`;
                      const isArmed = armedCmd === key;
                      return (
                        <button
                          key={m.id}
                          type="button"
                          disabled={sendingCmd !== null && sendingCmd !== key}
                          onClick={() =>
                            onRunCommand(key, "set_cabin_overheat", `Overophedning: ${m.label}`, {
                              sensitive: true,
                              params: { mode: m.id },
                              detailPatch: { cabin_overheat: m.id },
                            })
                          }
                          className={`ev-press relative overflow-hidden py-2 px-2 rounded-xl border text-[11px] font-semibold min-h-[40px] inline-flex items-center justify-center gap-1 ${
                            isArmed
                              ? "ev-armed bg-[var(--warn-soft)] text-[var(--warn)] border-[var(--warn)]"
                              : active
                                ? "bg-[var(--warn-soft)] text-[var(--warn)] border-[var(--warn)]/45"
                                : "bg-[var(--surface)] text-[var(--ink-muted)] border-[var(--line)]"
                          }`}
                        >
                          {sendingCmd === key ? <Loader2 className="w-3 h-3 animate-spin" /> : null}
                          <span>{isArmed ? `Bekræft ${armedSeconds}s` : m.label}</span>
                          {isArmed && (
                            <span
                              key={armedToken}
                              className="ev-countdown-bar absolute left-0 right-0 bottom-0 h-[2.5px] bg-[var(--warn)] pointer-events-none"
                            />
                          )}
                        </button>
                      );
                    })}
                  </div>
                </div>
              </div>
            </div>
          )}

          {/* FANE 2: DØRE, FRUNK, BAGAGERUM, VINDUER, LADEPORT, BLINK & HORN */}
          {activeTab === "access" && (
            <div className="space-y-3">
              <div className="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-6 gap-2.5">
                <ProControlTile
                  icon={Car}
                  title="Åbn Frunk"
                  subtitle={details.frunk_open ? "Åben" : "Lukket"}
                  active={Boolean(details.frunk_open)}
                  armed={armedCmd === "frunk"}
                  armedSeconds={armedSeconds}
                  armedToken={armedToken}
                  tone="var(--warn)"
                  toneSoft="var(--warn-soft)"
                  feedback={cmdFeedback["frunk"]}
                  busy={sendingCmd !== null && sendingCmd !== "frunk"}
                  onClick={() =>
                    onRunCommand("frunk", "open_frunk", "Frunk åbnet", {
                      sensitive: true,
                      detailPatch: { frunk_open: true },
                    })
                  }
                />

                <ProControlTile
                  icon={Car}
                  title="Bagagerum"
                  subtitle={details.trunk_open ? "Åbent · Luk" : "Lukket · Åbn"}
                  active={Boolean(details.trunk_open)}
                  armed={armedCmd === "trunk"}
                  armedSeconds={armedSeconds}
                  armedToken={armedToken}
                  tone="var(--warn)"
                  toneSoft="var(--warn-soft)"
                  feedback={cmdFeedback["trunk"]}
                  busy={sendingCmd !== null && sendingCmd !== "trunk"}
                  onClick={() =>
                    onRunCommand("trunk", "open_trunk", details.trunk_open ? "Bagagerum lukkes" : "Bagagerum åbnes", {
                      sensitive: true,
                      detailPatch: { trunk_open: !details.trunk_open },
                    })
                  }
                />

                <ProControlTile
                  icon={Wind}
                  title="Luft vinduer"
                  subtitle={details.window_fl || details.window_fr ? "Åbne" : "Sæt på klem"}
                  active={Boolean(details.window_fl || details.window_fr || details.window_rl || details.window_rr)}
                  armed={armedCmd === "vent"}
                  armedSeconds={armedSeconds}
                  armedToken={armedToken}
                  tone="var(--drive)"
                  toneSoft="var(--drive-soft)"
                  feedback={cmdFeedback["vent"]}
                  busy={sendingCmd !== null && sendingCmd !== "vent"}
                  onClick={() =>
                    onRunCommand("vent", "vent_windows", "Vinduer luftes", {
                      sensitive: true,
                      detailPatch: { window_fl: true, window_fr: true, window_rl: true, window_rr: true },
                    })
                  }
                />

                <ProControlTile
                  icon={DoorOpen}
                  title="Luk vinduer"
                  subtitle="Alle 4 ruder"
                  active={false}
                  armed={armedCmd === "close_win"}
                  armedSeconds={armedSeconds}
                  armedToken={armedToken}
                  tone="var(--charge)"
                  toneSoft="var(--charge-soft)"
                  feedback={cmdFeedback["close_win"]}
                  busy={sendingCmd !== null && sendingCmd !== "close_win"}
                  onClick={() =>
                    onRunCommand("close_win", "close_windows", "Vinduer lukkes", {
                      sensitive: true,
                      detailPatch: { window_fl: false, window_fr: false, window_rl: false, window_rr: false },
                    })
                  }
                />

                <ProControlTile
                  icon={PlugZap}
                  title="Ladeport"
                  subtitle={details.charge_port_open ? "Åben · Luk" : "Lukket · Åbn"}
                  active={Boolean(details.charge_port_open)}
                  armed={armedCmd === "port"}
                  armedSeconds={armedSeconds}
                  armedToken={armedToken}
                  tone="var(--charge)"
                  toneSoft="var(--charge-soft)"
                  feedback={cmdFeedback["port"]}
                  busy={sendingCmd !== null && sendingCmd !== "port"}
                  onClick={() =>
                    onRunCommand(
                      "port",
                      details.charge_port_open ? "close_charge_port" : "open_charge_port",
                      details.charge_port_open ? "Ladeport lukket" : "Ladeport åbnet",
                      { sensitive: true, detailPatch: { charge_port_open: !details.charge_port_open } },
                    )
                  }
                />

                <ProControlTile
                  icon={Volume2}
                  title="Dyt horn"
                  subtitle="Find bil"
                  active={false}
                  armed={armedCmd === "honk"}
                  armedSeconds={armedSeconds}
                  armedToken={armedToken}
                  tone="var(--warn)"
                  toneSoft="var(--warn-soft)"
                  feedback={cmdFeedback["honk"]}
                  busy={sendingCmd !== null && sendingCmd !== "honk"}
                  onClick={() => onRunCommand("honk", "honk", "Dyttede", { sensitive: true })}
                />
              </div>

              {/* Statusoversigt for alle åbninger */}
              <div className="ev-subpanel p-3 flex flex-wrap items-center gap-2 text-[11px]">
                <span className="font-semibold text-[var(--ink-muted)] mr-1">Status på åbninger:</span>
                <OpenStateChip label="Førerdør" open={Boolean(details.door_fl)} />
                <OpenStateChip label="Passagerdør" open={Boolean(details.door_fr)} />
                <OpenStateChip label="Bagdør V" open={Boolean(details.door_rl)} />
                <OpenStateChip label="Bagdør H" open={Boolean(details.door_rr)} />
                <OpenStateChip label="Frunk" open={Boolean(details.frunk_open)} />
                <OpenStateChip label="Bagagerum" open={Boolean(details.trunk_open)} />
                <OpenStateChip
                  label="Vinduer"
                  open={Boolean(details.window_fl || details.window_fr || details.window_rl || details.window_rr)}
                />
              </div>

              {/* Live dæktryk (TPMS) */}
              {(details.tpms_fl != null || details.tpms_fr != null || details.tpms_rl != null || details.tpms_rr != null) && (
                <div className="ev-subpanel p-3 space-y-2">
                  <div className="text-[11px] font-semibold text-[var(--ink-muted)]">Dæktryk (TPMS)</div>
                  <div className="grid grid-cols-2 sm:grid-cols-4 gap-2 text-xs tabular">
                    {(
                      [
                        { label: "For venstre", val: details.tpms_fl, warn: details.tpms_warn_fl },
                        { label: "For højre", val: details.tpms_fr, warn: details.tpms_warn_fr },
                        { label: "Bag venstre", val: details.tpms_rl, warn: details.tpms_warn_rl },
                        { label: "Bag højre", val: details.tpms_rr, warn: details.tpms_warn_rr },
                      ] as const
                    ).map((t) => {
                      const col =
                        t.val == null
                          ? "var(--ink-faint)"
                          : t.warn || t.val < 2.45
                            ? "var(--danger)"
                            : t.val < 2.65
                              ? "var(--warn)"
                              : "var(--charge)";
                      return (
                        <div key={t.label} className="px-2.5 py-2 rounded-xl bg-[var(--surface)] border border-[var(--line)] flex items-center justify-between">
                          <span className="text-[11px] text-[var(--ink-muted)]">{t.label}</span>
                          <span className="font-bold" style={{ color: col }}>
                            {t.val != null ? `${t.val.toFixed(2).replace(".", ",")} bar` : "–"}
                          </span>
                        </div>
                      );
                    })}
                  </div>
                </div>
              )}
            </div>
          )}

          {/* FANE 3: DIREKTE OPLADNING I BILEN (Ladeloft, Ampere, Start/Stop, Ladeport) */}
          {activeTab === "charging" && (
            <div className="space-y-3">
              <div className="grid grid-cols-1 md:grid-cols-2 gap-3">
                {/* Ladeloft direkte */}
                <div className="ev-subpanel p-3.5 space-y-2.5">
                  <div className="flex items-center justify-between">
                    <span className="text-xs font-semibold">Ladeloft i bilen</span>
                    <span className="text-base font-bold tabular text-[var(--charge)]">{limitDraft} %</span>
                  </div>
                  <input
                    type="range"
                    min={50}
                    max={100}
                    step={5}
                    value={limitDraft}
                    onChange={(e) => setLimitDraft(Number(e.target.value))}
                    className="w-full accent-[var(--charge)]"
                  />
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex gap-1">
                      {[60, 80, 90, 100].map((p) => (
                        <button
                          key={p}
                          type="button"
                          onClick={() => setLimitDraft(p)}
                          className={`ev-press px-2 py-1 rounded-lg text-[11px] font-semibold border ${
                            limitDraft === p
                              ? "bg-[var(--charge)] text-white border-transparent"
                              : "bg-[var(--surface)] border-[var(--line)] text-[var(--ink-muted)]"
                          }`}
                        >
                          {p}%
                        </button>
                      ))}
                    </div>
                    <ActionChipButton
                      busy={sendingCmd === "car_limit"}
                      feedback={cmdFeedback["car_limit"]}
                      label="Gem grænse"
                      primary
                      onClick={() =>
                        onRunCommand("car_limit", "set_charge_limit", `Sat til ${limitDraft}%`, {
                          params: { percent: limitDraft },
                          optimistic: { charge_limit_soc: limitDraft },
                        })
                      }
                    />
                  </div>
                </div>

                {/* Ladestrøm i bilen (Ampere) */}
                <div className="ev-subpanel p-3.5 space-y-2.5">
                  <div className="flex items-center justify-between">
                    <span className="text-xs font-semibold">Ladestrøm i bilen</span>
                    <span className="text-base font-bold tabular text-[var(--drive)]">
                      {ampsDraft} A <span className="text-[11px] font-normal text-[var(--ink-faint)]">/ {maxAmps} A</span>
                    </span>
                  </div>
                  <input
                    type="range"
                    min={5}
                    max={Math.max(16, maxAmps)}
                    step={1}
                    value={ampsDraft}
                    onChange={(e) => setAmpsDraft(Number(e.target.value))}
                    className="w-full accent-[var(--drive)]"
                  />
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex gap-1">
                      {[6, 10, 13, 16].map((a) => (
                        <button
                          key={a}
                          type="button"
                          onClick={() => setAmpsDraft(a)}
                          className={`ev-press px-2 py-1 rounded-lg text-[11px] font-semibold border ${
                            ampsDraft === a
                              ? "bg-[var(--drive)] text-white border-transparent"
                              : "bg-[var(--surface)] border-[var(--line)] text-[var(--ink-muted)]"
                          }`}
                        >
                          {a} A
                        </button>
                      ))}
                    </div>
                    <ActionChipButton
                      busy={sendingCmd === "car_amps"}
                      feedback={cmdFeedback["car_amps"]}
                      label="Sæt strøm"
                      primary
                      onClick={() =>
                        onRunCommand("car_amps", "set_charging_amps", `Sat til ${ampsDraft} A`, {
                          params: { amps: ampsDraft },
                          detailPatch: { charging_amps: ampsDraft },
                        })
                      }
                    />
                  </div>
                </div>
              </div>

              {/* Start / Stop ladning + Ladeport + elektriske målinger */}
              <div className="ev-subpanel p-3.5 flex flex-wrap items-center justify-between gap-3">
                <div className="flex flex-wrap gap-2">
                  <ActionChipButton
                    busy={sendingCmd === "chg_start"}
                    feedback={cmdFeedback["chg_start"]}
                    armed={armedCmd === "chg_start"}
                    armedSeconds={armedSeconds}
                    armedToken={armedToken}
                    label={armedCmd === "chg_start" ? "Bekræft start" : "Start ladning i bil"}
                    tone="var(--charge)"
                    icon={<Zap className="w-3.5 h-3.5" />}
                    onClick={() => onRunCommand("chg_start", "charge_start", "Ladning startet", { sensitive: true })}
                  />
                  <ActionChipButton
                    busy={sendingCmd === "chg_stop"}
                    feedback={cmdFeedback["chg_stop"]}
                    armed={armedCmd === "chg_stop"}
                    armedSeconds={armedSeconds}
                    armedToken={armedToken}
                    label={armedCmd === "chg_stop" ? "Bekræft stop" : "Stop ladning i bil"}
                    tone="var(--warn)"
                    icon={<Power className="w-3.5 h-3.5" />}
                    onClick={() => onRunCommand("chg_stop", "charge_stop", "Ladning stoppet", { sensitive: true })}
                  />
                  <ActionChipButton
                    busy={sendingCmd === "chg_port"}
                    feedback={cmdFeedback["chg_port"]}
                    armed={armedCmd === "chg_port"}
                    armedSeconds={armedSeconds}
                    armedToken={armedToken}
                    label={
                      armedCmd === "chg_port"
                        ? "Bekræft ladeport"
                        : details.charge_port_open
                          ? "Luk ladeport"
                          : "Åbn ladeport"
                    }
                    icon={<PlugZap className="w-3.5 h-3.5" />}
                    onClick={() =>
                      onRunCommand(
                        "chg_port",
                        details.charge_port_open ? "close_charge_port" : "open_charge_port",
                        details.charge_port_open ? "Ladeport lukket" : "Ladeport åbnet",
                        { sensitive: true, detailPatch: { charge_port_open: !details.charge_port_open } },
                      )
                    }
                  />
                </div>
                <div className="flex flex-wrap items-center gap-3 text-[11px] text-[var(--ink-muted)] tabular">
                  {details.charger_voltage != null && details.charger_voltage > 0 && <span>{details.charger_voltage} V</span>}
                  {details.charger_phases != null && details.charger_phases > 0 && <span>{details.charger_phases} faser</span>}
                  {details.charge_rate_kmh != null && details.charge_rate_kmh > 0 && (
                    <span>+{Math.round(details.charge_rate_kmh)} km/t</span>
                  )}
                  {details.charge_energy_added != null && details.charge_energy_added > 0 && (
                    <span>+{details.charge_energy_added.toFixed(1).replace(".", ",")} kWh</span>
                  )}
                  {details.minutes_to_full != null && details.minutes_to_full > 0 && (
                    <span>{Math.floor(details.minutes_to_full / 60)}t {details.minutes_to_full % 60}m tilbage</span>
                  )}
                </div>
              </div>
            </div>
          )}

          {/* FANE 4: SIKKERHED, VALET, HASTIGHED, FJERNSTART, MEDIE & SOFTWARE */}
          {activeTab === "security" && (
            <div className="space-y-3">
              <div className="grid grid-cols-1 md:grid-cols-2 gap-3">
                {/* Valet Mode */}
                <div className="ev-subpanel p-3.5 space-y-2.5">
                  <div className="flex items-center justify-between">
                    <span className="text-xs font-semibold flex items-center gap-1.5">
                      <KeyRound className="w-3.5 h-3.5 text-[var(--warn)]" /> Valet Mode
                    </span>
                    <span
                      className="text-[11px] font-semibold px-2 py-0.5 rounded-full"
                      style={{
                        background: details.valet_mode ? "var(--warn-soft)" : "var(--surface)",
                        color: details.valet_mode ? "var(--warn)" : "var(--ink-faint)",
                      }}
                    >
                      {details.valet_mode ? "Aktiv" : "Fra"}
                    </span>
                  </div>
                  <div className="flex items-center gap-2">
                    <input
                      type="password"
                      inputMode="numeric"
                      maxLength={4}
                      placeholder="4-cifret PIN"
                      value={valetPin}
                      onChange={(e) => setValetPin(e.target.value.replace(/\D/g, "").slice(0, 4))}
                      className="w-28 px-3 py-2 rounded-xl bg-[var(--surface)] border border-[var(--line)] text-xs font-mono"
                    />
                    <ActionChipButton
                      busy={sendingCmd === "valet"}
                      feedback={cmdFeedback["valet"]}
                      armed={armedCmd === "valet"}
                      armedSeconds={armedSeconds}
                      armedToken={armedToken}
                      label={armedCmd === "valet" ? "Bekræft Valet" : details.valet_mode ? "Slå Valet fra" : "Aktivér Valet"}
                      tone={details.valet_mode ? "var(--charge)" : "var(--warn)"}
                      onClick={() =>
                        onRunCommand("valet", "set_valet", details.valet_mode ? "Valet slået fra" : "Valet aktiveret", {
                          sensitive: true,
                          params: { on: !details.valet_mode, pin: valetPin },
                          detailPatch: { valet_mode: !details.valet_mode },
                        })
                      }
                    />
                  </div>
                </div>

                {/* Hastighedsgrænse */}
                <div className="ev-subpanel p-3.5 space-y-2.5">
                  <div className="flex items-center justify-between">
                    <span className="text-xs font-semibold flex items-center gap-1.5">
                      <Gauge className="w-3.5 h-3.5 text-[var(--danger)]" /> Hastighedsgrænse
                    </span>
                    <span className="text-xs font-bold tabular">
                      {speedDraft} km/t · {details.speed_limit_active ? "Aktiv" : "Fra"}
                    </span>
                  </div>
                  <input
                    type="range"
                    min={80}
                    max={190}
                    step={5}
                    value={speedDraft}
                    onChange={(e) => setSpeedDraft(Number(e.target.value))}
                    className="w-full accent-[var(--danger)]"
                  />
                  <div className="flex flex-wrap items-center gap-2">
                    <input
                      type="password"
                      inputMode="numeric"
                      maxLength={4}
                      placeholder="PIN"
                      value={speedPin}
                      onChange={(e) => setSpeedPin(e.target.value.replace(/\D/g, "").slice(0, 4))}
                      className="w-20 px-2.5 py-1.5 rounded-xl bg-[var(--surface)] border border-[var(--line)] text-xs font-mono"
                    />
                    <ActionChipButton
                      busy={sendingCmd === "spd_set"}
                      feedback={cmdFeedback["spd_set"]}
                      label="Sæt km/t"
                      onClick={() =>
                        onRunCommand("spd_set", "set_speed_limit", `Grænse ${speedDraft} km/t`, {
                          params: { kmh: speedDraft },
                          detailPatch: { speed_limit_kmh: speedDraft },
                        })
                      }
                    />
                    <ActionChipButton
                      busy={sendingCmd === "spd_tog"}
                      feedback={cmdFeedback["spd_tog"]}
                      armed={armedCmd === "spd_tog"}
                      armedSeconds={armedSeconds}
                      armedToken={armedToken}
                      label={
                        armedCmd === "spd_tog"
                          ? "Bekræft grænse"
                          : details.speed_limit_active
                            ? "Deaktivér"
                            : "Aktivér"
                      }
                      tone={details.speed_limit_active ? "var(--charge)" : "var(--danger)"}
                      onClick={() =>
                        onRunCommand(
                          "spd_tog",
                          details.speed_limit_active ? "deactivate_speed_limit" : "activate_speed_limit",
                          details.speed_limit_active ? "Grænse fra" : "Grænse aktiv",
                          {
                            sensitive: true,
                            params: { pin: speedPin },
                            detailPatch: { speed_limit_active: !details.speed_limit_active },
                          },
                        )
                      }
                    />
                  </div>
                </div>
              </div>

              {/* Mediestyring + Fjernstart + Software */}
              <div className="grid grid-cols-1 md:grid-cols-2 gap-3">
                <div className="ev-subpanel p-3.5 space-y-2">
                  <div className="text-xs font-semibold flex items-center gap-1.5">
                    <Music className="w-3.5 h-3.5 text-[var(--drive)]" /> Medie &amp; Lydstyrke i bilen
                  </div>
                  <div className="flex flex-wrap items-center gap-1.5">
                    <IconCmdBtn
                      icon={SkipBack}
                      label="Forrige"
                      busy={sendingCmd === "m_prev"}
                      onClick={() => onRunCommand("m_prev", "media_prev", "Forrige")}
                    />
                    <IconCmdBtn
                      icon={Play}
                      label="Afspil/Pause"
                      busy={sendingCmd === "m_play"}
                      onClick={() => onRunCommand("m_play", "media_toggle", "Skiftet")}
                    />
                    <IconCmdBtn
                      icon={SkipForward}
                      label="Næste"
                      busy={sendingCmd === "m_next"}
                      onClick={() => onRunCommand("m_next", "media_next", "Næste")}
                    />
                    <IconCmdBtn
                      icon={Volume1}
                      label="Lavere"
                      busy={sendingCmd === "v_down"}
                      onClick={() => onRunCommand("v_down", "volume_down", "Lyd ned")}
                    />
                    <IconCmdBtn
                      icon={Volume2}
                      label="Højere"
                      busy={sendingCmd === "v_up"}
                      onClick={() => onRunCommand("v_up", "volume_up", "Lyd op")}
                    />
                  </div>
                </div>

                <div className="ev-subpanel p-3.5 space-y-2.5">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-xs font-semibold flex items-center gap-1.5">
                      <Sparkles className="w-3.5 h-3.5 text-[var(--charge)]" /> Nøglefri start &amp; Software
                    </span>
                    <span className="text-[11px] font-mono text-[var(--ink-faint)]">
                      {details.car_version ? `v${details.car_version}` : vehicle.model_name}
                    </span>
                  </div>
                  <div className="flex flex-wrap items-center gap-2">
                    <ActionChipButton
                      busy={sendingCmd === "remote_start"}
                      feedback={cmdFeedback["remote_start"]}
                      armed={armedCmd === "remote_start"}
                      armedSeconds={armedSeconds}
                      armedToken={armedToken}
                      label={armedCmd === "remote_start" ? "Bekræft start bil" : "Nøglefri start (2 min)"}
                      tone="var(--warn)"
                      icon={<KeyRound className="w-3.5 h-3.5" />}
                      onClick={() =>
                        onRunCommand("remote_start", "remote_start", "Klar til kørsel (2 min)", { sensitive: true })
                      }
                    />
                    {details.sw_update_status && details.sw_update_status !== "" && (
                      <ActionChipButton
                        busy={sendingCmd === "sw_upd"}
                        feedback={cmdFeedback["sw_upd"]}
                        armed={armedCmd === "sw_upd"}
                        armedSeconds={armedSeconds}
                        armedToken={armedToken}
                        label={
                          armedCmd === "sw_upd"
                            ? "Bekræft opdatering"
                            : details.sw_update_status === "scheduled"
                              ? "Annullér opdatering"
                              : `Installér ${details.sw_update_version || "opdatering"}`
                        }
                        tone="var(--charge)"
                        icon={<Download className="w-3.5 h-3.5" />}
                        onClick={() =>
                          onRunCommand(
                            "sw_upd",
                            details.sw_update_status === "scheduled" ? "cancel_software_update" : "schedule_software_update",
                            details.sw_update_status === "scheduled" ? "Annulleret" : "Opdatering planlagt",
                            { sensitive: true, params: { delay_sec: 120 } },
                          )
                        }
                      />
                    )}
                  </div>
                </div>
              </div>
            </div>
          )}
        </div>
      )}
    </section>
  );
}

function TempStepper({
  label,
  value,
  onDec,
  onInc,
}: {
  label: string;
  value: number;
  onDec: () => void;
  onInc: () => void;
}) {
  return (
    <div className="flex items-center gap-2">
      <span className="text-[11px] text-[var(--ink-muted)] font-medium">{label}</span>
      <button
        type="button"
        aria-label={`Sænk ${label}`}
        onClick={onDec}
        className="ev-press w-8 h-8 rounded-xl bg-[var(--surface)] border border-[var(--line)] flex items-center justify-center"
      >
        <Minus className="w-3.5 h-3.5" />
      </button>
      <span className="w-14 text-center text-sm font-bold tabular">{value.toFixed(1).replace(".", ",")}°C</span>
      <button
        type="button"
        aria-label={`Hæv ${label}`}
        onClick={onInc}
        className="ev-press w-8 h-8 rounded-xl bg-[var(--surface)] border border-[var(--line)] flex items-center justify-center"
      >
        <Plus className="w-3.5 h-3.5" />
      </button>
    </div>
  );
}

function TogglePill({
  label,
  active,
  armed,
  armedSeconds = 0,
  armedToken = 0,
  busy,
  feedback,
  tone,
  onClick,
}: {
  label: string;
  active: boolean;
  armed?: boolean;
  armedSeconds?: number;
  armedToken?: number;
  busy?: boolean;
  feedback?: { status: ControlCmdStatus; text?: string };
  tone: string;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      disabled={busy}
      onClick={onClick}
      className={`ev-press relative overflow-hidden px-2.5 py-1 rounded-lg text-[11px] font-semibold border inline-flex items-center gap-1.5 transition-colors ${
        armed ? "ev-armed" : ""
      }`}
      style={{
        background: armed
          ? "var(--warn-soft)"
          : active
            ? `color-mix(in srgb, ${tone} 18%, var(--surface))`
            : "var(--surface)",
        borderColor: armed ? "var(--warn)" : active ? `color-mix(in srgb, ${tone} 50%, transparent)` : "var(--line)",
        color: armed ? "var(--warn)" : active ? tone : "var(--ink-muted)",
      }}
    >
      {busy ? (
        <Loader2 className="w-3 h-3 animate-spin" />
      ) : feedback?.status === "ok" ? (
        <Check className="w-3 h-3 text-[var(--charge)]" />
      ) : (
        <span className="w-1.5 h-1.5 rounded-full" style={{ background: armed ? "var(--warn)" : active ? tone : "var(--ink-faint)" }} />
      )}
      <span>{armed ? `Bekræft` : label}</span>
      {armed && armedSeconds > 0 && (
        <span className="px-1 rounded bg-[var(--warn)] text-[#090e16] text-[10px] font-extrabold tabular">
          {armedSeconds}s
        </span>
      )}
      {armed && (
        <span
          key={armedToken}
          className="ev-countdown-bar absolute left-0 right-0 bottom-0 h-[2px] bg-[var(--warn)] pointer-events-none"
        />
      )}
    </button>
  );
}

function ActionChipButton({
  label,
  busy,
  feedback,
  primary,
  armed,
  armedSeconds = 0,
  armedToken = 0,
  tone,
  icon,
  onClick,
}: {
  label: string;
  busy?: boolean;
  feedback?: { status: ControlCmdStatus; text?: string };
  primary?: boolean;
  armed?: boolean;
  armedSeconds?: number;
  armedToken?: number;
  tone?: string;
  icon?: React.ReactNode;
  onClick: () => void;
}) {
  const isOk = feedback?.status === "ok";
  const isErr = feedback?.status === "err";
  return (
    <button
      type="button"
      disabled={busy}
      onClick={onClick}
      className={`ev-press relative overflow-hidden px-3 py-2 rounded-xl text-xs font-semibold min-h-[36px] inline-flex items-center gap-1.5 border transition-colors ${
        armed ? "ev-armed" : ""
      }`}
      style={
        primary
          ? {
              background: isOk ? "var(--charge)" : isErr ? "var(--danger)" : "var(--drive)",
              color: "#ffffff",
              borderColor: "transparent",
            }
          : {
              background: armed
                ? "var(--warn-soft)"
                : tone
                  ? `color-mix(in srgb, ${tone} 14%, var(--surface))`
                  : "var(--surface)",
              borderColor: armed
                ? "var(--warn)"
                : tone
                  ? `color-mix(in srgb, ${tone} 40%, transparent)`
                  : "var(--line)",
              color: isOk ? "var(--charge)" : isErr ? "var(--danger)" : armed ? "var(--warn)" : tone || "var(--ink)",
            }
      }
    >
      {busy ? (
        <Loader2 className="w-3.5 h-3.5 animate-spin" />
      ) : isOk ? (
        <Check className="w-3.5 h-3.5" />
      ) : isErr ? (
        <X className="w-3.5 h-3.5" />
      ) : (
        icon
      )}
      <span>{busy ? "Sender…" : isOk && feedback?.text ? feedback.text : isErr ? "Fejlede" : label}</span>
      {armed && armedSeconds > 0 && (
        <span className="px-1.5 py-0.5 rounded-full bg-[var(--warn)] text-[#090e16] text-[10px] font-extrabold tabular leading-none">
          {armedSeconds}s
        </span>
      )}
      {armed && (
        <span
          key={armedToken}
          className="ev-countdown-bar absolute left-0 right-0 bottom-0 h-[2.5px] bg-[var(--warn)] pointer-events-none"
        />
      )}
    </button>
  );
}

function IconCmdBtn({
  icon: Icon,
  label,
  busy,
  onClick,
}: {
  icon: typeof Play;
  label: string;
  busy?: boolean;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      disabled={busy}
      onClick={onClick}
      title={label}
      aria-label={label}
      className="ev-press px-2.5 py-2 rounded-xl bg-[var(--surface)] border border-[var(--line)] text-xs font-semibold inline-flex items-center gap-1.5 min-h-[36px] text-[var(--ink)] hover:bg-[var(--surface-hover)]"
    >
      {busy ? <Loader2 className="w-3.5 h-3.5 animate-spin text-[var(--drive)]" /> : <Icon className="w-3.5 h-3.5" />}
      <span className="hidden sm:inline">{label}</span>
    </button>
  );
}

function OpenStateChip({ label, open }: { label: string; open: boolean }) {
  return (
    <span
      className="px-2 py-0.5 rounded-full font-semibold border"
      style={{
        background: open ? "var(--warn-soft)" : "var(--surface)",
        borderColor: open ? "color-mix(in srgb, var(--warn) 45%, transparent)" : "var(--line)",
        color: open ? "var(--warn)" : "var(--ink-faint)",
      }}
    >
      {label}: {open ? "Åben" : "Lukket"}
    </span>
  );
}

export function ProControlTile({
  icon: Icon,
  title,
  subtitle,
  active,
  armed,
  armedSeconds = 0,
  armedToken = 0,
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
  armedSeconds?: number;
  armedToken?: number;
  tone: string;
  toneSoft: string;
  feedback?: { status: ControlCmdStatus; text?: string };
  busy: boolean;
  onClick: () => void;
}) {
  const isSending = feedback?.status === "sending";
  const isOk = feedback?.status === "ok";
  const isErr = feedback?.status === "err";

  const bg = armed
    ? "var(--warn-soft)"
    : isErr
      ? "var(--danger-soft)"
      : isOk
        ? "var(--charge-soft)"
        : active
          ? toneSoft
          : "var(--surface-2)";

  const borderColor = armed
    ? "var(--warn)"
    : isErr
      ? "var(--danger)"
      : isOk
        ? "var(--charge)"
        : active
          ? tone
          : "var(--line)";

  const iconBg = armed
    ? "var(--warn)"
    : isErr
      ? "var(--danger)"
      : isOk
        ? "var(--charge)"
        : active
          ? tone
          : "var(--surface)";

  const iconColor = armed || isErr || isOk || active ? "#ffffff" : "var(--ink-muted)";

  const subText = isSending
    ? "Sender…"
    : isOk
      ? feedback?.text || "Udført"
      : isErr
        ? "Fejlede"
        : armed
          ? "Bekræft tryk"
          : subtitle;

  return (
    <button
      type="button"
      disabled={busy || isSending}
      onClick={onClick}
      className={`ev-press relative overflow-hidden rounded-2xl p-3 border text-left flex flex-col justify-between gap-2.5 min-h-[96px] select-none disabled:opacity-55 ${
        armed ? "ev-armed" : ""
      }`}
      style={{
        background: bg,
        borderColor,
        boxShadow: active && !armed && !isErr ? `0 0 0 1px color-mix(in srgb, ${tone} 28%, transparent)` : undefined,
      }}
    >
      <div className="flex items-center justify-between w-full">
        <div
          className="w-9 h-9 rounded-xl flex items-center justify-center transition-colors duration-200"
          style={{ background: iconBg, color: iconColor }}
        >
          {isSending ? (
            <Loader2 className="w-4 h-4 animate-spin" />
          ) : isOk ? (
            <Check className="w-4 h-4" />
          ) : isErr ? (
            <X className="w-4 h-4" />
          ) : (
            <Icon className="w-4 h-4" />
          )}
        </div>
        {armed && armedSeconds > 0 ? (
          <span className="px-2 py-0.5 rounded-full bg-[var(--warn)] text-[#090e16] text-[11px] font-extrabold tabular leading-tight shadow-sm">
            {armedSeconds}s
          </span>
        ) : (
          <span
            className={`w-2 h-2 rounded-full transition-opacity ${isSending ? "animate-ping" : ""}`}
            style={{
              background: isErr ? "var(--danger)" : isOk ? "var(--charge)" : active ? tone : "transparent",
              opacity: isSending || isOk || isErr || active ? 1 : 0,
            }}
          />
        )}
      </div>

      <div className="min-w-0">
        <div className="text-xs font-semibold truncate text-[var(--ink)]">{title}</div>
        <div
          className="text-[11px] font-semibold truncate mt-0.5 tabular"
          style={{
            color: isErr
              ? "var(--danger)"
              : isOk
                ? "var(--charge)"
                : armed
                  ? "var(--warn)"
                  : active
                    ? tone
                    : "var(--ink-muted)",
          }}
        >
          {subText}
        </div>
      </div>

      {/* Glidende 5-sekunders nedtællings-bar langs bunden af knappen */}
      {armed && (
        <span
          key={armedToken}
          className="ev-countdown-bar absolute left-0 right-0 bottom-0 h-[3px] bg-[var(--warn)] pointer-events-none"
        />
      )}
    </button>
  );
}
