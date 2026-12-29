import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  Car,
  ExternalLink,
  Loader2,
  LocateFixed,
  Map as MapIcon,
  Minus,
  Navigation,
  Plus,
  RefreshCw,
  Route,
  Satellite,
  Search,
  X,
  Zap,
} from "lucide-react";
import { api, type DashboardState, type MapChargerStation, type Trip, type VehicleView } from "../api/client";
import { CarMarker, RouteLayer, StationLayer, TileLayer, TripLayer, tileGrid, useGlide, type MapStyle } from "../components/MapLayers";
import { fmtDuration, fmtKm, fmtPrice, fmtTime } from "../lib/format";
import {
  distanceKm,
  FAST_KW,
  fitPoints,
  fromPx,
  hasRoute,
  isSupercharger,
  kmPerPx,
  matchesFilter,
  MAX_ZOOM,
  MIN_ZOOM,
  stationColor,
  toPx,
  tripPoints,
  type LatLon,
  type StationKind,
} from "../lib/mapGeo";

interface Props {
  state: DashboardState;
  selectedVehicleId: string;
  onToast: (msg: string, isError?: boolean) => void;
}

type MapMode = "car" | "trips" | "chargers";

interface MapPrefs {
  mode: MapMode;
  style: MapStyle;
  kind: StationKind;
  fast: boolean;
}

const PREFS_KEY = "evledger_map";
const DEFAULT_PREFS: MapPrefs = { mode: "car", style: "dark", kind: "all", fast: false };
const NO_TRIPS: Trip[] = [];
const DENMARK: LatLon = { lat: 56.15, lon: 10.2 };
const MODES: { id: MapMode; label: string; icon: typeof Car }[] = [
  { id: "car", label: "Bilen", icon: Car },
  { id: "trips", label: "Ture", icon: Route },
  { id: "chargers", label: "Ladestandere", icon: Zap },
];
const KINDS: { id: StationKind; label: string }[] = [
  { id: "all", label: "Alle" },
  { id: "supercharger", label: "Supercharger" },
  { id: "other", label: "Andre" },
];

function loadPrefs(): MapPrefs {
  try {
    return { ...DEFAULT_PREFS, ...JSON.parse(localStorage.getItem(PREFS_KEY) ?? "{}") };
  } catch {
    return DEFAULT_PREFS;
  }
}

function vehiclePosition(view?: VehicleView): LatLon | null {
  const lat = view?.telemetry?.latitude;
  const lon = view?.telemetry?.longitude;
  if (lat == null || lon == null || (Math.abs(lat) < 0.1 && Math.abs(lon) < 0.1)) return null;
  return { lat, lon };
}

function isDriving(view?: VehicleView): boolean {
  const tel = view?.telemetry;
  if (!tel?.awake) return false;
  return ["D", "R", "N"].includes((tel.shift_state ?? "").toUpperCase()) || (tel.speed_kmh ?? 0) >= 2;
}

function halfDiagonal(box: { w: number; h: number }): number {
  return Math.hypot(box.w, box.h) / 2;
}

