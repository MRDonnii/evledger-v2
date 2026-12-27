import { lazy, Suspense, useEffect, useMemo, useState } from "react";
import {
  AlertTriangle,
  Box,
  Car,
  Dog,
  Eye,
  Fan,
  Flame,
  Gauge,
  Loader2,
  Lock,
  LockOpen,
  PlugZap,
  RotateCcw,
  Snowflake,
  Sparkles,
  Tent,
  Thermometer,
  Zap,
} from "lucide-react";
import { api, type Vehicle, type VehicleDetails, type VehicleTelemetry } from "../api/client";
import type { CameraPreset } from "./Tesla3DViewer";

const Tesla3DViewer = lazy(() =>
  import("./Tesla3DViewer").then((m) => ({ default: m.Tesla3DViewer })),
);

export type HeroStageMode = "webgl" | "studio" | "cabin" | "tpms";

export interface HeroCommandAction {
  tileKey: string;
  cmd: string;
  okText: string;
  sensitive?: boolean;
  params?: Record<string, unknown>;
}

interface PreviewToggles {
  doorFL: boolean;
  doorFR: boolean;
  doorRL: boolean;
  doorRR: boolean;
  windows: boolean;
  frunk: boolean;
  trunk: boolean;
  heating: boolean;
  cooling: boolean;
  charging: boolean;
  sentry: boolean;
}

const EMPTY_PREVIEW: PreviewToggles = {
  doorFL: false,
  doorFR: false,
  doorRL: false,
  doorRR: false,
  windows: false,
  frunk: false,
  trunk: false,
  heating: false,
  cooling: false,
  charging: false,
  sentry: false,
};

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
  canUploadModel?: boolean;
  onToast?: (msg: string, isError?: boolean) => void;
  onAction: (action: HeroCommandAction) => void;
  onSeatClick?: (seat: "fl" | "fr" | "rl" | "rc" | "rr", nextLevel: number) => void;
  onSteeringClick?: (nextOn: boolean) => void;
}

type StudioPose = "parked" | "charging" | "frunk" | "trunk" | "doors" | "all_open";

function deriveVariantUrl(baseUrl: string | undefined, suffix: string): string | null {
  if (!baseUrl) return null;
  const clean = baseUrl.replace(/_(charging|frunk|trunk|doors|all_open|cabin|top)(\.[^./?]+)$/, "$2");
  const idx = clean.lastIndexOf(".");
  if (idx <= 0) return null;
  return `${clean.slice(0, idx)}_${suffix}${clean.slice(idx)}`;
}

