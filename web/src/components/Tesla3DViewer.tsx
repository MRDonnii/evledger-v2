import { useEffect, useRef, useState } from "react";
import * as THREE from "three";
import { OrbitControls } from "three/examples/jsm/controls/OrbitControls.js";
import { RoomEnvironment } from "three/examples/jsm/environments/RoomEnvironment.js";
import { RoundedBoxGeometry } from "three/examples/jsm/geometries/RoundedBoxGeometry.js";
import { GLTFLoader } from "three/examples/jsm/loaders/GLTFLoader.js";
import { DRACOLoader } from "three/examples/jsm/loaders/DRACOLoader.js";
import { MeshoptDecoder } from "three/examples/jsm/libs/meshopt_decoder.module.js";
import { RotateCcw, Trash2, Upload } from "lucide-react";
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

interface Props {
  state: Tesla3DState;
  cameraPreset: CameraPreset;
  cameraTrigger: number;
  canUploadModel?: boolean;
  onModelToast?: (msg: string, isError?: boolean) => void;
  onCustomModelChange?: (hasCustom: boolean) => void;
}

const CAMERA_PRESETS: Record<CameraPreset, { pos: [number, number, number]; target: [number, number, number] }> = {
  front_left: { pos: [3.45, 1.62, 3.55], target: [0, 0.56, 0.05] },
  rear_left: { pos: [3.35, 1.68, -3.6], target: [0, 0.60, -0.15] },
  front_right: { pos: [-3.45, 1.62, 3.55], target: [0, 0.56, 0.05] },
  rear_right: { pos: [-3.35, 1.68, -3.6], target: [0, 0.60, -0.15] },
  top: { pos: [0.05, 5.55, 0.75], target: [0, 0.45, 0] },
};

function makeContactShadowTexture(): THREE.CanvasTexture {
  const canvas = document.createElement("canvas");
  canvas.width = 512;
  canvas.height = 512;
  const ctx = canvas.getContext("2d")!;
  const grad = ctx.createRadialGradient(256, 256, 28, 256, 256, 245);
  grad.addColorStop(0, "rgba(0,0,0,0.88)");
  grad.addColorStop(0.52, "rgba(0,0,0,0.52)");
  grad.addColorStop(0.84, "rgba(0,0,0,0.12)");
  grad.addColorStop(1, "rgba(0,0,0,0)");
  ctx.fillStyle = grad;
  ctx.fillRect(0, 0, 512, 512);
  return new THREE.CanvasTexture(canvas);
}

function makeFloorStudioTexture(): THREE.CanvasTexture {
  const canvas = document.createElement("canvas");
  canvas.width = 512;
  canvas.height = 512;
  const ctx = canvas.getContext("2d")!;
  const grad = ctx.createRadialGradient(256, 256, 12, 256, 256, 256);
  grad.addColorStop(0, "rgba(56,189,248,0.10)");
  grad.addColorStop(0.42, "rgba(30,41,59,0.22)");
  grad.addColorStop(1, "rgba(13,19,31,0)");
  ctx.fillStyle = grad;
  ctx.fillRect(0, 0, 512, 512);
  return new THREE.CanvasTexture(canvas);
}

function heatEmissive(level: number): number {
  if (level >= 3) return 0xef4444;
  if (level === 2) return 0xf97316;
  if (level === 1) return 0xf59e0b;
  return 0x000000;
}

function normalizeStealthGrey(hex?: string): THREE.Color {
  const c = new THREE.Color(hex || "#2a323e");
  // Hvis brugerens bilfarve er mellem-grå (#475569), gør den dybere Stealth Grey til PBR studio-lys
  const hsl = { h: 0, s: 0, l: 0 };
  c.getHSL(hsl);
  if (hsl.l > 0.28 && hsl.l < 0.45 && hsl.s < 0.25) {
    c.setHSL(hsl.h, Math.min(hsl.s, 0.14), 0.17);
  }
  return c;
}

/**
 * Bygger en glat, skulpteret 3D-skal (lofted mesh) ud fra en liste af tværsnit langs Z.
 * Giver ægte, bløde, aerodynamiske bilkurver uden skarpe kassekanter!
 */
function buildLoftedSurface(
  sections: { z: number; pts: [number, number][] }[],
  mat: THREE.Material,
): THREE.Mesh {
  const cols = sections[0].pts.length;
  const rows = sections.length;
  const verts: number[] = [];
  const indices: number[] = [];
  for (const s of sections) {
    for (const [x, y] of s.pts) {
      verts.push(x, y, s.z);
    }
  }
  for (let r = 0; r < rows - 1; r++) {
    for (let c = 0; c < cols - 1; c++) {
      const a = r * cols + c;
      const b = a + 1;
      const d = (r + 1) * cols + c;
      const e = d + 1;
      indices.push(a, d, b, b, d, e);
    }
  }
  const geo = new THREE.BufferGeometry();
  geo.setAttribute("position", new THREE.Float32BufferAttribute(verts, 3));
  geo.setIndex(indices);
  geo.computeVertexNormals();
  return new THREE.Mesh(geo, mat);
}

function createAeroWheel(): THREE.Group {
  const g = new THREE.Group();
  const tireMat = new THREE.MeshStandardMaterial({ color: 0x0c1017, roughness: 0.88, metalness: 0.04 });
  const rimMat = new THREE.MeshPhysicalMaterial({ color: 0x1e242e, roughness: 0.24, metalness: 0.82, clearcoat: 0.6 });
  const spokeMat = new THREE.MeshPhysicalMaterial({ color: 0x151a22, roughness: 0.3, metalness: 0.72 });
  const discMat = new THREE.MeshStandardMaterial({ color: 0x64748b, roughness: 0.32, metalness: 0.88 });

  // Blødt afrundet dækprofil (Torus + indre cylinder)
  const tireWall = new THREE.Mesh(new THREE.CylinderGeometry(0.33, 0.33, 0.22, 40), tireMat);
  tireWall.rotation.z = Math.PI / 2;
  g.add(tireWall);
  for (const sx of [-0.085, 0.085]) {
    const shoulder = new THREE.Mesh(new THREE.TorusGeometry(0.285, 0.048, 12, 36), tireMat);
    shoulder.rotation.y = Math.PI / 2;
    shoulder.position.x = sx;
    g.add(shoulder);
  }

  const rim = new THREE.Mesh(new THREE.CylinderGeometry(0.238, 0.238, 0.235, 36), rimMat);
  rim.rotation.z = Math.PI / 2;
  g.add(rim);

  for (let i = 0; i < 5; i++) {
    const a = (i / 5) * Math.PI * 2;
    const blade = new THREE.Mesh(new RoundedBoxGeometry(0.242, 0.165, 0.068, 2, 0.012), spokeMat);
    blade.position.set(0, Math.cos(a) * 0.11, Math.sin(a) * 0.11);
    blade.rotation.x = a + 0.2;
    g.add(blade);
  }

  const hub = new THREE.Mesh(new THREE.CylinderGeometry(0.05, 0.05, 0.248, 24), rimMat);
  hub.rotation.z = Math.PI / 2;
  g.add(hub);

  const disc = new THREE.Mesh(new THREE.CylinderGeometry(0.175, 0.175, 0.03, 24), discMat);
  disc.rotation.z = Math.PI / 2;
  g.add(disc);

  return g;
}

