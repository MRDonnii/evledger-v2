import { memo, useEffect, useRef, useState } from "react";
import { Zap } from "lucide-react";
import type { MapChargerStation, Trip } from "../api/client";
import { distanceKm, hasRoute, isSupercharger, stationColor, toPx, tripPoints, type LatLon, type Point } from "../lib/mapGeo";

// Lagene ligger fast i forhold til `origin` (pixel-koordinat). Kun det ydre lag flyttes, når kortet panoreres
// eller følger bilen, så fliser og ladestandere ikke gentegnes for hvert billede.

export type MapStyle = "dark" | "satellite";

// Begge kort kommer fra Esri og kræver ingen nøgle. (CARTO's mørke fliser gør: de stemples "API KEY REQUIRED".)
const ESRI = "https://server.arcgisonline.com/ArcGIS/rest/services";
const TILE_LAYERS: Record<MapStyle, { path: string; opacity: number }[]> = {
  // Grundkortet dæmpes mod den sorte baggrund, mens vej- og bynavne står klart
  dark: [
    { path: "Canvas/World_Dark_Gray_Base", opacity: 0.62 },
    { path: "Canvas/World_Dark_Gray_Reference", opacity: 1 },
  ],
  satellite: [{ path: "World_Imagery", opacity: 1 }],
};
// Tættere på end dette har kilden ingen fliser, så de forstørres
const TILE_MAX_ZOOM: Record<MapStyle, number> = { dark: 16, satellite: 18 };

/** Flisernes eget zoomtrin og deres størrelse på skærmen. */
export function tileGrid(style: MapStyle, zoom: number): { tileZoom: number; size: number } {
  const tileZoom = Math.min(zoom, TILE_MAX_ZOOM[style]);
  return { tileZoom, size: 256 * 2 ** (zoom - tileZoom) };
}

interface TileLayerProps {
  style: MapStyle;
  zoom: number;
  x0: number;
  x1: number;
  y0: number;
  y1: number;
  originX: number;
  originY: number;
}

export const TileLayer = memo(function TileLayer({ style, zoom, x0, x1, y0, y1, originX, originY }: TileLayerProps) {
  const { tileZoom, size } = tileGrid(style, zoom);
  const count = 2 ** tileZoom;
  const tiles = [];
  for (const layer of TILE_LAYERS[style]) {
    for (let ty = Math.max(0, y0); ty <= Math.min(count - 1, y1); ty++) {
      for (let tx = x0; tx <= x1; tx++) {
        const x = ((tx % count) + count) % count;
        tiles.push(
          <img
            key={`${layer.path}-${zoom}-${tx}-${ty}`}
            src={`${ESRI}/${layer.path}/MapServer/tile/${tileZoom}/${ty}/${x}`}
            alt=""
            draggable={false}
            className="absolute max-w-none pointer-events-none"
            style={{
              left: tx * size - originX,
              top: ty * size - originY,
              width: size,
              height: size,
              opacity: layer.opacity,
            }}
          />,
        );
      }
    }
  }
  return <>{tiles}</>;
});

interface StationLayerProps {
  stations: MapChargerStation[];
  zoom: number;
  originX: number;
  originY: number;
  selectedId?: string;
  onSelect: (st: MapChargerStation) => void;
}

export const StationLayer = memo(function StationLayer({
  stations,
  zoom,
  originX,
  originY,
  selectedId,
  onSelect,
}: StationLayerProps) {
  // Langt ude ville mærkaterne dække hinanden, så dér vises kun prikker
  const dots = zoom < 10;
  return (
    <>
      {stations.map((st) => {
        const p = toPx(st, zoom);
        const tesla = isSupercharger(st);
        const selected = st.id === selectedId;
        const compact = dots && !selected;
        return (
          <button
            key={st.id}
            type="button"
            onClick={() => onSelect(st)}
            aria-label={st.name}
            style={{
              left: p.x - originX,
              top: p.y - originY,
              background: stationColor(st),
              zIndex: selected ? 25 : tesla ? 18 : 10,
            }}
            className={`ev-press absolute -translate-x-1/2 -translate-y-1/2 rounded-full text-white shadow-lg border flex items-center gap-1 whitespace-nowrap text-[11px] font-bold ${
              compact ? "w-3.5 h-3.5 border-white/60" : "px-2 py-1"
            } ${selected ? "scale-125 border-white ring-2 ring-white/60" : compact ? "" : "border-white/70"}`}
          >
            {!compact && (
              <>
                <Zap className="w-3 h-3 fill-current shrink-0" />
                {st.max_kw ? <span>{Math.round(st.max_kw)}</span> : null}
                {st.price != null && (
                  <span className="text-[10px] font-semibold bg-black/30 px-1 rounded">
                    {st.price.toFixed(2).replace(".", ",")}
                  </span>
                )}
              </>
            )}
          </button>
        );
      })}
    </>
  );
});