function heatBadgeColor(level: number): string {
  if (level >= 3) return "#ef4444";
  if (level === 2) return "#f97316";
  if (level === 1) return "#f59e0b";
  return "rgba(148,163,184,0.35)";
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
  armedSeconds,
  armedToken,
  sendingKey,
  canUploadModel = false,
  onToast,
  onAction,
  onSeatClick,
  onSteeringClick,
}: Props) {
  const [viewMode, setViewMode] = useState<HeroStageMode>("studio");
  const [hasOfficial3D, setHasOfficial3D] = useState(false);
  const [testPanelOpen, setTestPanelOpen] = useState(false);
  const [testToggles, setTestToggles] = useState<PreviewToggles>(EMPTY_PREVIEW);
  const [cameraPreset, setCameraPreset] = useState<CameraPreset>("front_left");
  const [cameraTrigger, setCameraTrigger] = useState(0);
  const [failedUrls, setFailedUrls] = useState<Record<string, boolean>>({});
  const [isFlashing, setIsFlashing] = useState(false);
  const [isHonking, setIsHonking] = useState(false);

  // Tjek om brugeren har uploadet den officielle Tesla-app .glb 3D-model (aldrig 404 i konsol)
  useEffect(() => {
    let active = true;
    api
      .getVehicleModel3D(vehicle.id)
      .then((info) => {
        if (!active) return;
        const ok = Boolean(info?.exists);
        setHasOfficial3D(ok);
        if (ok) setViewMode("webgl");
      })
      .catch(() => {
        if (active) setHasOfficial3D(false);
      });
    return () => {
      active = false;
    };
  }, [vehicle.id]);

  const previewActive = Object.values(testToggles).some(Boolean);

  const markFailed = (url: string | null) => {
    if (!url) return;
    setFailedUrls((prev) => (prev[url] ? prev : { ...prev, [url]: true }));
  };

  const flyCamera = (preset: CameraPreset) => {
    setCameraPreset(preset);
    setCameraTrigger((n) => n + 1);
  };

  const togglePart = (key: keyof PreviewToggles) => {
    setTestToggles((prev) => {
      const nextVal = !prev[key];
      const next = { ...prev, [key]: nextVal };
      if (key === "heating" && nextVal) next.cooling = false;
      if (key === "cooling" && nextVal) next.heating = false;
      // Hvis den officielle Tesla-app 3D-model er indlæst, skift til 360° 3D og drej kameraet til delen!
      // Ellers bliv på det rigtige fotorealistiske Model 3-billede (skift aldrig til en tom/tegnet 3D-bil).
      if (nextVal && hasOfficial3D) {
        if (key === "doorFL" || key === "doorFR" || key === "doorRL" || key === "doorRR" || key === "windows") {
          setViewMode("webgl");
        }
        if (key === "trunk" || key === "charging") flyCamera("rear_left");
        else if (key === "doorFR") flyCamera("front_right");
        else if (key === "doorRR") flyCamera("rear_right");
        else if (key === "doorFL" || key === "doorRL" || key === "frunk") flyCamera("front_left");
      }
      return next;
    });
  };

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

  // Kombinér live-tilstand med evt. individuelle 3D test-toggles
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
      flashing: isFlashing,
      honking: isHonking,
    };

    if (!previewActive) return base;

    const anyTestOpen =
      testToggles.doorFL || testToggles.doorFR || testToggles.doorRL || testToggles.doorRR || testToggles.frunk || testToggles.trunk;

    return {
      ...base,
      locked: anyTestOpen ? false : base.locked,
      doorFL: testToggles.doorFL,
      doorFR: testToggles.doorFR,
      doorRL: testToggles.doorRL,
      doorRR: testToggles.doorRR,
      winFL: testToggles.windows,
      winFR: testToggles.windows,
      winRL: testToggles.windows,
      winRR: testToggles.windows,
      frunkOpen: testToggles.frunk,
      trunkOpen: testToggles.trunk,
      climateOn: testToggles.heating || testToggles.cooling,
      defrostOn: testToggles.heating,
      insideTemp: testToggles.heating ? 6.5 : testToggles.cooling ? 28.0 : base.insideTemp,
      driverTemp: testToggles.heating ? 22.0 : testToggles.cooling ? 19.0 : base.driverTemp,
      seatFL: testToggles.heating ? 3 : 0,
      seatFR: testToggles.heating ? 2 : 0,
      seatRL: testToggles.heating ? 1 : 0,
      seatRR: testToggles.heating ? 1 : 0,
      steeringHeater: testToggles.heating,
      isPlugged: testToggles.charging,
      isCharging: testToggles.charging,
      chargePortOpen: testToggles.charging,
      liveKw: testToggles.charging ? Math.max(base.liveKw, 11.0) : base.liveKw,
      sentryOn: testToggles.sentry,
    };
  }, [
    previewActive,
    testToggles,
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

  const isHeating = eff.defrostOn || (eff.climateOn && eff.driverTemp >= eff.insideTemp - 0.5);
  const isCooling = eff.climateOn && !eff.defrostOn && eff.driverTemp < eff.insideTemp - 0.5;
  const climateColor = eff.defrostOn ? "#f97316" : isHeating ? "#fb923c" : "#38bdf8";

  // Variant-URLs til 3D Foto, Klima-kabine og TPMS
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
  const cabinUrl = useMemo(() => deriveVariantUrl(vehicle.image_url, "cabin"), [vehicle.image_url]);
  const topUrl = useMemo(() => deriveVariantUrl(vehicle.image_url, "top"), [vehicle.image_url]);

  const desiredPose: StudioPose = useMemo(() => {
    const openGroups = (anyDoorOpen ? 1 : 0) + (eff.frunkOpen ? 1 : 0) + (eff.trunkOpen ? 1 : 0);
    if (openGroups >= 2) return "all_open";
    if (eff.trunkOpen) return "trunk";
    if (eff.frunkOpen) return "frunk";
    if (anyDoorOpen) return "doors";
    if (eff.isPlugged || eff.isCharging) return "charging";
    return "parked";
  }, [anyDoorOpen, eff.frunkOpen, eff.trunkOpen, eff.isPlugged, eff.isCharging]);

  const activePose: StudioPose = useMemo(() => {
    const u = poseUrls[desiredPose];
    if (u && !failedUrls[u]) return desiredPose;
    if (desiredPose === "all_open") {
      for (const fb of ["doors", "frunk", "trunk"] as StudioPose[]) {
        const fu = poseUrls[fb];
        if (fu && !failedUrls[fu]) return fb;
      }
    }
    return "parked";
  }, [desiredPose, poseUrls, failedUrls]);

  const activeStudioUrl = poseUrls[activePose] || vehicle.image_url || null;
  const isRearAngle = activePose === "charging" || activePose === "trunk";

  const openBadges: string[] = [];
  if (eff.doorFL) openBadges.push("Førerdør");
  if (eff.doorFR) openBadges.push("Passagerdør");
  if (eff.doorRL) openBadges.push("Bagdør V");
  if (eff.doorRR) openBadges.push("Bagdør H");
  if (eff.frunkOpen) openBadges.push("Frunk");
  if (eff.trunkOpen) openBadges.push("Bagagerum");
  if (anyWindowOpen) openBadges.push("Vinduer");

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
    <div
      className="my-3.5 rounded-2xl border border-[var(--line)] overflow-hidden relative"
      style={{ background: "#0d131f" }}
    >
      {/* Topbjælke: 4 visningsfaner + kamera-genveje / individuel 3D-test */}
      <div className="flex flex-wrap items-center justify-between gap-2 px-3 py-2 border-b border-white/10 bg-black/25">
        <div className="inline-flex items-center gap-1 p-0.5 rounded-xl bg-white/5 border border-white/10 overflow-x-auto max-w-full">
          <button
            type="button"
            onClick={() => setViewMode("studio")}
            className={`ev-press px-2.5 py-1 rounded-lg text-[11px] font-semibold inline-flex items-center gap-1.5 whitespace-nowrap transition-colors ${
              viewMode === "studio" ? "bg-white/15 text-white shadow-sm" : "text-slate-400 hover:text-white"
            }`}
          >
            <span>3D Foto</span>
            {anyOpening && <span className="w-1.5 h-1.5 rounded-full bg-[var(--warn)] animate-pulse" />}
          </button>
          <button
            type="button"
            onClick={() => setViewMode("webgl")}
            className={`ev-press px-2.5 py-1 rounded-lg text-[11px] font-semibold inline-flex items-center gap-1.5 whitespace-nowrap transition-colors ${
              viewMode === "webgl" ? "bg-white/15 text-white shadow-sm" : "text-slate-400 hover:text-white"
            }`}
          >
            <Box className="w-3 h-3 text-sky-400" />
            <span>360° 3D</span>
          </button>
          <button
            type="button"
            onClick={() => setViewMode("cabin")}
            className={`ev-press px-2.5 py-1 rounded-lg text-[11px] font-semibold inline-flex items-center gap-1.5 whitespace-nowrap transition-colors ${
              viewMode === "cabin" ? "bg-white/15 text-white shadow-sm" : "text-slate-400 hover:text-white"
            }`}
          >
            <span>Klima &amp; Sæder</span>
            {(eff.climateOn || anySeatHeat) && (
              <span className="w-1.5 h-1.5 rounded-full animate-pulse" style={{ background: climateColor }} />
            )}
          </button>
          <button
            type="button"
            onClick={() => setViewMode("tpms")}
            className={`ev-press px-2.5 py-1 rounded-lg text-[11px] font-semibold inline-flex items-center gap-1 whitespace-nowrap transition-colors ${
              viewMode === "tpms" ? "bg-white/15 text-white shadow-sm" : "text-slate-400 hover:text-white"
            }`}
          >
            <Gauge className="w-3 h-3" />
            <span>Dæk</span>
          </button>
        </div>

        {/* Højre side: Kameravinkler (kun når officiel 3D-model er aktiv) + Test individuelle døre/dele */}
        <div className="flex items-center gap-1 overflow-x-auto max-w-full">
          {viewMode === "webgl" && hasOfficial3D && (
            <>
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
                  className={`ev-press px-2 py-1 rounded-lg text-[10px] font-semibold whitespace-nowrap border transition-colors ${
                    cameraPreset === c.id
                      ? "bg-sky-500/20 text-sky-300 border-sky-400/40"
                      : "bg-transparent text-slate-400 border-transparent hover:text-slate-200"
                  }`}
                >
                  {c.label}
                </button>
              ))}
              <span className="w-px h-3.5 bg-white/10 mx-0.5" />
            </>
          )}

          <button
            type="button"
            onClick={() => setTestPanelOpen((o) => !o)}
            className={`ev-press px-2 py-1 rounded-lg text-[10px] font-semibold whitespace-nowrap border inline-flex items-center gap-1 transition-colors ${
              previewActive || testPanelOpen
                ? "bg-amber-500/20 text-amber-300 border-amber-400/40"
                : "bg-white/5 text-slate-300 border-white/10 hover:text-white"
            }`}
          >
            <Eye className="w-2.5 h-2.5" />
            <span>{previewActive ? "Test aktiv" : "Test døre"}</span>
          </button>
        </div>
      </div>

      {/* Individuel dør-/bagklap-/klima-testbjælke (hver eneste del kan testes uafhængigt i enhver kombination!) */}
      {testPanelOpen && (
        <div className="px-3 py-2 bg-black/35 border-b border-white/10 flex flex-wrap items-center gap-1.5">
          {(
            [
              { k: "doorFL", label: "Førerdør" },
              { k: "doorFR", label: "Passagerdør" },
              { k: "doorRL", label: "Bagdør V" },
              { k: "doorRR", label: "Bagdør H" },
              { k: "frunk", label: "Frunk" },
              { k: "trunk", label: "Bagklap" },
              { k: "windows", label: "Vinduer" },
              { k: "heating", label: "Varmer" },
              { k: "cooling", label: "Køler" },
              { k: "charging", label: "Lader" },
              { k: "sentry", label: "Sentry" },
            ] as { k: keyof PreviewToggles; label: string }[]
          ).map((item) => {
            const on = testToggles[item.k];
            return (
              <button
                key={item.k}
                type="button"
                onClick={() => togglePart(item.k)}
                className={`ev-press px-2 py-1 rounded-lg text-[10px] font-semibold border transition-colors ${
                  on
                    ? "bg-amber-500/25 text-amber-200 border-amber-400/60"
                    : "bg-white/5 text-slate-400 border-white/10 hover:text-white"
                }`}
              >
                {item.label}
              </button>
            );
          })}
          {previewActive && (
            <button
              type="button"
              onClick={() => setTestToggles(EMPTY_PREVIEW)}
              className="ev-press px-2 py-1 rounded-lg text-[10px] font-semibold bg-emerald-500/20 text-emerald-300 border border-emerald-400/40 inline-flex items-center gap-1 ml-auto"
            >
              <RotateCcw className="w-2.5 h-2.5" /> Live
            </button>
          )}
        </div>
      )}

      {/* Forhåndsvisnings-banner hvis mindst én test-toggle er aktiv */}
      {previewActive && (
        <div className="px-3 py-1 bg-amber-500/15 border-b border-amber-500/25 flex items-center justify-between text-[11px]">
          <span className="font-semibold text-amber-400 inline-flex items-center gap-1.5">
            <Sparkles className="w-3 h-3" /> Testtilstand aktiv (viser ikke bilens rigtige tilstand)
          </span>
          <button
            type="button"
            onClick={() => {
              setTestToggles(EMPTY_PREVIEW);
              setTestPanelOpen(false);
            }}
            className="underline font-semibold text-white ml-2"
          >
            Tilbage til Live
          </button>
        </div>
      )}

      {/* === VISNING 1: ÆGTE INTERAKTIV 360° 3D TESLA (THREE.JS WEBGL) === */}
      {viewMode === "webgl" && (
        <div className="relative flex flex-col">
          {/* Live status-chips øverst i 3D-scenen */}
          <div className="absolute top-2.5 left-3 right-3 z-20 flex flex-wrap items-center justify-between gap-1.5 pointer-events-none">
            <div className="flex flex-wrap items-center gap-1.5">
              {eff.climateOn && (
                <span
                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded-full text-[11px] font-semibold backdrop-blur-md border"
                  style={{
                    background: `color-mix(in srgb, ${climateColor} 20%, #0d131f)`,
                    borderColor: `color-mix(in srgb, ${climateColor} 50%, transparent)`,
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
                  {eff.defrostOn ? "Max Afrimning" : isCooling ? "Køler" : "Varmer"} ·{" "}
                  {eff.insideTemp.toFixed(1).replace(".", ",")}° → {eff.driverTemp.toFixed(1).replace(".", ",")}°
                </span>
              )}
              {eff.keeper && eff.keeper !== "off" && (
                <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[11px] font-semibold bg-sky-500/20 text-sky-300 border border-sky-400/35">
                  {eff.keeper === "dog" ? <Dog className="w-3 h-3" /> : eff.keeper === "camp" ? <Tent className="w-3 h-3" /> : <Thermometer className="w-3 h-3" />}
                  {eff.keeper === "dog" ? "Hund" : eff.keeper === "camp" ? "Camping" : "Hold klima"}
                </span>
              )}
              {eff.sentryOn && (
                <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[11px] font-semibold bg-red-500/20 text-red-400 border border-red-500/40">
                  <span className="w-2 h-2 rounded-full bg-red-500 animate-ping" />
                  Sentry aktiv
                </span>
              )}
              {eff.isCharging && (
                <span className="inline-flex items-center gap-1 px-2.5 py-0.5 rounded-full text-[11px] font-semibold bg-emerald-500/20 text-emerald-300 border border-emerald-400/40 tabular">
                  <Zap className="w-3 h-3 animate-pulse" />
                  Lader · {eff.liveKw.toFixed(1).replace(".", ",")} kW
                </span>
              )}
            </div>

            {anyOpening && (
              <span className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full text-[11px] font-semibold bg-amber-500/20 text-amber-300 border border-amber-400/45 shadow-sm backdrop-blur-sm">
                <AlertTriangle className="w-3 h-3 animate-pulse" />
                <span>{openBadges.join(" · ")} åben</span>
              </span>
            )}
          </div>

          <Suspense
            fallback={
              <div className="h-[270px] sm:h-[325px] flex items-center justify-center gap-2 text-xs text-slate-400">
                <Loader2 className="w-4 h-4 animate-spin text-sky-400" /> Indlæser 3D Tesla…
              </div>
            }
          >
            <Tesla3DViewer
              cameraPreset={cameraPreset}
              cameraTrigger={cameraTrigger}
              fallbackImageUrl={vehicle.image_url || null}
              canUploadModel={canUploadModel}
              onModelToast={onToast}
              onCustomModelChange={(has) => setHasOfficial3D(has)}
              state={{
                vehicleId: vehicle.id,
                bodyColor: vehicle.color || "#475569",
                locked: eff.locked,
                doorFL: eff.doorFL,
                doorFR: eff.doorFR,
                doorRL: eff.doorRL,
                doorRR: eff.doorRR,
                winFL: eff.winFL,
                winFR: eff.winFR,
                winRL: eff.winRL,
                winRR: eff.winRR,
                frunkOpen: eff.frunkOpen,
                trunkOpen: eff.trunkOpen,
                chargePortOpen: eff.chargePortOpen,
                isPlugged: eff.isPlugged,
                isCharging: eff.isCharging,
                climateOn: eff.climateOn,
                defrostOn: eff.defrostOn,
                isCooling,
                sentryOn: eff.sentryOn,
                seatFL: eff.seatFL,
                seatFR: eff.seatFR,
                seatRL: eff.seatRL,
                seatRC: eff.seatRC,
                seatRR: eff.seatRR,
                steeringHeater: eff.steeringHeater,
                flashing: eff.flashing,
                honking: eff.honking,
              }}
            />
          </Suspense>

          {/* Direkte 2-trins bekræftelsesknapper under 3D-bilen (alle med 5s nedtælling) */}
          {vehicle.supports_commands && (
            <div className="px-3 pb-3 pt-1 flex flex-wrap items-center justify-center gap-1.5 border-t border-white/5 bg-black/20">
              <StageQuickPill
                icon={eff.locked ? Lock : LockOpen}
                label={armedKey === "stage_lock" ? (eff.locked ? "Bekræft lås op" : "Bekræft lås") : eff.locked ? "Låst" : "Ulåst"}
                active={!eff.locked}
                armed={armedKey === "stage_lock"}
                armedSeconds={armedSeconds}
                armedToken={armedToken}
                busy={sendingKey === "stage_lock"}
                tone={!eff.locked ? "var(--warn)" : "var(--charge)"}
                onClick={() =>
                  onAction({
                    tileKey: "stage_lock",
                    cmd: eff.locked ? "unlock" : "lock",
                    okText: eff.locked ? "Låst op" : "Låst",
                    sensitive: true,
                  })
                }
              />
              <StageQuickPill
                icon={Car}
                label={armedKey === "stage_frunk" ? "Bekræft frunk" : eff.frunkOpen ? "Frunk åben" : "Frunk"}
                active={eff.frunkOpen}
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
              <StageQuickPill
                icon={Car}
                label={
                  armedKey === "stage_trunk"
                    ? eff.trunkOpen
                      ? "Bekræft luk"
                      : "Bekræft åbn"
                    : eff.trunkOpen
                      ? "Luk bagagerum"
                      : "Bagagerum"
                }
                active={eff.trunkOpen}
                armed={armedKey === "stage_trunk"}
                armedSeconds={armedSeconds}
                armedToken={armedToken}
                busy={sendingKey === "stage_trunk"}
                tone="var(--warn)"
                onClick={() =>
                  onAction({
                    tileKey: "stage_trunk",
                    cmd: "open_trunk",
                    okText: eff.trunkOpen ? "Bagagerum lukkes" : "Bagagerum åbnet",
                    sensitive: true,
                  })
                }
              />
              <StageQuickPill
                icon={PlugZap}
                label={
                  armedKey === "stage_port"
                    ? eff.chargePortOpen
                      ? "Bekræft luk"
                      : "Bekræft åbn"
                    : eff.chargePortOpen
                      ? "Luk ladeport"
                      : "Ladeport"
                }
                active={eff.chargePortOpen}
                armed={armedKey === "stage_port"}
                armedSeconds={armedSeconds}
                armedToken={armedToken}
                busy={sendingKey === "stage_port"}
                tone="var(--charge)"
                onClick={() =>
                  onAction({
                    tileKey: "stage_port",
                    cmd: eff.chargePortOpen ? "close_charge_port" : "open_charge_port",
                    okText: eff.chargePortOpen ? "Ladeport lukket" : "Ladeport åbnet",
                    sensitive: true,
                  })
                }
              />
            </div>
          )}
        </div>
      )}

      {/* === VISNING 2: FOTOREALISTISK 3D FOTO-STUDIE === */}
      {viewMode === "studio" && (
        <div className="relative px-3 pt-4 pb-3 min-h-[240px] sm:min-h-[285px] flex flex-col items-center justify-center overflow-hidden">
          <div
            className={`absolute bottom-6 w-4/5 max-w-[480px] h-16 rounded-full blur-3xl pointer-events-none transition-colors duration-700 ${
              eff.climateOn || eff.isCharging || eff.sentryOn ? "ev-anim-breathe" : ""
            }`}
            style={{ background: auraColor, opacity: eff.climateOn || eff.isCharging ? 0.34 : 0.16 }}
          />

          {/* Live status-chips på 3D Foto */}
          <div className="absolute top-2.5 left-3 right-3 z-20 flex flex-wrap items-center justify-between gap-1.5 pointer-events-none">
            <div className="flex flex-wrap items-center gap-1.5">
              {eff.climateOn && (
                <span
                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded-full text-[11px] font-semibold backdrop-blur-md border"
                  style={{
                    background: `color-mix(in srgb, ${climateColor} 20%, #0d131f)`,
                    borderColor: `color-mix(in srgb, ${climateColor} 50%, transparent)`,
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
                  {eff.defrostOn ? "Max Afrimning" : isCooling ? "Køler" : "Varmer"} ·{" "}
                  {eff.insideTemp.toFixed(1).replace(".", ",")}° → {eff.driverTemp.toFixed(1).replace(".", ",")}°
                </span>
              )}
              {eff.sentryOn && (
                <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[11px] font-semibold bg-red-500/20 text-red-400 border border-red-500/40">
                  <span className="w-2 h-2 rounded-full bg-red-500 animate-ping" />
                  Sentry aktiv
                </span>
              )}
              {eff.isCharging && (
                <span className="inline-flex items-center gap-1 px-2.5 py-0.5 rounded-full text-[11px] font-semibold bg-emerald-500/20 text-emerald-300 border border-emerald-400/40 tabular">
                  <Zap className="w-3 h-3 animate-pulse" />
                  Lader · {eff.liveKw.toFixed(1).replace(".", ",")} kW
                </span>
              )}
            </div>
            {anyOpening &&
              (hasOfficial3D ? (
                <button
                  type="button"
                  onClick={() => setViewMode("webgl")}
                  className="pointer-events-auto ev-press inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full text-[11px] font-semibold bg-amber-500/20 text-amber-300 border border-amber-400/45 shadow-sm"
                >
                  <AlertTriangle className="w-3 h-3 animate-pulse" />
                  <span>{openBadges.join(" · ")} åben</span>
                  <span className="underline ml-0.5">Se 360°</span>
                </button>
              ) : (
                <span className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full text-[11px] font-semibold bg-amber-500/20 text-amber-300 border border-amber-400/45 shadow-sm">
                  <AlertTriangle className="w-3 h-3 animate-pulse" />
                  <span>{openBadges.join(" · ")} åben</span>
                </span>
              ))}
          </div>

          <div className="relative w-full max-w-[500px] aspect-[16/9] flex items-center justify-center mt-5 mb-2">
            {activeStudioUrl ? (
              <div className="relative w-full h-full">
                {(["parked", "charging", "frunk", "trunk", "doors", "all_open"] as StudioPose[]).map((pose) => {
                  const u = poseUrls[pose];
                  if (!u || failedUrls[u]) return null;
                  const isCurrent = pose === activePose;
                  return (
                    <img
                      key={pose}
                      src={u}
                      alt={vehicle.name}
                      onError={() => markFailed(u)}
                      className={`absolute inset-0 w-full h-full object-contain select-none transition-all duration-500 ease-out ${
                        isCurrent ? "opacity-100 scale-100 z-10" : "opacity-0 scale-[0.985] z-0 pointer-events-none"
                      }`}
                      style={{ filter: "drop-shadow(0 18px 24px rgba(0,0,0,0.55))" }}
                      loading={isCurrent ? "eager" : "lazy"}
                    />
                  );
                })}
              </div>
            ) : (
              <Car className="relative z-10 w-28 h-28 text-slate-500 opacity-60" strokeWidth={1.2} />
            )}

            <svg viewBox="0 0 440 248" className="absolute inset-0 w-full h-full z-20 pointer-events-none" aria-hidden="true">
              <defs>
                <radialGradient id="evHeatGlow3D" cx="50%" cy="46%" r="50%">
                  <stop offset="0%" stopColor={climateColor} stopOpacity="0.46" />
                  <stop offset="55%" stopColor={climateColor} stopOpacity="0.15" />
                  <stop offset="100%" stopColor={climateColor} stopOpacity="0" />
                </radialGradient>
                <linearGradient id="evHeatWaveStroke" x1="0%" y1="100%" x2="0%" y2="0%">
                  <stop offset="0%" stopColor={climateColor} stopOpacity="0" />
                  <stop offset="30%" stopColor={climateColor} stopOpacity="0.9" />
                  <stop offset="72%" stopColor={eff.defrostOn ? "#fef08a" : climateColor} stopOpacity="0.72" />
                  <stop offset="100%" stopColor={climateColor} stopOpacity="0" />
                </linearGradient>
                <radialGradient id="evPortGlow" cx="50%" cy="50%" r="50%">
                  <stop offset="0%" stopColor="#10b981" stopOpacity="0.95" />
                  <stop offset="50%" stopColor="#10b981" stopOpacity="0.35" />
                  <stop offset="100%" stopColor="#10b981" stopOpacity="0" />
                </radialGradient>
                <filter id="evSoftBlur" x="-30%" y="-30%" width="160%" height="160%">
                  <feGaussianBlur stdDeviation="4.5" />
                </filter>
              </defs>

              {eff.climateOn && (
                <g>
                  <ellipse cx={isRearAngle ? 225 : 220} cy={isRearAngle ? 76 : 82} rx="118" ry="52" fill="url(#evHeatGlow3D)" className="ev-anim-breathe" />
                  {[0, 1, 2, 3, 4].map((i) => {
                    const x = (isRearAngle ? 156 : 150) + i * 33;
                    return (
                      <g key={i} className="ev-anim-heat-rise" style={{ animationDelay: `${i * 0.42}s` }}>
                        <path d={`M ${x} 118 Q ${x - 8} 94 ${x + 5} 70 T ${x - 2} 30`} fill="none" stroke={climateColor} strokeWidth={eff.defrostOn ? 7 : 5} strokeLinecap="round" opacity="0.22" filter="url(#evSoftBlur)" />
                        <path d={`M ${x} 118 Q ${x - 8} 94 ${x + 5} 70 T ${x - 2} 30`} fill="none" stroke="url(#evHeatWaveStroke)" strokeWidth={eff.defrostOn ? 2.6 : 2.0} strokeLinecap="round" />
                      </g>
                    );
                  })}
                </g>
              )}

              {eff.isCharging && activePose === "charging" && (
                <g>
                  <path d="M 125 148 C 122 204, 148 238, 194 236 C 232 234, 240 165, 260 128" fill="none" stroke="#34d399" strokeWidth="5" strokeLinecap="round" opacity="0.32" filter="url(#evSoftBlur)" />
                  <path d="M 125 148 C 122 204, 148 238, 194 236 C 232 234, 240 165, 260 128" fill="none" stroke="#6ee7b7" strokeWidth="3" strokeLinecap="round" className="ev-anim-cable" />
                  <circle cx="268" cy="122" r="20" fill="url(#evPortGlow)" className="ev-anim-breathe" />
                  <circle cx="268" cy="122" r="4.5" fill="#34d399" />
                </g>
              )}
            </svg>
          </div>

          {/* Direkte 2-trins bekræftelsesknapper også på 3D Foto */}
          {vehicle.supports_commands && (
            <div className="relative z-20 flex flex-wrap items-center justify-center gap-1.5 mt-1">
              <StageQuickPill
                icon={eff.locked ? Lock : LockOpen}
                label={armedKey === "stage_lock" ? (eff.locked ? "Bekræft lås op" : "Bekræft lås") : eff.locked ? "Låst" : "Ulåst"}
                active={!eff.locked}
                armed={armedKey === "stage_lock"}
                armedSeconds={armedSeconds}
                armedToken={armedToken}
                busy={sendingKey === "stage_lock"}
                tone={!eff.locked ? "var(--warn)" : "var(--charge)"}
                onClick={() =>
                  onAction({
                    tileKey: "stage_lock",
                    cmd: eff.locked ? "unlock" : "lock",
                    okText: eff.locked ? "Låst op" : "Låst",
                    sensitive: true,
                  })
                }
              />
              <StageQuickPill
                icon={Car}
                label={armedKey === "stage_frunk" ? "Bekræft frunk" : eff.frunkOpen ? "Frunk åben" : "Frunk"}
                active={eff.frunkOpen}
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
              <StageQuickPill
                icon={Car}
                label={
                  armedKey === "stage_trunk"
                    ? eff.trunkOpen
                      ? "Bekræft luk"
                      : "Bekræft åbn"
                    : eff.trunkOpen
                      ? "Luk bagagerum"
                      : "Bagagerum"
                }
                active={eff.trunkOpen}
                armed={armedKey === "stage_trunk"}
                armedSeconds={armedSeconds}
                armedToken={armedToken}
                busy={sendingKey === "stage_trunk"}
                tone="var(--warn)"
                onClick={() =>
                  onAction({
                    tileKey: "stage_trunk",
                    cmd: "open_trunk",
                    okText: eff.trunkOpen ? "Bagagerum lukkes" : "Bagagerum åbnet",
                    sensitive: true,
                  })
                }
              />
              <StageQuickPill
                icon={PlugZap}
                label={
                  armedKey === "stage_port"
                    ? eff.chargePortOpen
                      ? "Bekræft luk"
                      : "Bekræft åbn"
                    : eff.chargePortOpen
                      ? "Luk ladeport"
                      : "Ladeport"
                }
                active={eff.chargePortOpen}
                armed={armedKey === "stage_port"}
                armedSeconds={armedSeconds}
                armedToken={armedToken}
                busy={sendingKey === "stage_port"}
                tone="var(--charge)"
                onClick={() =>
                  onAction({
                    tileKey: "stage_port",
                    cmd: eff.chargePortOpen ? "close_charge_port" : "open_charge_port",
                    okText: eff.chargePortOpen ? "Ladeport lukket" : "Ladeport åbnet",
                    sensitive: true,
                  })
                }
              />
            </div>
          )}
        </div>
      )}

      {/* === VISNING 3: TESLA-APP FOTOREALISTISK KLIMA & SÆDER (Cutaway-kabine ovenfra) === */}
      {viewMode === "cabin" && (
        <div className="relative px-3 py-4 flex flex-col items-center justify-center overflow-hidden">
          <div
            className="absolute inset-x-10 top-8 bottom-8 rounded-full blur-3xl pointer-events-none transition-colors duration-700"
            style={{ background: eff.climateOn ? climateColor : "#38bdf8", opacity: eff.climateOn ? 0.25 : 0.08 }}
          />

          <div className="relative z-20 flex flex-wrap items-center justify-center gap-2 mb-2">
            <span
              className="inline-flex items-center gap-1.5 px-3 py-1 rounded-full text-xs font-semibold border tabular"
              style={{
                background: eff.climateOn ? `color-mix(in srgb, ${climateColor} 20%, #0d131f)` : "rgba(255,255,255,0.06)",
                borderColor: eff.climateOn ? `color-mix(in srgb, ${climateColor} 50%, transparent)` : "rgba(255,255,255,0.12)",
                color: eff.climateOn ? climateColor : "#cbd5e1",
              }}
            >
              <Thermometer className="w-3.5 h-3.5" />
              Kabine {eff.insideTemp.toFixed(1).replace(".", ",")}°
              {eff.climateOn ? ` → Mål ${eff.driverTemp.toFixed(1).replace(".", ",")}°` : " · Klima slukket"}
            </span>
            {eff.defrostOn && (
              <span className="inline-flex items-center gap-1 px-2.5 py-1 rounded-full text-xs font-semibold bg-orange-500/20 text-orange-300 border border-orange-400/45">
                <Flame className="w-3.5 h-3.5 animate-pulse" /> Max Afrimning
              </span>
            )}
          </div>

          <div className="relative z-10 w-full max-w-[265px] aspect-[9/16] max-h-[385px] flex items-center justify-center">
            {cabinUrl && !failedUrls[cabinUrl] ? (
              <img
                src={cabinUrl}
                alt={`${vehicle.name} kabine`}
                onError={() => markFailed(cabinUrl)}
                className="w-full h-full object-contain select-none drop-shadow-[0_14px_24px_rgba(0,0,0,0.6)]"
              />
            ) : (
              <div className="text-xs text-slate-400">Kabinebillede ikke fundet</div>
            )}

            <svg viewBox="0 0 220 390" className="absolute inset-0 w-full h-full pointer-events-none z-10" aria-hidden="true">
              {eff.climateOn && (
                <g>
                  {[68, 92, 128, 152].map((x, idx) => (
                    <path
                      key={x}
                      d={`M ${x} 122 Q ${x + (idx % 2 === 0 ? -9 : 9)} 185 ${x} 262`}
                      fill="none"
                      stroke={climateColor}
                      strokeWidth={eff.defrostOn ? 3.2 : 2.4}
                      strokeLinecap="round"
                      className="ev-anim-airflow"
                      style={{ animationDelay: `${idx * 0.24}s` }}
                    />
                  ))}
                </g>
              )}
              {eff.defrostOn && (
                <g>
                  {[92, 102, 112].map((y) => (
                    <path key={y} d={`M 54 ${y} Q 110 ${y - 8} 166 ${y}`} fill="none" stroke="#fb923c" strokeWidth="2.2" strokeLinecap="round" className="ev-anim-breathe" />
                  ))}
                </g>
              )}
            </svg>

            <button
              type="button"
              disabled={!vehicle.supports_commands || !onSteeringClick}
              onClick={() => onSteeringClick?.(!eff.steeringHeater)}
              title="Ratvarme"
              className="ev-press absolute z-20 w-9 h-9 -translate-x-1/2 -translate-y-1/2 rounded-full border flex items-center justify-center backdrop-blur-sm transition-all"
              style={{
                left: "35%",
                top: "37%",
                background: eff.steeringHeater ? "rgba(249,115,22,0.82)" : "rgba(15,23,42,0.72)",
                borderColor: eff.steeringHeater ? "#fdba74" : "rgba(255,255,255,0.25)",
                boxShadow: eff.steeringHeater ? "0 0 18px rgba(249,115,22,0.75)" : undefined,
              }}
            >
              <Flame className={`w-4 h-4 ${eff.steeringHeater ? "text-white" : "text-slate-300"}`} />
            </button>

            {(
              [
                { key: "fl", left: "36%", top: "49%", lvl: eff.seatFL, label: "Fører" },
                { key: "fr", left: "64%", top: "49%", lvl: eff.seatFR, label: "Passager" },
                { key: "rl", left: "35%", top: "67%", lvl: eff.seatRL, label: "Bag V" },
                { key: "rc", left: "50%", top: "68%", lvl: eff.seatRC, label: "Bag M" },
                { key: "rr", left: "65%", top: "67%", lvl: eff.seatRR, label: "Bag H" },
              ] as const
            ).map((s) => (
              <button
                key={s.key}
                type="button"
                disabled={!vehicle.supports_commands || !onSeatClick}
                onClick={() => onSeatClick?.(s.key, (s.lvl + 1) % 4)}
                title={`${s.label} sædevarme (${s.lvl === 0 ? "Fra" : `Trin ${s.lvl}`})`}
                className="ev-press absolute z-20 -translate-x-1/2 -translate-y-1/2 px-2 py-1 rounded-full border text-[11px] font-bold backdrop-blur-sm flex items-center gap-0.5 transition-all tabular"
                style={{
                  left: s.left,
                  top: s.top,
                  background: s.lvl > 0 ? heatBadgeColor(s.lvl) : "rgba(15,23,42,0.76)",
                  borderColor: s.lvl > 0 ? "#fed7aa" : "rgba(255,255,255,0.22)",
                  color: s.lvl > 0 ? "#ffffff" : "#cbd5e1",
                  boxShadow: s.lvl > 0 ? `0 0 16px ${heatBadgeColor(s.lvl)}` : undefined,
                }}
              >
                <Flame className="w-3 h-3" />
                <span>{s.lvl > 0 ? s.lvl : "–"}</span>
              </button>
            ))}
          </div>

          <p className="relative z-10 text-[10px] text-slate-400 mt-2 text-center">
            Tryk direkte på sæderne (trin 1–3) eller rattet for at styre varme
          </p>
        </div>
      )}

      {/* === VISNING 4: FOTOREALISTISK TOP-DOWN DÆKTRYK (TPMS) === */}
      {viewMode === "tpms" && (
        <div className="relative px-2 sm:px-3 py-4 flex flex-col items-center justify-center overflow-hidden">
          <div className="relative z-10 w-full max-w-[540px] grid grid-cols-[minmax(0,1fr)_minmax(130px,180px)_minmax(0,1fr)] sm:grid-cols-[minmax(96px,1fr)_minmax(175px,205px)_minmax(96px,1fr)] items-center gap-1.5 sm:gap-4">
            <div className="flex flex-col justify-between h-full py-6 gap-6 items-end text-right min-w-0">
              <TpmsTag pos="V. for" fullPos="Venstre for" val={details.tpms_fl} warn={details.tpms_warn_fl} align="right" />
              <div className="text-[10px] font-semibold" style={{ color: eff.doorFL || eff.doorRL ? "var(--warn)" : "#64748b" }}>
                {[eff.doorFL && "Førerdør åben", eff.doorRL && "Bagdør V åben"].filter(Boolean).join(" · ") || "Venstre lukket"}
              </div>
              <TpmsTag pos="V. bag" fullPos="Venstre bag" val={details.tpms_rl} warn={details.tpms_warn_rl} align="right" />
            </div>

            <div className="flex flex-col items-center min-w-0">
              <div className="relative w-full max-w-[168px] sm:max-w-[192px]">
                {topUrl && !failedUrls[topUrl] ? (
                  <img
                    src={topUrl}
                    alt={`${vehicle.name} ovenfra`}
                    onError={() => markFailed(topUrl)}
                    className="w-full h-auto object-contain select-none drop-shadow-[0_14px_24px_rgba(0,0,0,0.6)]"
                  />
                ) : (
                  <Car className="w-24 h-24 mx-auto text-slate-500 opacity-50" />
                )}
              </div>
            </div>

            <div className="flex flex-col justify-between h-full py-6 gap-6 items-start text-left min-w-0">
              <TpmsTag pos="H. for" fullPos="Højre for" val={details.tpms_fr} warn={details.tpms_warn_fr} align="left" />
              <div className="text-[10px] font-semibold" style={{ color: eff.doorFR || eff.doorRR ? "var(--warn)" : "#64748b" }}>
                {[eff.doorFR && "Passagerdør åben", eff.doorRR && "Bagdør H åben"].filter(Boolean).join(" · ") || "Højre lukket"}
              </div>
              <TpmsTag pos="H. bag" fullPos="Højre bag" val={details.tpms_rr} warn={details.tpms_warn_rr} align="left" />
            </div>
          </div>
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
      className={`px-2 sm:px-2.5 py-1.5 rounded-xl bg-white/5 border border-white/10 max-w-full ${
        align === "right" ? "text-right" : "text-left"
      }`}
    >
      <div className="text-[9px] sm:text-[10px] text-slate-400 leading-tight truncate">
        <span className="sm:hidden">{pos}</span>
        <span className="hidden sm:inline">{fullPos || pos}</span>
      </div>
      <div className="text-xs sm:text-sm font-bold tabular mt-0.5 whitespace-nowrap text-white">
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
  armedSeconds = 0,
  armedToken = 0,
  busy,
  tone,
  onClick,
}: {
  icon: typeof Lock;
  label: string;
  active: boolean;
  armed?: boolean;
  armedSeconds?: number;
  armedToken?: number;
  busy?: boolean;
  tone: string;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      disabled={busy}
      onClick={onClick}
      className={`ev-press relative overflow-hidden px-2.5 py-1.5 rounded-full text-[11px] font-semibold border inline-flex items-center gap-1.5 min-h-[32px] transition-colors ${
        armed ? "ev-armed" : ""
      }`}
      style={{
        background: armed
          ? "var(--warn-soft)"
          : active
            ? `color-mix(in srgb, ${tone} 18%, #0d131f)`
            : "rgba(255,255,255,0.06)",
        borderColor: armed
          ? "var(--warn)"
          : active
            ? `color-mix(in srgb, ${tone} 55%, transparent)`
            : "rgba(255,255,255,0.14)",
        color: armed ? "var(--warn)" : active ? tone : "#cbd5e1",
      }}
    >
      <Icon className={`w-3.5 h-3.5 ${busy ? "animate-spin" : ""}`} />
      <span>{busy ? "Sender…" : label}</span>
      {armed && armedSeconds > 0 && (
        <span className="px-1.5 py-0.2 rounded-full bg-[var(--warn)] text-[#090e16] text-[10px] font-extrabold tabular leading-tight">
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
