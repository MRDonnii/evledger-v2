import { useEffect, useRef, useState } from "react";
import * as THREE from "three";
import { OrbitControls } from "three/examples/jsm/controls/OrbitControls.js";
import { RoomEnvironment } from "three/examples/jsm/environments/RoomEnvironment.js";
import { GLTFLoader } from "three/examples/jsm/loaders/GLTFLoader.js";
import { DRACOLoader } from "three/examples/jsm/loaders/DRACOLoader.js";
import { MeshoptDecoder } from "three/examples/jsm/libs/meshopt_decoder.module.js";
import { Loader2, RotateCcw } from "lucide-react";

export type CameraPreset = "front_left" | "rear_left" | "front_right" | "rear_right" | "top";

export interface Model3DAssetInfo {
  exists: boolean;
  size?: number;
  updated_at?: string;
  model_url?: string;
  has_meta?: boolean;
  meta_url?: string;
  has_studio?: boolean;
  studio_url?: string;
}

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
  flashing: boolean;
  honking: boolean;
}

interface UnrealSidecar {
  hidden_nodes?: string[];
  lights?: Record<string, { on?: string[]; off?: string[] }>;
  closures?: Record<string, string[]>;
  additive_materials?: string[];
}

interface Props {
  modelInfo: Model3DAssetInfo;
  state: Tesla3DState;
  cameraPreset: CameraPreset;
  cameraTrigger: number;
}

