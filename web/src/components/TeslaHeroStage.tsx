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

/** Originalt Tesla Frunk-ikon (bil-snude med åben motorhjelm) */
function TeslaFrunkIcon({ className }: { className?: string }) {
  return (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.85" strokeLinecap="round" strokeLinejoin="round" className={className}>
      <path d="M14 14.5H5.5a2 2 0 0 1-2-2v-1.2c0-.9.6-1.7 1.5-1.9L11 8l4.5-3.2" />
      <path d="M14 14.5h6.5v-4.2L15.5 9H11" />
      <circle cx="8.5" cy="15.5" r="2.2" />
    </svg>
  );
}

/** Originalt Tesla Bagklap-ikon (bil-bagende med åben bagklap) */
function TeslaTrunkIcon({ className }: { className?: string }) {
  return (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.85" strokeLinecap="round" strokeLinejoin="round" className={className}>
      <path d="M10 14.5h8.5a2 2 0 0 0 2-2v-1.2c0-.9-.6-1.7-1.5-1.9L13 8 8.5 4.8" />
      <path d="M10 14.5H3.5v-4.2L8.5 9H13" />
      <circle cx="15.5" cy="15.5" r="2.2" />
    </svg>
  );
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
  const latchEngaged = Boolean(details.charge_port_open) && (details.charge_port_latch || "").toLowerCase() === "engaged";
  const effPlugged = isPlugged || isCharging || latchEngaged;
  // Mens bilen lader, kan porten ikke røres. Sidder kablet i, låses den op.
  const chargePortOpen = !!details.charge_port_open || effPlugged;
  const portCloses = !effPlugged && Boolean(details.charge_port_open);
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

  // Automatisk live-kamerafokus: front_left viser allerede både bilen OG 3D-ladestanderen bagtil som i Tesla-appen!
  // Drej kun kameraet hvis bagklappen eller en dør på højre side åbnes.
  useEffect(() => {
    if (!modelInfo?.exists) return;
    let desired: CameraPreset = "front_left";
    if (trunkOpen) desired = "rear_left";
    else if (doorRR) desired = "rear_right";
    else if (doorFR) desired = "front_right";

    if (desired !== lastAutoFocusRef.current) {
      lastAutoFocusRef.current = desired;
      flyCamera(desired);
    }
  }, [modelInfo?.exists, trunkOpen, doorFR, doorRR]);

  const openBadges: string[] = [];
  if (doorFL) openBadges.push("Førerdør");
  if (doorFR) openBadges.push("Passagerdør");
  if (doorRL) openBadges.push("Bagdør V");
  if (doorRR) openBadges.push("Bagdør H");
  if (frunkOpen) openBadges.push("Frunk");
  if (trunkOpen) openBadges.push("Bagagerum");
  if (anyWindowOpen) openBadges.push("Vinduer");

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
    if (effPlugged) return "charging";
    return "parked";
  }, [anyDoorOpen, frunkOpen, trunkOpen, effPlugged]);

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
        ? "#22c55e"
        : sentryOn
          ? "#ef4444"
          : anyOpening
            ? "#f59e0b"
            : accentColor;

  const has3D = Boolean(modelInfo?.exists && modelInfo.model_url);

  return (
    <div className="relative -mx-5 mt-1">
      {/* Live-chips & diskrete kameravinkler */}
      <div className="px-5 flex flex-wrap items-center justify-between gap-2 relative z-20">
        <div className="flex flex-wrap items-center gap-1.5">
          {climateOn && (
            <span
              className="inline-flex items-center gap-1 px-2.5 py-0.5 rounded-full text-[11px] font-semibold border"
              style={{
                background: `color-mix(in srgb, ${climateColor} 18%, #14161a)`,
                borderColor: `color-mix(in srgb, ${climateColor} 45%, transparent)`,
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
            <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[11px] font-semibold bg-sky-500/15 text-sky-300 border border-sky-400/30">
              {keeper === "dog" ? <Dog className="w-3 h-3" /> : keeper === "camp" ? <Tent className="w-3 h-3" /> : <Thermometer className="w-3 h-3" />}
              {keeper === "dog" ? "Hund" : keeper === "camp" ? "Camping" : "Hold klima"}
            </span>
          )}
          {sentryOn && (
            <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[11px] font-semibold bg-red-500/15 text-red-400 border border-red-500/35">
              <span className="w-1.5 h-1.5 rounded-full bg-red-500 animate-ping" />
              Sentry
            </span>
          )}
          {isCharging && (
            <span className="inline-flex items-center gap-1 px-2.5 py-0.5 rounded-full text-[11px] font-semibold bg-emerald-500/15 text-emerald-400 border border-emerald-500/35 tabular">
              <Zap className="w-3 h-3 animate-pulse" />
              {liveKw.toFixed(1).replace(".", ",")} kW
            </span>
          )}
          {anyOpening && (
            <span className="inline-flex items-center gap-1 px-2.5 py-0.5 rounded-full text-[11px] font-semibold bg-amber-500/15 text-amber-300 border border-amber-400/40">
              <AlertTriangle className="w-3 h-3" />
              <span>{openBadges.join(" · ")} åben</span>
            </span>
          )}
        </div>

        {has3D && (
          <div className="inline-flex items-center gap-0.5 p-0.5 rounded-lg bg-white/[0.04] border border-white/[0.07] ml-auto">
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
                className={`ev-press px-2 py-0.5 rounded-md text-[10px] font-semibold whitespace-nowrap transition-colors ${
                  cameraPreset === c.id ? "bg-white/14 text-white" : "text-zinc-500 hover:text-zinc-300"
                }`}
              >
                {c.label}
              </button>
            ))}
          </div>
        )}
      </div>

      {/* Bilen frit på mørkt Tesla showroom-gulv (MED 3D-ladestander og grønt kabel når tilsluttet!) */}
      {has3D && modelInfo ? (
        <Suspense
          fallback={
            <div className="h-[300px] sm:h-[360px] flex items-center justify-center gap-2 text-xs text-zinc-400">
              <Loader2 className="w-4 h-4 animate-spin" /> Indlæser 3D…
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
              isPlugged: effPlugged,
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
        <div className="relative px-4 py-6 min-h-[240px] sm:min-h-[290px] flex items-center justify-center overflow-hidden">
          <div
            className="absolute bottom-6 w-4/5 max-w-[460px] h-16 rounded-full blur-3xl pointer-events-none transition-colors duration-700"
            style={{ background: auraColor, opacity: climateOn || isCharging ? 0.28 : 0.14 }}
          />
          {activeStudioUrl ? (
            <img
              src={activeStudioUrl}
              alt={vehicle.name}
              onError={() => setFailedUrls((p) => ({ ...p, [activeStudioUrl]: true }))}
              className="relative z-10 w-full max-w-[480px] aspect-[16/9] object-contain select-none"
              style={{ filter: "drop-shadow(0 18px 24px rgba(0,0,0,0.65))" }}
            />
          ) : (
            <Car className="relative z-10 w-24 h-24 text-zinc-600 opacity-55" strokeWidth={1.2} />
          )}
        </div>
      )}

      {/* Rammeløs original Tesla-app ikonrække (Lås · Klima · Lyn/Ladeport · Frunk · Bagklap · Mere) med 2-trins 5s bekræftelse */}
      {vehicle.supports_commands && (
        <div className="px-4 sm:px-8 pt-1 pb-3 grid grid-cols-6 gap-1 items-center">
          <TeslaMinimalIconBtn
            icon={locked ? Lock : LockOpen}
            label={locked ? "Låst" : "Ulåst"}
            confirmLabel={locked ? "Lås op?" : "Lås?"}
            active={!locked}
            armed={armedKey === "stage_lock"}
            armedSeconds={armedSeconds}
            armedToken={armedToken}
            busy={sendingKey === "stage_lock"}
            activeColor="#f59e0b"
            onClick={() =>
              onAction({
                tileKey: "stage_lock",
                cmd: locked ? "unlock" : "lock",
                okText: locked ? "Låst op" : "Låst",
                sensitive: true,
              })
            }
          />
          <TeslaMinimalIconBtn
            icon={defrostOn ? Flame : Fan}
            label={climateOn ? `${Math.round(driverTemp)}°` : "Klima"}
            confirmLabel={climateOn ? "Sluk?" : "Tænd?"}
            active={climateOn}
            armed={armedKey === "stage_climate"}
            armedSeconds={armedSeconds}
            armedToken={armedToken}
            busy={sendingKey === "stage_climate"}
            activeColor={defrostOn ? "#f97316" : "#38bdf8"}
            onClick={() =>
              onAction({
                tileKey: "stage_climate",
                cmd: climateOn ? "climate_off" : "climate_on",
                okText: climateOn ? "Klima slukket" : "Klima tændt",
                sensitive: true,
              })
            }
          />
          <TeslaMinimalIconBtn
            icon={Zap}
            label={effPlugged ? "Tilsluttet" : "Ladeport"}
            confirmLabel={effPlugged ? "Lås op?" : portCloses ? "Luk?" : "Åbn?"}
            active={effPlugged || chargePortOpen}
            armed={armedKey === "stage_port"}
            armedSeconds={armedSeconds}
            armedToken={armedToken}
            busy={sendingKey === "stage_port"}
            disabled={isCharging}
            activeColor="#22c55e"
            onClick={() =>
              onAction({
                tileKey: "stage_port",
                cmd: portCloses ? "close_charge_port" : "open_charge_port",
                okText: effPlugged ? "Ladeport låst op" : portCloses ? "Ladeport lukket" : "Ladeport åbnet",
                sensitive: true,
              })
            }
          />
          <TeslaMinimalIconBtn
            icon={TeslaFrunkIcon}
            label="Frunk"
            confirmLabel="Åbn?"
            active={frunkOpen}
            armed={armedKey === "stage_frunk"}
            armedSeconds={armedSeconds}
            armedToken={armedToken}
            busy={sendingKey === "stage_frunk"}
            activeColor="#f59e0b"
            onClick={() =>
              onAction({
                tileKey: "stage_frunk",
                cmd: "open_frunk",
                okText: "Frunk åbnet",
                sensitive: true,
              })
            }
          />
          <TeslaMinimalIconBtn
            icon={TeslaTrunkIcon}
            label="Bagklap"
            confirmLabel={trunkOpen ? "Luk?" : "Åbn?"}
            active={trunkOpen}
            armed={armedKey === "stage_trunk"}
            armedSeconds={armedSeconds}
            armedToken={armedToken}
            busy={sendingKey === "stage_trunk"}
            activeColor="#f59e0b"
            onClick={() =>
              onAction({
                tileKey: "stage_trunk",
                cmd: "open_trunk",
                okText: trunkOpen ? "Bagagerum lukkes" : "Bagagerum åbnet",
                sensitive: true,
              })
            }
          />
          <TeslaMinimalIconBtn
            icon={moreOpen ? X : MoreHorizontal}
            label={moreOpen ? "Luk" : "Mere"}
            confirmLabel="Mere"
            active={moreOpen}
            armed={false}
            armedSeconds={0}
            armedToken={0}
            busy={false}
            activeColor="#e2e8f0"
            onClick={onToggleMore}
          />
        </div>
      )}
    </div>
  );
}

