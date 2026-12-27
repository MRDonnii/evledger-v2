import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  Car,
  Compass,
  ExternalLink,
  Loader2,
  LocateFixed,
  MapPin,
  Minus,
  Navigation,
  Plus,
  RefreshCw,
  Search,
  X,
  Zap,
} from "lucide-react";
import { api, type DashboardState, type MapChargerStation } from "../api/client";
import { fmtPrice } from "../lib/format";

interface Props {
  state: DashboardState;
  selectedVehicleId: string;
  onToast: (msg: string, isError?: boolean) => void;
}

// Web Mercator hjælpere (256px tiles)
function lonToX(lon: number, zoom: number): number {
  return ((lon + 180) / 360) * 256 * Math.pow(2, zoom);
}
function latToY(lat: number, zoom: number): number {
  const rad = (Math.max(-85, Math.min(85, lat)) * Math.PI) / 180;
  return ((1 - Math.log(Math.tan(rad) + 1 / Math.cos(rad)) / Math.PI) / 2) * 256 * Math.pow(2, zoom);
}
function xToLon(x: number, zoom: number): number {
  return (x / (256 * Math.pow(2, zoom))) * 360 - 180;
}
function yToLat(y: number, zoom: number): number {
  const n = Math.PI - (2 * Math.PI * y) / (256 * Math.pow(2, zoom));
  return (180 / Math.PI) * Math.atan(0.5 * (Math.exp(n) - Math.exp(-n)));
}

