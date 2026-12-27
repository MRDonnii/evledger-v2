import { lazy, Suspense, useEffect, useMemo, useRef, useState } from "react";
import {
  AlertTriangle,
  Car,
  Check,
  Dog,
  Fan,
  Flame,
  Loader2,
  Lock,
  LockOpen,
  MoreHorizontal,
  PlugZap,
  Snowflake,
  Tent,
  Thermometer,
  X,
  Zap,
} from "lucide-react";
import { api, type Vehicle, type VehicleDetails, type VehicleTelemetry } from "../api/client";
import type { CameraPreset, Model3DAssetInfo } from "./Tesla3DViewer";

const Tesla3DViewer = lazy(() =>
  import("./Tesla3DViewer").then((m) => ({ default: m.Tesla3DViewer })),
);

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
  armedSeconds: number;
  armedToken: number;
  sendingKey: string | null;
  moreOpen: boolean;
  onToggleMore: () => void;
  onAction: (action: HeroCommandAction) => void;
}

type StudioPose = "parked" | "charging" | "frunk" | "trunk" | "doors" | "all_open";

function deriveVariantUrl(baseUrl: string | undefined, suffix: string): string | null {
  if (!baseUrl) return null;
  const clean = baseUrl.replace(/_(charging|frunk|trunk|doors|all_open|cabin|top)(\.[^./?]+)$/, "$2");
  const idx = clean.lastIndexOf(".");
  if (idx <= 0) return null;
  return `${clean.slice(0, idx)}_${suffix}${clean.slice(idx)}`;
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
  armedSeconds,
  armedToken,
  sendingKey,
  moreOpen,
  onToggleMore,
  onAction,
}: Props) {
  const [modelInfo, setModelInfo] = useState<Model3DAssetInfo | null>(null);
  const [cameraPreset, setCameraPreset] = useState<CameraPreset>("front_left");
  const [cameraTrigger, setCameraTrigger] = useState(0);
  const [failedUrls, setFailedUrls] = useState<Record<string, boolean>>({});
  const [isFlashing, setIsFlashing] = useState(false);
  const [isHonking, setIsHonking] = useState(false);
  const lastAutoFocusRef = useRef<CameraPreset>("front_left");

  // Hent bilens officielle 3D-model (hvis uploadet til bilen)
  useEffect(() => {
    let active = true;
    setModelInfo(null);
    api
      .getVehicleModel3D(vehicle.id)
      .then((info) => {
        if (active) setModelInfo(info);
      })
      .catch(() => {
        if (active) setModelInfo({ exists: false });
      });
    return () => {
      active = false;
    };
  }, [vehicle.id]);

  useEffect(() => {
    setFailedUrls({});
  }, [vehicle.image_url]);

  useEffect(() => {
    if (flashPulse <= 0) return;
    setIsFlashing(true);
    const id = window.setTimeout(() => setIsFlashing(false), 1500);
    return () => window.clearTimeout(id);
  }, [flashPulse]);

  useEffect(() => {
    if (hornPulse <= 0) return;
    setIsHonking(true);
    const id = window.setTimeout(() => setIsHonking(false), 1600);
    return () => window.clearTimeout(id);
  }, [hornPulse]);

  const insideTemp = telemetry?.inside_temp_c ?? 10.0;
  const doorFL = !!details.door_fl;
  const doorFR = !!details.door_fr;
  const doorRL = !!details.door_rl;
  const doorRR = !!details.door_rr;
  const frunkOpen = !!details.frunk_open;
  const trunkOpen = !!details.trunk_open;
  const winFL = !!details.window_fl;
  const winFR = !!details.window_fr;
  const winRL = !!details.window_rl;
  const winRR = !!details.window_rr;
  const chargePortOpen = !!details.charge_port_open || isPlugged || isCharging;
  const keeper = details.climate_keeper || "off";

  const anyDoorOpen = doorFL || doorFR || doorRL || doorRR;
  const anyWindowOpen = winFL || winFR || winRL || winRR;
  const anyOpening = anyDoorOpen || frunkOpen || trunkOpen || anyWindowOpen;

  const isHeating = defrostOn || (climateOn && driverTemp >= insideTemp - 0.5);
  const isCooling = climateOn && !defrostOn && driverTemp < insideTemp - 0.5;
  const climateColor = defrostOn ? "#f97316" : isHeating ? "#fb923c" : "#38bdf8";

  const flyCamera = (preset: CameraPreset) => {
    setCameraPreset(preset);
    setCameraTrigger((n) => n + 1);
  };

  // Automatisk live-kamerafokus: drejer roligt mod den side af bilen hvor noget åbner/lader i virkeligheden
  useEffect(() => {
    if (!modelInfo?.exists) return;
    let desired: CameraPreset = "front_left";
    if (trunkOpen) desired = "rear_left";
    else if (doorRR) desired = "rear_right";
    else if (doorFR) desired = "front_right";
    else if (doorFL || doorRL || frunkOpen) desired = "front_left";
    else if (isCharging) desired = "rear_left";

    if (desired !== lastAutoFocusRef.current) {
      lastAutoFocusRef.current = desired;
      flyCamera(desired);
    }
  }, [modelInfo?.exists, trunkOpen, doorFL, doorFR, doorRL, doorRR, frunkOpen, isCharging]);

  const openBadges: string[] = [];
  if (doorFL) openBadges.push("Førerdør");
  if (doorFR) openBadges.push("Passagerdør");
  if (doorRL) openBadges.push("Bagdør V");
  if (doorRR) openBadges.push("Bagdør H");
  if (frunkOpen) openBadges.push("Frunk");
  if (trunkOpen) openBadges.push("Bagagerum");
  if (anyWindowOpen) openBadges.push("Vinduer");

  // Fallback til fotorealistisk studie-billede for biler uden 3D-model
  const poseUrls: Record<StudioPose, string | null> = useMemo(
    () => ({
      parked: vehicle.image_url || null,
      charging: deriveVariantUrl(vehicle.image_url, "charging"),
      frunk: deriveVariantUrl(vehicle.image_url, "frunk"),
      trunk: deriveVariantUrl(vehicle.image_url, "trunk"),
      doors: deriveVariantUrl(vehicle.image_url, "doors"),
      all_open: deriveVariantUrl(vehicle.image_url, "all_open"),
    }),
    [vehicle.image_url],
  );

  const desiredPose: StudioPose = useMemo(() => {
    const openGroups = (anyDoorOpen ? 1 : 0) + (frunkOpen ? 1 : 0) + (trunkOpen ? 1 : 0);
    if (openGroups >= 2) return "all_open";
    if (trunkOpen) return "trunk";
    if (frunkOpen) return "frunk";
    if (anyDoorOpen) return "doors";
    if (isPlugged || isCharging) return "charging";
    return "parked";
  }, [anyDoorOpen, frunkOpen, trunkOpen, isPlugged, isCharging]);

  const activePose: StudioPose = useMemo(() => {
    const u = poseUrls[desiredPose];
    if (u && !failedUrls[u]) return desiredPose;
    return "parked";
  }, [desiredPose, poseUrls, failedUrls]);

  const activeStudioUrl = poseUrls[activePose] || vehicle.image_url || null;
  const auraColor = defrostOn
    ? "#f97316"
    : climateOn
      ? climateColor
      : isCharging
        ? "var(--charge)"
        : sentryOn
          ? "var(--danger)"
          : anyOpening
            ? "var(--warn)"
            : accentColor;

  const has3D = Boolean(modelInfo?.exists && modelInfo.model_url);

  return (
    <div
      className="my-3.5 rounded-2xl border border-[var(--line)] overflow-hidden relative"
      style={{ background: "#0d131f" }}
    >
      {/* Live status-chips (venstre) + enkle kameravinkler (højre, når 3D er aktiv) */}
      <div className="absolute top-2.5 left-3 right-3 z-20 flex flex-wrap items-center justify-between gap-2 pointer-events-none">
        <div className="flex flex-wrap items-center gap-1.5">
          {climateOn && (
            <span
              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-full text-[11px] font-semibold backdrop-blur-md border"
              style={{
                background: `color-mix(in srgb, ${climateColor} 20%, #0d131f)`,
                borderColor: `color-mix(in srgb, ${climateColor} 50%, transparent)`,
                color: climateColor,
              }}
            >
              {defrostOn ? (
                <Flame className="w-3 h-3 animate-pulse" />
              ) : isCooling ? (
                <Snowflake className="w-3 h-3 animate-spin" style={{ animationDuration: "5s" }} />
              ) : (
                <Fan className="w-3 h-3 animate-spin" style={{ animationDuration: "2.2s" }} />
              )}
              {defrostOn ? "Max Afrimning" : isCooling ? "Køler" : "Varmer"} ·{" "}
              {insideTemp.toFixed(1).replace(".", ",")}° → {driverTemp.toFixed(1).replace(".", ",")}°
            </span>
          )}
          {keeper && keeper !== "off" && (
            <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[11px] font-semibold bg-sky-500/20 text-sky-300 border border-sky-400/35">
              {keeper === "dog" ? <Dog className="w-3 h-3" /> : keeper === "camp" ? <Tent className="w-3 h-3" /> : <Thermometer className="w-3 h-3" />}
              {keeper === "dog" ? "Hund" : keeper === "camp" ? "Camping" : "Hold klima"}
            </span>
          )}
          {sentryOn && (
            <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[11px] font-semibold bg-red-500/20 text-red-400 border border-red-500/40">
              <span className="w-2 h-2 rounded-full bg-red-500 animate-ping" />
              Sentry aktiv
            </span>
          )}
          {isCharging && (
            <span className="inline-flex items-center gap-1 px-2.5 py-0.5 rounded-full text-[11px] font-semibold bg-emerald-500/20 text-emerald-300 border border-emerald-400/40 tabular">
              <Zap className="w-3 h-3 animate-pulse" />
              Lader · {liveKw.toFixed(1).replace(".", ",")} kW
            </span>
          )}
          {anyOpening && (
            <span className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full text-[11px] font-semibold bg-amber-500/20 text-amber-300 border border-amber-400/45 shadow-sm backdrop-blur-sm">
              <AlertTriangle className="w-3 h-3 animate-pulse" />
              <span>{openBadges.join(" · ")} åben</span>
            </span>
          )}
        </div>

        {has3D && (
          <div className="pointer-events-auto inline-flex items-center gap-0.5 p-0.5 rounded-xl bg-black/45 border border-white/10 backdrop-blur-md ml-auto">
            {(
              [
                { id: "front_left", label: "Front" },
                { id: "rear_left", label: "Bag" },
                { id: "front_right", label: "Højre" },
                { id: "top", label: "Top" },
              ] as { id: CameraPreset; label: string }[]
            ).map((c) => (
              <button
                key={c.id}
                type="button"
                onClick={() => flyCamera(c.id)}
                className={`ev-press px-2.5 py-1 rounded-lg text-[11px] font-semibold whitespace-nowrap transition-colors ${
                  cameraPreset === c.id
                    ? "bg-white/15 text-white shadow-sm"
                    : "text-slate-400 hover:text-slate-200"
                }`}
              >
                {c.label}
              </button>
            ))}
          </div>
        )}
      </div>

      {/* Hovedvisning: Ægte 360° 3D-Tesla (hvis uploadet) – ellers rent bilbillede */}
      {has3D && modelInfo ? (
        <Suspense
          fallback={
            <div className="h-[305px] sm:h-[365px] flex items-center justify-center gap-2 text-xs text-slate-400">
              <Loader2 className="w-4 h-4 animate-spin text-sky-400" /> Indlæser 3D…
            </div>
          }
        >
          <Tesla3DViewer
            modelInfo={modelInfo}
            cameraPreset={cameraPreset}
            cameraTrigger={cameraTrigger}
            state={{
              vehicleId: vehicle.id,
              bodyColor: vehicle.color || "#30353f",
              locked,
              doorFL,
              doorFR,
              doorRL,
              doorRR,
              winFL,
              winFR,
              winRL,
              winRR,
              frunkOpen,
              trunkOpen,
              chargePortOpen,
              isPlugged,
              isCharging,
              climateOn,
              defrostOn,
              isCooling,
              sentryOn,
              flashing: isFlashing,
              honking: isHonking,
            }}
          />
        </Suspense>
      ) : (
        <div className="relative px-3 pt-10 pb-4 min-h-[240px] sm:min-h-[290px] flex items-center justify-center overflow-hidden">
          <div
            className="absolute bottom-6 w-4/5 max-w-[460px] h-16 rounded-full blur-3xl pointer-events-none transition-colors duration-700"
            style={{ background: auraColor, opacity: climateOn || isCharging ? 0.32 : 0.16 }}
          />
          {activeStudioUrl ? (
            <img
              src={activeStudioUrl}
              alt={vehicle.name}
              onError={() => setFailedUrls((p) => ({ ...p, [activeStudioUrl]: true }))}
              className="relative z-10 w-full max-w-[480px] aspect-[16/9] object-contain select-none"
              style={{ filter: "drop-shadow(0 18px 24px rgba(0,0,0,0.55))" }}
            />
          ) : (
            <Car className="relative z-10 w-24 h-24 text-slate-500 opacity-55" strokeWidth={1.2} />
          )}
        </div>
      )}

      {/* Original Tesla-app knaprække på én række (Lås · Klima · Ladeport · Frunk · Bagagerum · Mere) med 2-trins 5s bekræftelse */}
      {vehicle.supports_commands && (
        <div className="px-2 sm:px-3 py-2.5 grid grid-cols-6 gap-1 sm:gap-2 border-t border-white/8 bg-black/30">
          <TeslaRowButton
            icon={locked ? Lock : LockOpen}
            label={armedKey === "stage_lock" ? (locked ? "Lås op?" : "Lås?") : locked ? "Låst" : "Ulåst"}
            active={!locked}
            armed={armedKey === "stage_lock"}
            armedSeconds={armedSeconds}
            armedToken={armedToken}
            busy={sendingKey === "stage_lock"}
            tone={!locked ? "var(--warn)" : "var(--charge)"}
            onClick={() =>
              onAction({
                tileKey: "stage_lock",
                cmd: locked ? "unlock" : "lock",
                okText: locked ? "Låst op" : "Låst",
                sensitive: true,
              })
            }
          />
          <TeslaRowButton
            icon={defrostOn ? Flame : Fan}
            label={armedKey === "stage_climate" ? (climateOn ? "Sluk?" : "Tænd?") : climateOn ? `${Math.round(driverTemp)}°` : "Klima"}
            active={climateOn}
            armed={armedKey === "stage_climate"}
            armedSeconds={armedSeconds}
            armedToken={armedToken}
            busy={sendingKey === "stage_climate"}
            tone={defrostOn ? "#f97316" : "var(--drive)"}
            onClick={() =>
              onAction({
                tileKey: "stage_climate",
                cmd: climateOn ? "climate_off" : "climate_on",
                okText: climateOn ? "Klima slukket" : "Klima tændt",
                sensitive: true,
              })
            }
          />
          <TeslaRowButton
            icon={PlugZap}
            label={armedKey === "stage_port" ? (chargePortOpen ? "Luk?" : "Åbn?") : "Ladeport"}
            active={chargePortOpen}
            armed={armedKey === "stage_port"}
            armedSeconds={armedSeconds}
            armedToken={armedToken}
            busy={sendingKey === "stage_port"}
            tone="var(--charge)"
            onClick={() =>
              onAction({
                tileKey: "stage_port",
                cmd: chargePortOpen ? "close_charge_port" : "open_charge_port",
                okText: chargePortOpen ? "Ladeport lukket" : "Ladeport åbnet",
                sensitive: true,
              })
            }
          />
          <TeslaRowButton
            icon={Car}
            label={armedKey === "stage_frunk" ? "Åbn?" : "Frunk"}
            active={frunkOpen}
            armed={armedKey === "stage_frunk"}
            armedSeconds={armedSeconds}
            armedToken={armedToken}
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
          <TeslaRowButton
            icon={Car}
            label={armedKey === "stage_trunk" ? (trunkOpen ? "Luk?" : "Åbn?") : "Bagklap"}
            active={trunkOpen}
            armed={armedKey === "stage_trunk"}
            armedSeconds={armedSeconds}
            armedToken={armedToken}
            busy={sendingKey === "stage_trunk"}
            tone="var(--warn)"
            onClick={() =>
              onAction({
                tileKey: "stage_trunk",
                cmd: "open_trunk",
                okText: trunkOpen ? "Bagagerum lukkes" : "Bagagerum åbnet",
                sensitive: true,
              })
            }
          />
          <TeslaRowButton
            icon={moreOpen ? X : MoreHorizontal}
            label={moreOpen ? "Luk" : "Mere"}
            active={moreOpen}
            armed={false}
            armedSeconds={0}
            armedToken={0}
            busy={false}
            tone="var(--drive)"
            onClick={onToggleMore}
          />
        </div>
      )}
    </div>
  );
}