interface RouteLayerProps {
  route: [number, number][];
  head: LatLon;
  target: LatLon;
  zoom: number;
  origin: Point;
}

export function RouteLayer({ route, head, target, zoom, origin }: RouteLayerProps) {
  // Nyeste punkt er dér, bilen er på vej hen. Linjen skal slutte ved bilen og ikke foran den.
  const last = route[route.length - 1];
  const passed = last && distanceKm({ lat: last[0], lon: last[1] }, target) < 0.02 ? route.slice(0, -1) : route;
  const points = [...passed.map(([lat, lon]) => ({ lat, lon })), head]
    .map((ll) => {
      const p = toPx(ll, zoom);
      return `${(p.x - origin.x).toFixed(1)},${(p.y - origin.y).toFixed(1)}`;
    })
    .join(" ");
  const line = { points, fill: "none", strokeLinecap: "round", strokeLinejoin: "round" } as const;
  return (
    <svg width="1" height="1" className="absolute left-0 top-0 overflow-visible pointer-events-none" style={{ zIndex: 8 }}>
      <polyline {...line} stroke="#22d3ee" strokeOpacity={0.18} strokeWidth={16} />
      <polyline {...line} stroke="#38bdf8" strokeOpacity={0.4} strokeWidth={9} />
      <polyline {...line} stroke="#a5f3fc" strokeWidth={3.5} />
    </svg>
  );
}

interface TripLayerProps {
  trips: Trip[];
  selectedId: string | null;
  zoom: number;
  originX: number;
  originY: number;
  onSelect: (id: string) => void;
}

/** Kørte ture. Er vejen ikke gemt, vises en stiplet linje fra start til slut. */
export const TripLayer = memo(function TripLayer({ trips, selectedId, zoom, originX, originY, onSelect }: TripLayerProps) {
  const drawn = trips
    .map((trip) => ({ trip, on: selectedId === trip.id, pts: tripPoints(trip).map((ll) => toPx(ll, zoom)) }))
    .filter((t) => t.pts.length > 1)
    .sort((a, b) => Number(a.on) - Number(b.on));
  return (
    <svg width="1" height="1" className="absolute left-0 top-0 overflow-visible" style={{ zIndex: 8 }}>
      {drawn.map(({ trip, on, pts }) => {
        const xy = pts.map((p) => [p.x - originX, p.y - originY]);
        const points = xy.map(([x, y]) => `${x.toFixed(1)},${y.toFixed(1)}`).join(" ");
        const known = hasRoute(trip);
        const faded = selectedId != null && !on;
        const line = { points, fill: "none", strokeLinecap: "round", strokeLinejoin: "round" } as const;
        const [sx, sy] = xy[0];
        const [ex, ey] = xy[xy.length - 1];
        return (
          <g key={trip.id} opacity={faded ? 0.35 : 1} onClick={() => onSelect(trip.id)} className="cursor-pointer">
            <polyline {...line} stroke="transparent" strokeWidth={24} pointerEvents="stroke" />
            <polyline {...line} stroke="#020617" strokeOpacity={0.6} strokeWidth={on ? 9 : 7} strokeDasharray={known ? undefined : "2 11"} />
            <polyline {...line} stroke={on ? "#7dd3fc" : "#38bdf8"} strokeWidth={on ? 5 : 3.5} strokeDasharray={known ? undefined : "2 11"} />
            {!faded && (
              <>
                <circle cx={sx} cy={sy} r="6" fill="#fff" stroke="#0369a1" strokeWidth="3" />
                <circle cx={ex} cy={ey} r="7" fill="#22c55e" stroke="#fff" strokeWidth="3" />
              </>
            )}
          </g>
        );
      })}
    </svg>
  );
});

interface CarMarkerProps {
  x: number;
  y: number;
  heading: number | null;
  live: boolean;
  badge: string;
}

