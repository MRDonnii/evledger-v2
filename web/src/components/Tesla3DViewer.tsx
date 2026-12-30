import { useEffect, useRef, useState } from "react";
import * as THREE from "three";
import { OrbitControls } from "three/examples/jsm/controls/OrbitControls.js";
import { RoomEnvironment } from "three/examples/jsm/environments/RoomEnvironment.js";
import { RoundedBoxGeometry } from "three/examples/jsm/geometries/RoundedBoxGeometry.js";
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

// Vinkel kalibreret 1:1 efter den originale Tesla-app: hævet 3/4 forfra-venstre viser hele snuden til venstre OG hele ladestanderen til højre
const CAMERA_PRESETS: Record<CameraPreset, { pos: [number, number, number]; target: [number, number, number] }> = {
  front_left: { pos: [-4.16, 2.26, -3.92], target: [-0.30, 0.48, 0.22] },
  rear_left: { pos: [-3.95, 1.86, 4.25], target: [-0.20, 0.58, 0.18] },
  front_right: { pos: [3.85, 1.82, -3.95], target: [0, 0.52, -0.04] },
  rear_right: { pos: [3.95, 1.86, 4.25], target: [0, 0.58, 0.12] },
  top: { pos: [0.0, 6.95, 0.30], target: [0.0, 0.4, 0.0] },
};

// Uden ladestander er der intet at gøre plads til, så bilen står midt i billedet.
const SOLO_PRESETS: Partial<typeof CAMERA_PRESETS> = {
  front_left: { pos: [-3.86, 2.26, -4.14], target: [0, 0.48, 0] },
  rear_left: { pos: [-3.75, 1.86, 4.07], target: [0, 0.58, 0] },
};

function framing(preset: CameraPreset, withStand: boolean) {
  return (!withStand && SOLO_PRESETS[preset]) || CAMERA_PRESETS[preset];
}

function fovForAspect(aspect: number): number {
  if (aspect >= 1.65) return 35;
  return Math.min(48, 35 * Math.pow(1.65 / Math.max(aspect, 1.0), 0.78));
}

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
  const grad = ctx.createRadialGradient(256, 256, 28, 256, 256, 246);
  grad.addColorStop(0, "rgba(0,0,0,0.92)");
  grad.addColorStop(0.55, "rgba(0,0,0,0.54)");
  grad.addColorStop(0.86, "rgba(0,0,0,0.12)");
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
  const grad = ctx.createRadialGradient(256, 256, 12, 256, 256, 256);
  grad.addColorStop(0, "rgba(255,255,255,0.09)");
  grad.addColorStop(0.38, "rgba(148,163,184,0.06)");
  grad.addColorStop(0.74, "rgba(30,33,40,0.04)");
  grad.addColorStop(1, "rgba(17,18,21,0)");
  ctx.fillStyle = grad;
  ctx.fillRect(0, 0, 512, 512);
  return new THREE.CanvasTexture(canvas);
}

/**
 * Bygger Teslas 3D-ladestander på sølv/hvid stolpe + sort ladeboks + grønt 3D-ladekabel ind i bilens ladeport
 * + dæmpet gulvrefleksion (nøjagtig som i den originale Tesla-app når bilen står sat til lader).
 */
