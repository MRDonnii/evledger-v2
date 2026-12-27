import { useEffect, useRef, useState } from "react";
import * as THREE from "three";
import { OrbitControls } from "three/examples/jsm/controls/OrbitControls.js";
import { RoomEnvironment } from "three/examples/jsm/environments/RoomEnvironment.js";
import { GLTFLoader } from "three/examples/jsm/loaders/GLTFLoader.js";
import { DRACOLoader } from "three/examples/jsm/loaders/DRACOLoader.js";
import { MeshoptDecoder } from "three/examples/jsm/libs/meshopt_decoder.module.js";
import { Box, CheckCircle2, ExternalLink, Loader2, RotateCcw, Sparkles, Trash2, Upload } from "lucide-react";
import { api } from "../api/client";

export type CameraPreset = "front_left" | "rear_left" | "front_right" | "rear_right" | "top";

export interface Tesla3DState {
  vehicleId: string;
  bodyColor: string;
  locked: boolean;
  doorFL: boolean;
  doorFR: boolean;
  doorRL: boolean;
  doorRR: boolean;
  winFL: boolean;
  winFR: boolean;
  winRL: boolean;
  winRR: boolean;
  frunkOpen: boolean;
  trunkOpen: boolean;
  chargePortOpen: boolean;
  isPlugged: boolean;
  isCharging: boolean;
  climateOn: boolean;
  defrostOn: boolean;
  isCooling: boolean;
  sentryOn: boolean;
  seatFL: number;
  seatFR: number;
  seatRL: number;
  seatRC: number;
  seatRR: number;
  steeringHeater: boolean;
  flashing: boolean;
  honking: boolean;
}

interface Model3DInfo {
  exists: boolean;
  size?: number;
  updated_at?: string;
  model_url?: string;
  has_meta?: boolean;
  meta_url?: string;
  has_studio?: boolean;
  studio_url?: string;
}

interface UnrealSidecar {
  hidden_nodes?: string[];
  lights?: Record<string, { on?: string[]; off?: string[] }>;
  closures?: Record<string, string[]>;
  additive_materials?: string[];
}

interface Props {
  state: Tesla3DState;
  cameraPreset: CameraPreset;
  cameraTrigger: number;
  fallbackImageUrl?: string | null;
  canUploadModel?: boolean;
  onModelToast?: (msg: string, isError?: boolean) => void;
  onCustomModelChange?: (hasCustom: boolean) => void;
}

// Koordinater fra Tesla-app / tesla-model-extractor: snude mod -Z, venstre/førerside er -X, gulv Y = 0
const CAMERA_PRESETS: Record<CameraPreset, { pos: [number, number, number]; target: [number, number, number] }> = {
  front_left: { pos: [-3.35, 1.4, -3.65], target: [0, 0.56, -0.04] },
  rear_left: { pos: [-3.65, 1.58, 4.05], target: [0, 0.62, 0.12] },
  front_right: { pos: [3.35, 1.4, -3.65], target: [0, 0.56, -0.04] },
  rear_right: { pos: [3.65, 1.58, 4.05], target: [0, 0.62, 0.12] },
  top: { pos: [0.04, 5.45, 0.35], target: [0, 0.42, 0] },
};

function isObjectVisible(obj: THREE.Object3D): boolean {
  let cur: THREE.Object3D | null = obj;
  while (cur) {
    if (!cur.visible) return false;
    cur = cur.parent;
  }
  return true;
}

function computeVisibleCarBox(root: THREE.Object3D): THREE.Box3 {
  root.updateMatrixWorld(true);
  const box = new THREE.Box3();
  const tmp = new THREE.Box3();
  root.traverse((obj) => {
    const mesh = obj as THREE.Mesh;
    if (!mesh.isMesh || !mesh.geometry || !isObjectVisible(obj)) return;
    if (/projection|floor|shadow|marker|anchor|beam/i.test(obj.name)) return;
    mesh.geometry.computeBoundingBox();
    if (!mesh.geometry.boundingBox) return;
    tmp.copy(mesh.geometry.boundingBox).applyMatrix4(mesh.matrixWorld);
    if (!tmp.isEmpty()) box.union(tmp);
  });
  return box;
}

type ClosureChannel =
  | "frunk"
  | "trunk"
  | "charge_port"
  | "door_fl"
  | "door_fr"
  | "door_rl"
  | "door_rr"
  | "window_fl"
  | "window_fr"
  | "window_rl"
  | "window_rr"
  | "mirrors";

