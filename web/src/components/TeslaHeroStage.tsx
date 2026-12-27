import { useEffect, useMemo, useState } from "react";
import {
  AlertTriangle,
  Car,
  Dog,
  Eye,
  Fan,
  Flame,
  Lock,
  LockOpen,
  PlugZap,
  Snowflake,
  Sparkles,
  Tent,
  Thermometer,
  Zap,
} from "lucide-react";
import type { Vehicle, VehicleDetails, VehicleTelemetry } from "../api/client";

export type HeroStageMode = "studio" | "top";
export type HeroPreviewScene = "live" | "heating" | "doors" | "charging";

export interface HeroCommandAction {
  tileKey: string;
  cmd: string;
  okText: string;
  sensitive?: boolean;
  params?: Record<string, unknown>;
}

interface Props {
  vehicle: Vehicle;
  telemetry?: VehicleTelemetry | null;
  details: VehicleDetails;
  locked: boolean;
  climateOn: boolean;
  defrostOn: boolean;
  sentryOn: boolean;
  driverTemp: number;
  isPlugged: boolean;
  isCharging: boolean;
  liveKw: number;
  accentColor: string;
  flashPulse: number;
  hornPulse: number;
  armedKey: string | null;
  sendingKey: string | null;
  onAction: (action: HeroCommandAction) => void;
  onSeatClick?: (seat: "fl" | "fr" | "rl" | "rc" | "rr", nextLevel: number) => void;
  onSteeringClick?: (nextOn: boolean) => void;
}

function deriveChargingImage(url?: string): string | null {
  if (!url) return null;
  if (url.includes("_charging.")) return url;
  const idx = url.lastIndexOf(".");
  if (idx <= 0) return null;
  return `${url.slice(0, idx)}_charging${url.slice(idx)}`;
}

function heatFill(level: number): string {
  if (level >= 3) return "#ef4444";
  if (level === 2) return "#f97316";
  if (level === 1) return "#f59e0b";
  return "transparent";
}

function tpmsTone(val?: number | null, warn?: boolean): { fg: string; label: string } {
  if (val == null) return { fg: "var(--ink-faint)", label: "–" };
  if (warn || val < 2.45) return { fg: "var(--danger)", label: "Lavt" };
  if (val < 2.65) return { fg: "var(--warn)", label: "Under" };
  return { fg: "var(--charge)", label: "Normalt" };
}