interface ProceduralRig {
  root: THREE.Group;
  doorFL: THREE.Group;
  doorFR: THREE.Group;
  doorRL: THREE.Group;
  doorRR: THREE.Group;
  winFL: THREE.Mesh;
  winFR: THREE.Mesh;
  winRL: THREE.Mesh;
  winRR: THREE.Mesh;
  mirrorFL: THREE.Group;
  mirrorFR: THREE.Group;
  frunkPivot: THREE.Group;
  trunkPivot: THREE.Group;
  chargePortPivot: THREE.Group;
  chargeLedMat: THREE.MeshStandardMaterial;
  cabinLight: THREE.PointLight;
  frunkLight: THREE.PointLight;
  trunkLight: THREE.PointLight;
  screenMat: THREE.MeshStandardMaterial;
  steeringMat: THREE.MeshStandardMaterial;
  seatMats: {
    fl: THREE.MeshStandardMaterial;
    fr: THREE.MeshStandardMaterial;
    rl: THREE.MeshStandardMaterial;
    rc: THREE.MeshStandardMaterial;
    rr: THREE.MeshStandardMaterial;
  };
  headlightMat: THREE.MeshStandardMaterial;
  beamGroup: THREE.Group;
  hornRings: THREE.Mesh[];
  chargerGroup: THREE.Group;
  cablePulses: { mesh: THREE.Mesh; offset: number }[];
  cableCurve: THREE.CatmullRomCurve3;
  climateGroup: THREE.Group;
  climateStreams: { mesh: THREE.Mesh; speed: number; phase: number }[];
  climateLight: THREE.PointLight;
  defrostLines: THREE.Group;
  sentryGroup: THREE.Group;
  sentrySweep: THREE.Mesh;
}