// Koordinater fra Tesla-app / tesla-model-extractor: snude mod -Z, venstre/førerside er -X, gulv Y = 0
const CAMERA_PRESETS: Record<CameraPreset, { pos: [number, number, number]; target: [number, number, number] }> = {
  front_left: { pos: [-3.32, 1.38, -3.62], target: [0, 0.56, -0.04] },
  rear_left: { pos: [-3.65, 1.56, 4.02], target: [0, 0.62, 0.12] },
  front_right: { pos: [3.32, 1.38, -3.62], target: [0, 0.56, -0.04] },
  rear_right: { pos: [3.65, 1.56, 4.02], target: [0, 0.62, 0.12] },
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

export function Tesla3DViewer({ modelInfo, state, cameraPreset, cameraTrigger }: Props) {
  const hostRef = useRef<HTMLDivElement>(null);
  const stateRef = useRef<Tesla3DState>(state);
  stateRef.current = state;

  const camGoalRef = useRef<{ pos: THREE.Vector3; target: THREE.Vector3; active: boolean }>({
    pos: new THREE.Vector3(...CAMERA_PRESETS.front_left.pos),
    target: new THREE.Vector3(...CAMERA_PRESETS.front_left.target),
    active: false,
  });

  const [loadingScene, setLoadingScene] = useState(true);
  const [loadError, setLoadError] = useState<string | null>(null);

  useEffect(() => {
    if (cameraTrigger <= 0) return;
    const p = CAMERA_PRESETS[cameraPreset];
    camGoalRef.current = {
      pos: new THREE.Vector3(...p.pos),
      target: new THREE.Vector3(...p.target),
      active: true,
    };
  }, [cameraPreset, cameraTrigger]);

  useEffect(() => {
    if (!modelInfo.exists || !modelInfo.model_url) return;
    const container = hostRef.current;
    if (!container) return;

    setLoadingScene(true);
    setLoadError(null);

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
    renderer.toneMappingExposure = 1.08;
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

    // Studio-belysning afstemt til original Tesla koksgrå (Stealth Grey / Midnight Silver Metallic)
    const hemi = new THREE.HemisphereLight(0xf1f5ff, 0x1e293b, 0.85);
    scene.add(hemi);
    const keyLight = new THREE.DirectionalLight(0xffffff, 1.35);
    keyLight.position.set(-4.5, 7.5, -4.5);
    scene.add(keyLight);
    const fillLight = new THREE.DirectionalLight(0xdbeafe, 0.85);
    fillLight.position.set(5.2, 4.5, 4.5);
    scene.add(fillLight);
    const wheelLight = new THREE.DirectionalLight(0xcbd5e1, 0.72);
    wheelLight.position.set(-5.0, 1.1, 0.4);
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

    // Klima-luftstrømme i kabinen når varme/køling kører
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

    // Diskret ladeport-LED og blød grøn refleksion på bagskærmen ved aktiv opladning
    const chargeGlowMat = new THREE.MeshBasicMaterial({
      color: 0x22c55e,
      transparent: true,
      opacity: 0.85,
      blending: THREE.AdditiveBlending,
      depthWrite: false,
    });
    const chargeGlow = new THREE.Mesh(new THREE.SphereGeometry(0.024, 14, 14), chargeGlowMat);
    chargeGlow.position.set(-0.91, 0.83, 1.88);
    chargeGlow.visible = false;
    scene.add(chargeGlow);
    const chargeLight = new THREE.PointLight(0x22c55e, 0, 1.35);
    chargeLight.position.set(-1.05, 0.85, 1.88);
    scene.add(chargeLight);

    // 360° Sentry-radar på gulvet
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
          renderer.toneMappingExposure = 1.08;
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

                // Kalibrér Tesla-appens CarPaint tilbage fra Unreal 8x-lysstyrke til original dyb koksgrå (Stealth Grey)
                const std = m as THREE.MeshStandardMaterial;
                const isCarPaint =
                  m.userData?.godot?.kind === "car_paint" ||
                  m.userData?.paint_brightness != null ||
                  /^paintskybox$/i.test(m.name || "");
                if (isCarPaint && std.isMeshStandardMaterial) {
                  // Original Tesla koksgrå / Stealth Grey (dyb gunmetal charcoal i linear PBR-rum)
                  std.color.setRGB(0.036, 0.041, 0.049);
                  std.metalness = 0.84;
                  std.roughness = 0.16;
                  std.envMapIntensity = 1.28;
                  const phys = std as THREE.MeshPhysicalMaterial;
                  if (phys.isMeshPhysicalMaterial) {
                    phys.clearcoat = 1.0;
                    phys.clearcoatRoughness = 0.05;
                  }
                  std.needsUpdate = true;
                } else if (/pinwheel|aero.*wheel/i.test(m.name || "") && std.isMeshStandardMaterial) {
                  // Satin-grafit 18" Aero-fælge så bladene træder tydeligt frem
                  std.color.setRGB(0.06, 0.066, 0.076);
                  std.metalness = 0.72;
                  std.roughness = 0.34;
                  std.envMapIntensity = 1.25;
                  std.needsUpdate = true;
                }
              }
            }
          });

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

          defrostNodes = ["Defrost_Front", "Defrost_Rear"]
            .map((n) => nodeMap.get(n))
            .filter((o): o is THREE.Object3D => !!o);
          defrostNodes.forEach((o) => {
            o.visible = false;
          });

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
              const initTarget = channelTarget(ch, stateRef.current);
              action.time = initTarget * Math.max(clip.duration, 0.001);
              clipBindings.push({
                channel: ch,
                action,
                duration: Math.max(clip.duration, 0.001),
                progress: initTarget,
              });
            }
            mixer.update(0);
          }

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

    void loadAll();

    let rafId = 0;
    const clock = new THREE.Clock();

    const animate = () => {
      rafId = window.requestAnimationFrame(animate);
      const dt = Math.min(clock.getDelta(), 0.05);
      const elapsed = clock.elapsedTime;
      const s = stateRef.current;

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

      if (defrostNodes.length > 0) {
        defrostNodes.forEach((o) => {
          o.visible = s.defrostOn;
        });
      }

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
        chargeLight.intensity = s.isCharging ? 0.55 + 1.0 * pulse : 0.4;
      } else {
        chargeLight.intensity = 0;
      }

      sentryGroup.visible = s.sentryOn;
      if (s.sentryOn) {
        sentrySweep.rotation.z = -elapsed * 1.45;
      }

      if (camGoalRef.current.active) {
        camera.position.lerp(camGoalRef.current.pos, Math.min(1, dt * 4.8));
        controls.target.lerp(camGoalRef.current.target, Math.min(1, dt * 4.8));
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
  }, [modelInfo.exists, modelInfo.model_url, modelInfo.meta_url, modelInfo.studio_url]);

  return (
    <div className="relative w-full h-[305px] sm:h-[365px] select-none">
      <div ref={hostRef} className="w-full h-full cursor-grab active:cursor-grabbing" />

      {loadingScene && (
        <div className="absolute inset-0 flex items-center justify-center bg-[#0d131f]/70 backdrop-blur-sm text-xs text-slate-300 gap-2 z-20">
          <Loader2 className="w-4 h-4 animate-spin text-sky-400" /> Indlæser 3D…
        </div>
      )}

      {loadError && (
        <div className="absolute inset-0 flex items-center justify-center bg-[#0d131f]/90 p-4 text-center text-xs text-red-300 z-20">
          {loadError}
        </div>
      )}

      <div className="absolute bottom-2.5 left-3 z-10 pointer-events-none">
        <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[10px] font-medium bg-black/45 text-slate-400 border border-white/8 backdrop-blur-sm">
          <RotateCcw className="w-2.5 h-2.5" /> 360°
        </span>
      </div>
    </div>
  );
}
