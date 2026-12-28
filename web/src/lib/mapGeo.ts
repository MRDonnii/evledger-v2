import type { MapChargerStation } from "../api/client";

export interface LatLon {
  lat: number;
  lon: number;
}

export interface Point {
  x: number;
  y: number;
}

export type StationKind = "all" | "supercharger" | "other";

export const FAST_KW = 100;
export const MIN_ZOOM = 6;
export const MAX_ZOOM = 18;

// Web Mercator med 256 px fliser
export function toPx({ lat, lon }: LatLon, zoom: number): Point {
  const size = 256 * 2 ** zoom;
  const rad = (Math.max(-85, Math.min(85, lat)) * Math.PI) / 180;
  return {
    x: ((lon + 180) / 360) * size,
    y: ((1 - Math.log(Math.tan(rad) + 1 / Math.cos(rad)) / Math.PI) / 2) * size,
  };
}

export function fromPx({ x, y }: Point, zoom: number): LatLon {
  const size = 256 * 2 ** zoom;
  const n = Math.PI - (2 * Math.PI * y) / size;
  return { lat: (180 / Math.PI) * Math.atan(Math.sinh(n)), lon: (x / size) * 360 - 180 };
}

export function distanceKm(a: LatLon, b: LatLon): number {
  const rad = Math.PI / 180;
  const x = (b.lon - a.lon) * rad * Math.cos(((a.lat + b.lat) / 2) * rad);
  const y = (b.lat - a.lat) * rad;
  return Math.hypot(x, y) * 6371;
}

export function kmPerPx(lat: number, zoom: number): number {
  return (40075 * Math.cos((lat * Math.PI) / 180)) / (256 * 2 ** zoom);
}

export function isSupercharger(st: MapChargerStation): boolean {
  return st.kind === "supercharger" || (st.operator ?? "").trim().toLowerCase().startsWith("tesla");
}

export function matchesFilter(st: MapChargerStation, kind: StationKind, fastOnly: boolean): boolean {
  if (kind !== "all" && isSupercharger(st) !== (kind === "supercharger")) return false;
  return !fastOnly || (st.max_kw ?? 0) >= FAST_KW;
}

export function stationColor(st: MapChargerStation): string {
  if (isSupercharger(st)) return "#e31937";
  return (st.max_kw ?? 0) >= FAST_KW ? "#0284c7" : "#15803d";
}
