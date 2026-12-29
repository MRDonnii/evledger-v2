import type { MapChargerStation, Trip } from "../api/client";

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

export function hasRoute(trip: Trip): boolean {
  return (trip.route?.length ?? 0) > 1;
}

/** Turens vej, eller kun start og slut, hvis vejen ikke er gemt. Tom, når turen ingen positioner har. */
export function tripPoints(trip: Trip): LatLon[] {
  if (hasRoute(trip)) return trip.route!.map(([lat, lon]) => ({ lat, lon }));
  const { start_lat: a, start_lon: b, end_lat: c, end_lon: d } = trip;
  if (!a || !b || !c || !d) return [];
  return [{ lat: a, lon: b }, { lat: c, lon: d }];
}

/** Det tætteste zoomtrin, hvor alle punkter kan ses på `w` x `h` px. */
export function fitPoints(points: LatLon[], w: number, h: number): { center: LatLon; zoom: number } | null {
  if (points.length === 0) return null;
  for (let zoom = 16; ; zoom--) {
    const px = points.map((p) => toPx(p, zoom));
    const xs = px.map((p) => p.x);
    const ys = px.map((p) => p.y);
    const [x0, x1, y0, y1] = [Math.min(...xs), Math.max(...xs), Math.min(...ys), Math.max(...ys)];
    if (zoom <= MIN_ZOOM || (x1 - x0 <= w && y1 - y0 <= h))
      return { center: fromPx({ x: (x0 + x1) / 2, y: (y0 + y1) / 2 }, zoom), zoom };
  }
}