function buildTeslaChargerRig(portWorld: THREE.Vector3) {
  const group = new THREE.Group();

  const postX = portWorld.x - 0.78;
  const postZ = portWorld.z + 0.36;

  const baseMat = new THREE.MeshStandardMaterial({ color: 0x1e2127, metalness: 0.55, roughness: 0.42 });
  const postMat = new THREE.MeshStandardMaterial({ color: 0xe4e9f0, metalness: 0.22, roughness: 0.24 });
  const boxBodyMat = new THREE.MeshPhysicalMaterial({
    color: 0x16191e,
    metalness: 0.35,
    roughness: 0.16,
    clearcoat: 1.0,
    clearcoatRoughness: 0.06,
  });
  const faceplateMat = new THREE.MeshPhysicalMaterial({
    color: 0x20242c,
    metalness: 0.25,
    roughness: 0.1,
    clearcoat: 1.0,
    clearcoatRoughness: 0.04,
  });
  const ledMat = new THREE.MeshBasicMaterial({ color: 0x30d158 });
  const cableMat = new THREE.MeshStandardMaterial({
    color: 0x2bd45a,
    emissive: 0x1db947,
    emissiveIntensity: 0.72,
    roughness: 0.24,
    metalness: 0.08,
  });
  const plugMat = new THREE.MeshStandardMaterial({ color: 0x14171c, roughness: 0.32, metalness: 0.35 });

  // Stander-enhed roteret let ind mod indkørslen/kameraet (-Z / +X) nøjagtig som i Tesla-appen
  const standGroup = new THREE.Group();
  standGroup.position.set(postX, 0, postZ);
  standGroup.rotation.y = -0.26;
  group.add(standGroup);

  // Fodplade på gulvet
  const basePlate = new THREE.Mesh(new RoundedBoxGeometry(0.22, 0.026, 0.22, 3, 0.008), baseMat);
  basePlate.position.set(0, 0.013, 0);
  standGroup.add(basePlate);

  // Slank hvid/sølv stolpe
  const postH = 1.46;
  const post = new THREE.Mesh(new RoundedBoxGeometry(0.105, postH, 0.082, 3, 0.012), postMat);
  post.position.set(0, postH / 2, 0);
  standGroup.add(post);

  // Sort Tesla Wall Connector på forsiden (-Z) af stolpen, så både kamera og bil ser frontpladen og den grønne LED
  const boxY = 1.24;
  const chargerBox = new THREE.Mesh(new RoundedBoxGeometry(0.21, 0.35, 0.095, 4, 0.032), boxBodyMat);
  chargerBox.position.set(0, boxY, -0.068);
  standGroup.add(chargerBox);

  const faceplate = new THREE.Mesh(new RoundedBoxGeometry(0.185, 0.32, 0.02, 4, 0.026), faceplateMat);
  faceplate.position.set(0, boxY, -0.11);
  standGroup.add(faceplate);

  // Lysende grøn Tesla status-LED stribe på fronten af Wall Connectoren
  const ledStrip = new THREE.Mesh(new RoundedBoxGeometry(0.016, 0.16, 0.014, 2, 0.005), ledMat);
  ledStrip.position.set(0, boxY + 0.03, -0.121);
  standGroup.add(ledStrip);

  // Diskret mørkt kabel-hylster på siden af stolpen (som på Tesla-standeren)
  const sideHolster = new THREE.Mesh(new RoundedBoxGeometry(0.048, 0.12, 0.065, 3, 0.012), plugMat);
  sideHolster.position.set(-0.068, 0.9, -0.01);
  standGroup.add(sideHolster);

  // Ladepistol sat direkte ind i bilens åbne ladeport
  const handle = new THREE.Mesh(new RoundedBoxGeometry(0.14, 0.05, 0.05, 3, 0.014), plugMat);
  handle.position.set(portWorld.x - 0.055, portWorld.y - 0.004, portWorld.z + 0.01);
  handle.rotation.z = -0.16;
  group.add(handle);

  // Udgangspunkt under Wall Connectoren i verdenskoordinater
  const cableStart = new THREE.Vector3(0, boxY - 0.175, -0.068)
    .applyAxisAngle(new THREE.Vector3(0, 1, 0), standGroup.rotation.y)
    .add(new THREE.Vector3(postX, 0, postZ));

  // Buet grønt 3D-ladekabel i naturlig U-bue fra undersiden af Wall Connectoren op i bilens ladeport
  const cableCurve = new THREE.CatmullRomCurve3([
    cableStart,
    new THREE.Vector3(cableStart.x + 0.06, 0.64, cableStart.z - 0.04),
    new THREE.Vector3((cableStart.x + portWorld.x) * 0.52, 0.45, (cableStart.z + portWorld.z) * 0.5 - 0.05),
    new THREE.Vector3(portWorld.x - 0.23, portWorld.y - 0.13, portWorld.z + 0.02),
    new THREE.Vector3(portWorld.x - 0.1, portWorld.y - 0.012, portWorld.z + 0.01),
  ]);
  const cableMesh = new THREE.Mesh(new THREE.TubeGeometry(cableCurve, 48, 0.0145, 12, false), cableMat);
  group.add(cableMesh);

  // Blank showroom-gulvrefleksion under stolpen, boksen og det grønne kabel (1:1 som i Tesla-appen)
  const reflPostMat = new THREE.MeshBasicMaterial({
    color: 0xd8dee6,
    transparent: true,
    opacity: 0.16,
    depthWrite: false,
  });
  const reflPost = new THREE.Mesh(new THREE.BoxGeometry(0.1, 0.98, 0.078), reflPostMat);
  reflPost.position.set(0, -0.49, 0);
  standGroup.add(reflPost);

  const reflCableMat = new THREE.MeshBasicMaterial({
    color: 0x2bd45a,
    transparent: true,
    opacity: 0.16,
    depthWrite: false,
  });
  const reflCurve = new THREE.CatmullRomCurve3(
    cableCurve.getPoints(18).map((p) => new THREE.Vector3(p.x, -p.y * 0.55, p.z)),
  );
  const reflCable = new THREE.Mesh(new THREE.TubeGeometry(reflCurve, 32, 0.014, 8, false), reflCableMat);
  group.add(reflCable);

  // Diskret fugleperspektiv-ladekabel (når kameraet kigger lodret oppefra som på Teslas Betjening-skærm)
  const topCableCurve = new THREE.CatmullRomCurve3([
    new THREE.Vector3(portWorld.x - 0.08, portWorld.y - 0.01, portWorld.z + 0.01),
    new THREE.Vector3(portWorld.x - 0.2, portWorld.y - 0.06, portWorld.z + 0.03),
    new THREE.Vector3(portWorld.x - 0.11, 0.45, portWorld.z + 0.48),
    new THREE.Vector3(portWorld.x - 0.02, 0.12, portWorld.z + 1.05),
  ]);
  const topCableMesh = new THREE.Mesh(new THREE.TubeGeometry(topCableCurve, 28, 0.013, 10, false), cableMat);
  topCableMesh.visible = false;
  group.add(topCableMesh);

  // Kontakt-skygge under stolpen
  const postShadow = new THREE.Mesh(
    new THREE.CircleGeometry(0.32, 32),
    new THREE.MeshBasicMaterial({ color: 0x000000, transparent: true, opacity: 0.58, depthWrite: false }),
  );
  postShadow.rotation.x = -Math.PI / 2;
  postShadow.position.set(postX, 0.002, postZ);
  group.add(postShadow);

  return { group, standGroup, postShadow, cableMesh, reflCable, topCableMesh, ledMat, cableMat };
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

  const camGoalRef = useRef<{ pos: THREE.Vector3; target: THREE.Vector3; active: boolean; isTop: boolean }>({
    pos: new THREE.Vector3(...CAMERA_PRESETS.front_left.pos),
    target: new THREE.Vector3(...CAMERA_PRESETS.front_left.target),
    active: false,
    isTop: false,
  });

  const hasStand = state.isPlugged || state.isCharging;
  const framed = useRef(hasStand);

  const [loadingScene, setLoadingScene] = useState(true);
  const [loadError, setLoadError] = useState<string | null>(null);

  useEffect(() => {
    if (cameraTrigger <= 0 && framed.current === hasStand) return;
    framed.current = hasStand;
    const p = framing(cameraPreset, hasStand);
    camGoalRef.current = {
      pos: new THREE.Vector3(...p.pos),
      target: new THREE.Vector3(...p.target),
      active: true,
      isTop: cameraPreset === "top",
    };
  }, [cameraPreset, cameraTrigger, hasStand]);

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

    const camera = new THREE.PerspectiveCamera(fovForAspect(w / h), w / h, 0.08, 60);
    const start = framing(cameraPreset, framed.current);
    camera.position.set(...start.pos);

    const controls = new OrbitControls(camera, renderer.domElement);
    controls.target.set(...start.target);
    controls.enableDamping = true;
    controls.dampingFactor = 0.07;
    controls.enablePan = false;
    controls.enableZoom = false;
    controls.minDistance = 2.6;
    controls.maxDistance = 9.5;
    controls.maxPolarAngle = Math.PI / 2 - 0.04;
    controls.minPolarAngle = 0.005;
    controls.addEventListener("start", () => {
      camGoalRef.current.active = false;
    });

    // Studio-belysning afstemt til original Tesla koksgrå (Stealth Grey)
    const hemi = new THREE.HemisphereLight(0xf1f5ff, 0x181c24, 0.85);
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

    // Showroom spotlight-gulv og kontakt-skygge
    const floorTex = makeStudioFloorTexture();
    const floorMat = new THREE.MeshBasicMaterial({ map: floorTex, transparent: true, depthWrite: false });
    const floorDisk = new THREE.Mesh(new THREE.CircleGeometry(4.8, 64), floorMat);
    floorDisk.rotation.x = -Math.PI / 2;
    floorDisk.position.y = 0.001;
    scene.add(floorDisk);

    const shadowTex = makeContactShadowTexture();
    const shadowMat = new THREE.MeshBasicMaterial({ map: shadowTex, transparent: true, depthWrite: false, opacity: 0.92 });
    const shadowPlane = new THREE.Mesh(new THREE.PlaneGeometry(2.65, 5.2), shadowMat);
    shadowPlane.rotation.x = -Math.PI / 2;
    shadowPlane.position.set(0, 0.003, 0);
    scene.add(shadowPlane);

    // Klima-luftstrømme i kabinen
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

    // 3D Ladestander + grønt ladekabel (opbygges med præcis ladeport-position, fallback [-0.765, 0.901, 1.955])
    let chargerRig = buildTeslaChargerRig(new THREE.Vector3(-0.765, 0.901, 1.955));
    chargerRig.group.visible = false;
    scene.add(chargerRig.group);

    const chargeLight = new THREE.PointLight(0x22c55e, 0, 1.5);
    chargeLight.position.set(-0.98, 0.88, 1.95);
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

                // Original Tesla koksgrå (Stealth Grey)
                const std = m as THREE.MeshStandardMaterial;
                const isCarPaint =
                  m.userData?.godot?.kind === "car_paint" ||
                  m.userData?.paint_brightness != null ||
                  /^paintskybox$/i.test(m.name || "");
                if (isCarPaint && std.isMeshStandardMaterial) {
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
          root.updateMatrixWorld(true);

          // Forankr 3D-ladestanderen præcis i bilens rigtige ChargePort / ChargePortMarker
          const portNode = nodeMap.get("ChargePortMarker") || nodeMap.get("ChargePort");
          if (portNode) {
            const wp = new THREE.Vector3();
            portNode.getWorldPosition(wp);
            if (wp.lengthSq() > 0.2) {
              scene.remove(chargerRig.group);
              chargerRig = buildTeslaChargerRig(wp);
              scene.add(chargerRig.group);
              chargeLight.position.set(wp.x - 0.18, wp.y, wp.z);
            }
          }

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

      // Vis 3D-ladestander på stolpe + grønt ladekabel i ladeporten så snart bilen er tilsluttet lader!
      const showCable = s.isPlugged || s.isCharging;
      const isTopCam = camera.position.y > 4.4;
      floorDisk.visible = !isTopCam;
      chargerRig.group.visible = showCable;
      if (showCable) {
        chargerRig.standGroup.visible = !isTopCam;
        chargerRig.postShadow.visible = !isTopCam;
        chargerRig.cableMesh.visible = !isTopCam;
        chargerRig.reflCable.visible = !isTopCam;
        chargerRig.topCableMesh.visible = isTopCam;
        const pulse = 0.5 + 0.5 * Math.sin(elapsed * 4.2);
        chargerRig.cableMat.emissiveIntensity = s.isCharging ? 0.55 + 0.55 * pulse : 0.48;
        chargerRig.ledMat.color.setHex(0x22c55e);
        chargeLight.color.setHex(0x22c55e);
        chargeLight.intensity = s.isCharging ? 0.45 + 0.7 * pulse : 0.35;
      } else {
        chargeLight.intensity = 0;
      }

      sentryGroup.visible = s.sentryOn;
      if (s.sentryOn) {
        sentrySweep.rotation.z = -elapsed * 1.45;
      }

      if (camGoalRef.current.active) {
        if (camGoalRef.current.isTop) {
          // Lås X=0 øjeblikkeligt i fugleperspektiv så bilen altid står 100 % lodret (0,00° rotation)
          camera.position.x = 0;
          controls.target.x = 0;
        }
        camera.position.lerp(camGoalRef.current.pos, Math.min(1, dt * 6.5));
        controls.target.lerp(camGoalRef.current.target, Math.min(1, dt * 6.5));
        if (camera.position.distanceTo(camGoalRef.current.pos) < 0.0008) {
          camera.position.copy(camGoalRef.current.pos);
          controls.target.copy(camGoalRef.current.target);
          controls.update();
          controls.saveState();
          controls.reset();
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
      camera.fov = fovForAspect(nw / nh);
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
    <div className="relative w-full h-[300px] sm:h-[360px] select-none">
      <div ref={hostRef} className="w-full h-full cursor-grab active:cursor-grabbing" />

      {loadingScene && (
        <div className="absolute inset-0 flex items-center justify-center bg-[#14161a]/70 backdrop-blur-sm text-xs text-zinc-400 gap-2 z-20">
          <Loader2 className="w-4 h-4 animate-spin text-zinc-300" /> Indlæser 3D…
        </div>
      )}

      {loadError && (
        <div className="absolute inset-0 flex items-center justify-center bg-[#14161a]/90 p-4 text-center text-xs text-red-300 z-20">
          {loadError}
        </div>
      )}

      <div className="absolute bottom-2 left-4 z-10 pointer-events-none">
        <span className="inline-flex items-center gap-1 text-[10px] font-medium text-zinc-500">
          <RotateCcw className="w-2.5 h-2.5" /> 360°
        </span>
      </div>
    </div>
  );
}