function TeslaRowButton({
  icon: Icon,
  label,
  active,
  armed,
  armedSeconds,
  armedToken,
  busy,
  tone,
  onClick,
}: {
  icon: React.ComponentType<{ className?: string }>;
  label: string;
  active: boolean;
  armed: boolean;
  armedSeconds: number;
  armedToken: number;
  busy: boolean;
  tone: string;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      disabled={busy}
      onClick={onClick}
      className={`ev-press relative overflow-hidden py-2 px-1 rounded-xl border flex flex-col items-center justify-center gap-1 min-h-[58px] transition-colors ${
        armed ? "ev-armed" : ""
      }`}
      style={{
        background: armed
          ? "var(--warn-soft)"
          : active
            ? `color-mix(in srgb, ${tone} 18%, rgba(15,23,42,0.8))`
            : "rgba(255,255,255,0.04)",
        borderColor: armed ? "var(--warn)" : active ? tone : "rgba(255,255,255,0.08)",
        color: armed ? "var(--warn)" : active ? tone : "#cbd5e1",
      }}
    >
      {armed && armedSeconds > 0 && (
        <span className="absolute top-1 right-1 px-1 py-0.5 rounded-full bg-[var(--warn)] text-[#090e16] text-[9px] font-extrabold tabular leading-none">
          {armedSeconds}s
        </span>
      )}
      {busy ? (
        <Loader2 className="w-4 h-4 sm:w-[18px] sm:h-[18px] animate-spin" />
      ) : armed ? (
        <Check className="w-4 h-4 sm:w-[18px] sm:h-[18px]" />
      ) : (
        <Icon className="w-4 h-4 sm:w-[18px] sm:h-[18px]" />
      )}
      <span className="text-[10px] sm:text-[11px] font-semibold leading-tight truncate max-w-full">{label}</span>
      {armed && (
        <span
          key={armedToken}
          className="ev-countdown-bar absolute left-0 right-0 bottom-0 h-[2.5px] bg-[var(--warn)] pointer-events-none"
        />
      )}
    </button>
  );
}