export function CarMarker({ x, y, heading, live, badge }: CarMarkerProps) {
  const angle = useContinuousAngle(heading);
  return (
    <div className="absolute pointer-events-none" style={{ left: x, top: y, zIndex: 30 }}>
      <div className="absolute w-24 h-24 -left-12 -top-12">
        {live && <div className="ev-car-halo absolute inset-0 rounded-full bg-sky-400/45" />}
        <svg viewBox="-48 -48 96 96" className="ev-car-turn absolute inset-0" style={{ transform: `rotate(${angle}deg)` }}>
          <circle r="25" fill="#0b1220" fillOpacity="0.72" stroke={live ? "#38bdf8" : "#e2e8f0"} strokeWidth="2" />
          {heading != null && <path d="M0 -42 L9 -28 Q0 -32 -9 -28 Z" fill={live ? "#38bdf8" : "#e2e8f0"} />}
          <path
            d="M-6.5 -18 Q0 -21 6.5 -18 Q9 -16 9 -10 L9.4 12 Q9.4 18 6 19 Q0 20.5 -6 19 Q-9.4 18 -9.4 12 L-9 -10 Q-9 -16 -6.5 -18 Z"
            fill="#f1f5f9"
          />
          <path d="M-6.8 -7 Q0 -11 6.8 -7 L5.6 -1.5 Q0 -3.5 -5.6 -1.5 Z" fill="#1e293b" />
          <path d="M-5.6 0 Q0 -2 5.6 0 L5.6 8 Q0 9.5 -5.6 8 Z" fill="#334155" />
          <path d="M-5.6 9.8 Q0 11.2 5.6 9.8 L6.3 14 Q0 15.8 -6.3 14 Z" fill="#1e293b" />
          <path d="M-9.4 -6.5 L-12 -5 M9.4 -6.5 L12 -5" stroke="#f1f5f9" strokeWidth="2" strokeLinecap="round" />
          <path d="M-6.4 -16.4 L-3.4 -17.6 M6.4 -16.4 L3.4 -17.6" stroke="#7dd3fc" strokeWidth="1.8" strokeLinecap="round" />
          <path d="M-7.4 17 L-3.6 18 M7.4 17 L3.6 18" stroke="#ef4444" strokeWidth="1.8" strokeLinecap="round" />
        </svg>
      </div>
      <div className="absolute top-8 -translate-x-1/2 px-2 py-0.5 rounded-full bg-zinc-950/90 border border-white/20 text-white text-[11px] font-bold whitespace-nowrap tabular shadow-lg">
        {badge}
      </div>
    </div>
  );
}

/** Lægger vinkler sammen, så 359° → 1° drejer 2° og ikke hele vejen rundt. */
function useContinuousAngle(heading: number | null): number {
  const angle = useRef(heading ?? 0);
  if (heading != null) {
    const delta = ((((heading - angle.current) % 360) + 540) % 360) - 180;
    angle.current += delta;
  }
  return angle.current;
}

/** Glider jævnt mellem to GPS-målinger i cirka den tid, der går mellem dem. */
export function useGlide(target: LatLon | null): LatLon | null {
  const [pos, setPos] = useState(target);
  const current = useRef(target);
  const lastAt = useRef(0);
  const lat = target?.lat;
  const lon = target?.lon;

  useEffect(() => {
    if (lat == null || lon == null) {
      current.current = null;
      setPos(null);
      return;
    }
    const to = { lat, lon };
    const from = current.current;
    const now = performance.now();
    const gap = now - lastAt.current;
    lastAt.current = now;
    const still = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    // Store spring (ny bil, lang pause) vises med det samme
    if (!from || still || gap > 30_000 || distanceKm(from, to) > 1.5) {
      current.current = to;
      setPos(to);
      return;
    }
    const duration = Math.min(5500, Math.max(800, gap));
    let frame = 0;
    const step = (t: number) => {
      const k = Math.min(1, Math.max(0, (t - now) / duration));
      const next = { lat: from.lat + (to.lat - from.lat) * k, lon: from.lon + (to.lon - from.lon) * k };
      current.current = next;
      setPos(next);
      if (k < 1) frame = requestAnimationFrame(step);
    };
    frame = requestAnimationFrame(step);
    return () => cancelAnimationFrame(frame);
  }, [lat, lon]);

  return pos;
}