export function MapPage({ state, selectedVehicleId, onToast }: Props) {
  const view = state.vehicles.find((v) => v.vehicle.id === selectedVehicleId) ?? state.vehicles[0];
  const vehLat = view?.telemetry?.latitude;
  const vehLon = view?.telemetry?.longitude;
  const hasVehicleGPS = vehLat != null && vehLon != null && (Math.abs(vehLat) > 0.1 || Math.abs(vehLon) > 0.1);

  const [center, setCenter] = useState<{ lat: number; lon: number }>(() =>
    hasVehicleGPS ? { lat: vehLat!, lon: vehLon! } : { lat: 56.15, lon: 10.2 },
  );
  const [zoom, setZoom] = useState<number>(11);
  const [fastOnly, setFastOnly] = useState(false);
  const [query, setQuery] = useState("");
  const [stations, setStations] = useState<MapChargerStation[]>([]);
  const [totalInRadius, setTotalInRadius] = useState(0);
  const [afirSitesCount, setAfirSitesCount] = useState<number | null>(null);
  const [selected, setSelected] = useState<MapChargerStation | null>(null);
  const [loading, setLoading] = useState(false);
  const [refreshingFeeds, setRefreshingFeeds] = useState(false);
  const [movedNeedsFetch, setMovedNeedsFetch] = useState(false);

  const mapBoxRef = useRef<HTMLDivElement>(null);
  const [boxSize, setBoxSize] = useState<{ w: number; h: number }>({ w: 800, h: 460 });
  const dragRef = useRef<{ startX: number; startY: number; baseX: number; baseY: number; moved: boolean } | null>(null);

  useEffect(() => {
    const el = mapBoxRef.current;
    if (!el) return;
    const update = () => setBoxSize({ w: Math.max(300, el.clientWidth), h: Math.max(340, el.clientHeight) });
    update();
    const ro = new ResizeObserver(update);
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const radiusForZoom = (z: number) => {
    if (z >= 13) return 12;
    if (z >= 11) return 28;
    if (z >= 9) return 65;
    return 130;
  };

  const fetchChargers = useCallback(
    async (lat: number, lon: number, z: number, fast: boolean, q: string) => {
      setLoading(true);
      try {
        const res = await api.mapChargers({
          lat,
          lon,
          radius_km: radiusForZoom(z),
          fast_only: fast,
          q,
          limit: 180,
        });
        setStations(res.stations ?? []);
        setTotalInRadius(res.total_in_radius ?? 0);
        if (res.afir?.sites != null) {
          setAfirSitesCount((res.afir.sites || 0) + (res.afir.superchargers || 0));
        }
        if (
          res.resolved_place &&
          res.center_lat != null &&
          res.center_lon != null &&
          (Math.abs(res.center_lat - lat) > 0.01 || Math.abs(res.center_lon - lon) > 0.01)
        ) {
          setCenter({ lat: res.center_lat, lon: res.center_lon });
          setZoom(12);
        }
        setMovedNeedsFetch(false);
      } catch (e) {
        onToast((e as Error).message, true);
      } finally {
        setLoading(false);
      }
    },
    [onToast],
  );

  useEffect(() => {
    void fetchChargers(center.lat, center.lon, zoom, fastOnly, query);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [fastOnly]);

  // Beregn synlige OSM-tiles
  const centerPx = useMemo(
    () => ({ x: lonToX(center.lon, zoom), y: latToY(center.lat, zoom) }),
    [center.lat, center.lon, zoom],
  );

  const tiles = useMemo(() => {
    const maxTile = Math.pow(2, zoom);
    const left = centerPx.x - boxSize.w / 2;
    const top = centerPx.y - boxSize.h / 2;
    const tx0 = Math.floor(left / 256);
    const ty0 = Math.floor(top / 256);
    const tx1 = Math.floor((left + boxSize.w) / 256);
    const ty1 = Math.floor((top + boxSize.h) / 256);

    const list: { key: string; url: string; x: number; y: number }[] = [];
    const subs = ["a", "b", "c"];
    for (let tx = tx0; tx <= tx1; tx++) {
      for (let ty = ty0; ty <= ty1; ty++) {
        if (ty < 0 || ty >= maxTile) continue;
        const wrappedX = ((tx % maxTile) + maxTile) % maxTile;
        const sub = subs[Math.abs(tx + ty) % subs.length];
        list.push({
          key: `${zoom}-${tx}-${ty}`,
          url: `https://${sub}.basemaps.cartocdn.com/rastertiles/voyager/${zoom}/${wrappedX}/${ty}.png`,
          x: tx * 256 - left,
          y: ty * 256 - top,
        });
      }
    }
    return list;
  }, [centerPx, boxSize, zoom]);

  const project = (lat: number, lon: number) => ({
    x: lonToX(lon, zoom) - (centerPx.x - boxSize.w / 2),
    y: latToY(lat, zoom) - (centerPx.y - boxSize.h / 2),
  });

  const onPointerDown = (e: React.PointerEvent) => {
    if ((e.target as HTMLElement).closest("button")) return;
    (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
    dragRef.current = {
      startX: e.clientX,
      startY: e.clientY,
      baseX: centerPx.x,
      baseY: centerPx.y,
      moved: false,
    };
  };

  const onPointerMove = (e: React.PointerEvent) => {
    const d = dragRef.current;
    if (!d) return;
    const dx = e.clientX - d.startX;
    const dy = e.clientY - d.startY;
    if (Math.abs(dx) > 4 || Math.abs(dy) > 4) d.moved = true;
    const nx = d.baseX - dx;
    const ny = d.baseY - dy;
    setCenter({ lat: yToLat(ny, zoom), lon: xToLon(nx, zoom) });
  };

  const onPointerUp = () => {
    if (dragRef.current?.moved) {
      setMovedNeedsFetch(true);
    }
    dragRef.current = null;
  };

  const changeZoom = (delta: number) => {
    const nz = Math.max(6, Math.min(16, zoom + delta));
    setZoom(nz);
    void fetchChargers(center.lat, center.lon, nz, fastOnly, query);
  };

  const centerOnCar = () => {
    if (hasVehicleGPS) {
      const next = { lat: vehLat!, lon: vehLon! };
      setCenter(next);
      setZoom(12);
      void fetchChargers(next.lat, next.lon, 12, fastOnly, query);
    } else {
      onToast("Bilen har ingen aktiv GPS-position endnu");
    }
  };

  return (
    <div className="space-y-4">
      {/* Søge- og filterbjælke */}
      <div className="ev-panel p-3.5 flex flex-wrap items-center gap-2.5">
        <form
          onSubmit={(e) => {
            e.preventDefault();
            void fetchChargers(center.lat, center.lon, zoom, fastOnly, query);
          }}
          className="flex-1 min-w-[210px] relative"
        >
          <Search className="w-4 h-4 text-[var(--ink-muted)] absolute left-3.5 top-1/2 -translate-y-1/2" />
          <input
            type="text"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Søg by, operatør eller ladestander (fx Aarhus, Supercharger, Norlys)…"
            className="w-full pl-9 pr-9 py-2 rounded-xl bg-[var(--surface-2)] border border-[var(--line)] text-sm min-h-[40px]"
          />
          {query && (
            <button
              type="button"
              onClick={() => {
                setQuery("");
                void fetchChargers(center.lat, center.lon, zoom, fastOnly, "");
              }}
              className="absolute right-2.5 top-1/2 -translate-y-1/2 p-1 text-[var(--ink-muted)] hover:text-[var(--ink)]"
            >
              <X className="w-3.5 h-3.5" />
            </button>
          )}
        </form>

        <button
          type="button"
          onClick={() => setFastOnly((f) => !f)}
          className={`ev-press px-3.5 py-2 rounded-xl text-xs font-semibold border min-h-[40px] flex items-center gap-1.5 ${
            fastOnly
              ? "bg-[var(--drive)] text-white border-transparent"
              : "bg-[var(--surface-2)] text-[var(--ink)] border-[var(--line)]"
          }`}
        >
          <Zap className="w-3.5 h-3.5" />
          <span>Kun lynladere</span>
        </button>

        {hasVehicleGPS && (
          <button
            type="button"
            onClick={centerOnCar}
            className="ev-press px-3 py-2 rounded-xl text-xs font-semibold bg-[var(--surface-2)] border border-[var(--line)] min-h-[40px] flex items-center gap-1.5"
          >
            <LocateFixed className="w-3.5 h-3.5 text-[var(--charge)]" />
            <span>{view?.vehicle.name || "Bil"}</span>
          </button>
        )}

        <button
          type="button"
          disabled={refreshingFeeds}
          onClick={async () => {
            setRefreshingFeeds(true);
            try {
              await api.refreshMapChargers();
              onToast("Opdaterer danske AFIR-ladestandere i baggrunden…");
              window.setTimeout(() => void fetchChargers(center.lat, center.lon, zoom, fastOnly, query), 1500);
            } catch (e) {
              onToast((e as Error).message, true);
            } finally {
              setRefreshingFeeds(false);
            }
          }}
          title="Opdatér danske AFIR-ladestandere"
          className="ev-press px-3 py-2 rounded-xl text-xs font-semibold bg-[var(--surface-2)] border border-[var(--line)] min-h-[40px] flex items-center gap-1.5"
        >
          <RefreshCw className={`w-3.5 h-3.5 ${refreshingFeeds ? "animate-spin" : ""}`} />
          <span className="hidden sm:inline">AFIR</span>
        </button>
      </div>

      {/* Interaktivt Ladekort */}
      <section className="ev-panel overflow-hidden relative">
        <div
          ref={mapBoxRef}
          onPointerDown={onPointerDown}
          onPointerMove={onPointerMove}
          onPointerUp={onPointerUp}
          onPointerCancel={onPointerUp}
          className="relative w-full h-[430px] sm:h-[510px] overflow-hidden select-none touch-none cursor-grab active:cursor-grabbing bg-[#1b222c]"
        >
          {/* Kort-fliser */}
          {tiles.map((t) => (
            <img
              key={t.key}
              src={t.url}
              alt=""
              draggable={false}
              className="absolute w-[256px] h-[256px] max-w-none pointer-events-none"
              style={{ left: `${t.x}px`, top: `${t.y}px` }}
            />
          ))}

          {/* Offentlige ladestandere */}
          {stations.map((st) => {
            const p = project(st.lat, st.lon);
            if (p.x < -60 || p.y < -60 || p.x > boxSize.w + 60 || p.y > boxSize.h + 60) return null;
            const isSC = st.kind === "supercharger";
            const isFast = Boolean(st.fast || (st.max_kw ?? 0) >= 50);
            const isSel = selected?.id === st.id;
            const bg = isSC ? "#e11d48" : isFast ? "#0284c7" : "#16a34a";

            return (
              <button
                key={st.id}
                type="button"
                onClick={() => setSelected(st)}
                style={{
                  left: `${p.x}px`,
                  top: `${p.y}px`,
                  background: bg,
                  zIndex: isSel ? 25 : isSC ? 18 : isFast ? 14 : 10,
                }}
                className={`ev-press absolute -translate-x-1/2 -translate-y-1/2 px-2 py-1 rounded-full text-[11px] font-bold text-white shadow-lg border flex items-center gap-1 whitespace-nowrap transition-transform ${
                  isSel ? "scale-125 border-white ring-2 ring-white/70" : "border-white/80 hover:scale-110"
                }`}
              >
                <Zap className="w-3 h-3 fill-current shrink-0" />
                {st.max_kw ? <span>{Math.round(st.max_kw)}</span> : null}
                {st.price != null ? (
                  <span className="text-[10px] font-semibold bg-black/25 px-1 rounded">
                    {st.price.toFixed(2).replace(".", ",")}
                  </span>
                ) : null}
              </button>
            );
          })}

          {/* Bilens live GPS-markør */}
          {hasVehicleGPS &&
            (() => {
              const cp = project(vehLat!, vehLon!);
              if (cp.x < -80 || cp.y < -80 || cp.x > boxSize.w + 80 || cp.y > boxSize.h + 80) return null;
              return (
                <div
                  style={{ left: `${cp.x}px`, top: `${cp.y}px`, zIndex: 30 }}
                  className="absolute -translate-x-1/2 -translate-y-full pointer-events-none flex flex-col items-center"
                >
                  <div className="px-2.5 py-1 rounded-full bg-zinc-900 text-white border-2 border-emerald-400 shadow-xl text-xs font-bold flex items-center gap-1.5 whitespace-nowrap">
                    <Car className="w-3.5 h-3.5 text-emerald-400" />
                    <span>{view?.vehicle.name}</span>
                    {view?.vehicle.soc != null && (
                      <span className="text-emerald-400 tabular">{Math.round(view.vehicle.soc)}%</span>
                    )}
                  </div>
                  <div className="w-2.5 h-2.5 rotate-45 bg-emerald-400 -mt-1.5 shadow" />
                </div>
              );
            })()}

          {/* Status-pill øverst til venstre */}
          <div className="absolute top-3 left-3 z-30 flex flex-wrap items-center gap-2">
            <span className="px-3 py-1.5 rounded-full text-xs font-semibold bg-zinc-900/88 text-white border border-white/15 shadow-lg flex items-center gap-1.5 tabular">
              {loading ? <Loader2 className="w-3.5 h-3.5 animate-spin text-emerald-400" /> : <Compass className="w-3.5 h-3.5 text-emerald-400" />}
              <span>
                {stations.length} ladestandere vist
                {totalInRadius > stations.length ? ` (af ${totalInRadius} i området)` : ""}
              </span>
            </span>

            {movedNeedsFetch && (
              <button
                type="button"
                onClick={() => void fetchChargers(center.lat, center.lon, zoom, fastOnly, query)}
                className="ev-press px-3 py-1.5 rounded-full text-xs font-bold bg-emerald-500 text-white shadow-lg flex items-center gap-1.5"
              >
                <Search className="w-3.5 h-3.5" />
                <span>Søg i dette område</span>
              </button>
            )}
          </div>

          {/* Zoom-knapper øverst til højre */}
          <div className="absolute top-3 right-3 z-30 flex flex-col gap-1.5">
            <button
              type="button"
              onClick={() => changeZoom(1)}
              className="ev-press w-9 h-9 rounded-xl bg-zinc-900/88 text-white border border-white/15 shadow-lg flex items-center justify-center"
              aria-label="Zoom ind"
            >
              <Plus className="w-4 h-4" />
            </button>
            <button
              type="button"
              onClick={() => changeZoom(-1)}
              className="ev-press w-9 h-9 rounded-xl bg-zinc-900/88 text-white border border-white/15 shadow-lg flex items-center justify-center"
              aria-label="Zoom ud"
            >
              <Minus className="w-4 h-4" />
            </button>
          </div>

          {/* Valgt ladestander-kort nederst på kortet */}
          {selected && (
            <div className="absolute bottom-3 inset-x-3 sm:left-auto sm:right-3 sm:w-[370px] z-30 rounded-2xl bg-zinc-900/95 text-white border border-white/15 p-4 shadow-2xl">
              <div className="flex items-start justify-between gap-3">
                <div className="min-w-0">
                  <div className="font-bold text-sm truncate">{selected.name}</div>
                  <div className="text-xs text-zinc-400 mt-0.5 truncate">
                    {selected.operator || selected.feed || "Offentlig ladestander"}
                    {selected.distance_km != null ? ` · ${selected.distance_km.toFixed(1).replace(".", ",")} km væk` : ""}
                  </div>
                </div>
                <button
                  type="button"
                  onClick={() => setSelected(null)}
                  className="p-1 rounded-lg text-zinc-400 hover:text-white"
                >
                  <X className="w-4 h-4" />
                </button>
              </div>

              <div className="grid grid-cols-3 gap-2 mt-3 text-xs">
                <div className="px-2.5 py-2 rounded-xl bg-white/[0.06]">
                  <div className="text-[10px] text-zinc-400">Effekt</div>
                  <div className="font-bold tabular mt-0.5 text-sky-300">
                    {selected.max_kw ? `${Math.round(selected.max_kw)} kW` : "Ukendt"}
                  </div>
                </div>
                <div className="px-2.5 py-2 rounded-xl bg-white/[0.06]">
                  <div className="text-[10px] text-zinc-400">Pris nu</div>
                  <div className="font-bold tabular mt-0.5 text-emerald-400">
                    {selected.price != null ? fmtPrice(selected.price, state.currency) : "Operatør"}
                  </div>
                </div>
                <div className="px-2.5 py-2 rounded-xl bg-white/[0.06]">
                  <div className="text-[10px] text-zinc-400">Udtag</div>
                  <div className="font-bold tabular mt-0.5">
                    {selected.points || selected.connectors || "–"} stk
                  </div>
                </div>
              </div>

              {selected.plugs && selected.plugs.length > 0 && (
                <div className="flex flex-wrap gap-1.5 mt-2.5">
                  {selected.plugs.map((pl) => (
                    <span key={pl} className="px-2 py-0.5 rounded-md text-[11px] font-medium bg-white/10 text-zinc-200">
                      {pl}
                    </span>
                  ))}
                </div>
              )}

              <div className="mt-3 flex items-center gap-2">
                <a
                  href={`https://maps.apple.com/?daddr=${selected.lat},${selected.lon}&dirflg=d`}
                  target="_blank"
                  rel="noreferrer"
                  className="ev-press flex-1 py-2 px-3 rounded-xl bg-emerald-500 text-white text-xs font-bold flex items-center justify-center gap-1.5 min-h-[38px]"
                >
                  <Navigation className="w-3.5 h-3.5" />
                  <span>Navigér</span>
                </a>
                <a
                  href={`https://www.google.com/maps/dir/?api=1&destination=${selected.lat},${selected.lon}`}
                  target="_blank"
                  rel="noreferrer"
                  className="ev-press py-2 px-3 rounded-xl bg-white/10 text-zinc-200 text-xs font-semibold flex items-center justify-center gap-1 min-h-[38px]"
                >
                  <span>Google</span>
                  <ExternalLink className="w-3 h-3" />
                </a>
              </div>
            </div>
          )}
        </div>
      </section>

      {/* Liste over nærmeste ladestandere med live AFIR-priser */}
      <section className="ev-panel p-4 space-y-2.5">
        <div className="flex items-center justify-between gap-2">
          <h2 className="text-sm font-bold">Nærmeste offentlige ladestandere</h2>
          {afirSitesCount != null && afirSitesCount > 0 && (
            <span className="text-xs text-[var(--ink-muted)] tabular">
              {afirSitesCount.toLocaleString("da-DK")} stationer i databasen
            </span>
          )}
        </div>

        {stations.length === 0 && !loading ? (
          <p className="text-xs text-[var(--ink-muted)] py-4 text-center">
            Ingen ladestandere fundet i dette udsnit — zoom ud eller søg på en by.
          </p>
        ) : (
          <div className="divide-y divide-[var(--line)]">
            {stations.slice(0, 20).map((st) => (
              <button
                key={st.id}
                type="button"
                onClick={() => {
                  setSelected(st);
                  setCenter({ lat: st.lat, lon: st.lon });
                }}
                className="w-full py-2.5 flex items-center justify-between gap-3 text-left hover:bg-[var(--surface-2)]/50 px-2 rounded-xl transition-colors"
              >
                <div className="flex items-center gap-3 min-w-0">
                  <div
                    className="w-9 h-9 rounded-xl flex items-center justify-center text-white shrink-0 font-bold text-xs"
                    style={{
                      background:
                        st.kind === "supercharger"
                          ? "#e11d48"
                          : st.fast || (st.max_kw ?? 0) >= 50
                            ? "#0284c7"
                            : "#16a34a",
                    }}
                  >
                    {st.max_kw ? `${Math.round(st.max_kw)}` : <MapPin className="w-4 h-4" />}
                  </div>
                  <div className="min-w-0">
                    <div className="text-sm font-semibold truncate">{st.name}</div>
                    <div className="text-xs text-[var(--ink-muted)] truncate">
                      {st.operator || st.feed}
                      {st.plugs?.length ? ` · ${st.plugs.join(", ")}` : ""}
                      {st.points ? ` · ${st.points} udtag` : ""}
                    </div>
                  </div>
                </div>

                <div className="text-right shrink-0 tabular">
                  {st.price != null ? (
                    <div className="text-sm font-bold text-[var(--charge)]">
                      {fmtPrice(st.price, state.currency)}
                    </div>
                  ) : (
                    <div className="text-xs font-medium text-[var(--ink-muted)]">
                      {st.max_kw ? `${Math.round(st.max_kw)} kW` : "AC/DC"}
                    </div>
                  )}
                  {st.distance_km != null && (
                    <div className="text-[11px] text-[var(--ink-muted)]">
                      {st.distance_km.toFixed(1).replace(".", ",")} km
                    </div>
                  )}
                </div>
              </button>
            ))}
          </div>
        )}
      </section>
    </div>
  );
}