function TeslaMinimalIconBtn({
  icon: Icon,
  label,
  confirmLabel,
  active,
  armed,
  armedSeconds,
  armedToken,
  busy,
  disabled,
  activeColor,
  onClick,
}: {
  icon: React.ComponentType<{ className?: string }>;
  label: string;
  confirmLabel: string;
  active: boolean;
  armed: boolean;
  armedSeconds: number;
  armedToken: number;
  busy: boolean;
  disabled?: boolean;
  activeColor: string;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      disabled={busy || disabled}
      onClick={onClick}
      className="ev-press relative py-2 px-1 rounded-2xl flex flex-col items-center justify-center gap-1.5 min-h-[58px] transition-all hover:bg-white/[0.04]"
      style={{
        color: armed ? "#f59e0b" : active ? activeColor : "#9ca3af",
        background: armed ? "rgba(245,158,11,0.12)" : "transparent",
      }}
    >
      <div className="relative flex items-center justify-center w-9 h-9">
        {armed && (
          <span className="absolute inset-0 rounded-full border border-amber-400/75 animate-pulse pointer-events-none" />
        )}
        {busy ? (
          <Loader2 className="w-[22px] h-[22px] animate-spin" />
        ) : armed ? (
          <Check className="w-[21px] h-[21px]" />
        ) : (
          <Icon className="w-[22px] h-[22px]" />
        )}
        {armed && armedSeconds > 0 && (
          <span className="absolute -top-1.5 -right-2.5 px-1.5 py-0.5 rounded-full bg-amber-400 text-[#090e16] text-[9px] font-extrabold tabular leading-none shadow">
            {armedSeconds}s
          </span>
        )}
      </div>
      <span className="text-[10px] font-medium leading-none truncate max-w-full tracking-tight">
        {armed ? confirmLabel : label}
      </span>
      {armed && (
        <span
          key={armedToken}
          className="ev-countdown-bar absolute left-2 right-2 bottom-0.5 h-[2px] rounded-full bg-amber-400 pointer-events-none"
        />
      )}
    </button>
  );
}