const CLOSURE_PATTERNS: Record<ClosureChannel, RegExp[]> = {
  frunk: [/^hoodanimation$/i, /^hood$/i, /^(hood|frunk)/i, /frunk|hood/i],
  trunk: [/^trunkanimation$/i, /^trunk$/i, /^(trunk|liftgate)/i, /trunk|liftgate|boot/i],
  charge_port: [/^chargeportanimation$/i, /^chargecapanimation$/i, /^charge_?(cap|port)/i, /charge.?port|charge.?cap/i],
  door_fl: [/^lfdooranimation$/i, /^door_lf$/i, /^lfdoor$/i, /(lf|fl|front_?left|left_?front).*door|door.*(lf|fl|front_?left)/i],
  door_fr: [/^rfdooranimation$/i, /^door_rf$/i, /^rfdoor$/i, /(rf|fr|front_?right|right_?front).*door|door.*(rf|fr|front_?right)/i],
  door_rl: [/^lrdooranimation$/i, /^door_lr$/i, /^lrdoor$/i, /(lr|rl|rear_?left|left_?rear).*door|door.*(lr|rl|rear_?left)/i],
  door_rr: [/^rrdooranimation$/i, /^door_rr$/i, /^rrdoor$/i, /(rr|rear_?right|right_?rear).*door|door.*(rr|rear_?right)/i],
  window_fl: [/^lfwindowanimation$/i, /^window_lf$/i, /^lfwindow$/i, /(lf|fl|front_?left).*(win|glass)|(win|glass).*(lf|fl)/i],
  window_fr: [/^rfwindowanimation$/i, /^window_rf$/i, /^rfwindow$/i, /(rf|fr|front_?right).*(win|glass)|(win|glass).*(rf|fr)/i],
  window_rl: [/^lrwindowanimation$/i, /^window_lr$/i, /^lrwindow$/i, /(lr|rl|rear_?left).*(win|glass)|(win|glass).*(lr|rl)/i],
  window_rr: [/^rrwindowanimation$/i, /^window_rr$/i, /^rrwindow$/i, /(rr|rear_?right).*(win|glass)|(win|glass).*rr/i],
  mirrors: [/mirror.*fold|fold.*mirror|^mirror/i],
};

function matchClipChannel(clipName: string, sidecar?: UnrealSidecar | null): ClosureChannel | null {
  if (sidecar?.closures) {
    for (const [ch, names] of Object.entries(sidecar.closures)) {
      if (names?.some((n) => n.toLowerCase() === clipName.toLowerCase())) {
        return ch as ClosureChannel;
      }
    }
  }
  const channels = Object.keys(CLOSURE_PATTERNS) as ClosureChannel[];
  for (const ch of channels) {
    if (CLOSURE_PATTERNS[ch].some((rx) => rx.test(clipName))) {
      return ch;
    }
  }
  return null;
}

function makeContactShadowTexture(): THREE.CanvasTexture {
  const canvas = document.createElement("canvas");
  canvas.width = 512;
  canvas.height = 512;
  const ctx = canvas.getContext("2d")!;
  const grad = ctx.createRadialGradient(256, 256, 30, 256, 256, 246);
  grad.addColorStop(0, "rgba(0,0,0,0.86)");
  grad.addColorStop(0.55, "rgba(0,0,0,0.48)");
  grad.addColorStop(0.86, "rgba(0,0,0,0.10)");
  grad.addColorStop(1, "rgba(0,0,0,0)");
  ctx.fillStyle = grad;
  ctx.fillRect(0, 0, 512, 512);
  return new THREE.CanvasTexture(canvas);
}

function makeStudioFloorTexture(): THREE.CanvasTexture {
  const canvas = document.createElement("canvas");
  canvas.width = 512;
  canvas.height = 512;
  const ctx = canvas.getContext("2d")!;
  const grad = ctx.createRadialGradient(256, 256, 16, 256, 256, 256);
  grad.addColorStop(0, "rgba(56,189,248,0.08)");
  grad.addColorStop(0.45, "rgba(30,41,59,0.20)");
  grad.addColorStop(1, "rgba(13,19,31,0)");
  ctx.fillStyle = grad;
  ctx.fillRect(0, 0, 512, 512);
  return new THREE.CanvasTexture(canvas);
}

interface ClipBinding {
  channel: ClosureChannel;
  action: THREE.AnimationAction;
  duration: number;
  progress: number;
}

interface PivotFallback {
  obj: THREE.Object3D;
  axis: "x" | "y" | "z";
  base: number;
  delta: number;
  progress: number;
  channel: ClosureChannel;
}