function buildProceduralTeslaModel3(bodyHex: string): ProceduralRig {
  const root = new THREE.Group();

  const paintMat = new THREE.MeshPhysicalMaterial({
    color: normalizeStealthGrey(bodyHex),
    metalness: 0.78,
    roughness: 0.19,
    clearcoat: 1.0,
    clearcoatRoughness: 0.06,
    reflectivity: 0.98,
    side: THREE.DoubleSide,
  });

  const trimMat = new THREE.MeshStandardMaterial({ color: 0x0b0f17, roughness: 0.55, metalness: 0.25 });
  const darkMat = new THREE.MeshStandardMaterial({ color: 0x101520, roughness: 0.82, metalness: 0.1 });
  const carpetMat = new THREE.MeshStandardMaterial({ color: 0x151b26, roughness: 0.95, metalness: 0 });
  const glassMat = new THREE.MeshPhysicalMaterial({
    color: 0x08101c,
    metalness: 0.12,
    roughness: 0.04,
    transparent: true,
    opacity: 0.62,
    clearcoat: 1.0,
    clearcoatRoughness: 0.03,
    side: THREE.DoubleSide,
  });
  const doorGlassMat = new THREE.MeshPhysicalMaterial({
    color: 0x0b1525,
    metalness: 0.12,
    roughness: 0.04,
    transparent: true,
    opacity: 0.46,
    clearcoat: 1.0,
    side: THREE.DoubleSide,
  });
  const woodMat = new THREE.MeshStandardMaterial({ color: 0x5c3d28, roughness: 0.62, metalness: 0.05 });

  // === 1. GLAT UNDERVOGN & SIDE-SKØRTER ===
  const chassis = new THREE.Mesh(new RoundedBoxGeometry(1.72, 0.16, 4.10, 4, 0.06), trimMat);
  chassis.position.set(0, 0.24, 0);
  root.add(chassis);

  for (const sx of [1, -1]) {
    const skirt = new THREE.Mesh(new RoundedBoxGeometry(0.14, 0.16, 2.08, 4, 0.05), paintMat);
    skirt.position.set(sx * 0.84, 0.27, -0.02);
    root.add(skirt);
  }

  // === 2. SKULPTEREDE BUEDE FORSKÆRME + NÆSE + FORSÆNKET FRUNK ===
  const makeFenderLoft = (sx: 1 | -1) =>
    buildLoftedSurface(
      [
        { z: 2.32, pts: [[sx * 0.54, 0.34], [sx * 0.64, 0.48], [sx * 0.62, 0.60], [sx * 0.52, 0.64]] },
        { z: 2.06, pts: [[sx * 0.78, 0.28], [sx * 0.88, 0.46], [sx * 0.86, 0.68], [sx * 0.62, 0.74]] },
        { z: 1.65, pts: [[sx * 0.86, 0.56], [sx * 0.93, 0.66], [sx * 0.90, 0.79], [sx * 0.63, 0.82]] },
        { z: 1.42, pts: [[sx * 0.86, 0.68], [sx * 0.94, 0.73], [sx * 0.91, 0.83], [sx * 0.63, 0.86]] },
        { z: 1.16, pts: [[sx * 0.86, 0.50], [sx * 0.93, 0.62], [sx * 0.90, 0.86], [sx * 0.64, 0.89]] },
        { z: 1.02, pts: [[sx * 0.85, 0.24], [sx * 0.92, 0.54], [sx * 0.89, 0.88], [sx * 0.66, 0.90]] },
      ],
      paintMat,
    );
  root.add(makeFenderLoft(1));
  root.add(makeFenderLoft(-1));

  // Blød, buet Model 3 front-næse (uden kølergrill)
  const frontNose = buildLoftedSurface(
    [
      { z: 2.34, pts: [[-0.56, 0.34], [-0.30, 0.30], [0, 0.29], [0.30, 0.30], [0.56, 0.34]] },
      { z: 2.36, pts: [[-0.64, 0.48], [-0.35, 0.47], [0, 0.46], [0.35, 0.47], [0.64, 0.48]] },
      { z: 2.28, pts: [[-0.63, 0.61], [-0.36, 0.63], [0, 0.64], [0.36, 0.63], [0.63, 0.61]] },
      { z: 2.06, pts: [[-0.62, 0.69], [-0.36, 0.71], [0, 0.72], [0.36, 0.71], [0.62, 0.69]] },
    ],
    paintMat,
  );
  root.add(frontNose);

  const frontLip = new THREE.Mesh(new RoundedBoxGeometry(1.36, 0.08, 0.16, 3, 0.03), trimMat);
  frontLip.position.set(0, 0.23, 2.24);
  root.add(frontLip);

  // Indre hjulkasser for + bag (sort dybde)
  for (const [wx, wz] of [
    [0.74, 1.42],
    [-0.74, 1.42],
    [0.74, -1.45],
    [-0.74, -1.45],
  ]) {
    const well = new THREE.Mesh(new THREE.CylinderGeometry(0.38, 0.38, 0.32, 24, 1, false, 0, Math.PI), trimMat);
    well.rotation.z = Math.PI / 2;
    well.rotation.x = Math.PI / 2;
    well.position.set(wx, 0.35, wz);
    root.add(well);
  }

  // Forsænket 3D FRUNK-LASTRUM
  const frunkTub = new THREE.Mesh(new RoundedBoxGeometry(1.16, 0.34, 0.90, 3, 0.05), darkMat);
  frunkTub.position.set(0, 0.44, 1.56);
  root.add(frunkTub);
  const frunkWell = new THREE.Mesh(new THREE.BoxGeometry(1.04, 0.24, 0.76), carpetMat);
  frunkWell.position.set(0, 0.52, 1.56);
  root.add(frunkWell);
  const frunkLight = new THREE.PointLight(0xfff1d6, 0, 2.2, 2);
  frunkLight.position.set(0, 0.78, 1.62);
  root.add(frunkLight);

  // === 3. SKULPTEREDE BUEDE BAGSKÆRME + BAGKOFANGER + BAGAGERUM ===
  const makeRearFenderLoft = (sx: 1 | -1) =>
    buildLoftedSurface(
      [
        { z: -0.92, pts: [[sx * 0.85, 0.25], [sx * 0.92, 0.56], [sx * 0.89, 0.93], [sx * 0.68, 0.97]] },
        { z: -1.16, pts: [[sx * 0.86, 0.52], [sx * 0.94, 0.66], [sx * 0.90, 0.96], [sx * 0.66, 1.02]] },
        { z: -1.45, pts: [[sx * 0.86, 0.68], [sx * 0.95, 0.74], [sx * 0.91, 0.98], [sx * 0.65, 1.05]] },
        { z: -1.78, pts: [[sx * 0.86, 0.48], [sx * 0.93, 0.64], [sx * 0.89, 0.96], [sx * 0.63, 1.02]] },
        { z: -2.14, pts: [[sx * 0.76, 0.30], [sx * 0.86, 0.54], [sx * 0.83, 0.88], [sx * 0.60, 0.96]] },
        { z: -2.30, pts: [[sx * 0.58, 0.34], [sx * 0.68, 0.54], [sx * 0.65, 0.80], [sx * 0.54, 0.90]] },
      ],
      paintMat,
    );
  root.add(makeRearFenderLoft(1));
  root.add(makeRearFenderLoft(-1));

  // Blød, buet bagkofanger + diffusor
  const rearBumper = new THREE.Mesh(new RoundedBoxGeometry(1.56, 0.42, 0.30, 5, 0.11), paintMat);
  rearBumper.position.set(0, 0.48, -2.18);
  root.add(rearBumper);
  const diffuser = new THREE.Mesh(new RoundedBoxGeometry(1.36, 0.14, 0.14, 3, 0.04), trimMat);
  diffuser.position.set(0, 0.27, -2.28);
  root.add(diffuser);
  const plate = new THREE.Mesh(
    new RoundedBoxGeometry(0.50, 0.11, 0.02, 2, 0.006),
    new THREE.MeshStandardMaterial({ color: 0xe2e8f0, roughness: 0.4 }),
  );
  plate.position.set(0, 0.55, -2.33);
  root.add(plate);

  // Bagagerum indvendigt
  const trunkFloor = new THREE.Mesh(new THREE.BoxGeometry(1.16, 0.05, 1.04), carpetMat);
  trunkFloor.position.set(0, 0.48, -1.62);
  root.add(trunkFloor);
  for (const sx of [1, -1]) {
    const tw = new THREE.Mesh(new THREE.BoxGeometry(0.06, 0.46, 1.02), carpetMat);
    tw.position.set(sx * 0.58, 0.72, -1.62);
    root.add(tw);
  }
  const trunkLight = new THREE.PointLight(0xfff1d6, 0, 2.6, 2);
  trunkLight.position.set(0, 0.94, -1.68);
  root.add(trunkLight);

  // === 4. AERODYNAMISK FASTBACK-TAGBUE & PANORAMAGLASTAG ===
  for (const sx of [1, -1]) {
    const railCurve = new THREE.CatmullRomCurve3([
      new THREE.Vector3(sx * 0.73, 0.89, 1.04),
      new THREE.Vector3(sx * 0.65, 1.29, 0.46),
      new THREE.Vector3(sx * 0.62, 1.43, -0.14),
      new THREE.Vector3(sx * 0.64, 1.35, -0.82),
      new THREE.Vector3(sx * 0.68, 1.15, -1.44),
      new THREE.Vector3(sx * 0.70, 0.98, -1.88),
    ]);
    const rail = new THREE.Mesh(new THREE.TubeGeometry(railCurve, 36, 0.042, 12, false), paintMat);
    root.add(rail);

    const bPillar = new THREE.Mesh(new RoundedBoxGeometry(0.055, 0.56, 0.09, 2, 0.015), trimMat);
    bPillar.position.set(sx * 0.75, 1.12, 0.06);
    bPillar.rotation.z = sx * 0.28;
    root.add(bPillar);
  }

  // Blødt buet panoramatag + forrude + fastback-bagrude
  const roofSections = [
    { z: 1.06, hw: 0.71, y: 0.90, crown: 0.03 },
    { z: 0.68, hw: 0.66, y: 1.18, crown: 0.045 },
    { z: 0.24, hw: 0.62, y: 1.39, crown: 0.055 },
    { z: -0.26, hw: 0.61, y: 1.42, crown: 0.055 },
    { z: -0.84, hw: 0.63, y: 1.33, crown: 0.045 },
    { z: -1.36, hw: 0.66, y: 1.16, crown: 0.035 },
    { z: -1.66, hw: 0.67, y: 1.04, crown: 0.025 },
  ].map((s) => ({
    z: s.z,
    pts: [-1, -0.5, 0, 0.5, 1].map((u) => [u * s.hw, s.y + (1 - u * u) * s.crown] as [number, number]),
  }));
  root.add(buildLoftedSurface(roofSections, glassMat));

  // === 5. FULDT 3D-INTERIØR (Minimalistisk Tesla Model 3 kabine) ===
  const cabinFloor = new THREE.Mesh(new THREE.BoxGeometry(1.52, 0.04, 2.02), carpetMat);
  cabinFloor.position.set(0, 0.36, -0.05);
  root.add(cabinFloor);

  const dash = new THREE.Mesh(new RoundedBoxGeometry(1.46, 0.22, 0.42, 3, 0.05), darkMat);
  dash.position.set(0, 0.82, 0.84);
  root.add(dash);
  const woodStrip = new THREE.Mesh(new RoundedBoxGeometry(1.42, 0.045, 0.08, 2, 0.015), woodMat);
  woodStrip.position.set(0, 0.88, 0.66);
  root.add(woodStrip);

  const consoleBox = new THREE.Mesh(new RoundedBoxGeometry(0.26, 0.26, 1.12, 3, 0.04), darkMat);
  consoleBox.position.set(0, 0.56, 0.16);
  root.add(consoleBox);

  const screenMat = new THREE.MeshStandardMaterial({
    color: 0x0ea5e9,
    emissive: 0x0284c7,
    emissiveIntensity: 0.75,
    roughness: 0.15,
  });
  const screen = new THREE.Mesh(new RoundedBoxGeometry(0.34, 0.21, 0.024, 2, 0.008), screenMat);
  screen.position.set(0, 0.87, 0.60);
  screen.rotation.x = -0.15;
  root.add(screen);

  const steeringMat = new THREE.MeshStandardMaterial({ color: 0x1e2532, emissive: 0x000000, emissiveIntensity: 0, roughness: 0.45 });
  const wheelRing = new THREE.Mesh(new THREE.TorusGeometry(0.16, 0.024, 14, 30), steeringMat);
  wheelRing.position.set(0.38, 0.87, 0.55);
  wheelRing.rotation.x = 0.35;
  root.add(wheelRing);

  const makeSeatMat = () =>
    new THREE.MeshStandardMaterial({ color: 0x1a202c, emissive: 0x000000, emissiveIntensity: 0, roughness: 0.62 });
  const seatMats = {
    fl: makeSeatMat(),
    fr: makeSeatMat(),
    rl: makeSeatMat(),
    rc: makeSeatMat(),
    rr: makeSeatMat(),
  };

  const makeFrontSeat = (x: number, mat: THREE.MeshStandardMaterial) => {
    const sg = new THREE.Group();
    const base = new THREE.Mesh(new RoundedBoxGeometry(0.46, 0.13, 0.48, 3, 0.04), mat);
    base.position.set(x, 0.49, 0.08);
    sg.add(base);
    const back = new THREE.Mesh(new RoundedBoxGeometry(0.44, 0.56, 0.13, 3, 0.045), mat);
    back.position.set(x, 0.80, -0.14);
    back.rotation.x = -0.22;
    sg.add(back);
    const head = new THREE.Mesh(new RoundedBoxGeometry(0.24, 0.18, 0.10, 3, 0.04), mat);
    head.position.set(x, 1.12, -0.20);
    sg.add(head);
    return sg;
  };
  root.add(makeFrontSeat(0.38, seatMats.fl));
  root.add(makeFrontSeat(-0.38, seatMats.fr));

  const makeRearSeat = (x: number, w: number, mat: THREE.MeshStandardMaterial) => {
    const sg = new THREE.Group();
    const base = new THREE.Mesh(new RoundedBoxGeometry(w, 0.13, 0.46, 3, 0.04), mat);
    base.position.set(x, 0.51, -0.68);
    sg.add(base);
    const back = new THREE.Mesh(new RoundedBoxGeometry(w, 0.52, 0.13, 3, 0.045), mat);
    back.position.set(x, 0.82, -0.92);
    back.rotation.x = -0.24;
    sg.add(back);
    return sg;
  };
  root.add(makeRearSeat(0.44, 0.42, seatMats.rl));
  root.add(makeRearSeat(0.0, 0.36, seatMats.rc));
  root.add(makeRearSeat(-0.44, 0.42, seatMats.rr));

  const cabinLight = new THREE.PointLight(0xfff1d6, 0.15, 3.2, 2);
  cabinLight.position.set(0, 1.24, 0.0);
  root.add(cabinLight);

  // === 6. ALLE 4 UAFHÆNGIGE, BUEDE 3D-DØRE + RAMMELØSE GLASVINDUER + FOLDBARE SPEJLE ===
  const makeDoor = (side: 1 | -1, isFront: boolean) => {
    const hingeZ = isFront ? 1.03 : 0.05;
    const len = isFront ? 0.97 : 0.95;
    const pivot = new THREE.Group();
    pivot.position.set(side * 0.89, 0.62, hingeZ);

    // Blødt afrundet dørpanel der flugter med for- og bagskærm
    const panel = new THREE.Mesh(new RoundedBoxGeometry(0.10, 0.58, len, 4, 0.036), paintMat);
    panel.position.set(-side * 0.025, 0.0, -len / 2);
    pivot.add(panel);

    const inner = new THREE.Mesh(new RoundedBoxGeometry(0.04, 0.48, len - 0.08, 2, 0.015), darkMat);
    inner.position.set(-side * 0.065, 0.0, -len / 2);
    pivot.add(inner);

    const handle = new THREE.Mesh(new RoundedBoxGeometry(0.022, 0.032, 0.16, 2, 0.008), trimMat);
    handle.position.set(side * 0.03, 0.17, -len + 0.17);
    pivot.add(handle);

    // Rammeløst glasvindue (formet til tagbuen!)
    const winShape = new THREE.Shape();
    if (isFront) {
      winShape.moveTo(0.02, 0);
      winShape.lineTo(len - 0.06, 0);
      winShape.lineTo(len - 0.08, 0.46);
      winShape.quadraticCurveTo(len * 0.45, 0.42, 0.05, 0.08);
      winShape.closePath();
    } else {
      winShape.moveTo(0.04, 0);
      winShape.lineTo(len - 0.08, 0);
      winShape.quadraticCurveTo(len * 0.72, 0.30, 0.06, 0.46);
      winShape.closePath();
    }
    const winGeo = new THREE.ExtrudeGeometry(winShape, { depth: 0.014, bevelEnabled: false });
    winGeo.rotateY(Math.PI / 2);
    const winMesh = new THREE.Mesh(winGeo, doorGlassMat);
    winMesh.position.set(-side * 0.04, 0.25, 0);
    winMesh.rotation.z = side * 0.27;
    pivot.add(winMesh);

    const mirrorPivot = new THREE.Group();
    if (isFront) {
      mirrorPivot.position.set(side * 0.03, 0.28, -0.17);
      const stalk = new THREE.Mesh(new RoundedBoxGeometry(0.08, 0.032, 0.048, 2, 0.01), trimMat);
      stalk.position.set(side * 0.05, 0, 0);
      mirrorPivot.add(stalk);
      const cap = new THREE.Mesh(new RoundedBoxGeometry(0.15, 0.09, 0.11, 4, 0.035), paintMat);
      cap.position.set(side * 0.13, 0.02, -0.02);
      mirrorPivot.add(cap);
      pivot.add(mirrorPivot);
    }

    root.add(pivot);
    return { pivot, winMesh, mirrorPivot };
  };

  const dFL = makeDoor(1, true);
  const dFR = makeDoor(-1, true);
  const dRL = makeDoor(1, false);
  const dRR = makeDoor(-1, false);

  // === 7. BUET FRUNK-HJELM (Løfter op i 3D!) ===
  const frunkPivot = new THREE.Group();
  frunkPivot.position.set(0, 0.89, 1.06);
  const hoodSections = [
    { z: 0.0, hw: 0.64, y: 0.0, crown: 0.02 },
    { z: 0.45, hw: 0.63, y: -0.06, crown: 0.03 },
    { z: 0.90, hw: 0.60, y: -0.16, crown: 0.03 },
    { z: 1.14, hw: 0.52, y: -0.25, crown: 0.02 },
  ].map((s) => ({
    z: s.z,
    pts: [-1, -0.5, 0, 0.5, 1].map((u) => [u * s.hw, s.y + (1 - u * u) * s.crown] as [number, number]),
  }));
  frunkPivot.add(buildLoftedSurface(hoodSections, paintMat));
  root.add(frunkPivot);

  // === 8. BUET FASTBACK BAGKLAP MED DUCKTAIL (Løfter op i 3D!) ===
  const trunkPivot = new THREE.Group();
  trunkPivot.position.set(0, 1.04, -1.64);
  const trunkSections = [
    { z: 0.0, hw: 0.64, y: 0.0, crown: 0.025 },
    { z: -0.32, hw: 0.62, y: -0.05, crown: 0.03 },
    { z: -0.58, hw: 0.58, y: -0.10, crown: 0.03 },
    { z: -0.64, hw: 0.56, y: -0.38, crown: 0.02 },
  ].map((s) => ({
    z: s.z,
    pts: [-1, -0.5, 0, 0.5, 1].map((u) => [u * s.hw, s.y + (1 - u * u) * s.crown] as [number, number]),
  }));
  trunkPivot.add(buildLoftedSurface(trunkSections, paintMat));
  root.add(trunkPivot);

  // === 9. LADEPORT + SLANK 3D-LADESTANDER + KABEL & ENERGIPULSER ===
  const chargePortPivot = new THREE.Group();
  chargePortPivot.position.set(0.89, 0.78, -1.80);
  const portFlap = new THREE.Mesh(new RoundedBoxGeometry(0.025, 0.12, 0.16, 2, 0.008), paintMat);
  portFlap.position.set(0.01, 0, -0.08);
  chargePortPivot.add(portFlap);
  root.add(chargePortPivot);

  const chargeLedMat = new THREE.MeshStandardMaterial({ color: 0x38bdf8, emissive: 0x38bdf8, emissiveIntensity: 0 });
  const chargeLed = new THREE.Mesh(new THREE.SphereGeometry(0.03, 12, 12), chargeLedMat);
  chargeLed.position.set(0.88, 0.78, -1.88);
  root.add(chargeLed);

  const chargerGroup = new THREE.Group();
  const post = new THREE.Mesh(new RoundedBoxGeometry(0.11, 1.15, 0.11, 3, 0.025), trimMat);
  post.position.set(1.92, 0.58, -1.42);
  chargerGroup.add(post);
  const box = new THREE.Mesh(
    new RoundedBoxGeometry(0.15, 0.36, 0.22, 4, 0.035),
    new THREE.MeshPhysicalMaterial({ color: 0x1e293b, roughness: 0.22, metalness: 0.45, clearcoat: 0.85 }),
  );
  box.position.set(1.90, 0.95, -1.42);
  chargerGroup.add(box);
  const boxLed = new THREE.Mesh(
    new THREE.BoxGeometry(0.018, 0.14, 0.018),
    new THREE.MeshStandardMaterial({ color: 0x10b981, emissive: 0x10b981, emissiveIntensity: 2.2 }),
  );
  boxLed.position.set(1.82, 0.96, -1.42);
  chargerGroup.add(boxLed);

  const cableCurve = new THREE.CatmullRomCurve3([
    new THREE.Vector3(1.88, 0.78, -1.42),
    new THREE.Vector3(1.74, 0.20, -1.52),
    new THREE.Vector3(1.38, 0.12, -1.78),
    new THREE.Vector3(1.12, 0.50, -1.90),
    new THREE.Vector3(0.91, 0.78, -1.88),
  ]);
  const cableMesh = new THREE.Mesh(
    new THREE.TubeGeometry(cableCurve, 44, 0.02, 10, false),
    new THREE.MeshStandardMaterial({ color: 0x10b981, emissive: 0x059669, emissiveIntensity: 0.55, roughness: 0.32 }),
  );
  chargerGroup.add(cableMesh);

  const cablePulses: { mesh: THREE.Mesh; offset: number }[] = [];
  const pulseMat = new THREE.MeshBasicMaterial({ color: 0x6ee7b7 });
  for (let i = 0; i < 6; i++) {
    const pm = new THREE.Mesh(new THREE.SphereGeometry(0.032, 10, 10), pulseMat);
    chargerGroup.add(pm);
    cablePulses.push({ mesh: pm, offset: i / 6 });
  }
  chargerGroup.visible = false;
  root.add(chargerGroup);

  // === 10. 4× 18" SORTE AERO-HJUL ===
  for (const [wx, wy, wz] of [
    [0.82, 0.33, 1.42],
    [-0.82, 0.33, 1.42],
    [0.82, 0.33, -1.45],
    [-0.82, 0.33, -1.45],
  ] as [number, number, number][]) {
    const w = createAeroWheel();
    w.position.set(wx, wy, wz);
    if (wx < 0) w.rotation.y = Math.PI;
    root.add(w);
  }

  // === 11. SLANKE LED-FORLYGTER, BAGLYGTER, BLINK & HORN ===
  const headlightMat = new THREE.MeshStandardMaterial({
    color: 0xf1f5f9,
    emissive: 0xf8fafc,
    emissiveIntensity: 0.75,
    roughness: 0.08,
  });
  for (const sx of [1, -1]) {
    const hl = new THREE.Mesh(new RoundedBoxGeometry(0.32, 0.075, 0.14, 3, 0.025), headlightMat);
    hl.position.set(sx * 0.65, 0.62, 2.13);
    hl.rotation.y = sx * -0.44;
    hl.rotation.x = 0.18;
    root.add(hl);
  }

  const taillightMat = new THREE.MeshStandardMaterial({
    color: 0xdc2626,
    emissive: 0xef4444,
    emissiveIntensity: 1.0,
    roughness: 0.15,
  });
  for (const sx of [1, -1]) {
    const tl = new THREE.Mesh(new RoundedBoxGeometry(0.34, 0.10, 0.09, 3, 0.03), taillightMat);
    tl.position.set(sx * 0.65, 0.79, -2.23);
    tl.rotation.y = sx * 0.28;
    root.add(tl);
  }

  const beamGroup = new THREE.Group();
  const beamMat = new THREE.MeshBasicMaterial({
    color: 0xfef08a,
    transparent: true,
    opacity: 0.36,
    side: THREE.DoubleSide,
    depthWrite: false,
  });
  for (const sx of [1, -1]) {
    const cone = new THREE.Mesh(new THREE.ConeGeometry(0.60, 2.8, 20, 1, true), beamMat);
    cone.rotation.x = -Math.PI / 2;
    cone.position.set(sx * 0.64, 0.58, 3.6);
    beamGroup.add(cone);
  }
  beamGroup.visible = false;
  root.add(beamGroup);

  const hornRings: THREE.Mesh[] = [];
  for (let i = 0; i < 3; i++) {
    const ring = new THREE.Mesh(
      new THREE.TorusGeometry(0.35 + i * 0.22, 0.018, 8, 32),
      new THREE.MeshBasicMaterial({ color: 0xfbbf24, transparent: true, opacity: 0.75 }),
    );
    ring.position.set(0, 0.56, 2.38);
    ring.visible = false;
    root.add(ring);
    hornRings.push(ring);
  }

  // === 12. 3D OPVARMNING / NEDKØLING / AFRIMNING ===
  const climateGroup = new THREE.Group();
  const climateStreams: { mesh: THREE.Mesh; speed: number; phase: number }[] = [];
  for (let i = 0; i < 12; i++) {
    const col = (i % 4) - 1.5;
    const row = Math.floor(i / 4);
    const waveCurve = new THREE.CatmullRomCurve3([
      new THREE.Vector3(0, 0, 0.24),
      new THREE.Vector3(0.05, 0.04, 0.08),
      new THREE.Vector3(-0.05, 0.08, -0.08),
      new THREE.Vector3(0.03, 0.11, -0.24),
    ]);
    const mat = new THREE.MeshBasicMaterial({ color: 0xfb923c, transparent: true, opacity: 0.72, depthWrite: false });
    const m = new THREE.Mesh(new THREE.TubeGeometry(waveCurve, 16, 0.014, 6, false), mat);
    m.position.set(col * 0.32, 0.96 + row * 0.06, 0.55 - row * 0.52);
    climateGroup.add(m);
    climateStreams.push({ mesh: m, speed: 0.55 + (i % 3) * 0.12, phase: i * 0.7 });
  }
  const climateLight = new THREE.PointLight(0xf97316, 0, 3.6, 1.8);
  climateLight.position.set(0, 1.15, 0.15);
  climateGroup.add(climateLight);

  const defrostLines = new THREE.Group();
  const defMat = new THREE.MeshBasicMaterial({ color: 0xf97316, transparent: true, opacity: 0.85 });
  for (let i = 0; i < 4; i++) {
    const t = i / 3;
    const bar = new THREE.Mesh(new THREE.BoxGeometry(1.12 - t * 0.08, 0.012, 0.012), defMat);
    bar.position.set(0, 1.0 + t * 0.22, 0.92 - t * 0.34);
    defrostLines.add(bar);
  }
  defrostLines.visible = false;
  climateGroup.add(defrostLines);
  climateGroup.visible = false;
  root.add(climateGroup);

  // === 13. SENTRY RADAR-RING ===
  const sentryGroup = new THREE.Group();
  const sRing = new THREE.Mesh(
    new THREE.RingGeometry(2.58, 2.66, 64),
    new THREE.MeshBasicMaterial({ color: 0xef4444, transparent: true, opacity: 0.45, side: THREE.DoubleSide }),
  );
  sRing.rotation.x = -Math.PI / 2;
  sRing.position.y = 0.015;
  sentryGroup.add(sRing);
  const sentrySweep = new THREE.Mesh(
    new THREE.CircleGeometry(2.62, 32, 0, Math.PI / 5),
    new THREE.MeshBasicMaterial({ color: 0xef4444, transparent: true, opacity: 0.14, side: THREE.DoubleSide, depthWrite: false }),
  );
  sentrySweep.rotation.x = -Math.PI / 2;
  sentrySweep.position.y = 0.018;
  sentryGroup.add(sentrySweep);
  sentryGroup.visible = false;
  root.add(sentryGroup);

  return {
    root,
    doorFL: dFL.pivot,
    doorFR: dFR.pivot,
    doorRL: dRL.pivot,
    doorRR: dRR.pivot,
    winFL: dFL.winMesh,
    winFR: dFR.winMesh,
    winRL: dRL.winMesh,
    winRR: dRR.winMesh,
    mirrorFL: dFL.mirrorPivot,
    mirrorFR: dFR.mirrorPivot,
    frunkPivot,
    trunkPivot,
    chargePortPivot,
    chargeLedMat,
    cabinLight,
    frunkLight,
    trunkLight,
    screenMat,
    steeringMat,
    seatMats,
    headlightMat,
    beamGroup,
    hornRings,
    chargerGroup,
    cablePulses,
    cableCurve,
    climateGroup,
    climateStreams,
    climateLight,
    defrostLines,
    sentryGroup,
    sentrySweep,
  };
}