export function TeslaHeroStage({
  vehicle,
  telemetry,
  details,
  locked,
  climateOn,
  defrostOn,
  sentryOn,
  driverTemp,
  isPlugged,
  isCharging,
  liveKw,
  accentColor,
  flashPulse,
  hornPulse,
  armedKey,
  sendingKey,
  onAction,
  onSeatClick,
  onSteeringClick,
}: Props) {
  const [viewMode, setViewMode] = useState<HeroStageMode>("studio");
  const [preview, setPreview] = useState<HeroPreviewScene>("live");
  const [chargingImgFailed, setChargingImgFailed] = useState(false);
  const [isFlashing, setIsFlashing] = useState(false);
  const [isHonking, setIsHonking] = useState(false);

  // Afspil forlygte-blink når brugeren trykker Blink lys
  useEffect(() => {
    if (flashPulse <= 0) return;
    setIsFlashing(true);
    const id = window.setTimeout(() => setIsFlashing(false), 1500);
    return () => window.clearTimeout(id);
  }, [flashPulse]);

  // Afspil lydbølge-animation når brugeren trykker Dyt
  useEffect(() => {
    if (hornPulse <= 0) return;
    setIsHonking(true);
    const id = window.setTimeout(() => setIsHonking(false), 1600);
    return () => window.clearTimeout(id);
  }, [hornPulse]);

  useEffect(() => {
    setChargingImgFailed(false);
  }, [vehicle.image_url]);

  // Kombinér live-tilstand med evt. valgt animations-forhåndsvisning
  const eff = useMemo(() => {
    const base = {
      locked,
      climateOn,
      defrostOn,
      sentryOn,
      isPlugged,
      isCharging,
      liveKw,
      insideTemp: telemetry?.inside_temp_c ?? 10.0,
      driverTemp,
      doorFL: !!details.door_fl,
      doorFR: !!details.door_fr,
      doorRL: !!details.door_rl,
      doorRR: !!details.door_rr,
      frunkOpen: !!details.frunk_open,
      trunkOpen: !!details.trunk_open,
      winFL: !!details.window_fl,
      winFR: !!details.window_fr,
      winRL: !!details.window_rl,
      winRR: !!details.window_rr,
      chargePortOpen: !!details.charge_port_open || isPlugged || isCharging,
      seatFL: details.seat_heater_fl ?? 0,
      seatFR: details.seat_heater_fr ?? 0,
      seatRL: details.seat_heater_rl ?? 0,
      seatRC: details.seat_heater_rc ?? 0,
      seatRR: details.seat_heater_rr ?? 0,
      steeringHeater: !!details.steering_wheel_heater,
      keeper: details.climate_keeper || "off",
      batteryHeater: !!details.battery_heater,
      bioweapon: !!details.bioweapon_mode,
      flashing: isFlashing,
      honking: isHonking,
    };

    if (preview === "heating") {
      return {
        ...base,
        climateOn: true,
        defrostOn: true,
        insideTemp: 6.5,
        driverTemp: 22.0,
        seatFL: 3,
        seatFR: 2,
        seatRL: 1,
        seatRR: 1,
        steeringHeater: true,
        batteryHeater: true,
      };
    }
    if (preview === "doors") {
      return {
        ...base,
        locked: false,
        doorFL: true,
        doorRR: true,
        frunkOpen: true,
        trunkOpen: true,
        winFR: true,
        chargePortOpen: true,
      };
    }
    if (preview === "charging") {
      return {
        ...base,
        isPlugged: true,
        isCharging: true,
        chargePortOpen: true,
        liveKw: Math.max(base.liveKw, 11.0),
        sentryOn: true,
      };
    }
    return base;
  }, [
    preview,
    locked,
    climateOn,
    defrostOn,
    sentryOn,
    isPlugged,
    isCharging,
    liveKw,
    telemetry?.inside_temp_c,
    driverTemp,
    details,
    isFlashing,
    isHonking,
  ]);

  const anyDoorOpen = eff.doorFL || eff.doorFR || eff.doorRL || eff.doorRR;
  const anyWindowOpen = eff.winFL || eff.winFR || eff.winRL || eff.winRR;
  const anyHatchOpen = eff.frunkOpen || eff.trunkOpen;
  const anyOpening = anyDoorOpen || anyHatchOpen || anyWindowOpen;
  const anySeatHeat = eff.seatFL + eff.seatFR + eff.seatRL + eff.seatRC + eff.seatRR > 0 || eff.steeringHeater;

  // Varm eller kold luftstrøm?
  const isHeating = eff.defrostOn || (eff.climateOn && eff.driverTemp >= eff.insideTemp - 0.5);
  const isCooling = eff.climateOn && !eff.defrostOn && eff.driverTemp < eff.insideTemp - 0.5;
  const climateColor = eff.defrostOn ? "#f97316" : isHeating ? "#fb923c" : "#38bdf8";

  // Aktive åbnings-mærkater
  const openBadges: string[] = [];
  if (eff.doorFL) openBadges.push("Førerdør");
  if (eff.doorFR) openBadges.push("Passagerdør");
  if (eff.doorRL) openBadges.push("Bagdør V");
  if (eff.doorRR) openBadges.push("Bagdør H");
  if (eff.frunkOpen) openBadges.push("Frunk");
  if (eff.trunkOpen) openBadges.push("Bagagerum");
  if (anyWindowOpen) openBadges.push("Vinduer åbne");

  // Skift automatisk til Top-visning hvis brugeren vælger "Døre & Bagagerum" forhåndsvisning
  const choosePreview = (next: HeroPreviewScene) => {
    setPreview(next);
    if (next === "doors") setViewMode("top");
    if (next === "charging") setViewMode("studio");
  };

  // Billedkilde til 3D Studie
  const chargingUrl = deriveChargingImage(vehicle.image_url);
  const useChargingPhoto = (eff.isPlugged || eff.isCharging) && !!chargingUrl && !chargingImgFailed;
  const studioImg = useChargingPhoto ? chargingUrl! : vehicle.image_url;

  const auraColor = eff.defrostOn
    ? "#f97316"
    : eff.climateOn
      ? climateColor
      : eff.isCharging
        ? "var(--charge)"
        : eff.sentryOn
          ? "var(--danger)"
          : anyOpening
            ? "var(--warn)"
            : accentColor;

  return (
    <div className="my-3.5 rounded-2xl border border-[var(--line)] bg-[var(--surface-2)]/55 overflow-hidden relative">
      {/* Topbjælke: Visningsskift + animations-forhåndsvisning */}
      <div className="flex flex-wrap items-center justify-between gap-2 px-3 py-2 border-b border-[var(--line)]/70 bg-[var(--surface)]/50">
        <div className="inline-flex items-center gap-1 p-0.5 rounded-xl bg-[var(--surface-2)] border border-[var(--line)]">
          <button
            type="button"
            onClick={() => setViewMode("studio")}
            className={`ev-press px-2.5 py-1 rounded-lg text-[11px] font-semibold transition-colors ${
              viewMode === "studio"
                ? "bg-[var(--surface)] text-[var(--ink)] shadow-sm"
                : "text-[var(--ink-muted)] hover:text-[var(--ink)]"
            }`}
          >
            3D Studie
          </button>
          <button
            type="button"
            onClick={() => setViewMode("top")}
            className={`ev-press px-2.5 py-1 rounded-lg text-[11px] font-semibold inline-flex items-center gap-1.5 transition-colors ${
              viewMode === "top"
                ? "bg-[var(--surface)] text-[var(--ink)] shadow-sm"
                : "text-[var(--ink-muted)] hover:text-[var(--ink)]"
            }`}
          >
            <span>Døre &amp; Kabine</span>
            {(anyOpening || eff.climateOn || anySeatHeat) && (
              <span
                className="w-1.5 h-1.5 rounded-full animate-pulse"
                style={{ background: anyOpening ? "var(--warn)" : climateColor }}
              />
            )}
          </button>
        </div>

        {/* Diskret animations-forhåndsvisning så alle tilstande kan afprøves på stedet */}
        <div className="flex items-center gap-1 overflow-x-auto">
          {(
            [
              { id: "live", label: "Live" },
              { id: "heating", label: "Varmer" },
              { id: "doors", label: "Døre/Bag." },
              { id: "charging", label: "Lader" },
            ] as { id: HeroPreviewScene; label: string }[]
          ).map((item) => {
            const active = preview === item.id;
            return (
              <button
                key={item.id}
                type="button"
                onClick={() => choosePreview(item.id)}
                className={`ev-press px-2 py-1 rounded-lg text-[10px] font-semibold whitespace-nowrap border transition-colors ${
                  active
                    ? item.id === "live"
                      ? "bg-[var(--charge-soft)] text-[var(--charge)] border-[var(--charge)]/40"
                      : "bg-[var(--warn-soft)] text-[var(--warn)] border-[var(--warn)]/40"
                    : "bg-transparent text-[var(--ink-faint)] border-transparent hover:text-[var(--ink-muted)]"
                }`}
              >
                {item.id !== "live" && active ? <Eye className="w-2.5 h-2.5 inline mr-1 -mt-0.5" /> : null}
                {item.label}
              </button>
            );
          })}
        </div>
      </div>

      {/* Preview-banner hvis brugeren tester animationer */}
      {preview !== "live" && (
        <div className="px-3 py-1 bg-[var(--warn-soft)]/80 border-b border-[var(--warn)]/25 flex items-center justify-between text-[11px]">
          <span className="font-semibold text-[var(--warn)] inline-flex items-center gap-1.5">
            <Sparkles className="w-3 h-3" /> Forhåndsvisning af animationer (ikke bilens rigtige tilstand)
          </span>
          <button
            type="button"
            onClick={() => setPreview("live")}
            className="underline font-semibold text-[var(--ink)] ml-2"
          >
            Tilbage til Live
          </button>
        </div>
      )}

      {/* === VISNING A: 3D STUDIE (Rigtigt Tesla-foto med levende klima-, lade-, dør- & lys-animationer) === */}
      {viewMode === "studio" ? (
        <div className="relative px-3 pt-4 pb-3 min-h-[215px] sm:min-h-[245px] flex flex-col items-center justify-center overflow-hidden">
          {/* Dynamisk ambient gulvglød */}
          <div
            className={`absolute bottom-4 w-4/5 max-w-[440px] h-14 rounded-full blur-3xl pointer-events-none transition-colors duration-700 ${
              eff.climateOn || eff.isCharging || eff.sentryOn ? "ev-anim-breathe" : ""
            }`}
            style={{ background: auraColor, opacity: eff.climateOn || eff.isCharging ? 0.32 : 0.18 }}
          />

          {/* Live status-chips i top-venstre & top-højre hjørne */}
          <div className="absolute top-2.5 left-3 right-3 z-20 flex flex-wrap items-center justify-between gap-1.5 pointer-events-none">
            <div className="flex flex-wrap items-center gap-1.5">
              {eff.climateOn && (
                <span
                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded-full text-[11px] font-semibold backdrop-blur-md border"
                  style={{
                    background: `color-mix(in srgb, ${climateColor} 18%, var(--surface))`,
                    borderColor: `color-mix(in srgb, ${climateColor} 45%, transparent)`,
                    color: climateColor,
                  }}
                >
                  {eff.defrostOn ? (
                    <Flame className="w-3 h-3 animate-pulse" />
                  ) : isCooling ? (
                    <Snowflake className="w-3 h-3 animate-spin" style={{ animationDuration: "5s" }} />
                  ) : (
                    <Fan className="w-3 h-3 animate-spin" style={{ animationDuration: "2.2s" }} />
                  )}
                  {eff.defrostOn ? "Max Afrimning" : isCooling ? "Køler kabine" : "Varmer kabine"} ·{" "}
                  {eff.insideTemp.toFixed(1).replace(".", ",")}° → {eff.driverTemp.toFixed(1).replace(".", ",")}°
                </span>
              )}
              {eff.keeper && eff.keeper !== "off" && (
                <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[11px] font-semibold bg-[var(--drive-soft)] text-[var(--drive)] border border-[var(--drive)]/35">
                  {eff.keeper === "dog" ? (
                    <Dog className="w-3 h-3" />
                  ) : eff.keeper === "camp" ? (
                    <Tent className="w-3 h-3" />
                  ) : (
                    <Thermometer className="w-3 h-3" />
                  )}
                  {eff.keeper === "dog" ? "Hundetilstand" : eff.keeper === "camp" ? "Camping" : "Hold klima"}
                </span>
              )}
              {eff.sentryOn && (
                <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[11px] font-semibold bg-[var(--danger-soft)] text-[var(--danger)] border border-[var(--danger)]/40">
                  <span className="w-2 h-2 rounded-full bg-[var(--danger)] animate-ping" />
                  Sentry aktiv
                </span>
              )}
              {eff.isCharging && (
                <span className="inline-flex items-center gap-1 px-2.5 py-0.5 rounded-full text-[11px] font-semibold bg-[var(--charge-soft)] text-[var(--charge)] border border-[var(--charge)]/40 tabular">
                  <Zap className="w-3 h-3 animate-pulse" />
                  Lader · {eff.liveKw.toFixed(1).replace(".", ",")} kW
                </span>
              )}
            </div>

            {anyOpening && (
              <button
                type="button"
                onClick={() => setViewMode("top")}
                className="pointer-events-auto ev-press inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full text-[11px] font-semibold bg-[var(--warn-soft)] text-[var(--warn)] border border-[var(--warn)]/45 shadow-sm"
              >
                <AlertTriangle className="w-3 h-3 animate-pulse" />
                <span>{openBadges.slice(0, 2).join(" · ")}{openBadges.length > 2 ? ` +${openBadges.length - 2}` : ""}</span>
                <span className="underline ml-0.5">Se åbne</span>
              </button>
            )}
          </div>

          {/* Bil-lærred med alle animerede SVG-overlays */}
          <div className="relative w-full max-w-[430px] aspect-[16/9] flex items-center justify-center mt-5 mb-2">
            {studioImg ? (
              <img
                src={studioImg}
                alt={vehicle.name}
                onError={() => {
                  if (useChargingPhoto) setChargingImgFailed(true);
                }}
                className="relative z-10 w-full h-full object-contain drop-shadow-[0_18px_24px_rgba(0,0,0,0.48)] transition-all duration-500 select-none"
                loading="eager"
              />
            ) : (
              <Car className="relative z-10 w-28 h-28 text-[var(--ink-muted)] opacity-60" strokeWidth={1.2} />
            )}

            {/* SVG-overlay nøjagtigt over 3D-bilen */}
            <svg
              viewBox="0 0 440 248"
              className="absolute inset-0 w-full h-full z-20 pointer-events-none"
              aria-hidden="true"
            >
              <defs>
                <radialGradient id="evHeatGlow3D" cx="50%" cy="46%" r="50%">
                  <stop offset="0%" stopColor={climateColor} stopOpacity="0.48" />
                  <stop offset="55%" stopColor={climateColor} stopOpacity="0.16" />
                  <stop offset="100%" stopColor={climateColor} stopOpacity="0" />
                </radialGradient>
                <linearGradient id="evHeatWaveStroke" x1="0%" y1="100%" x2="0%" y2="0%">
                  <stop offset="0%" stopColor={climateColor} stopOpacity="0" />
                  <stop offset="28%" stopColor={climateColor} stopOpacity="0.88" />
                  <stop offset="72%" stopColor={eff.defrostOn ? "#fef08a" : climateColor} stopOpacity="0.72" />
                  <stop offset="100%" stopColor={climateColor} stopOpacity="0" />
                </linearGradient>
                <radialGradient id="evBeam3D" cx="50%" cy="50%" r="50%">
                  <stop offset="0%" stopColor="#fef08a" stopOpacity="0.95" />
                  <stop offset="45%" stopColor="#fde047" stopOpacity="0.4" />
                  <stop offset="100%" stopColor="#fde047" stopOpacity="0" />
                </radialGradient>
                <radialGradient id="evPortGlow" cx="50%" cy="50%" r="50%">
                  <stop offset="0%" stopColor="#10b981" stopOpacity="0.95" />
                  <stop offset="50%" stopColor="#10b981" stopOpacity="0.35" />
                  <stop offset="100%" stopColor="#10b981" stopOpacity="0" />
                </radialGradient>
                <filter id="evSoftBlur" x="-30%" y="-30%" width="160%" height="160%">
                  <feGaussianBlur stdDeviation="4.5" />
                </filter>
              </defs>

              {/* 1. OPVARMNING / NEDKØLING / AFRIMNING — bløde, organiske varme- eller kuldebølger over kabinen */}
              {eff.climateOn && (
                <g>
                  <ellipse
                    cx={useChargingPhoto ? 225 : 215}
                    cy={useChargingPhoto ? 76 : 80}
                    rx="118"
                    ry="52"
                    fill="url(#evHeatGlow3D)"
                    className="ev-anim-breathe"
                  />
                  {[0, 1, 2, 3, 4].map((i) => {
                    const x = (useChargingPhoto ? 156 : 146) + i * 33;
                    return (
                      <g key={i} className="ev-anim-heat-rise" style={{ animationDelay: `${i * 0.42}s` }}>
                        <path
                          d={`M ${x} 118 Q ${x - 8} 94 ${x + 5} 70 T ${x - 2} 30`}
                          fill="none"
                          stroke={climateColor}
                          strokeWidth={eff.defrostOn ? 7 : 5}
                          strokeLinecap="round"
                          opacity="0.22"
                          filter="url(#evSoftBlur)"
                        />
                        <path
                          d={`M ${x} 118 Q ${x - 8} 94 ${x + 5} 70 T ${x - 2} 30`}
                          fill="none"
                          stroke="url(#evHeatWaveStroke)"
                          strokeWidth={eff.defrostOn ? 2.6 : 2.0}
                          strokeLinecap="round"
                        />
                      </g>
                    );
                  })}
                  {eff.defrostOn && (
                    <g opacity="0.72">
                      {[0, 1, 2].map((r) => (
                        <path
                          key={r}
                          d={`M ${useChargingPhoto ? 136 : 128} ${72 + r * 10} Q ${useChargingPhoto ? 186 : 178} ${61 + r * 10} ${useChargingPhoto ? 236 : 228} ${74 + r * 10}`}
                          fill="none"
                          stroke="#fdba74"
                          strokeWidth="1.4"
                          strokeDasharray="6 6"
                          className="ev-anim-airflow"
                        />
                      ))}
                    </g>
                  )}
                </g>
              )}

              {/* 2. ANIMERET LADEKABEL-STRØM på ladebilledet */}
              {eff.isCharging && useChargingPhoto && (
                <g>
                  {/* Energi-flow langs det grønne kabel fra lader til ladeport */}
                  <path
                    d="M 125 148 C 122 204, 148 238, 194 236 C 232 234, 240 165, 260 128"
                    fill="none"
                    stroke="#34d399"
                    strokeWidth="5"
                    strokeLinecap="round"
                    opacity="0.32"
                    filter="url(#evSoftBlur)"
                  />
                  <path
                    d="M 125 148 C 122 204, 148 238, 194 236 C 232 234, 240 165, 260 128"
                    fill="none"
                    stroke="#6ee7b7"
                    strokeWidth="3"
                    strokeLinecap="round"
                    className="ev-anim-cable"
                  />
                  {/* Pulserende ladeport-glød */}
                  <circle cx="268" cy="122" r="20" fill="url(#evPortGlow)" className="ev-anim-breathe" />
                  <circle cx="268" cy="122" r="4.5" fill="#34d399" />
                </g>
              )}

              {/* 3. ÅBNE DØRE / FRUNK / BAGAGERUM glød-indikatorer på 3D-foto */}
              {eff.frunkOpen && (
                <g>
                  <ellipse
                    cx={useChargingPhoto ? 72 : 112}
                    cy={useChargingPhoto ? 114 : 138}
                    rx="34"
                    ry="16"
                    fill="#f59e0b"
                    opacity="0.32"
                    filter="url(#evSoftBlur)"
                    className="ev-anim-breathe"
                  />
                  <circle cx={useChargingPhoto ? 72 : 112} cy={useChargingPhoto ? 114 : 138} r="5.5" fill="#fbbf24" />
                </g>
              )}
              {eff.trunkOpen && (
                <g>
                  <ellipse
                    cx={useChargingPhoto ? 364 : 368}
                    cy={useChargingPhoto ? 102 : 76}
                    rx="36"
                    ry="18"
                    fill="#f59e0b"
                    opacity="0.35"
                    filter="url(#evSoftBlur)"
                    className="ev-anim-breathe"
                  />
                  <circle cx={useChargingPhoto ? 364 : 368} cy={useChargingPhoto ? 102 : 76} r="5.5" fill="#fbbf24" />
                </g>
              )}
              {anyDoorOpen && (
                <g>
                  <ellipse
                    cx={useChargingPhoto ? 202 : 254}
                    cy={useChargingPhoto ? 124 : 138}
                    rx="44"
                    ry="20"
                    fill="#f59e0b"
                    opacity="0.28"
                    filter="url(#evSoftBlur)"
                    className="ev-anim-breathe"
                  />
                  <circle cx={useChargingPhoto ? 202 : 254} cy={useChargingPhoto ? 124 : 138} r="5.5" fill="#fbbf24" />
                </g>
              )}

              {/* 4. SENTRY MODE — rødt kamera-øje ved forruden */}
              {eff.sentryOn && (
                <g>
                  <circle
                    cx={useChargingPhoto ? 168 : 178}
                    cy={useChargingPhoto ? 82 : 96}
                    r="15"
                    fill="#ef4444"
                    opacity="0.28"
                    filter="url(#evSoftBlur)"
                    className="ev-anim-breathe"
                  />
                  <circle
                    cx={useChargingPhoto ? 168 : 178}
                    cy={useChargingPhoto ? 82 : 96}
                    r="4.2"
                    fill="#ef4444"
                    stroke="#fecaca"
                    strokeWidth="1.2"
                  />
                </g>
              )}

              {/* 5. FORLYGTE-BLINK (ved Blink lys-kommando) */}
              {eff.flashing && (
                <g className="ev-anim-beam">
                  <polygon
                    points={useChargingPhoto ? "38,118 0,92 0,165" : "148,170 22,195 45,246"}
                    fill="url(#evBeam3D)"
                  />
                  <polygon
                    points={useChargingPhoto ? "72,102 6,70 18,125" : "44,126 0,136 0,185"}
                    fill="url(#evBeam3D)"
                  />
                  <circle cx={useChargingPhoto ? 42 : 148} cy={useChargingPhoto ? 118 : 168} r="16" fill="url(#evBeam3D)" />
                </g>
              )}

              {/* 6. HORN-LYDBØLGER (ved Dyt-kommando) */}
              {eff.honking && (
                <g>
                  {[0, 1, 2].map((w) => (
                    <circle
                      key={w}
                      cx={useChargingPhoto ? 52 : 95}
                      cy={useChargingPhoto ? 132 : 158}
                      r={24 + w * 14}
                      fill="none"
                      stroke="#fbbf24"
                      strokeWidth="2.2"
                      className="ev-anim-horn"
                      style={{ animationDelay: `${w * 0.22}s` }}
                    />
                  ))}
                </g>
              )}
            </svg>
          </div>

          {/* Direkte interaktive trykpunkter under 3D-bilen (som i Tesla-appen) */}
          {vehicle.supports_commands && (
            <div className="relative z-20 flex flex-wrap items-center justify-center gap-1.5 mt-1">
              <StageQuickPill
                icon={eff.locked ? Lock : LockOpen}
                label={armedKey === "stage_lock" ? "Tryk igen!" : eff.locked ? "Låst" : "Ulåst"}
                active={!eff.locked}
                armed={armedKey === "stage_lock"}
                busy={sendingKey === "stage_lock"}
                tone={!eff.locked ? "var(--warn)" : "var(--charge)"}
                onClick={() =>
                  onAction({
                    tileKey: "stage_lock",
                    cmd: eff.locked ? "unlock" : "lock",
                    okText: eff.locked ? "Låst op" : "Låst",
                    sensitive: eff.locked,
                  })
                }
              />
              <StageQuickPill
                icon={Car}
                label={armedKey === "stage_frunk" ? "Bekræft frunk!" : eff.frunkOpen ? "Frunk åben" : "Frunk"}
                active={eff.frunkOpen}
                armed={armedKey === "stage_frunk"}
                busy={sendingKey === "stage_frunk"}
                tone="var(--warn)"
                onClick={() =>
                  onAction({
                    tileKey: "stage_frunk",
                    cmd: "open_frunk",
                    okText: "Frunk åbnet",
                    sensitive: true,
                  })
                }
              />
              <StageQuickPill
                icon={Car}
                label={eff.trunkOpen ? "Luk bagagerum" : "Bagagerum"}
                active={eff.trunkOpen}
                busy={sendingKey === "stage_trunk"}
                tone="var(--warn)"
                onClick={() =>
                  onAction({
                    tileKey: "stage_trunk",
                    cmd: "open_trunk",
                    okText: eff.trunkOpen ? "Bagagerum lukkes" : "Bagagerum åbnet",
                  })
                }
              />
              <StageQuickPill
                icon={PlugZap}
                label={eff.chargePortOpen ? "Luk ladeport" : "Ladeport"}
                active={eff.chargePortOpen}
                busy={sendingKey === "stage_port"}
                tone="var(--charge)"
                onClick={() =>
                  onAction({
                    tileKey: "stage_port",
                    cmd: eff.chargePortOpen ? "close_charge_port" : "open_charge_port",
                    okText: eff.chargePortOpen ? "Ladeport lukket" : "Ladeport åbnet",
                  })
                }
              />
            </div>
          )}
        </div>
      ) : (
        /* === VISNING B: INTERAKTIV TOP-DOWN X-RAY TESLA MODEL 3 (Fuld animation af alle døre, frunk, bagagerum, klima, sæder, TPMS) === */
        <div className="relative px-2 sm:px-3 py-4 flex flex-col items-center justify-center overflow-hidden">
          <div
            className="absolute inset-x-10 top-10 bottom-10 rounded-full blur-3xl pointer-events-none transition-colors duration-700"
            style={{ background: auraColor, opacity: eff.climateOn || eff.isCharging || anyOpening ? 0.2 : 0.1 }}
          />

          {/* Top-visning grid: Responsiv på både iPhone 390px og bred desktop uden afklipning */}
          <div className="relative z-10 w-full max-w-[560px] grid grid-cols-[minmax(0,1fr)_minmax(146px,205px)_minmax(0,1fr)] sm:grid-cols-[minmax(96px,1fr)_minmax(210px,240px)_minmax(96px,1fr)] items-center gap-1 sm:gap-3">
            {/* Venstre kolonne: TPMS Venstre For + Venstre Bag */}
            <div className="flex flex-col justify-between h-full py-5 sm:py-6 gap-4 sm:gap-6 items-end text-right min-w-0">
              <TpmsTag
                pos="V. for"
                fullPos="Venstre for"
                val={details.tpms_fl}
                warn={details.tpms_warn_fl}
                align="right"
              />
              {eff.doorFL || eff.doorRL ? (
                <div className="px-1.5 sm:px-2 py-1 rounded-lg bg-[var(--warn-soft)] border border-[var(--warn)]/40 text-[9px] sm:text-[10px] font-semibold text-[var(--warn)] leading-tight max-w-full">
                  {[eff.doorFL && "Førerdør åben", eff.doorRL && "Bagdør V åben"].filter(Boolean).join(" · ")}
                </div>
              ) : (
                <div className="text-[9px] sm:text-[10px] text-[var(--ink-faint)] leading-tight">
                  {eff.winFL || eff.winRL ? "Vindue V åbent" : "Venstre lukket"}
                </div>
              )}
              <TpmsTag
                pos="V. bag"
                fullPos="Venstre bag"
                val={details.tpms_rl}
                warn={details.tpms_warn_rl}
                align="right"
              />
            </div>

            {/* Midterkolonne: Ultra-detaljeret, fuldt animeret SVG Tesla Model 3 ovenfra */}
            <div className="relative flex flex-col items-center min-w-0">
              {/* Klikbar Frunk-chip øverst */}
              <button
                type="button"
                disabled={!vehicle.supports_commands}
                onClick={() =>
                  onAction({
                    tileKey: "stage_frunk",
                    cmd: "open_frunk",
                    okText: "Frunk åbnet",
                    sensitive: true,
                  })
                }
                className={`ev-press mb-1 px-2.5 py-0.5 rounded-full text-[10px] font-semibold border transition-colors ${
                  armedKey === "stage_frunk"
                    ? "ev-armed bg-[var(--warn-soft)] text-[var(--warn)] border-[var(--warn)]"
                    : eff.frunkOpen
                      ? "bg-[var(--warn-soft)] text-[var(--warn)] border-[var(--warn)]/50"
                      : "bg-[var(--surface)]/80 text-[var(--ink-muted)] border-[var(--line)] hover:text-[var(--ink)]"
                }`}
              >
                {armedKey === "stage_frunk" ? "Tryk igen: Frunk" : eff.frunkOpen ? "Frunk åben" : "Frunk"}
              </button>

              <svg
                viewBox="0 0 280 390"
                className="w-full max-w-[195px] sm:max-w-[240px] h-auto select-none overflow-visible"
                role="img"
                aria-label={`${vehicle.name} interaktiv biloversigt`}
              >
                <defs>
                  {/* Stealth Grey metallic karosseri */}
                  <linearGradient id="evBodyMetal" x1="0%" y1="0%" x2="100%" y2="0%">
                    <stop offset="0%" stopColor="#1e293b" />
                    <stop offset="20%" stopColor="#475569" />
                    <stop offset="50%" stopColor="#64748b" />
                    <stop offset="80%" stopColor="#334155" />
                    <stop offset="100%" stopColor="#1e293b" />
                  </linearGradient>
                  <linearGradient id="evRoofGlass" x1="0%" y1="0%" x2="0%" y2="100%">
                    <stop offset="0%" stopColor="#0f172a" stopOpacity="0.88" />
                    <stop offset="45%" stopColor="#1e293b" stopOpacity="0.62" />
                    <stop offset="100%" stopColor="#090e16" stopOpacity="0.9" />
                  </linearGradient>
                  <linearGradient id="evOpenGlow" x1="0%" y1="0%" x2="0%" y2="100%">
                    <stop offset="0%" stopColor="#fbbf24" stopOpacity="0.58" />
                    <stop offset="100%" stopColor="#f59e0b" stopOpacity="0.16" />
                  </linearGradient>
                  <linearGradient id="evHeadlightBeam" x1="0%" y1="100%" x2="0%" y2="0%">
                    <stop offset="0%" stopColor="#fef08a" stopOpacity="0.95" />
                    <stop offset="55%" stopColor="#fde047" stopOpacity="0.3" />
                    <stop offset="100%" stopColor="#fde047" stopOpacity="0" />
                  </linearGradient>
                  <radialGradient id="evCabinClimate" cx="50%" cy="48%" r="52%">
                    <stop offset="0%" stopColor={climateColor} stopOpacity="0.45" />
                    <stop offset="70%" stopColor={climateColor} stopOpacity="0.15" />
                    <stop offset="100%" stopColor={climateColor} stopOpacity="0" />
                  </radialGradient>
                  <filter id="evCarShadow" x="-25%" y="-15%" width="150%" height="130%">
                    <feDropShadow dx="0" dy="8" stdDeviation="10" floodColor="#000000" floodOpacity="0.55" />
                  </filter>
                </defs>

                {/* SENTRY 360° RADAR-RING omkring bilen */}
                {eff.sentryOn && (
                  <g>
                    <ellipse
                      cx="140"
                      cy="195"
                      rx="108"
                      ry="178"
                      fill="none"
                      stroke="#ef4444"
                      strokeWidth="1.5"
                      strokeDasharray="6 6"
                      opacity="0.55"
                      className="ev-anim-breathe"
                    />
                    <g className="ev-anim-sentry-radar" style={{ transformOrigin: "140px 195px" }}>
                      <path
                        d="M 140 195 L 140 18 A 108 178 0 0 1 206 58 Z"
                        fill="#ef4444"
                        opacity="0.12"
                      />
                    </g>
                  </g>
                )}

                {/* FORLYGTE-LYSKEGLER (når Blink lys aktiveres) */}
                {eff.flashing && (
                  <g className="ev-anim-beam">
                    <polygon points="94,40 52,-32 122,-32" fill="url(#evHeadlightBeam)" />
                    <polygon points="186,40 158,-32 228,-32" fill="url(#evHeadlightBeam)" />
                  </g>
                )}

                {/* HORN-LYDBØLGER */}
                {eff.honking && (
                  <g>
                    {[0, 1, 2].map((i) => (
                      <circle
                        key={i}
                        cx="140"
                        cy="36"
                        r={24 + i * 16}
                        fill="none"
                        stroke="#fbbf24"
                        strokeWidth="2.2"
                        className="ev-anim-horn"
                        style={{ animationDelay: `${i * 0.22}s` }}
                      />
                    ))}
                  </g>
                )}

                {/* LADEKABEL + ANIMERET STRØM (Venstre bagskærm) */}
                {(eff.isPlugged || eff.isCharging || eff.chargePortOpen) && (
                  <g>
                    {(eff.isPlugged || eff.isCharging) && (
                      <>
                        <path
                          d="M 16 322 C 36 322, 48 310, 74 306"
                          fill="none"
                          stroke={eff.isCharging ? "#10b981" : "#38bdf8"}
                          strokeWidth="6"
                          strokeLinecap="round"
                          opacity="0.28"
                        />
                        <path
                          d="M 16 322 C 36 322, 48 310, 74 306"
                          fill="none"
                          stroke={eff.isCharging ? "#34d399" : "#38bdf8"}
                          strokeWidth="3"
                          strokeLinecap="round"
                          className={eff.isCharging ? "ev-anim-cable" : ""}
                        />
                      </>
                    )}
                    {/* Åben ladeport-klap */}
                    <rect
                      x="67"
                      y="296"
                      width="11"
                      height="20"
                      rx="3"
                      fill="#1e293b"
                      stroke={eff.isCharging ? "#34d399" : "#38bdf8"}
                      strokeWidth="1.8"
                      transform="rotate(-24 76 306)"
                    />
                    <circle
                      cx="76"
                      cy="306"
                      r="4"
                      fill={eff.isCharging ? "#34d399" : eff.isPlugged ? "#38bdf8" : "#f8fafc"}
                      className={eff.isCharging ? "ev-anim-breathe" : ""}
                    />
                  </g>
                )}

                {/* 4 HJUL */}
                <g fill="#0b111b" stroke="#334155" strokeWidth="1.2">
                  <rect x="66" y="76" width="14" height="44" rx="5" />
                  <rect x="200" y="76" width="14" height="44" rx="5" />
                  <rect x="66" y="268" width="14" height="44" rx="5" />
                  <rect x="200" y="268" width="14" height="44" rx="5" />
                </g>

                {/* SIDESPEJLE (klapper lidt ind når låst!) */}
                <g
                  className="ev-door-hinge"
                  style={{
                    transformOrigin: "78px 134px",
                    transform: eff.locked ? "rotate(22deg)" : "rotate(0deg)",
                  }}
                >
                  <path d="M 78 134 L 58 130 Q 54 134 59 140 L 78 142 Z" fill="#475569" stroke="#1e293b" strokeWidth="1" />
                </g>
                <g
                  className="ev-door-hinge"
                  style={{
                    transformOrigin: "202px 134px",
                    transform: eff.locked ? "rotate(-22deg)" : "rotate(0deg)",
                  }}
                >
                  <path d="M 202 134 L 222 130 Q 226 134 221 140 L 202 142 Z" fill="#475569" stroke="#1e293b" strokeWidth="1" />
                </g>

                {/* HOVEDKAROSSERI (Tesla Model 3 kontur) */}
                <path
                  d="M 140 24 C 176 24, 198 40, 204 72 L 206 142 L 206 254 L 204 322 C 199 352, 178 366, 140 366 C 102 366, 81 352, 76 322 L 74 254 L 74 142 L 76 72 C 82 40, 104 24, 140 24 Z"
                  fill="url(#evBodyMetal)"
                  stroke="#94a3b8"
                  strokeOpacity="0.35"
                  strokeWidth="1.5"
                  filter="url(#evCarShadow)"
                />

                {/* KAROSSERI-HØJLYS / SKULDERLINJER */}
                <path
                  d="M 90 66 Q 84 195 90 326"
                  fill="none"
                  stroke="#cbd5e1"
                  strokeOpacity="0.16"
                  strokeWidth="2"
                />
                <path
                  d="M 190 66 Q 196 195 190 326"
                  fill="none"
                  stroke="#cbd5e1"
                  strokeOpacity="0.16"
                  strokeWidth="2"
                />

                {/* LED-FORLYGTER & BAGLYGTER */}
                <path
                  d="M 86 52 Q 96 36 112 34"
                  fill="none"
                  stroke={eff.flashing ? "#fef08a" : "#e2e8f0"}
                  strokeWidth={eff.flashing ? 4 : 2.5}
                  strokeLinecap="round"
                />
                <path
                  d="M 194 52 Q 184 36 168 34"
                  fill="none"
                  stroke={eff.flashing ? "#fef08a" : "#e2e8f0"}
                  strokeWidth={eff.flashing ? 4 : 2.5}
                  strokeLinecap="round"
                />
                <path d="M 88 344 Q 98 356 116 358" fill="none" stroke="#ef4444" strokeWidth="2.6" strokeLinecap="round" opacity="0.85" />
                <path d="M 192 344 Q 182 356 164 358" fill="none" stroke="#ef4444" strokeWidth="2.6" strokeLinecap="round" opacity="0.85" />

                {/* FRUNK (forreste bagagerum) — løfter/åbner sig fysisk med oplyst indre! */}
                {eff.frunkOpen && (
                  <path
                    d="M 104 42 Q 140 34 176 42 L 172 94 Q 140 99 108 94 Z"
                    fill="url(#evOpenGlow)"
                    stroke="#fbbf24"
                    strokeWidth="1.5"
                  />
                )}
                <g
                  className="ev-hatch-slide"
                  style={{
                    transformOrigin: "140px 104px",
                    transform: eff.frunkOpen ? "translateY(-14px) scaleY(0.72)" : "translateY(0) scaleY(1)",
                  }}
                >
                  <path
                    d="M 98 44 Q 140 32 182 44 L 176 104 Q 140 109 104 104 Z"
                    fill="url(#evBodyMetal)"
                    stroke={eff.frunkOpen ? "#fbbf24" : "#94a3b8"}
                    strokeOpacity={eff.frunkOpen ? 0.9 : 0.25}
                    strokeWidth={eff.frunkOpen ? 1.8 : 1.1}
                  />
                  {/* Tesla-T emblem på fronten */}
                  <path d="M 134 45 Q 140 43 146 45 M 140 44 L 140 52" stroke="#cbd5e1" strokeWidth="1.2" strokeLinecap="round" opacity="0.7" />
                </g>

                {/* BAGAGERUM / TRUNK — åbner sig fysisk bagud med bagagerumslys! */}
                {eff.trunkOpen && (
                  <path
                    d="M 100 306 Q 140 312 180 306 L 176 352 Q 140 360 104 352 Z"
                    fill="url(#evOpenGlow)"
                    stroke="#fbbf24"
                    strokeWidth="1.5"
                  />
                )}
                <g
                  className="ev-hatch-slide"
                  style={{
                    transformOrigin: "140px 302px",
                    transform: eff.trunkOpen ? "translateY(16px) scaleY(0.7)" : "translateY(0) scaleY(1)",
                  }}
                >
                  <path
                    d="M 96 306 Q 140 313 184 306 L 179 354 Q 140 363 101 354 Z"
                    fill="url(#evBodyMetal)"
                    stroke={eff.trunkOpen ? "#fbbf24" : "#94a3b8"}
                    strokeOpacity={eff.trunkOpen ? 0.9 : 0.25}
                    strokeWidth={eff.trunkOpen ? 1.8 : 1.1}
                  />
                </g>

                {/* PANORAMA-KABINE & FOR-/BAGRUDE */}
                <path
                  d="M 94 110 Q 140 99 186 110 L 190 156 L 190 250 L 182 302 Q 140 311 98 302 L 90 250 L 90 156 Z"
                  fill="url(#evRoofGlass)"
                  stroke="#94a3b8"
                  strokeOpacity="0.28"
                  strokeWidth="1.2"
                />

                {/* KABINE-KLIMA GLØD (varm orange eller kølig cyan) */}
                {eff.climateOn && (
                  <ellipse
                    cx="140"
                    cy="205"
                    rx="50"
                    ry="88"
                    fill="url(#evCabinClimate)"
                    className="ev-anim-breathe"
                  />
                )}

                {/* INSTRUMENTBRÆT + RAT (klikbart til ratvarme!) */}
                <rect x="97" y="138" width="86" height="9" rx="3" fill="#1e293b" stroke="#475569" strokeWidth="0.9" />
                {/* Midterskærm */}
                <rect x="131" y="140" width="18" height="10" rx="2" fill={eff.sentryOn ? "#ef4444" : "#38bdf8"} opacity="0.85" />
                {/* Rat med ratvarme-glød */}
                <g
                  className={vehicle.supports_commands && onSteeringClick ? "cursor-pointer" : ""}
                  onClick={() => onSteeringClick?.(!eff.steeringHeater)}
                >
                  {eff.steeringHeater && (
                    <circle cx="114" cy="158" r="13" fill="#f97316" opacity="0.34" className="ev-anim-breathe" />
                  )}
                  <circle
                    cx="114"
                    cy="158"
                    r="9"
                    fill="none"
                    stroke={eff.steeringHeater ? "#fb923c" : "#64748b"}
                    strokeWidth={eff.steeringHeater ? 2.6 : 1.8}
                  />
                  <line x1="106" y1="158" x2="122" y2="158" stroke={eff.steeringHeater ? "#fb923c" : "#64748b"} strokeWidth="1.4" />
                </g>

                {/* 5 SÆDER I KABINEN — gløder i 3 niveauer & kan klikkes direkte for at styre sædevarme! */}
                {/* Forsæde Venstre (Fører) */}
                <g
                  className={vehicle.supports_commands && onSeatClick ? "cursor-pointer" : ""}
                  onClick={() => onSeatClick?.("fl", (eff.seatFL + 1) % 4)}
                >
                  <rect
                    x="100"
                    y="170"
                    width="30"
                    height="36"
                    rx="8"
                    fill={eff.seatFL > 0 ? heatFill(eff.seatFL) : "#1e293b"}
                    fillOpacity={eff.seatFL > 0 ? 0.3 + eff.seatFL * 0.18 : 0.85}
                    stroke={eff.seatFL > 0 ? heatFill(eff.seatFL) : "#475569"}
                    strokeWidth={eff.seatFL > 0 ? 1.8 : 1.1}
                  />
                  {eff.seatFL > 0 && (
                    <text x="115" y="192" textAnchor="middle" fontSize="10" fontWeight="700" fill="#fff">
                      {eff.seatFL}
                    </text>
                  )}
                </g>

                {/* Forsæde Højre (Passager) */}
                <g
                  className={vehicle.supports_commands && onSeatClick ? "cursor-pointer" : ""}
                  onClick={() => onSeatClick?.("fr", (eff.seatFR + 1) % 4)}
                >
                  <rect
                    x="150"
                    y="170"
                    width="30"
                    height="36"
                    rx="8"
                    fill={eff.seatFR > 0 ? heatFill(eff.seatFR) : "#1e293b"}
                    fillOpacity={eff.seatFR > 0 ? 0.3 + eff.seatFR * 0.18 : 0.85}
                    stroke={eff.seatFR > 0 ? heatFill(eff.seatFR) : "#475569"}
                    strokeWidth={eff.seatFR > 0 ? 1.8 : 1.1}
                  />
                  {eff.seatFR > 0 && (
                    <text x="165" y="192" textAnchor="middle" fontSize="10" fontWeight="700" fill="#fff">
                      {eff.seatFR}
                    </text>
                  )}
                </g>

                {/* Bagsæde Venstre / Midt / Højre */}
                {(
                  [
                    { key: "rl", x: 100, w: 25, lvl: eff.seatRL },
                    { key: "rc", x: 128, w: 24, lvl: eff.seatRC },
                    { key: "rr", x: 155, w: 25, lvl: eff.seatRR },
                  ] as const
                ).map((s) => (
                  <g
                    key={s.key}
                    className={vehicle.supports_commands && onSeatClick ? "cursor-pointer" : ""}
                    onClick={() => onSeatClick?.(s.key, (s.lvl + 1) % 4)}
                  >
                    <rect
                      x={s.x}
                      y="224"
                      width={s.w}
                      height="34"
                      rx="7"
                      fill={s.lvl > 0 ? heatFill(s.lvl) : "#1e293b"}
                      fillOpacity={s.lvl > 0 ? 0.3 + s.lvl * 0.18 : 0.85}
                      stroke={s.lvl > 0 ? heatFill(s.lvl) : "#475569"}
                      strokeWidth={s.lvl > 0 ? 1.8 : 1.1}
                    />
                    {s.lvl > 0 && (
                      <text x={s.x + s.w / 2} y="245" textAnchor="middle" fontSize="10" fontWeight="700" fill="#fff">
                        {s.lvl}
                      </text>
                    )}
                  </g>
                ))}

                {/* ANIMEREDE KLIMA-LUFTSTRØMME GENNEM KABINEN */}
                {eff.climateOn && (
                  <g pointerEvents="none">
                    {[108, 128, 152, 172].map((x, idx) => (
                      <path
                        key={x}
                        d={`M ${x} 148 Q ${x + (idx % 2 === 0 ? -7 : 7)} 195 ${x} 252`}
                        fill="none"
                        stroke={climateColor}
                        strokeWidth={eff.defrostOn ? 2.8 : 2.1}
                        strokeLinecap="round"
                        className="ev-anim-airflow"
                        style={{ animationDelay: `${idx * 0.25}s` }}
                      />
                    ))}
                  </g>
                )}

                {/* MAX AFRIMNING — glødende varmetråde på forrude & bagrude */}
                {eff.defrostOn && (
                  <g pointerEvents="none">
                    {[116, 124, 132].map((y) => (
                      <path
                        key={`f-${y}`}
                        d={`M 102 ${y} Q 140 ${y - 6} 178 ${y}`}
                        fill="none"
                        stroke="#fb923c"
                        strokeWidth="2"
                        strokeLinecap="round"
                        className="ev-anim-breathe"
                      />
                    ))}
                    {[274, 283, 292].map((y) => (
                      <path
                        key={`r-${y}`}
                        d={`M 104 ${y} Q 140 ${y + 5} 176 ${y}`}
                        fill="none"
                        stroke="#fb923c"
                        strokeWidth="1.8"
                        strokeLinecap="round"
                        className="ev-anim-breathe"
                      />
                    ))}
                  </g>
                )}

                {/* === ALLE 4 FYSISK ANIMEREDE DØRE + VINDUE-VENTILATION === */}
                {/* Venstre Fordør (Førerdør) — hængsel (74, 134) */}
                {eff.doorFL && (
                  <polygon points="74,134 26,188 74,200" fill="url(#evOpenGlow)" opacity="0.65" />
                )}
                <g
                  className="ev-door-hinge"
                  style={{
                    transformOrigin: "74px 134px",
                    transform: eff.doorFL ? "rotate(44deg)" : "rotate(0deg)",
                  }}
                >
                  <path
                    d="M 74 134 L 74 202"
                    stroke={eff.doorFL ? "#fbbf24" : "#94a3b8"}
                    strokeWidth={eff.doorFL ? 6.5 : 3.5}
                    strokeLinecap="round"
                  />
                  {eff.winFL && (
                    <path d="M 67 148 L 56 148 M 67 166 L 54 166 M 67 184 L 56 184" stroke="#38bdf8" strokeWidth="1.8" className="ev-anim-vent" />
                  )}
                </g>

                {/* Højre Fordør (Passagerdør) — hængsel (206, 134) */}
                {eff.doorFR && (
                  <polygon points="206,134 254,188 206,200" fill="url(#evOpenGlow)" opacity="0.65" />
                )}
                <g
                  className="ev-door-hinge"
                  style={{
                    transformOrigin: "206px 134px",
                    transform: eff.doorFR ? "rotate(-44deg)" : "rotate(0deg)",
                  }}
                >
                  <path
                    d="M 206 134 L 206 202"
                    stroke={eff.doorFR ? "#fbbf24" : "#94a3b8"}
                    strokeWidth={eff.doorFR ? 6.5 : 3.5}
                    strokeLinecap="round"
                  />
                  {eff.winFR && (
                    <path d="M 213 148 L 224 148 M 213 166 L 226 166 M 213 184 L 224 184" stroke="#38bdf8" strokeWidth="1.8" className="ev-anim-vent" />
                  )}
                </g>

                {/* Venstre Bagdør — hængsel (74, 206) */}
                {eff.doorRL && (
                  <polygon points="74,206 32,256 74,268" fill="url(#evOpenGlow)" opacity="0.65" />
                )}
                <g
                  className="ev-door-hinge"
                  style={{
                    transformOrigin: "74px 206px",
                    transform: eff.doorRL ? "rotate(38deg)" : "rotate(0deg)",
                  }}
                >
                  <path
                    d="M 74 206 L 74 268"
                    stroke={eff.doorRL ? "#fbbf24" : "#94a3b8"}
                    strokeWidth={eff.doorRL ? 6.5 : 3.5}
                    strokeLinecap="round"
                  />
                  {eff.winRL && (
                    <path d="M 67 220 L 56 220 M 67 238 L 54 238 M 67 254 L 56 254" stroke="#38bdf8" strokeWidth="1.8" className="ev-anim-vent" />
                  )}
                </g>

                {/* Højre Bagdør — hængsel (206, 206) */}
                {eff.doorRR && (
                  <polygon points="206,206 248,256 206,268" fill="url(#evOpenGlow)" opacity="0.65" />
                )}
                <g
                  className="ev-door-hinge"
                  style={{
                    transformOrigin: "206px 206px",
                    transform: eff.doorRR ? "rotate(-38deg)" : "rotate(0deg)",
                  }}
                >
                  <path
                    d="M 206 206 L 206 268"
                    stroke={eff.doorRR ? "#fbbf24" : "#94a3b8"}
                    strokeWidth={eff.doorRR ? 6.5 : 3.5}
                    strokeLinecap="round"
                  />
                  {eff.winRR && (
                    <path d="M 213 220 L 224 220 M 213 238 L 226 238 M 213 254 L 224 254" stroke="#38bdf8" strokeWidth="1.8" className="ev-anim-vent" />
                  )}
                </g>

                {/* LÅS-KNAP I MIDTEN AF TAGET (rent vektor-ikon, ens på iOS/Android/Desktop) */}
                <g
                  className={vehicle.supports_commands ? "cursor-pointer" : ""}
                  onClick={() =>
                    onAction({
                      tileKey: "stage_lock",
                      cmd: eff.locked ? "unlock" : "lock",
                      okText: eff.locked ? "Låst op" : "Låst",
                      sensitive: eff.locked,
                    })
                  }
                >
                  <circle
                    cx="140"
                    cy="214"
                    r="13"
                    fill="#0f172a"
                    fillOpacity="0.92"
                    stroke={armedKey === "stage_lock" ? "#f59e0b" : eff.locked ? "#10b981" : "#f59e0b"}
                    strokeWidth="1.8"
                  />
                  {eff.locked ? (
                    <g stroke="#34d399" strokeWidth="1.7" fill="none" strokeLinecap="round" strokeLinejoin="round">
                      <rect x="135" y="213" width="10" height="7.5" rx="1.8" />
                      <path d="M 137 213 V 210 A 3 3 0 0 1 143 210 V 213" />
                    </g>
                  ) : (
                    <g stroke="#fbbf24" strokeWidth="1.7" fill="none" strokeLinecap="round" strokeLinejoin="round">
                      <rect x="135" y="213" width="10" height="7.5" rx="1.8" />
                      <path d="M 137 213 V 210 A 3 3 0 0 1 143 208.5" />
                    </g>
                  )}
                </g>
              </svg>

              {/* Klikbar Bagagerum-chip nederst */}
              <button
                type="button"
                disabled={!vehicle.supports_commands}
                onClick={() =>
                  onAction({
                    tileKey: "stage_trunk",
                    cmd: "open_trunk",
                    okText: eff.trunkOpen ? "Bagagerum lukkes" : "Bagagerum åbnet",
                  })
                }
                className={`ev-press mt-1 px-2.5 py-0.5 rounded-full text-[10px] font-semibold border transition-colors text-center ${
                  eff.trunkOpen
                    ? "bg-[var(--warn-soft)] text-[var(--warn)] border-[var(--warn)]/50"
                    : "bg-[var(--surface)]/80 text-[var(--ink-muted)] border-[var(--line)] hover:text-[var(--ink)]"
                }`}
              >
                {eff.trunkOpen ? "Bagagerum åbent · Luk" : "Bagagerum"}
              </button>
            </div>

            {/* Højre kolonne: TPMS Højre For + Højre Bag */}
            <div className="flex flex-col justify-between h-full py-5 sm:py-6 gap-4 sm:gap-6 items-start text-left min-w-0">
              <TpmsTag
                pos="H. for"
                fullPos="Højre for"
                val={details.tpms_fr}
                warn={details.tpms_warn_fr}
                align="left"
              />
              {eff.doorFR || eff.doorRR ? (
                <div className="px-1.5 sm:px-2 py-1 rounded-lg bg-[var(--warn-soft)] border border-[var(--warn)]/40 text-[9px] sm:text-[10px] font-semibold text-[var(--warn)] leading-tight max-w-full">
                  {[eff.doorFR && "Passagerdør åben", eff.doorRR && "Bagdør H åben"].filter(Boolean).join(" · ")}
                </div>
              ) : (
                <div className="text-[9px] sm:text-[10px] text-[var(--ink-faint)] leading-tight">
                  {eff.winFR || eff.winRR ? "Vindue H åbent" : "Højre lukket"}
                </div>
              )}
              <TpmsTag
                pos="H. bag"
                fullPos="Højre bag"
                val={details.tpms_rr}
                warn={details.tpms_warn_rr}
                align="left"
              />
            </div>
          </div>

          <p className="relative z-10 text-[10px] text-[var(--ink-faint)] mt-2.5 text-center px-2">
            Tryk på sæder eller rat for varme · Tryk på Frunk, Bagagerum eller Lås for direkte styring
          </p>
        </div>
      )}
    </div>
  );
}