export function Tesla3DViewer({
  state,
  cameraPreset,
  cameraTrigger,
  fallbackImageUrl,
  canUploadModel = false,
  onModelToast,
  onCustomModelChange,
}: Props) {
  const hostRef = useRef<HTMLDivElement>(null);
  const stateRef = useRef<Tesla3DState>(state);
  stateRef.current = state;

  const camGoalRef = useRef<{ pos: THREE.Vector3; target: THREE.Vector3; active: boolean }>({
    pos: new THREE.Vector3(...CAMERA_PRESETS.front_left.pos),
    target: new THREE.Vector3(...CAMERA_PRESETS.front_left.target),
    active: false,
  });

  const [modelInfo, setModelInfo] = useState<Model3DInfo | null>(null);
  const [checkingInfo, setCheckingInfo] = useState(true);
  const [loadingScene, setLoadingScene] = useState(false);
  const [clipCount, setClipCount] = useState(0);
  const [uploading, setUploading] = useState(false);
  const [dragOver, setDragOver] = useState(false);
  const [loadError, setLoadError] = useState<string | null>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);

  // Hent metadata om bilens officielle Tesla-app 3D-model (aldrig 404 i konsollen)
  const refreshModelInfo = async () => {
    setCheckingInfo(true);
    try {
      const info = await api.getVehicleModel3D(state.vehicleId);
      setModelInfo(info);
      onCustomModelChange?.(Boolean(info.exists));
    } catch {
      setModelInfo({ exists: false });
      onCustomModelChange?.(false);
    } finally {
      setCheckingInfo(false);
    }
  };

  useEffect(() => {
    void refreshModelInfo();
  }, [state.vehicleId]);

  useEffect(() => {
    if (cameraTrigger <= 0) return;
    const p = CAMERA_PRESETS[cameraPreset];
    camGoalRef.current = {
      pos: new THREE.Vector3(...p.pos),
      target: new THREE.Vector3(...p.target),
      active: true,
    };
  }, [cameraPreset, cameraTrigger]);

  // Byg WebGL-scenen KUN når en ægte .glb 3D-model fra Tesla-appen er uploadet!
  useEffect(() => {
    if (!modelInfo?.exists || !modelInfo.model_url) return;
    const container = hostRef.current;
    if (!container) return;

    setLoadingScene(true);
    setLoadError(null);
    setClipCount(0);

    let renderer: THREE.WebGLRenderer;
    try {
      renderer = new THREE.WebGLRenderer({ antialias: true, alpha: true, powerPreference: "high-performance" });
    } catch {
      setLoadingScene(false);
      setLoadError("WebGL er ikke tilgængelig i denne browser.");
      return;
    }

    const w = Math.max(container.clientWidth, 320);
    const h = Math.max(container.clientHeight, 260);
    renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2));
    renderer.setSize(w, h);
    renderer.outputColorSpace = THREE.SRGBColorSpace;
    renderer.toneMapping = THREE.ACESFilmicToneMapping;
    renderer.toneMappingExposure = 0.96;
    container.innerHTML = "";
    container.appendChild(renderer.domElement);

    const scene = new THREE.Scene();
    const pmrem = new THREE.PMREMGenerator(renderer);
    const defaultEnvRT = pmrem.fromScene(new RoomEnvironment(), 0.04);
    scene.environment = defaultEnvRT.texture;
    let studioEnvRT: THREE.WebGLRenderTarget | null = null;

    const camera = new THREE.PerspectiveCamera(35, w / h, 0.08, 60);
    camera.position.set(...CAMERA_PRESETS.front_left.pos);

    const controls = new OrbitControls(camera, renderer.domElement);
    controls.target.set(...CAMERA_PRESETS.front_left.target);
    controls.enableDamping = true;
    controls.dampingFactor = 0.07;
    controls.enablePan = false;
    controls.minDistance = 2.6;
    controls.maxDistance = 8.5;
    controls.maxPolarAngle = Math.PI / 2 - 0.04;
    controls.minPolarAngle = 0.14;
    controls.addEventListener("start", () => {
      camGoalRef.current.active = false;
    });

    // Studio-belysning (blødt toplys + rim-lys der fremhæver Stealth Grey-linjerne og fælgene)
    const hemi = new THREE.HemisphereLight(0xeef5ff, 0x1e293b, 0.72);
    scene.add(hemi);
    const keyLight = new THREE.DirectionalLight(0xffffff, 1.05);
    keyLight.position.set(-4.5, 7.5, -4.5);
    scene.add(keyLight);
    const fillLight = new THREE.DirectionalLight(0xcbe2ff, 0.75);
    fillLight.position.set(5.0, 4.2, 4.5);
    scene.add(fillLight);
    const wheelLight = new THREE.DirectionalLight(0x94a3b8, 0.55);
    wheelLight.position.set(-5.0, 1.0, 0.5);
    scene.add(wheelLight);

    // Blød studio-gulvskygge under hjulene
    const floorTex = makeStudioFloorTexture();
    const floorMat = new THREE.MeshBasicMaterial({ map: floorTex, transparent: true, depthWrite: false });
    const floorDisk = new THREE.Mesh(new THREE.CircleGeometry(4.4, 64), floorMat);
    floorDisk.rotation.x = -Math.PI / 2;
    floorDisk.position.y = 0.001;
    scene.add(floorDisk);

    const shadowTex = makeContactShadowTexture();
    const shadowMat = new THREE.MeshBasicMaterial({ map: shadowTex, transparent: true, depthWrite: false, opacity: 0.9 });
    const shadowPlane = new THREE.Mesh(new THREE.PlaneGeometry(2.65, 5.2), shadowMat);
    shadowPlane.rotation.x = -Math.PI / 2;
    shadowPlane.position.set(0, 0.003, 0);
    scene.add(shadowPlane);

    // Subtile 3D-effekter oven på den rigtige Tesla-model (klima-luftstrøm, lade-glød, Sentry 360° ring)
    const climateGroup = new THREE.Group();
    const climateStreams: { mesh: THREE.Mesh; phase: number; speed: number }[] = [];
    for (let i = 0; i < 6; i++) {
      const side = i % 2 === 0 ? -0.34 : 0.34;
      const row = Math.floor(i / 2);
      const curve = new THREE.CatmullRomCurve3([
        new THREE.Vector3(side, 0.78, -0.55 + row * 0.48),
        new THREE.Vector3(side * 0.8, 1.06, -0.25 + row * 0.48),
        new THREE.Vector3(side * 0.65, 1.24, 0.1 + row * 0.48),
      ]);
      const mat = new THREE.MeshBasicMaterial({
        color: 0xf97316,
        transparent: true,
        opacity: 0.42,
        blending: THREE.AdditiveBlending,
        depthWrite: false,
      });
      const tube = new THREE.Mesh(new THREE.TubeGeometry(curve, 18, 0.024, 8, false), mat);
      climateGroup.add(tube);
      climateStreams.push({ mesh: tube, phase: i * 0.9, speed: 2.4 + (i % 3) * 0.4 });
    }
    climateGroup.visible = false;
    scene.add(climateGroup);

    const chargeGlowMat = new THREE.MeshBasicMaterial({
      color: 0x22c55e,
      transparent: true,
      opacity: 0.85,
      blending: THREE.AdditiveBlending,
      depthWrite: false,
    });
    const chargeGlow = new THREE.Mesh(new THREE.SphereGeometry(0.026, 14, 14), chargeGlowMat);
    chargeGlow.position.set(-0.91, 0.83, 1.88);
    chargeGlow.visible = false;
    scene.add(chargeGlow);
    const chargeLight = new THREE.PointLight(0x22c55e, 0, 1.4);
    chargeLight.position.set(-1.05, 0.85, 1.88);
    scene.add(chargeLight);

    const sentryGroup = new THREE.Group();
    const sentryRing = new THREE.Mesh(
      new THREE.RingGeometry(2.65, 2.74, 72),
      new THREE.MeshBasicMaterial({ color: 0xef4444, transparent: true, opacity: 0.42, side: THREE.DoubleSide, depthWrite: false }),
    );
    sentryRing.rotation.x = -Math.PI / 2;
    sentryRing.position.y = 0.014;
    sentryGroup.add(sentryRing);
    const sentrySweep = new THREE.Mesh(
      new THREE.RingGeometry(1.75, 2.72, 48, 1, 0, Math.PI / 3),
      new THREE.MeshBasicMaterial({ color: 0xef4444, transparent: true, opacity: 0.24, side: THREE.DoubleSide, depthWrite: false }),
    );
    sentrySweep.rotation.x = -Math.PI / 2;
    sentrySweep.position.y = 0.016;
    sentryGroup.add(sentrySweep);
    sentryGroup.visible = false;
    scene.add(sentryGroup);

    // Indlæs evt. officielt Tesla studio_panorama.png for 100 % ægte Tesla-app refleksioner
    let cancelled = false;
    if (modelInfo.has_studio && modelInfo.studio_url) {
      new THREE.TextureLoader().load(
        modelInfo.studio_url,
        (tex) => {
          if (cancelled) {
            tex.dispose();
            return;
          }
          tex.mapping = THREE.EquirectangularReflectionMapping;
          tex.colorSpace = THREE.SRGBColorSpace;
          studioEnvRT = pmrem.fromEquirectangular(tex);
          scene.environment = studioEnvRT.texture;
          renderer.toneMappingExposure = 0.86;
          tex.dispose();
        },
        undefined,
        () => {},
      );
    }

    let mixer: THREE.AnimationMixer | null = null;
    const clipBindings: ClipBinding[] = [];
    const pivotFallbacks: PivotFallback[] = [];
    const nodeMap = new Map<string, THREE.Object3D>();
    let lightGroups: Record<string, { on: THREE.Object3D[]; off: THREE.Object3D[] }> = {};
    let fallbackHeadlights: THREE.Object3D[] = [];
    let defrostNodes: THREE.Object3D[] = [];

    const loader = new GLTFLoader();
    const draco = new DRACOLoader();
    draco.setDecoderPath("/assets/");
    loader.setDRACOLoader(draco);
    loader.setMeshoptDecoder(MeshoptDecoder);

    const loadAll = async () => {
      let sidecar: UnrealSidecar | null = null;
      if (modelInfo.has_meta && modelInfo.meta_url) {
        try {
          const r = await fetch(modelInfo.meta_url, { credentials: "include" });
          if (r.ok) sidecar = (await r.json()) as UnrealSidecar;
        } catch {
          sidecar = null;
        }
      }
      if (cancelled) return;

      loader.load(
        modelInfo.model_url!,
        (gltf) => {
          if (cancelled) return;
          const root = gltf.scene;

          // Skjul noder som tesla-model-extractor markerede med extras.visible = false eller hidden_nodes
          const hiddenSet = new Set((sidecar?.hidden_nodes ?? []).map((n) => n.toLowerCase()));
          const additiveSet = new Set((sidecar?.additive_materials ?? []).map((n) => n.toLowerCase()));

          root.traverse((obj) => {
            if (obj.name) nodeMap.set(obj.name, obj);
            if (obj.userData && obj.userData.visible === false) {
              obj.visible = false;
            }
            if (obj.name && hiddenSet.has(obj.name.toLowerCase())) {
              obj.visible = false;
            }
            const mesh = obj as THREE.Mesh;
            if (mesh.isMesh && mesh.material) {
              const mats = Array.isArray(mesh.material) ? mesh.material : [mesh.material];
              for (const m of mats) {
                if (
                  m.userData?.godot_blend_mode === "add" ||
                  (m.name && additiveSet.has(m.name.toLowerCase()))
                ) {
                  m.blending = THREE.AdditiveBlending;
                  m.depthWrite = false;
                  m.transparent = true;
                }
              }
            }
          });

          // Normalisér placering og skala UDELUKKENDE ud fra synlige bil-meshes
          // (ignorerer skjulte lys-projektioner som ellers er 20+ meter lange og krymper bilen!)
          const box = computeVisibleCarBox(root);
          if (!box.isEmpty()) {
            const size = new THREE.Vector3();
            const center = new THREE.Vector3();
            box.getSize(size);
            box.getCenter(center);
            const maxDim = Math.max(size.x, size.y, size.z, 0.01);
            const scale = maxDim < 3.8 || maxDim > 5.8 ? 4.72 / maxDim : 1.0;
            root.scale.setScalar(scale);
            root.position.set(-center.x * scale, -box.min.y * scale, -center.z * scale);
          }
          scene.add(root);

          // Find officielle Tesla defrost-ruder (Defrost_Front / Defrost_Rear)
          defrostNodes = ["Defrost_Front", "Defrost_Rear"]
            .map((n) => nodeMap.get(n))
            .filter((o): o is THREE.Object3D => !!o);
          defrostNodes.forEach((o) => {
            o.visible = false;
          });

          // Opdater lygtegrupper fra unreal.json (eller find forlygter via navn)
          if (sidecar?.lights) {
            for (const [k, g] of Object.entries(sidecar.lights)) {
              const onObjs = (g.on ?? []).map((n) => nodeMap.get(n)).filter((o): o is THREE.Object3D => !!o);
              const offObjs = (g.off ?? []).map((n) => nodeMap.get(n)).filter((o): o is THREE.Object3D => !!o);
              lightGroups[k] = { on: onObjs, off: offObjs };
              onObjs.forEach((o) => {
                o.visible = false;
              });
              offObjs.forEach((o) => {
                o.visible = true;
              });
            }
          } else {
            root.traverse((obj) => {
              if (/headlight.*beam|drl|highbeam/i.test(obj.name)) {
                fallbackHeadlights.push(obj);
                obj.visible = false;
              }
            });
          }

          // Bind officielle glTF AnimationClips fra Tesla-appen (AnimationMixer)
          if (gltf.animations && gltf.animations.length > 0) {
            mixer = new THREE.AnimationMixer(root);
            for (const clip of gltf.animations) {
              const ch = matchClipChannel(clip.name, sidecar);
              if (!ch) continue;
              const action = mixer.clipAction(clip);
              action.setLoop(THREE.LoopOnce, 1);
              action.clampWhenFinished = true;
              action.play();
              action.paused = true;
              action.time = 0;
              clipBindings.push({
                channel: ch,
                action,
                duration: Math.max(clip.duration, 0.001),
                progress: 0,
              });
            }
            mixer.update(0);
            setClipCount(clipBindings.length);
          }

          // Fallback for generiske .glb-modeller uden glTF-animationer (roter navngivne pivoter)
          if (clipBindings.length === 0) {
            root.traverse((obj) => {
              const n = obj.name.toLowerCase();
              if (!n) return;
              const addP = (channel: ClosureChannel, axis: "x" | "y" | "z", delta: number) => {
                if (pivotFallbacks.some((p) => p.channel === channel)) return;
                pivotFallbacks.push({ obj, axis, base: obj.rotation[axis], delta, progress: 0, channel });
              };
              if (/(door_fl|fl_door|lf_door|front_left_door)/.test(n)) addP("door_fl", "y", -1.0);
              else if (/(door_fr|fr_door|rf_door|front_right_door)/.test(n)) addP("door_fr", "y", 1.0);
              else if (/(door_rl|rl_door|lr_door|rear_left_door)/.test(n)) addP("door_rl", "y", -0.92);
              else if (/(door_rr|rr_door|rear_right_door)/.test(n)) addP("door_rr", "y", 0.92);
              else if (/(frunk|hood)/.test(n)) addP("frunk", "x", 0.72);
              else if (/(trunk|tailgate|boot)/.test(n)) addP("trunk", "x", -1.1);
              else if (/charge_?port/.test(n)) addP("charge_port", "z", 0.9);
            });
          }

          setLoadingScene(false);
        },
        undefined,
        (err) => {
          if (cancelled) return;
          setLoadingScene(false);
          setLoadError(`Kunne ikke indlæse 3D-modellen: ${err instanceof Error ? err.message : "ugyldig .glb"}`);
        },
      );
    };

    void loadAll();

    const channelTarget = (ch: ClosureChannel, s: Tesla3DState): number => {
      switch (ch) {
        case "frunk":
          return s.frunkOpen ? 1 : 0;
        case "trunk":
          return s.trunkOpen ? 1 : 0;
        case "charge_port":
          return s.chargePortOpen || s.isPlugged || s.isCharging ? 1 : 0;
        case "door_fl":
          return s.doorFL ? 1 : 0;
        case "door_fr":
          return s.doorFR ? 1 : 0;
        case "door_rl":
          return s.doorRL ? 1 : 0;
        case "door_rr":
          return s.doorRR ? 1 : 0;
        case "window_fl":
          return s.winFL ? 1 : 0;
        case "window_fr":
          return s.winFR ? 1 : 0;
        case "window_rl":
          return s.winRL ? 1 : 0;
        case "window_rr":
          return s.winRR ? 1 : 0;
        case "mirrors":
          return s.locked ? 1 : 0;
      }
    };

    let rafId = 0;
    const clock = new THREE.Clock();

    const animate = () => {
      rafId = window.requestAnimationFrame(animate);
      const dt = Math.min(clock.getDelta(), 0.05);
      const elapsed = clock.elapsedTime;
      const s = stateRef.current;

      // 1. Afspil alle officielle Tesla-app glTF-animationer glidende og uafhængigt
      if (mixer && clipBindings.length > 0) {
        let dirty = false;
        for (const b of clipBindings) {
          const tgt = channelTarget(b.channel, s);
          if (Math.abs(b.progress - tgt) > 0.0008) {
            const step = dt * 2.1;
            b.progress = tgt > b.progress ? Math.min(tgt, b.progress + step) : Math.max(tgt, b.progress - step);
            b.action.time = b.progress * b.duration;
            dirty = true;
          }
        }
        if (dirty) mixer.update(0);
      } else if (pivotFallbacks.length > 0) {
        for (const p of pivotFallbacks) {
          const tgt = channelTarget(p.channel, s);
          p.progress += (tgt - p.progress) * Math.min(1, dt * 6);
          p.obj.rotation[p.axis] = p.base + p.delta * p.progress;
        }
      }

      // 2. Forlygte-blink & DRL
      const flashBlink = s.flashing && Math.sin(elapsed * 22) > -0.1;
      const drlActive = flashBlink || s.climateOn || s.isCharging || !s.locked;
      if (Object.keys(lightGroups).length > 0) {
        const onSet = new Set<THREE.Object3D>();
        const offHideSet = new Set<THREE.Object3D>();
        for (const [name, g] of Object.entries(lightGroups)) {
          const active =
            (name === "headlights" && flashBlink) ||
            (name === "drl" && drlActive) ||
            (name === "parking" && s.isCharging);
          if (active) {
            g.on.forEach((o) => onSet.add(o));
            g.off.forEach((o) => offHideSet.add(o));
          }
        }
        for (const g of Object.values(lightGroups)) {
          g.on.forEach((o) => {
            o.visible = onSet.has(o);
          });
          g.off.forEach((o) => {
            o.visible = !offHideSet.has(o);
          });
        }
      } else if (fallbackHeadlights.length > 0) {
        fallbackHeadlights.forEach((o) => {
          o.visible = flashBlink;
        });
      }

      // 2b. Teslas officielle forrude-/bagrude-afrimning (Defrost_Front / Defrost_Rear)
      if (defrostNodes.length > 0) {
        defrostNodes.forEach((o) => {
          o.visible = s.defrostOn;
        });
      }

      // 3. Klima-luftstrøm, lade-puls & Sentry 360° radar
      climateGroup.visible = s.climateOn || s.defrostOn;
      if (climateGroup.visible) {
        const col = s.defrostOn ? 0xf97316 : s.isCooling ? 0x38bdf8 : 0xfb923c;
        for (const cs of climateStreams) {
          const m = cs.mesh.material as THREE.MeshBasicMaterial;
          m.color.setHex(col);
          m.opacity = 0.22 + 0.25 * (0.5 + 0.5 * Math.sin(elapsed * cs.speed + cs.phase));
          cs.mesh.position.y = Math.sin(elapsed * 2.1 + cs.phase) * 0.04;
        }
      }

      chargeGlow.visible = s.isCharging || s.isPlugged;
      if (chargeGlow.visible) {
        const pulse = 0.5 + 0.5 * Math.sin(elapsed * 4.5);
        chargeGlowMat.color.setHex(s.isCharging ? 0x22c55e : 0x38bdf8);
        chargeGlowMat.opacity = s.isCharging ? 0.45 + 0.5 * pulse : 0.45;
        chargeLight.color.setHex(s.isCharging ? 0x22c55e : 0x38bdf8);
        chargeLight.intensity = s.isCharging ? 0.6 + 1.2 * pulse : 0.45;
      } else {
        chargeLight.intensity = 0;
      }

      sentryGroup.visible = s.sentryOn;
      if (s.sentryOn) {
        sentrySweep.rotation.z = -elapsed * 1.45;
      }

      // 4. Glidende kameraskift ved klik på Front/Bag/Højre/Top
      if (camGoalRef.current.active) {
        camera.position.lerp(camGoalRef.current.pos, Math.min(1, dt * 5.2));
        controls.target.lerp(camGoalRef.current.target, Math.min(1, dt * 5.2));
        if (camera.position.distanceTo(camGoalRef.current.pos) < 0.03) {
          camGoalRef.current.active = false;
        }
      }

      controls.update();
      renderer.render(scene, camera);
    };
    animate();

    const ro = new ResizeObserver(() => {
      if (!container) return;
      const nw = Math.max(container.clientWidth, 300);
      const nh = Math.max(container.clientHeight, 240);
      camera.aspect = nw / nh;
      camera.updateProjectionMatrix();
      renderer.setSize(nw, nh);
    });
    ro.observe(container);

    return () => {
      cancelled = true;
      window.cancelAnimationFrame(rafId);
      ro.disconnect();
      controls.dispose();
      draco.dispose();
      defaultEnvRT.dispose();
      studioEnvRT?.dispose();
      pmrem.dispose();
      floorTex.dispose();
      shadowTex.dispose();
      renderer.dispose();
    };
  }, [modelInfo?.exists, modelInfo?.model_url, modelInfo?.meta_url, modelInfo?.studio_url]);

  const handleFile = async (file: File) => {
    const ln = file.name.toLowerCase();
    if (!ln.endsWith(".glb") && !ln.endsWith(".zip")) {
      onModelToast?.("Vælg en .glb-fil eller en .zip-pakke eksporteret fra tesla-model-extractor", true);
      return;
    }
    setUploading(true);
    try {
      const res = await api.uploadVehicleModel3D(state.vehicleId, file);
      const extras = [res.has_meta && "lys/animationer", res.has_studio && "studielys"].filter(Boolean).join(" + ");
      onModelToast?.(
        extras
          ? `Ægte Tesla 3D-model indlæst (${extras})!`
          : "Ægte Tesla 3D-model (.glb) indlæst!",
      );
      await refreshModelInfo();
    } catch (err) {
      onModelToast?.((err as Error).message, true);
    } finally {
      setUploading(false);
      if (fileInputRef.current) fileInputRef.current.value = "";
    }
  };

  const handleDelete = async () => {
    setUploading(true);
    try {
      await api.deleteVehicleModel3D(state.vehicleId);
      onModelToast?.("3D-model fjernet");
      await refreshModelInfo();
    } catch (err) {
      onModelToast?.((err as Error).message, true);
    } finally {
      setUploading(false);
    }
  };

  // === INGEN OFFICIEL TESLA-APP .GLB ENDNU -> VIS RENDYRKET IMPORT-KORT (ALDRIG EN GRIM TEGNING!) ===
  if (checkingInfo) {
    return (
      <div className="h-[270px] sm:h-[325px] flex items-center justify-center gap-2 text-xs text-slate-400">
        <Loader2 className="w-4 h-4 animate-spin text-sky-400" /> Tjekker Tesla 3D-model…
      </div>
    );
  }

  if (!modelInfo?.exists) {
    return (
      <div
        className={`relative min-h-[280px] sm:min-h-[325px] flex flex-col items-center justify-center p-5 text-center overflow-hidden transition-colors ${
          dragOver ? "bg-sky-500/15" : ""
        }`}
        onDragOver={(e) => {
          if (!canUploadModel) return;
          e.preventDefault();
          setDragOver(true);
        }}
        onDragLeave={() => setDragOver(false)}
        onDrop={(e) => {
          e.preventDefault();
          setDragOver(false);
          const f = e.dataTransfer.files?.[0];
          if (f && canUploadModel) void handleFile(f);
        }}
      >
        {fallbackImageUrl && (
          <img
            src={fallbackImageUrl}
            alt=""
            aria-hidden="true"
            className="absolute inset-0 w-full h-full object-contain opacity-20 blur-[1px] pointer-events-none select-none scale-105"
          />
        )}
        <div className="relative z-10 max-w-md w-full rounded-2xl bg-[#0d131f]/88 backdrop-blur-md border border-white/12 p-4 sm:p-5 space-y-3 shadow-xl">
          <div className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full text-[11px] font-semibold bg-sky-500/15 text-sky-300 border border-sky-400/30">
            <Box className="w-3.5 h-3.5" /> Ægte 3D-model fra Tesla-appen
          </div>
          <p className="text-xs text-slate-300 leading-relaxed">
            EV Ledger afspiller nu <strong>Teslas egne officielle 3D-modeller og animationer</strong> (alle 4 døre, ruder, frunk,
            bagklap med gasdæmpere, ladeport, forlygter og studielys) — direkte i 360°.
          </p>
          <ol className="text-left text-[11px] text-slate-400 space-y-1.5 bg-black/35 rounded-xl p-3 border border-white/8">
            <li>
              <strong className="text-slate-200">1.</strong> Hent det gratis værktøj{" "}
              <a
                href="https://github.com/koenhendriks/tesla-model-extractor/releases/latest"
                target="_blank"
                rel="noreferrer"
                className="text-sky-300 underline inline-flex items-center gap-0.5 hover:text-sky-200"
              >
                Tesla Model Extractor <ExternalLink className="w-2.5 h-2.5" />
              </a>{" "}
              (Mac / Windows / Linux).
            </li>
            <li>
              <strong className="text-slate-200">2.</strong> Åbn din kopi af Tesla Android-appen (<code>.apkm</code> /{" "}
              <code>.apks</code>), vælg <strong>GLB files</strong> og eksportér din Model 3 i din lakfarve.
            </li>
            <li>
              <strong className="text-slate-200">3.</strong> Upload <code>.glb</code>-filen (eller hele eksportmappen som{" "}
              <code>.zip</code> inkl. <code>unreal.json</code> og <code>studio_panorama.png</code>) herunder.
            </li>
          </ol>

          {canUploadModel && (
            <div className="pt-1 flex flex-wrap items-center justify-center gap-2">
              <input
                ref={fileInputRef}
                type="file"
                accept=".glb,.zip,model/gltf-binary,application/zip"
                onChange={(e) => {
                  const f = e.target.files?.[0];
                  if (f) void handleFile(f);
                }}
                className="hidden"
              />
              <button
                type="button"
                disabled={uploading}
                onClick={() => fileInputRef.current?.click()}
                className="ev-press px-4 py-2.5 rounded-xl text-xs font-semibold bg-[var(--charge)] text-white inline-flex items-center gap-2 shadow-md disabled:opacity-55 min-h-[40px]"
              >
                {uploading ? <Loader2 className="w-4 h-4 animate-spin" /> : <Upload className="w-4 h-4" />}
                <span>{uploading ? "Uploader 3D-model…" : "Upload Tesla-app .glb eller .zip"}</span>
              </button>
            </div>
          )}
        </div>
      </div>
    );
  }

  // === OFFICIEL TESLA-APP .GLB INDLÆST -> 360° INTERAKTIV 3D-VISNING ===
  return (
    <div className="relative w-full h-[300px] sm:h-[360px] select-none">
      <div ref={hostRef} className="w-full h-full cursor-grab active:cursor-grabbing" />

      {loadingScene && (
        <div className="absolute inset-0 flex items-center justify-center bg-[#0d131f]/75 backdrop-blur-sm text-xs text-slate-300 gap-2 z-20">
          <Loader2 className="w-4 h-4 animate-spin text-sky-400" /> Indlæser officiel Tesla 3D-model…
        </div>
      )}

      {loadError && (
        <div className="absolute inset-0 flex flex-col items-center justify-center bg-[#0d131f]/90 p-4 text-center text-xs text-red-300 gap-2 z-20">
          <span>{loadError}</span>
          {canUploadModel && (
            <button
              type="button"
              onClick={() => void handleDelete()}
              className="ev-press px-3 py-1.5 rounded-lg bg-red-500/20 border border-red-400/40 text-red-200 font-semibold"
            >
              Fjern beskadiget model
            </button>
          )}
        </div>
      )}

      {/* Bund-venstre: rotationstip + animationsstatus */}
      <div className="absolute bottom-2.5 left-3 z-10 pointer-events-none flex items-center gap-1.5">
        <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[10px] font-medium bg-black/55 text-slate-300 border border-white/10 backdrop-blur-sm">
          <RotateCcw className="w-2.5 h-2.5" /> Træk for at rotere 360°
        </span>
        {clipCount > 0 && (
          <span className="hidden sm:inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[10px] font-semibold bg-emerald-500/15 text-emerald-300 border border-emerald-400/30 backdrop-blur-sm">
            <CheckCircle2 className="w-2.5 h-2.5" /> {clipCount} Tesla-animationer
          </span>
        )}
        {modelInfo.has_studio && (
          <span className="hidden md:inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[10px] font-semibold bg-sky-500/15 text-sky-300 border border-sky-400/30 backdrop-blur-sm">
            <Sparkles className="w-2.5 h-2.5" /> Studielys
          </span>
        )}
      </div>

      {/* Bund-højre: udskift / slet model */}
      {canUploadModel && (
        <div className="absolute bottom-2.5 right-3 z-10 flex items-center gap-1.5">
          <input
            ref={fileInputRef}
            type="file"
            accept=".glb,.zip,model/gltf-binary,application/zip"
            onChange={(e) => {
              const f = e.target.files?.[0];
              if (f) void handleFile(f);
            }}
            className="hidden"
          />
          <button
            type="button"
            disabled={uploading}
            onClick={() => fileInputRef.current?.click()}
            title="Udskift Tesla-app 3D-model (.glb eller .zip)"
            className="ev-press inline-flex items-center gap-1 px-2 py-1 rounded-lg text-[10px] font-semibold bg-black/60 hover:bg-black/80 text-slate-200 border border-white/15 backdrop-blur-sm disabled:opacity-50"
          >
            <Upload className="w-3 h-3" />
            <span>{uploading ? "Uploader…" : "Udskift 3D"}</span>
          </button>
          <button
            type="button"
            disabled={uploading}
            onClick={() => void handleDelete()}
            title="Fjern uploadet 3D-model"
            className="ev-press p-1 rounded-lg bg-red-500/20 hover:bg-red-500/35 text-red-300 border border-red-400/35 backdrop-blur-sm disabled:opacity-50"
          >
            <Trash2 className="w-3 h-3" />
          </button>
        </div>
      )}
    </div>
  );
}