interface CustomGLBRig {
  root: THREE.Group;
  mixer?: THREE.AnimationMixer;
  actions: Record<string, THREE.AnimationAction>;
  pivots: Record<string, { obj: THREE.Object3D; baseRot: THREE.Euler }>;
}

function bindCustomGLB(gltf: { scene: THREE.Group; animations: THREE.AnimationClip[] }): CustomGLBRig {
  const root = new THREE.Group();
  const model = gltf.scene;
  const box = new THREE.Box3().setFromObject(model);
  const size = new THREE.Vector3();
  const center = new THREE.Vector3();
  box.getSize(size);
  box.getCenter(center);
  const longest = Math.max(size.x, size.z, 0.001);
  const scale = 4.69 / longest;
  model.scale.setScalar(scale);
  model.position.set(-center.x * scale, -box.min.y * scale, -center.z * scale);
  root.add(model);

  const actions: Record<string, THREE.AnimationAction> = {};
  let mixer: THREE.AnimationMixer | undefined;
  if (gltf.animations && gltf.animations.length > 0) {
    mixer = new THREE.AnimationMixer(model);
    for (const clip of gltf.animations) {
      const n = clip.name.toLowerCase();
      const act = mixer.clipAction(clip);
      act.setLoop(THREE.LoopOnce, 1);
      act.clampWhenFinished = true;
      if (n.includes("frunk") || n.includes("hood")) actions["frunk"] = act;
      else if (n.includes("trunk") || n.includes("boot") || n.includes("liftgate")) actions["trunk"] = act;
      else if (n.includes("charge") && n.includes("port")) actions["charge_port"] = act;
      else if (n.includes("door_fl") || n.includes("door_df") || (n.includes("front") && n.includes("left") && n.includes("door")))
        actions["door_fl"] = act;
      else if (n.includes("door_fr") || n.includes("door_pf") || (n.includes("front") && n.includes("right") && n.includes("door")))
        actions["door_fr"] = act;
      else if (n.includes("door_rl") || n.includes("door_dr") || (n.includes("rear") && n.includes("left") && n.includes("door")))
        actions["door_rl"] = act;
      else if (n.includes("door_rr") || n.includes("door_pr") || (n.includes("rear") && n.includes("right") && n.includes("door")))
        actions["door_rr"] = act;
    }
  }

  const pivots: Record<string, { obj: THREE.Object3D; baseRot: THREE.Euler }> = {};
  model.traverse((o) => {
    const n = o.name.toLowerCase();
    if (!pivots["frunk"] && (n === "frunk" || n.includes("frunk_pivot"))) pivots["frunk"] = { obj: o, baseRot: o.rotation.clone() };
    if (!pivots["trunk"] && (n === "trunk" || n.includes("trunk_pivot"))) pivots["trunk"] = { obj: o, baseRot: o.rotation.clone() };
    if (!pivots["door_fl"] && (n === "door_fl" || n === "door_df")) pivots["door_fl"] = { obj: o, baseRot: o.rotation.clone() };
    if (!pivots["door_fr"] && (n === "door_fr" || n === "door_pf")) pivots["door_fr"] = { obj: o, baseRot: o.rotation.clone() };
    if (!pivots["door_rl"] && (n === "door_rl" || n === "door_dr")) pivots["door_rl"] = { obj: o, baseRot: o.rotation.clone() };
    if (!pivots["door_rr"] && (n === "door_rr" || n === "door_pr")) pivots["door_rr"] = { obj: o, baseRot: o.rotation.clone() };
  });

  return { root, mixer, actions, pivots };
}