export function MapPage({ state, selectedVehicleId, onToast }: Props) {
  const view = state.vehicles.find((v) => v.vehicle.id === selectedVehicleId) ?? state.vehicles[0];
  const vehicleId = view?.vehicle.id ?? "";
  const target = vehiclePosition(view);
  const driving = isDriving(view);
  // Måles mod serverens ur, så et skævt ur på telefonen ikke giver falsk "live"
  const telemetryAge = Date.parse(state.updated_at) - Date.parse(view?.telemetry?.updated_at ?? "");
  const live = driving && telemetryAge < 60_000;
  const car = useGlide(target);

  const [prefs, setPrefs] = useState(loadPrefs);
  const [zoom, setZoom] = useState(driving ? 15 : 14);
  const [follow, setFollow] = useState(true);
  const [manualCenter, setManualCenter] = useState<LatLon>(target ?? DENMARK);
  const center = follow && car ? car : manualCenter;

  const [query, setQuery] = useState("");
  const [activeQuery, setActiveQuery] = useState("");
  const [stations, setStations] = useState<MapChargerStation[]>([]);
  const [totalInRadius, setTotalInRadius] = useState(0);
  const [databaseCount, setDatabaseCount] = useState<number | null>(null);
  const [selected, setSelected] = useState<MapChargerStation | null>(null);
  const [loading, setLoading] = useState(false);
  const [failed, setFailed] = useState(false);

  const showChargers = prefs.mode === "chargers";
  const showTrips = prefs.mode === "trips";
  const updatePrefs = (patch: Partial<MapPrefs>) => setPrefs((p) => ({ ...p, ...patch }));
  useEffect(() => {
    try {
      localStorage.setItem(PREFS_KEY, JSON.stringify(prefs));
    } catch {
      /* privat browsing: valget gælder så kun nu */
    }
  }, [prefs]);

  // --- Kortets størrelse og udsnit ---
  const boxRef = useRef<HTMLDivElement>(null);
  const [box, setBox] = useState({ w: 800, h: 560 });
  useEffect(() => {
    const el = boxRef.current;
    if (!el) return;
    const ro = new ResizeObserver(() => setBox({ w: el.clientWidth, h: el.clientHeight }));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const centerPx = toPx(center, zoom);
  // Nulpunktet hopper kun for hver 4096 px, så lagene normalt ligger helt stille
  const originX = Math.floor(centerPx.x / 4096) * 4096;
  const originY = Math.floor(centerPx.y / 4096) * 4096;
  const left = centerPx.x - box.w / 2;
  const top = centerPx.y - box.h / 2;
  const tileSize = tileGrid(prefs.style, zoom).size;

  // --- Ladestandere ---
  const requestId = useRef(0);
  const fetched = useRef<{ center: LatLon; zoom: number; radius: number } | null>(null);
  const latest = useRef({ center, zoom, box });
  latest.current = { center, zoom, box };

  const fetchChargers = useCallback(
    async (kind: StationKind, fast: boolean, q: string) => {
      const id = ++requestId.current;
      const { center: c, zoom: z, box: b } = latest.current;
      const radius = Math.round(Math.min(200, Math.max(5, halfDiagonal(b) * kmPerPx(c.lat, z) * 1.4)));
      fetched.current = { center: c, zoom: z, radius };
      setLoading(true);
      try {
        const res = await api.mapChargers({
          lat: c.lat,
          lon: c.lon,
          radius_km: radius,
          kind,
          min_kw: fast ? FAST_KW : 0,
          q,
          limit: 400,
        });
        if (id !== requestId.current) return; // Et nyere opslag er på vej
        const list = res.stations ?? [];
        setStations(list);
        setTotalInRadius(res.total_in_radius ?? 0);
        // Er listen skåret af, dækker den kun ud til den fjerneste station
        if (res.total_in_radius > list.length) fetched.current.radius = list[list.length - 1]?.distance_km ?? radius;
        setFailed(false);
        if (res.afir?.sites != null) setDatabaseCount(res.afir.sites + (res.afir.superchargers || 0));
        if (q && res.resolved_place) {
          // Søgningen var et bynavn: flyt kortet derhen og vis alt omkring byen
          const place = { lat: res.center_lat, lon: res.center_lon };
          fetched.current = { center: place, zoom: 12, radius };
          setFollow(false);
          setManualCenter(place);
          setZoom(12);
          setActiveQuery("");
        }
      } catch (e) {
        if (id !== requestId.current) return;
        setFailed(true);
        onToast((e as Error).message, true);
      } finally {
        if (id === requestId.current) setLoading(false);
      }
    },
    [onToast],
  );

  useEffect(() => {
    if (showChargers) void fetchChargers(prefs.kind, prefs.fast, activeQuery);
    // En tømt søgning efter et by-opslag må ikke hente igen; det klares af udsnittet herunder
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [showChargers, prefs.kind, prefs.fast, fetchChargers]);

  // Hent igen når udsnittet når ud over det hentede område. Sker ikke under en tekstsøgning, så træfferne bliver stående.
  const scale = kmPerPx(center.lat, zoom);
  const moved =
    !fetched.current ||
    fetched.current.zoom !== zoom ||
    distanceKm(fetched.current.center, center) >
      Math.max(Math.min(box.w, box.h) * 0.3 * scale, fetched.current.radius - halfDiagonal(box) * scale);
  useEffect(() => {
    if (!showChargers || !moved || activeQuery) return;
    const t = window.setTimeout(() => void fetchChargers(prefs.kind, prefs.fast, ""), 450);
    return () => window.clearTimeout(t);
  }, [moved, zoom, showChargers, prefs.kind, prefs.fast, activeQuery, fetchChargers]);

  const search = (q: string) => {
    setActiveQuery(q);
    void fetchChargers(prefs.kind, prefs.fast, q);
  };

  // Filtreres også her, så et tryk virker straks, mens serveren finder resten af området
  const visible = useMemo(
    () => stations.filter((st) => matchesFilter(st, prefs.kind, prefs.fast)),
    [stations, prefs.kind, prefs.fast],
  );
  const shownStation = showChargers && selected && matchesFilter(selected, prefs.kind, prefs.fast) ? selected : null;

  // --- Live kørespor ---
  const [trail, setTrail] = useState<{ vehicleId: string; points: [number, number][] }>({ vehicleId: "", points: [] });
  const lat = target?.lat;
  const lon = target?.lon;
  useEffect(() => {
    setTrail((prev) => {
      const points = prev.vehicleId === vehicleId ? prev.points : [];
      if (!driving || lat == null || lon == null) return points.length || prev.vehicleId !== vehicleId ? { vehicleId, points: [] } : prev;
      const last = points[points.length - 1];
      if (last && distanceKm({ lat: last[0], lon: last[1] }, { lat, lon }) < 0.015) return prev;
      return { vehicleId, points: [...points, [lat, lon] as [number, number]].slice(-500) };
    });
  }, [vehicleId, driving, lat, lon]);
  const serverRoute = view?.active_trip_route ?? [];
  // Serveren kender hele turen. Browserens eget spor bruges kun, hvis serveren ikke har et.
  const route = serverRoute.length > 0 ? serverRoute : trail.vehicleId === vehicleId ? trail.points : [];

  // --- Kørte ture ---
  const [trips, setTrips] = useState<Trip[] | null>(null);
  const [tripsFailed, setTripsFailed] = useState(false);
  const [day, setDay] = useState("");
  const [tripId, setTripId] = useState<string | null>(null);
  useEffect(() => {
    if (!showTrips) return;
    let gone = false;
    api
      .mapTrips()
      .then((res) => {
        if (gone) return;
        setTrips(res.trips ?? []);
        setTripsFailed(false);
      })
      .catch(() => !gone && setTripsFailed(true));
    return () => {
      gone = true;
    };
    // En ny tur er gemt, kort efter bilen er holdt op med at køre
  }, [showTrips, driving, serverRoute.length === 0]);
  const days = useMemo(() => {
    const map = new Map<string, Trip[]>();
    for (const t of trips ?? []) {
      if (t.vehicle_id !== vehicleId || tripPoints(t).length < 2) continue;
      const key = new Date(t.started_at).toLocaleDateString("sv-SE");
      map.set(key, [t, ...(map.get(key) ?? [])]);
    }
    return [...map.entries()].slice(0, 31);
  }, [trips, vehicleId]);
  const [shownDay, dayTrips] = days.find(([key]) => key === day) ?? days[0] ?? ["", NO_TRIPS];
  const shownTripId = dayTrips.some((t) => t.id === tripId) ? tripId : null;
  // Vis hele dagen, eller kun den valgte tur, i den frie plads mellem knapperne og listen
  const fitKey = showTrips ? `${shownDay}|${shownTripId}|${box.w}x${box.h}` : "";
  useEffect(() => {
    if (!fitKey) return;
    const chosen = shownTripId ? dayTrips.filter((t) => t.id === shownTripId) : dayTrips;
    const bottom = Math.min(290, box.h * 0.5);
    const fit = fitPoints(chosen.flatMap(tripPoints), box.w - 130, box.h - bottom - 120);
    if (!fit) return;
    const c = toPx(fit.center, fit.zoom);
    setFollow(false);
    setZoom(fit.zoom);
    setManualCenter(fromPx({ x: c.x, y: c.y + (bottom - 60) / 2 }, fit.zoom));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [fitKey]);

  const changeMode = (mode: MapMode) => {
    setSelected(null);
    setTripId(null);
    updatePrefs({ mode });
    if (mode === "trips") return;
    if (car) setFollow(true);
    setZoom(mode === "car" ? (driving ? 15 : 14) : 12);
  };

  // --- Panorering og zoom ---
  const pointers = useRef(new Map<number, { x: number; y: number }>());
  const drag = useRef<{ x: number; y: number; px: number; py: number; moved: boolean } | null>(null);
  const pinchDist = useRef(0);

  const zoomTo = useCallback((next: number) => setZoom(Math.max(MIN_ZOOM, Math.min(MAX_ZOOM, next))), []);

  const pinchDistance = () => {
    const [a, b] = [...pointers.current.values()];
    return Math.hypot(a.x - b.x, a.y - b.y);
  };
  const startDrag = (x: number, y: number) => {
    drag.current = { x, y, px: centerPx.x, py: centerPx.y, moved: false };
  };

  const onPointerDown = (e: React.PointerEvent) => {
    pointers.current.set(e.pointerId, { x: e.clientX, y: e.clientY });
    if (pointers.current.size === 2) {
      drag.current = null;
      pinchDist.current = pinchDistance();
    } else if (pointers.current.size === 1) {
      startDrag(e.clientX, e.clientY);
    }
  };

  const onPointerMove = (e: React.PointerEvent) => {
    if (!pointers.current.has(e.pointerId)) return;
    pointers.current.set(e.pointerId, { x: e.clientX, y: e.clientY });
    if (pointers.current.size === 2) {
      const ratio = pinchDistance() / pinchDist.current;
      if (ratio > 1.4 || ratio < 0.71) {
        zoomTo(zoom + (ratio > 1 ? 1 : -1));
        pinchDist.current = pinchDistance();
      }
      return;
    }
    const d = drag.current;
    if (!d) return;
    const dx = e.clientX - d.x;
    const dy = e.clientY - d.y;
    if (!d.moved) {
      if (Math.hypot(dx, dy) < 6) return; // Et almindeligt tryk på en ladestander
      d.moved = true;
      e.currentTarget.setPointerCapture(e.pointerId);
      setFollow(false);
    }
    setManualCenter(fromPx({ x: d.px - dx, y: d.py - dy }, zoom));
  };

  const onPointerEnd = (e: React.PointerEvent) => {
    pointers.current.delete(e.pointerId);
    drag.current = null;
    const [rest] = [...pointers.current.values()];
    if (rest) startDrag(rest.x, rest.y);
  };

  // Zoom ændrer nulpunktet for en igangværende bevægelse
  useEffect(() => {
    drag.current = null;
  }, [zoom]);

  // Rullehjul: egen lytter, fordi React lytter passivt og derfor ikke kan stoppe sidens rul
  useEffect(() => {
    const el = boxRef.current;
    if (!el) return;
    let sum = 0;
    const onWheel = (e: WheelEvent) => {
      e.preventDefault();
      sum += e.deltaY;
      if (Math.abs(sum) < 60) return;
      zoomTo(latest.current.zoom + (sum < 0 ? 1 : -1));
      sum = 0;
    };
    el.addEventListener("wheel", onWheel, { passive: false });
    return () => el.removeEventListener("wheel", onWheel);
  }, [zoomTo]);

  const toggleFollow = () => {
    if (!car) {
      onToast("Bilen har ingen GPS-position endnu");
    } else if (follow) {
      setManualCenter(car);
      setFollow(false);
    } else {
      setSelected(null);
      setFollow(true);
      if (zoom < 13) zoomTo(driving ? 15 : 13);
    }
  };

  const showStation = (st: MapChargerStation) => {
    setSelected(st);
    setFollow(false);
    setManualCenter({ lat: st.lat, lon: st.lon });
  };

  const speed = Math.round(view?.telemetry?.speed_kmh ?? 0);
  const soc = view?.vehicle.soc != null ? `${Math.round(view.vehicle.soc)} %` : "";
  const carPx = car && toPx(car, zoom);

  return (
    <div className="space-y-4">
      <section className="relative rounded-3xl overflow-hidden border border-[var(--line)] bg-[#08090b] text-white h-[calc(100dvh-11.5rem)] md:h-[calc(100dvh-6rem)] min-h-[500px] max-h-[860px]">
        <div
          ref={boxRef}
          onPointerDown={onPointerDown}
          onPointerMove={onPointerMove}
          onPointerUp={onPointerEnd}
          onPointerCancel={onPointerEnd}
          onPointerLeave={(e) => !drag.current?.moved && onPointerEnd(e)}
          className="absolute inset-0 overflow-hidden select-none touch-none cursor-grab active:cursor-grabbing"
        >
          <div
            className="absolute left-0 top-0 will-change-transform"
            style={{ transform: `translate3d(${originX - left}px, ${originY - top}px, 0)` }}
          >
            <TileLayer
              style={prefs.style}
              zoom={zoom}
              x0={Math.floor(left / tileSize)}
              x1={Math.floor((left + box.w) / tileSize)}
              y0={Math.floor(top / tileSize)}
              y1={Math.floor((top + box.h) / tileSize)}
              originX={originX}
              originY={originY}
            />
            {showTrips && (
              <TripLayer trips={dayTrips} selectedId={shownTripId} zoom={zoom} originX={originX} originY={originY} onSelect={setTripId} />
            )}
            {!showTrips && car && target && route.length > 0 && (
              <RouteLayer route={route} head={car} target={target} zoom={zoom} origin={{ x: originX, y: originY }} />
            )}
            {showChargers && (
              <StationLayer
                stations={visible}
                zoom={zoom}
                originX={originX}
                originY={originY}
                selectedId={shownStation?.id}
                onSelect={setSelected}
              />
            )}
            {carPx && (
              <CarMarker
                key={vehicleId}
                x={carPx.x - originX}
                y={carPx.y - originY}
                heading={view?.telemetry?.heading ?? null}
                live={live}
                badge={driving ? `${speed} km/t${soc && ` · ${soc}`}` : soc || (view?.vehicle.name ?? "")}
              />
            )}
          </div>
        </div>

        {/* Betjening oven på kortet */}
        <div className="absolute inset-0 z-40 flex flex-col gap-3 p-3 pointer-events-none">
          <div
            role="group"
            aria-label="Vis på kortet"
            className="pointer-events-auto self-center w-full max-w-md flex p-1 rounded-2xl bg-zinc-900/95 border border-white/10 shadow-lg"
          >
            {MODES.map(({ id, label, icon: Icon }) => (
              <button
                key={id}
                type="button"
                aria-pressed={prefs.mode === id}
                onClick={() => changeMode(id)}
                className={`ev-press flex-1 min-h-[44px] px-2 rounded-xl text-[13px] font-semibold flex items-center justify-center gap-1.5 ${
                  prefs.mode === id ? "bg-white text-zinc-900" : "text-zinc-300 hover:text-white"
                }`}
              >
                <Icon className="w-4 h-4 shrink-0" />
                {label}
              </button>
            ))}
          </div>
          {showChargers && (
            <div className="flex flex-col sm:flex-row gap-2 [&>*]:pointer-events-auto">
              <form
                onSubmit={(e) => {
                  e.preventDefault();
                  search(query.trim());
                }}
                className="relative sm:w-64"
              >
                <Search className="w-4 h-4 text-zinc-400 absolute left-3.5 top-1/2 -translate-y-1/2" />
                <input
                  type="text"
                  value={query}
                  onChange={(e) => setQuery(e.target.value)}
                  placeholder="Søg by eller operatør"
                  aria-label="Søg by eller operatør"
                  className="w-full pl-9 pr-9 h-11 rounded-2xl bg-zinc-900/95 border border-white/10 text-base sm:text-sm text-white placeholder:text-zinc-400 shadow-lg"
                />
                {query && (
                  <button
                    type="button"
                    aria-label="Ryd søgning"
                    onClick={() => {
                      setQuery("");
                      search("");
                    }}
                    className="absolute right-0 top-0 h-11 w-10 flex items-center justify-center text-zinc-400 hover:text-white"
                  >
                    <X className="w-4 h-4" />
                  </button>
                )}
              </form>
              <div className="flex gap-2 min-w-0 self-start max-w-full">
                <div className="flex p-1 rounded-2xl bg-zinc-900/95 border border-white/10 shadow-lg">
                  {KINDS.map((k) => (
                    <button
                      key={k.id}
                      type="button"
                      aria-pressed={prefs.kind === k.id}
                      onClick={() => updatePrefs({ kind: k.id })}
                      className={`ev-press h-9 px-2.5 sm:px-3 rounded-xl text-xs font-semibold ${
                        prefs.kind !== k.id
                          ? "text-zinc-300 hover:text-white"
                          : k.id === "supercharger"
                            ? "bg-[#e31937] text-white"
                            : "bg-white/20 text-white"
                      }`}
                    >
                      {k.label}
                    </button>
                  ))}
                </div>
                <button
                  type="button"
                  aria-pressed={prefs.fast}
                  aria-label={`Kun lynladere på mindst ${FAST_KW} kW`}
                  onClick={() => updatePrefs({ fast: !prefs.fast })}
                  className={`ev-press h-11 px-3 rounded-2xl border border-white/10 shadow-lg text-xs font-semibold whitespace-nowrap flex items-center gap-1 ${
                    prefs.fast ? "bg-sky-600 text-white" : "bg-zinc-900/95 text-zinc-300"
                  }`}
                >
                  <Zap className="w-3.5 h-3.5 fill-current" />≥{FAST_KW} kW
                </button>
              </div>
            </div>
          )}

          <div className="flex-1 min-h-0 flex items-end justify-between gap-3">
            <div className="flex flex-col items-start gap-1.5">
              {showChargers && (
                <span className="px-2.5 py-1 rounded-full bg-zinc-900/90 text-[11px] font-semibold text-zinc-200 tabular flex items-center gap-1.5">
                  {loading && <Loader2 className="w-3 h-3 animate-spin" />}
                  {totalInRadius > stations.length
                    ? `Viser de ${visible.length} nærmeste af ${totalInRadius}`
                    : `${visible.length} ladestandere`}
                </span>
              )}
              <span className="px-1.5 rounded bg-black/50 text-[10px] text-zinc-300">
                {prefs.style === "dark" ? "© Esri, HERE, Garmin, OpenStreetMap" : "© Esri, Maxar, Earthstar Geographics"}
              </span>
            </div>
            <div className="flex flex-col gap-2 [&>*]:pointer-events-auto">
              <MapButton
                label={prefs.style === "dark" ? "Skift til satellit" : "Skift til mørkt kort"}
                onClick={() => updatePrefs({ style: prefs.style === "dark" ? "satellite" : "dark" })}
              >
                {prefs.style === "dark" ? <Satellite className="w-5 h-5" /> : <MapIcon className="w-5 h-5" />}
              </MapButton>
              <MapButton
                label={follow ? "Slip bilen" : "Centrér og følg bilen"}
                active={follow && car != null}
                activeClass={`bg-zinc-900/95 ring-2 ${driving ? "ring-emerald-400 text-emerald-400" : "ring-sky-400 text-sky-400"}`}
                onClick={toggleFollow}
              >
                <LocateFixed className="w-5 h-5" />
              </MapButton>
              <div className="hidden sm:flex flex-col gap-2">
                <MapButton label="Zoom ind" onClick={() => zoomTo(zoom + 1)}>
                  <Plus className="w-5 h-5" />
                </MapButton>
                <MapButton label="Zoom ud" onClick={() => zoomTo(zoom - 1)}>
                  <Minus className="w-5 h-5" />
                </MapButton>
              </div>
            </div>
          </div>

          <div className="pointer-events-auto w-full sm:max-w-md sm:mx-auto">
            {showTrips ? (
              <TripsCard
                loading={trips == null && !tripsFailed}
                failed={tripsFailed && trips == null}
                days={days}
                day={shownDay}
                tripId={shownTripId}
                onDay={(d) => {
                  setDay(d);
                  setTripId(null);
                }}
                onTrip={(id) => setTripId(id === shownTripId ? null : id)}
              />
            ) : shownStation ? (
              <StationCard
                key={shownStation.id}
                station={shownStation}
                currency={state.currency}
                onClose={() => setSelected(null)}
              />
            ) : (
              view && <VehicleCard view={view} hasGps={target != null} driving={driving} live={live} speed={speed} />
            )}
          </div>
        </div>
      </section>

      {showChargers && (
        <section className="ev-panel p-4 space-y-2.5">
          <div className="flex items-center justify-between gap-2">
            <div>
              <h2 className="text-sm font-bold">Nærmeste ladestandere</h2>
              {databaseCount ? (
                <p className="text-xs text-[var(--ink-muted)] tabular">
                  {databaseCount.toLocaleString("da-DK")} stationer i databasen
                </p>
              ) : null}
            </div>
            <button
              type="button"
              onClick={async () => {
                try {
                  await api.refreshMapChargers();
                  onToast("Henter nye priser og stationer i baggrunden");
                } catch (e) {
                  onToast((e as Error).message, true);
                }
              }}
              className="ev-press px-3 min-h-[40px] rounded-xl text-xs font-semibold bg-[var(--surface-2)] border border-[var(--line)] flex items-center gap-1.5"
            >
              <RefreshCw className="w-3.5 h-3.5" />
              Opdatér priser
            </button>
          </div>

          {visible.length === 0 ? (
            <p className="text-xs text-[var(--ink-muted)] py-4 text-center">
              {loading
                ? "Henter ladestandere…"
                : failed
                  ? "Ladestanderne kunne ikke hentes. Flyt kortet for at prøve igen."
                  : "Ingen ladestandere her med det valgte filter. Zoom ud, eller søg på en by."}
            </p>
          ) : (
            <div className="divide-y divide-[var(--line)]">
              {visible.slice(0, 20).map((st) => (
                <button
                  key={st.id}
                  type="button"
                  onClick={() => {
                    showStation(st);
                    boxRef.current?.scrollIntoView({ behavior: "smooth", block: "center" });
                  }}
                  className="w-full py-2.5 px-2 flex items-center justify-between gap-3 text-left hover:bg-[var(--surface-2)]/50 rounded-xl transition-colors"
                >
                  <div className="flex items-center gap-3 min-w-0">
                    <div
                      className="w-9 h-9 rounded-xl flex items-center justify-center text-white shrink-0 font-bold text-xs"
                      style={{ background: stationColor(st) }}
                    >
                      {st.max_kw ? Math.round(st.max_kw) : <Zap className="w-4 h-4 fill-current" />}
                    </div>
                    <div className="min-w-0">
                      <div className="text-sm font-semibold truncate">{st.name}</div>
                      <div className="text-xs text-[var(--ink-muted)] truncate">
                        {[st.operator || st.feed, st.plugs?.join(", "), outlets(st)].filter(Boolean).join(" · ")}
                      </div>
                    </div>
                  </div>
                  <div className="text-right shrink-0 tabular">
                    {st.price != null && (
                      <div className="text-sm font-bold text-[var(--charge)]">{fmtPrice(st.price, state.currency)}</div>
                    )}
                    {st.distance_km != null && (
                      <div className="text-[11px] text-[var(--ink-muted)]">{fmtDistance(st.distance_km)}</div>
                    )}
                  </div>
                </button>
              ))}
            </div>
          )}
        </section>
      )}
    </div>
  );
}

function fmtDistance(km: number): string {
  return `${km.toFixed(1).replace(".", ",")} km`;
}

/** Superchargernes antal udtag er ikke kendt i datakilden, så det vises ikke. */
function outlets(st: MapChargerStation): string {
  const n = st.points || st.connectors;
  return n && !isSupercharger(st) ? `${n} udtag` : "";
}

interface MapButtonProps {
  label: string;
  onClick: () => void;
  active?: boolean;
  activeClass?: string;
  children: React.ReactNode;
}

function MapButton({ label, onClick, active, activeClass = "", children }: MapButtonProps) {
  return (
    <button
      type="button"
      onClick={onClick}
      aria-label={label}
      aria-pressed={active}
      title={label}
      className={`ev-press w-11 h-11 rounded-full border shadow-lg flex items-center justify-center ${
        active ? activeClass : "bg-zinc-900/95 text-zinc-200 border-white/10 hover:bg-zinc-800"
      }`}
    >
      {children}
    </button>
  );
}

interface TripsCardProps {
  loading: boolean;
  failed: boolean;
  days: [string, Trip[]][];
  day: string;
  tripId: string | null;
  onDay: (day: string) => void;
  onTrip: (id: string) => void;
}

function dayLabel(day: string): string {
  const date = (offset: number) => new Date(Date.now() - offset * 86_400_000).toLocaleDateString("sv-SE");
  if (day === date(0)) return "I dag";
  if (day === date(1)) return "I går";
  return new Date(`${day}T12:00:00`).toLocaleDateString("da-DK", { weekday: "short", day: "numeric", month: "short" });
}

function TripsCard({ loading, failed, days, day, tripId, onDay, onTrip }: TripsCardProps) {
  const trips = days.find(([key]) => key === day)?.[1] ?? [];
  const km = trips.reduce((sum, t) => sum + t.distance_km, 0);
  return (
    <div className="ev-sheet-up rounded-3xl bg-[#17181a]/95 border border-white/10 p-4 shadow-2xl">
      {days.length === 0 ? (
        <p className="text-sm text-zinc-300 text-center py-2">
          {loading ? "Henter ture…" : failed ? "Turene kunne ikke hentes. Prøv igen om lidt." : "Der er ingen ture med position endnu."}
        </p>
      ) : (
        <>
          <div className="flex gap-1.5 overflow-x-auto -mx-4 px-4 pb-1" style={{ scrollbarWidth: "none" }}>
            {days.map(([key]) => (
              <button
                key={key}
                type="button"
                aria-pressed={key === day}
                onClick={() => onDay(key)}
                className={`ev-press shrink-0 min-h-[44px] px-3.5 rounded-xl text-[13px] font-semibold ${
                  key === day ? "bg-sky-600 text-white" : "bg-white/10 text-zinc-200"
                }`}
              >
                {dayLabel(key)}
              </button>
            ))}
          </div>
          <div className="mt-2.5 mb-1 text-xs text-zinc-300 tabular">
            {trips.length} {trips.length === 1 ? "tur" : "ture"} · {fmtDistance(km)}
          </div>
          <div className="max-h-[148px] overflow-y-auto -mx-2">
            {trips.map((t) => (
              <button
                key={t.id}
                type="button"
                aria-pressed={t.id === tripId}
                onClick={() => onTrip(t.id)}
                className={`w-full min-h-[48px] px-2 py-1.5 rounded-xl flex items-center gap-3 text-left tabular ${
                  t.id === tripId ? "bg-sky-500/20" : "hover:bg-white/5"
                }`}
              >
                <span className="min-w-0 flex-1">
                  <span className="block text-sm font-semibold">
                    {fmtTime(t.started_at)}–{fmtTime(t.ended_at)}
                  </span>
                  <span className="block text-[11px] text-zinc-400">
                    {fmtDuration(t.started_at, t.ended_at)}
                    {!hasRoute(t) && " · kun start og slut er gemt"}
                  </span>
                </span>
                <span className="text-right shrink-0">
                  <span className="block text-sm font-bold">{fmtDistance(t.distance_km)}</span>
                  {t.start_soc != null && t.end_soc != null && (
                    <span className="block text-[11px] text-zinc-400">
                      {Math.round(t.start_soc)} → {Math.round(t.end_soc)} %
                    </span>
                  )}
                </span>
              </button>
            ))}
          </div>
        </>
      )}
    </div>
  );
}

interface VehicleCardProps {
  view: VehicleView;
  hasGps: boolean;
  driving: boolean;
  live: boolean;
  speed: number;
}

function VehicleCard({ view, hasGps, driving, live, speed }: VehicleCardProps) {
  const { vehicle, telemetry } = view;
  const soc = vehicle.soc != null ? Math.round(vehicle.soc) : null;
  const place = telemetry?.location_name || (telemetry?.is_home ? "Hjemme" : "Parkeret");
  return (
    <div className="ev-sheet-up rounded-3xl bg-[#17181a]/95 border border-white/10 px-4 py-3.5 shadow-2xl flex items-center gap-4">
      <div className="min-w-0 flex-1">
        <div className="font-bold text-base truncate">{vehicle.name}</div>
        <div className="mt-0.5 text-sm text-zinc-300 flex items-center gap-2 min-w-0">
          {live && (
            <span className="relative w-2 h-2 shrink-0">
              <span className="ev-car-halo absolute -inset-1.5 rounded-full bg-emerald-400" />
              <span className="absolute inset-0 rounded-full bg-emerald-400" />
            </span>
          )}
          <span className="truncate tabular">
            {!hasGps ? "Ingen GPS-position endnu" : driving ? `Kører · ${speed} km/t` : place}
          </span>
        </div>
        {hasGps && !live && telemetry?.updated_at && (
          <div className="text-[11px] text-zinc-400 mt-0.5 tabular">Opdateret kl. {fmtTime(telemetry.updated_at)}</div>
        )}
      </div>
      <div className="text-right shrink-0 tabular">
        <div className="font-bold text-base flex items-center justify-end gap-2">
          {soc != null && (
            <span className="relative w-7 h-3.5 rounded-[4px] border border-white/40 p-px">
              <span
                className={`block h-full rounded-[2px] ${soc <= 20 ? "bg-red-500" : "bg-emerald-500"}`}
                style={{ width: `${soc}%` }}
              />
            </span>
          )}
          {soc != null ? `${soc} %` : "–"}
        </div>
        <div className="text-sm text-zinc-300">{fmtKm(vehicle.range_km)}</div>
      </div>
      {hasGps && !driving && (
        <a
          href={`https://maps.apple.com/?daddr=${telemetry?.latitude},${telemetry?.longitude}`}
          target="_blank"
          rel="noreferrer"
          aria-label="Find vej til bilen"
          title="Find vej til bilen"
          className="ev-press w-11 h-11 shrink-0 rounded-full bg-sky-600 text-white flex items-center justify-center"
        >
          <Navigation className="w-5 h-5" />
        </a>
      )}
    </div>
  );
}

interface StationCardProps {
  station: MapChargerStation;
  currency: string;
  onClose: () => void;
}

function StationCard({ station: st, currency, onClose }: StationCardProps) {
  const tesla = isSupercharger(st);
  const facts = [
    { label: "Pris nu", value: st.price != null ? fmtPrice(st.price, currency) : tesla ? "Se Tesla-appen" : "Ukendt" },
    { label: "Effekt", value: st.max_kw ? `${Math.round(st.max_kw)} kW` : "Ukendt" },
    { label: "Udtag", value: outlets(st) || "Ukendt" },
  ];
  return (
    <div className="ev-sheet-up rounded-3xl bg-[#17181a]/95 border border-white/10 p-4 shadow-2xl">
      <div className="flex items-start gap-3">
        <div
          className="w-10 h-10 rounded-full flex items-center justify-center shrink-0"
          style={{ background: stationColor(st) }}
        >
          <Zap className="w-5 h-5 fill-current" />
        </div>
        <div className="min-w-0 flex-1">
          <div className="font-bold text-sm truncate">{st.name}</div>
          <div className="text-xs text-zinc-300 truncate mt-0.5">
            {[st.operator || st.feed, st.distance_km != null && fmtDistance(st.distance_km)].filter(Boolean).join(" · ")}
          </div>
        </div>
        <button
          type="button"
          onClick={onClose}
          aria-label="Luk"
          className="ev-press w-10 h-10 -mt-1.5 -mr-1.5 flex items-center justify-center text-zinc-400 hover:text-white"
        >
          <X className="w-5 h-5" />
        </button>
      </div>
      <dl className="grid grid-cols-3 gap-2 mt-3">
        {facts.map((f) => (
          <div key={f.label}>
            <dt className="text-[11px] text-zinc-400">{f.label}</dt>
            <dd className="text-sm font-bold tabular mt-0.5">{f.value}</dd>
          </div>
        ))}
      </dl>
      {st.plugs && st.plugs.length > 0 && <div className="text-xs text-zinc-300 mt-2.5">{st.plugs.join(" · ")}</div>}
      <div className="mt-3.5 flex gap-2">
        <a
          href={`https://maps.apple.com/?daddr=${st.lat},${st.lon}&dirflg=d`}
          target="_blank"
          rel="noreferrer"
          className="ev-press flex-1 min-h-[44px] rounded-2xl bg-sky-600 text-white text-sm font-bold flex items-center justify-center gap-2"
        >
          <Navigation className="w-4 h-4" />
          Apple Maps
        </a>
        <a
          href={`https://www.google.com/maps/dir/?api=1&destination=${st.lat},${st.lon}`}
          target="_blank"
          rel="noreferrer"
          className="ev-press flex-1 min-h-[44px] rounded-2xl bg-white/10 text-white text-sm font-bold flex items-center justify-center gap-2"
        >
          <ExternalLink className="w-4 h-4" />
          Google Maps
        </a>
      </div>
    </div>
  );
}