function TpmsTag({
  pos,
  fullPos,
  val,
  warn,
  align,
}: {
  pos: string;
  fullPos?: string;
  val?: number | null;
  warn?: boolean;
  align: "left" | "right";
}) {
  const tone = tpmsTone(val, warn);
  return (
    <div
      className={`px-1.5 sm:px-2.5 py-1 sm:py-1.5 rounded-xl bg-[var(--surface)]/75 border border-[var(--line)] max-w-full ${
        align === "right" ? "text-right" : "text-left"
      }`}
    >
      <div className="text-[9px] sm:text-[10px] text-[var(--ink-faint)] leading-tight truncate">
        <span className="sm:hidden">{pos}</span>
        <span className="hidden sm:inline">{fullPos || pos}</span>
      </div>
      <div className="text-[11px] sm:text-sm font-bold tabular mt-0.5 whitespace-nowrap" style={{ color: val != null ? "var(--ink)" : "var(--ink-faint)" }}>
        {val != null ? `${val.toFixed(1).replace(".", ",")} bar` : "– bar"}
      </div>
      <div className="text-[9px] sm:text-[10px] font-semibold leading-tight" style={{ color: tone.fg }}>
        {tone.label}
      </div>
    </div>
  );
}

function StageQuickPill({
  icon: Icon,
  label,
  active,
  armed,
  busy,
  tone,
  onClick,
}: {
  icon: typeof Lock;
  label: string;
  active: boolean;
  armed?: boolean;
  busy?: boolean;
  tone: string;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      disabled={busy}
      onClick={onClick}
      className={`ev-press px-2.5 py-1.5 rounded-full text-[11px] font-semibold border inline-flex items-center gap-1.5 min-h-[32px] transition-colors ${
        armed ? "ev-armed" : ""
      }`}
      style={{
        background: armed
          ? "var(--warn-soft)"
          : active
            ? `color-mix(in srgb, ${tone} 16%, var(--surface))`
            : "var(--surface)",
        borderColor: armed
          ? "var(--warn)"
          : active
            ? `color-mix(in srgb, ${tone} 50%, transparent)`
            : "var(--line)",
        color: armed ? "var(--warn)" : active ? tone : "var(--ink-muted)",
      }}
    >
      <Icon className={`w-3.5 h-3.5 ${busy ? "animate-spin" : ""}`} />
      <span>{busy ? "Sender…" : label}</span>
    </button>
  );
}