export function Tesla3DViewer({
  state,
  cameraPreset,
  cameraTrigger,
  canUploadModel = false,
  onModelToast,
  onCustomModelChange,
}: Props) {
  const containerRef = useRef<HTMLDivElement | null>(null);
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const stateRef = useRef<Tesla3DState>(state);
  stateRef.current = state;

  const [hasCustomGlb, setHasCustomGlb] = useState(false);
  const [glbVersion, setGlbVersion] = useState(0);
  const [uploading, setUploading] = useState(false);
  const [webglFailed, setWebglFailed] = useState(false);

  const cameraGoalRef = useRef<{ pos: THREE.Vector3; target: THREE.Vector3; active: boolean }>({
    pos: new THREE.Vector3(...CAMERA_PRESETS[cameraPreset].pos),
    target: new THREE.Vector3(...CAMERA_PRESETS[cameraPreset].target),
    active: false,
  });

  useEffect(() => {
    const p = CAMERA_PRESETS[cameraPreset] ?? CAMERA_PRESETS.front_left;
    cameraGoalRef.current = {
      pos: new THREE.Vector3(...p.pos),
      target: new THREE.Vector3(...p.target),
      active: true,
    };
  }, [cameraPreset, cameraTrigger]);

  useEffect(() => {
    const el = containerRef.current;
    if (!el) return;

    let renderer: THREE.WebGLRenderer;
    try {
      renderer = new THREE.WebGLRenderer({ antialias: true, alpha: true, powerPreference: "high-performance" });
    } catch {
      setWebglFailed(true);
      return;
    }
    setWebglFailed(false);

    renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2));
    renderer.toneMapping = THREE.ACESFilmicToneMapping;
    renderer.toneMappingExposure = 1.05;
    renderer.outputColorSpace = THREE.SRGBColorSpace;
    renderer.setSize(el.clientWidth || 480, el.clientHeight || 290);
    el.innerHTML = "";
    el.appendChild(renderer.domElement);
    renderer.domElement.style.display = "block";
    renderer.domElement.style.width = "100%";
    renderer.domElement.style.height = "100%";
    renderer.domElement.style.touchAction = "none";

    const scene = new THREE.Scene();

    const pmrem = new THREE.PMREMGenerator(renderer);
    const envTex = pmrem.fromScene(new RoomEnvironment(), 0.04).texture;
    scene.environment = envTex;

    const camera = new THREE.PerspectiveCamera(34, (el.clientWidth || 480) / (el.clientHeight || 290), 0.1, 60);
    camera.position.set(...CAMERA_PRESETS[cameraPreset].pos);

    const controls = new OrbitControls(camera, renderer.domElement);
    controls.target.set(...CAMERA_PRESETS[cameraPreset].target);
    controls.enableDamping = true;
    controls.dampingFactor = 0.07;
    controls.enablePan = false;
    controls.minDistance = 3.2;
    controls.maxDistance = 8.4;
    controls.maxPolarAngle = Math.PI / 2 - 0.04;
    controls.minPolarAngle = 0.12;
    controls.addEventListener("start", () => {
      cameraGoalRef.current.active = false;
    });

    // Dyb studie-lyssætning til mørk Stealth Grey lak
    scene.add(new THREE.AmbientLight(0xdbeafe, 0.35));
    const keyLight = new THREE.DirectionalLight(0xffffff, 1.95);
    keyLight.position.set(4.5, 6.8, 4.2);
    scene.add(keyLight);
    const rimLight = new THREE.DirectionalLight(0x93c5fd, 1.25);
    rimLight.position.set(-5.0, 3.6, -4.5);
    scene.add(rimLight);

    const floorGlow = new THREE.Mesh(
      new THREE.PlaneGeometry(9.5, 9.5),
      new THREE.MeshBasicMaterial({ map: makeFloorStudioTexture(), transparent: true, depthWrite: false }),
    );
    floorGlow.rotation.x = -Math.PI / 2;
    floorGlow.position.y = 0.002;
    scene.add(floorGlow);

    const shadowPlane = new THREE.Mesh(
      new THREE.PlaneGeometry(3.2, 5.8),
      new THREE.MeshBasicMaterial({ map: makeContactShadowTexture(), transparent: true, depthWrite: false }),
    );
    shadowPlane.rotation.x = -Math.PI / 2;
    shadowPlane.position.y = 0.005;
    scene.add(shadowPlane);

    const rig = buildProceduralTeslaModel3(stateRef.current.bodyColor);
    scene.add(rig.root);

    // Indlæs brugerens egen .glb (understøtter både rå glTF, Draco og Meshopt fra tesla-model-extractor!)
    let customRig: CustomGLBRig | null = null;
    let cancelled = false;
    const dracoLoader = new DRACOLoader();
    dracoLoader.setDecoderPath("https://www.gstatic.com/draco/versioned/decoders/1.5.7/");

    const glbUrl = `/api/uploads/veh_${encodeURIComponent(stateRef.current.vehicleId)}.glb?v=${glbVersion}`;
    fetch(glbUrl, { method: "HEAD", credentials: "include" })
      .then((r) => {
        if (cancelled || !r.ok) {
          setHasCustomGlb(false);
          onCustomModelChange?.(false);
          return;
        }
        const loader = new GLTFLoader();
        loader.setDRACOLoader(dracoLoader);
        loader.setMeshoptDecoder(MeshoptDecoder);
        loader.load(
          glbUrl,
          (gltf) => {
            if (cancelled) return;
            customRig = bindCustomGLB(gltf);
            scene.add(customRig.root);
            rig.root.visible = false;
            setHasCustomGlb(true);
            onCustomModelChange?.(true);
          },
          undefined,
          () => {
            if (!cancelled) {
              setHasCustomGlb(false);
              onCustomModelChange?.(false);
            }
          },
        );
      })
      .catch(() => {
        if (!cancelled) {
          setHasCustomGlb(false);
          onCustomModelChange?.(false);
        }
      });

    const ro = new ResizeObserver(() => {
      if (!el) return;
      const w = Math.max(100, el.clientWidth);
      const h = Math.max(100, el.clientHeight);
      camera.aspect = w / h;
      camera.updateProjectionMatrix();
      renderer.setSize(w, h);
    });
    ro.observe(el);

    const clock = new THREE.Clock();
    let rafId = 0;

    const damp = (cur: number, target: number, lambda: number, dt: number) =>
      THREE.MathUtils.lerp(cur, target, 1 - Math.exp(-lambda * dt));

    const animate = () => {
      rafId = window.requestAnimationFrame(animate);
      const dt = Math.min(clock.getDelta(), 0.05);
      const t = clock.elapsedTime;
      const st = stateRef.current;

      if (cameraGoalRef.current.active) {
        camera.position.lerp(cameraGoalRef.current.pos, 1 - Math.exp(-5.5 * dt));
        controls.target.lerp(cameraGoalRef.current.target, 1 - Math.exp(-5.5 * dt));
        if (camera.position.distanceTo(cameraGoalRef.current.pos) < 0.03) {
          cameraGoalRef.current.active = false;
        }
      }
      controls.update();

      if (customRig) {
        customRig.mixer?.update(dt);
        const setClip = (key: string, open: boolean) => {
          const act = customRig?.actions[key];
          if (act) {
            act.paused = false;
            act.timeScale = open ? 1.3 : -1.3;
            if (!act.isRunning()) act.play();
          }
          const piv = customRig?.pivots[key];
          if (piv) {
            const targetAng =
              key === "frunk"
                ? open ? -0.78 : 0
                : key === "trunk"
                  ? open ? 0.95 : 0
                  : key === "door_fl" || key === "door_rl"
                    ? open ? -0.95 : 0
                    : open ? 0.95 : 0;
            if (key === "frunk" || key === "trunk") {
              piv.obj.rotation.x = damp(piv.obj.rotation.x, piv.baseRot.x + targetAng, 6, dt);
            } else {
              piv.obj.rotation.y = damp(piv.obj.rotation.y, piv.baseRot.y + targetAng, 6, dt);
            }
          }
        };
        setClip("frunk", st.frunkOpen);
        setClip("trunk", st.trunkOpen);
        setClip("door_fl", st.doorFL);
        setClip("door_fr", st.doorFR);
        setClip("door_rl", st.doorRL);
        setClip("door_rr", st.doorRR);
        setClip("charge_port", st.chargePortOpen);
      } else {
        rig.doorFL.rotation.y = damp(rig.doorFL.rotation.y, st.doorFL ? -1.02 : 0, 6.5, dt);
        rig.doorFR.rotation.y = damp(rig.doorFR.rotation.y, st.doorFR ? 1.02 : 0, 6.5, dt);
        rig.doorRL.rotation.y = damp(rig.doorRL.rotation.y, st.doorRL ? -0.95 : 0, 6.5, dt);
        rig.doorRR.rotation.y = damp(rig.doorRR.rotation.y, st.doorRR ? 0.95 : 0, 6.5, dt);

        rig.winFL.position.y = damp(rig.winFL.position.y, st.winFL ? 0.04 : 0.25, 7, dt);
        rig.winFR.position.y = damp(rig.winFR.position.y, st.winFR ? 0.04 : 0.25, 7, dt);
        rig.winRL.position.y = damp(rig.winRL.position.y, st.winRL ? 0.04 : 0.25, 7, dt);
        rig.winRR.position.y = damp(rig.winRR.position.y, st.winRR ? 0.04 : 0.25, 7, dt);

        rig.mirrorFL.rotation.y = damp(rig.mirrorFL.rotation.y, st.locked ? 0.95 : 0, 7, dt);
        rig.mirrorFR.rotation.y = damp(rig.mirrorFR.rotation.y, st.locked ? -0.95 : 0, 7, dt);

        rig.frunkPivot.rotation.x = damp(rig.frunkPivot.rotation.x, st.frunkOpen ? -0.82 : 0, 5.8, dt);
        rig.trunkPivot.rotation.x = damp(rig.trunkPivot.rotation.x, st.trunkOpen ? 1.04 : 0, 5.8, dt);

        const anyDoor = st.doorFL || st.doorFR || st.doorRL || st.doorRR;
        rig.cabinLight.intensity = damp(rig.cabinLight.intensity, anyDoor ? 2.4 : 0.12, 6, dt);
        rig.frunkLight.intensity = damp(rig.frunkLight.intensity, st.frunkOpen ? 2.2 : 0, 6, dt);
        rig.trunkLight.intensity = damp(rig.trunkLight.intensity, st.trunkOpen ? 2.2 : 0, 6, dt);

        const portOpen = st.chargePortOpen || st.isPlugged || st.isCharging;
        rig.chargePortPivot.rotation.y = damp(rig.chargePortPivot.rotation.y, portOpen ? -1.15 : 0, 8, dt);
        if (st.isCharging) {
          rig.chargeLedMat.color.setHex(0x10b981);
          rig.chargeLedMat.emissive.setHex(0x10b981);
          rig.chargeLedMat.emissiveIntensity = 1.4 + Math.sin(t * 4.5) * 0.9;
        } else if (st.isPlugged) {
          rig.chargeLedMat.color.setHex(0x38bdf8);
          rig.chargeLedMat.emissive.setHex(0x38bdf8);
          rig.chargeLedMat.emissiveIntensity = 1.4;
        } else if (portOpen) {
          rig.chargeLedMat.color.setHex(0xf8fafc);
          rig.chargeLedMat.emissive.setHex(0xf8fafc);
          rig.chargeLedMat.emissiveIntensity = 1.2;
        } else {
          rig.chargeLedMat.emissiveIntensity = 0;
        }
        rig.chargerGroup.visible = st.isPlugged || st.isCharging;
        if (rig.chargerGroup.visible) {
          for (const p of rig.cablePulses) {
            p.mesh.visible = st.isCharging;
            if (st.isCharging) {
              const u = (p.offset + t * 0.55) % 1;
              rig.cableCurve.getPointAt(u, p.mesh.position);
            }
          }
        }

        const applySeat = (mat: THREE.MeshStandardMaterial, lvl: number) => {
          mat.emissive.setHex(heatEmissive(lvl));
          mat.emissiveIntensity = damp(mat.emissiveIntensity, lvl > 0 ? 0.35 + lvl * 0.25 : 0, 6, dt);
        };
        applySeat(rig.seatMats.fl, st.seatFL);
        applySeat(rig.seatMats.fr, st.seatFR);
        applySeat(rig.seatMats.rl, st.seatRL);
        applySeat(rig.seatMats.rc, st.seatRC);
        applySeat(rig.seatMats.rr, st.seatRR);
        rig.steeringMat.emissive.setHex(st.steeringHeater ? 0xf97316 : 0x000000);
        rig.steeringMat.emissiveIntensity = damp(rig.steeringMat.emissiveIntensity, st.steeringHeater ? 0.95 : 0, 6, dt);

        rig.climateGroup.visible = st.climateOn || st.defrostOn;
        if (rig.climateGroup.visible) {
          const hex = st.defrostOn ? 0xf97316 : st.isCooling ? 0x38bdf8 : 0xfb923c;
          rig.climateLight.color.setHex(hex);
          rig.climateLight.intensity = 1.8 + Math.sin(t * 3.2) * 0.5;
          rig.defrostLines.visible = st.defrostOn;
          for (const s of rig.climateStreams) {
            const mat = s.mesh.material as THREE.MeshBasicMaterial;
            mat.color.setHex(hex);
            const prog = (t * s.speed + s.phase) % 1;
            s.mesh.position.z = 0.72 - prog * 1.55;
            s.mesh.position.y = 0.98 + Math.sin(prog * Math.PI) * 0.16;
            mat.opacity = Math.sin(prog * Math.PI) * 0.78;
          }
        }

        rig.sentryGroup.visible = st.sentryOn;
        if (st.sentryOn) {
          rig.sentrySweep.rotation.z = -t * 1.4;
          rig.screenMat.color.setHex(0xef4444);
          rig.screenMat.emissive.setHex(0xef4444);
          rig.screenMat.emissiveIntensity = 1.5 + Math.sin(t * 4) * 0.5;
        } else if (st.climateOn) {
          rig.screenMat.color.setHex(st.isCooling ? 0x38bdf8 : 0xf97316);
          rig.screenMat.emissive.setHex(st.isCooling ? 0x38bdf8 : 0xf97316);
          rig.screenMat.emissiveIntensity = 0.9;
        } else {
          rig.screenMat.color.setHex(0x0ea5e9);
          rig.screenMat.emissive.setHex(0x0284c7);
          rig.screenMat.emissiveIntensity = 0.6;
        }

        const flashPulse = st.flashing ? Math.abs(Math.sin(t * 14)) : 0;
        rig.beamGroup.visible = st.flashing && flashPulse > 0.3;
        rig.headlightMat.emissiveIntensity = st.flashing ? 0.8 + flashPulse * 4.5 : 0.75;

        for (let i = 0; i < rig.hornRings.length; i++) {
          const r = rig.hornRings[i];
          r.visible = st.honking;
          if (st.honking) {
            const p = (t * 1.8 + i * 0.33) % 1;
            r.scale.setScalar(0.6 + p * 2.2);
            r.position.z = 2.38 + p * 1.4;
            (r.material as THREE.MeshBasicMaterial).opacity = (1 - p) * 0.85;
          }
        }
      }

      renderer.render(scene, camera);
    };

    animate();

    return () => {
      cancelled = true;
      window.cancelAnimationFrame(rafId);
      ro.disconnect();
      dracoLoader.dispose();
      controls.dispose();
      envTex.dispose();
      pmrem.dispose();
      renderer.dispose();
    };
  }, [state.vehicleId, glbVersion]);

  const handleUpload = async (file: File | undefined) => {
    if (!file) return;
    setUploading(true);
    try {
      await api.uploadVehicleModel3D(state.vehicleId, file);
      setGlbVersion((v) => v + 1);
      onModelToast?.("3D-model (.glb) uploadet og indlæst!");
    } catch (e) {
      onModelToast?.((e as Error).message, true);
    } finally {
      setUploading(false);
      if (fileInputRef.current) fileInputRef.current.value = "";
    }
  };

  const handleRemove = async () => {
    setUploading(true);
    try {
      await api.deleteVehicleModel3D(state.vehicleId);
      setHasCustomGlb(false);
      onCustomModelChange?.(false);
      setGlbVersion((v) => v + 1);
      onModelToast?.("Vendte tilbage til indbygget 3D Model 3");
    } catch (e) {
      onModelToast?.((e as Error).message, true);
    } finally {
      setUploading(false);
    }
  };

  if (webglFailed) {
    return (
      <div className="h-[260px] flex items-center justify-center text-xs text-slate-400 px-4 text-center">
        WebGL 3D er ikke tilgængelig i denne browser – brug fanen &quot;3D Foto&quot; for fotorealistisk visning.
      </div>
    );
  }

  return (
    <div className="relative w-full h-[270px] sm:h-[325px]">
      <div ref={containerRef} className="w-full h-full cursor-grab active:cursor-grabbing" />

      <div className="absolute bottom-2 left-2.5 right-2.5 z-10 flex items-center justify-between gap-2 pointer-events-none">
        <span className="px-2 py-0.5 rounded-full bg-black/45 backdrop-blur-sm border border-white/10 text-[10px] text-slate-300 inline-flex items-center gap-1">
          <RotateCcw className="w-2.5 h-2.5" /> Træk for at rotere 360°
        </span>

        {canUploadModel && (
          <div className="pointer-events-auto flex items-center gap-1">
            <input
              ref={fileInputRef}
              type="file"
              accept=".glb"
              className="hidden"
              onChange={(e) => void handleUpload(e.target.files?.[0])}
            />
            <button
              type="button"
              disabled={uploading}
              onClick={() => fileInputRef.current?.click()}
              title="Upload din egen .glb 3D-model (fx fra tesla-model-extractor)"
              className="ev-press px-2 py-1 rounded-lg bg-black/50 backdrop-blur-sm border border-white/15 text-[10px] font-semibold text-slate-200 hover:text-white inline-flex items-center gap-1"
            >
              <Upload className="w-2.5 h-2.5" />
              <span>{uploading ? "Uploader…" : hasCustomGlb ? "Skift .glb" : "Upload egen .glb"}</span>
            </button>
            {hasCustomGlb && (
              <button
                type="button"
                disabled={uploading}
                onClick={() => void handleRemove()}
                title="Fjern uploadet .glb"
                className="ev-press p-1 rounded-lg bg-red-500/20 border border-red-500/40 text-red-300 hover:text-white"
              >
                <Trash2 className="w-3 h-3" />
              </button>
            )}
          </div>
        )}
      </div>
    </div>
  );
}
