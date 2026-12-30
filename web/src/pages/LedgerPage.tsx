import { useEffect, useMemo, useState } from "react";
import { Briefcase, Coins, Download, Pencil, Printer, Search, Users } from "lucide-react";
import { api, type ChargeSession, type HistoryOverview, type Trip } from "../api/client";
import { ModalSheet } from "../components/ModalSheet";
import { fmtDuration, fmtKm, fmtKwh, fmtMoney, fmtPrice, fmtShortDateTime } from "../lib/format";

interface Props {
  currency: string;
  onToast: (msg: string, isError?: boolean) => void;
}

export function LedgerPage({ currency, onToast }: Props) {
  const [tab, setTab] = useState<"sessions" | "trips">("sessions");
  const [history, setHistory] = useState<HistoryOverview | null>(null);
  const [sessions, setSessions] = useState<ChargeSession[]>([]);
  const [trips, setTrips] = useState<Trip[]>([]);
  const [businessRate, setBusinessRate] = useState<number>(3.81);
  const [loading, setLoading] = useState(true);

  const [monthFilter, setMonthFilter] = useState<string>("all");
  const [vehicleFilter, setVehicleFilter] = useState<string>("all");
  const [onlyBusiness, setOnlyBusiness] = useState<boolean>(false);
  const [query, setQuery] = useState<string>("");
  const [editTrip, setEditTrip] = useState<Trip | null>(null);
  const [chartMetric, setChartMetric] = useState<"kwh" | "cost">("kwh");
  const [selectedYear, setSelectedYear] = useState<number | null>(null);

  const load = async () => {
    setLoading(true);
    try {
      const [h, s, t, cfg] = await Promise.all([
        api.history(),
        api.sessions(400),
        api.trips(400),
        api.settings().catch(() => ({} as Record<string, string>)),
      ]);
      setHistory(h);
      setSessions(s);
      setTrips(t);
      const rate = parseFloat(cfg.business_rate_kr || "");
      if (!Number.isNaN(rate) && rate > 0) setBusinessRate(rate);
    } catch (e) {
      onToast((e as Error).message, true);
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void load();
  }, []);

  const vehicleNames = useMemo(() => {
    const set = new Set<string>();
    sessions.forEach((s) => s.vehicle_name && set.add(s.vehicle_name));
    trips.forEach((t) => t.vehicle_name && set.add(t.vehicle_name));
    return Array.from(set).sort();
  }, [sessions, trips]);

  const months = useMemo(() => {
    const set = new Set<string>();
    sessions.forEach((s) => s.started_at && set.add(s.started_at.slice(0, 7)));
    trips.forEach((t) => t.started_at && set.add(t.started_at.slice(0, 7)));
    return Array.from(set).sort().reverse();
  }, [sessions, trips]);

  const hasGuestSessions = useMemo(() => sessions.some((s) => s.kind === "guest"), [sessions]);

  const filteredSessions = useMemo(() => {
    const q = query.trim().toLowerCase();
    return sessions.filter((s) => {
      if (monthFilter !== "all" && !s.started_at.startsWith(monthFilter)) return false;
      if (vehicleFilter === "__guest__") {
        if (s.kind !== "guest") return false;
      } else if (vehicleFilter !== "all" && s.vehicle_name !== vehicleFilter) {
        return false;
      }
      if (q && !(s.vehicle_name || "").toLowerCase().includes(q) && !(s.location_name || "").toLowerCase().includes(q)) return false;
      return true;
    });
  }, [sessions, monthFilter, vehicleFilter, query]);

  const filteredTrips = useMemo(() => {
    const q = query.trim().toLowerCase();
    return trips.filter((t) => {
      if (monthFilter !== "all" && !t.started_at.startsWith(monthFilter)) return false;
      if (vehicleFilter !== "all" && vehicleFilter !== "__guest__" && t.vehicle_name !== vehicleFilter) return false;
      if (onlyBusiness && !t.business) return false;
      if (q && !(t.vehicle_name || "").toLowerCase().includes(q) && !(t.purpose || "").toLowerCase().includes(q)) return false;
      return true;
    });
  }, [trips, monthFilter, vehicleFilter, onlyBusiness, query]);

  const homeKwhFiltered = useMemo(
    () => filteredSessions.filter((s) => s.kind === "home" || s.kind === "guest").reduce((acc, s) => acc + s.kwh, 0),
    [filteredSessions],
  );
  const guestSummaryFiltered = useMemo(() => {
    const gs = filteredSessions.filter((s) => s.kind === "guest");
    return {
      count: gs.length,
      kwh: gs.reduce((acc, s) => acc + s.kwh, 0),
      cost: gs.reduce((acc, s) => acc + s.cost, 0),
    };
  }, [filteredSessions]);
  const businessKmFiltered = useMemo(
    () => filteredTrips.filter((t) => t.business).reduce((acc, t) => acc + t.distance_km, 0),
    [filteredTrips],
  );

  const availableYears = useMemo(() => {
    const yrs = new Set<number>();
    (history?.months ?? []).forEach((m) => {
      const y = parseInt(m.month.slice(0, 4), 10);
      if (!Number.isNaN(y)) yrs.add(y);
    });
    if (yrs.size === 0) yrs.add(new Date().getFullYear());
    return Array.from(yrs).sort((a, b) => b - a);
  }, [history]);

  const activeYear = selectedYear ?? availableYears[0] ?? new Date().getFullYear();
  const prevYear = activeYear - 1;

  const yearComparison = useMemo(() => {
    const byKey = new Map<string, { kwh: number; cost: number; sessions: number }>();
    (history?.months ?? []).forEach((m) => {
      byKey.set(m.month, { kwh: m.kwh, cost: m.cost, sessions: m.sessions });
    });
    const labels = ["Jan", "Feb", "Mar", "Apr", "Maj", "Jun", "Jul", "Aug", "Sep", "Okt", "Nov", "Dec"];
    const rows = labels.map((label, idx) => {
      const mm = String(idx + 1).padStart(2, "0");
      const cur = byKey.get(`${activeYear}-${mm}`) ?? { kwh: 0, cost: 0, sessions: 0 };
      const prev = byKey.get(`${prevYear}-${mm}`) ?? { kwh: 0, cost: 0, sessions: 0 };
      return { mm, label, cur, prev };
    });
    const curTotalKwh = rows.reduce((a, r) => a + r.cur.kwh, 0);
    const prevTotalKwh = rows.reduce((a, r) => a + r.prev.kwh, 0);
    const curTotalCost = rows.reduce((a, r) => a + r.cur.cost, 0);
    const prevTotalCost = rows.reduce((a, r) => a + r.prev.cost, 0);
    const hasPrevData = prevTotalKwh > 0 || prevTotalCost > 0;
    const maxVal = Math.max(
      10,
      ...rows.map((r) => (chartMetric === "kwh" ? r.cur.kwh : r.cur.cost)),
      ...rows.map((r) => (chartMetric === "kwh" ? r.prev.kwh : r.prev.cost)),
    );
    return { rows, curTotalKwh, prevTotalKwh, curTotalCost, prevTotalCost, hasPrevData, maxVal };
  }, [history, activeYear, prevYear, chartMetric]);

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h1 className="text-2xl font-bold tracking-tight">Regnskab</h1>
          <p className="text-sm text-[var(--ink-muted)]">Samlet ladehistorik, elrefusion, kørebog og firmakørsel</p>
        </div>
        <div className="flex flex-wrap items-center gap-2 no-print">
          <a
            href={tab === "sessions" ? "/api/v2/export/sessions.csv" : "/api/v2/export/trips.csv"}
            className="ev-press px-3.5 py-2 rounded-xl text-xs font-semibold bg-[var(--surface)] border border-[var(--line)] hover:bg-[var(--surface-2)] min-h-[40px] inline-flex items-center gap-1.5"
          >
            <Download className="w-4 h-4" /> {tab === "sessions" ? "Ladninger CSV" : "Kørebog CSV"}
          </a>
          <button
            type="button"
            onClick={() => window.print()}
            className="ev-press px-3.5 py-2 rounded-xl text-xs font-semibold bg-[var(--surface)] border border-[var(--line)] hover:bg-[var(--surface-2)] min-h-[40px] inline-flex items-center gap-1.5"
          >
            <Printer className="w-4 h-4" /> Print / PDF
          </button>
        </div>
      </div>

      {history && (
        <div className="grid grid-cols-2 lg:grid-cols-4 gap-3">
          <MetricCard
            label={history.months[0] ? `Denne måned (${history.months[0].month})` : "Samlet energi"}
            value={fmtKwh(history.months[0]?.kwh ?? history.total_kwh)}
            sub={fmtMoney(history.months[0]?.cost ?? history.total_cost, currency)}
            accent="var(--charge)"
          />
          <MetricCard
            label="Gns. elpris"
            value={fmtPrice(history.avg_price_per_kwh, currency)}
            sub={`${history.sessions_count} ladninger i alt`}
            accent="var(--drive)"
          />
          {history.refund_enabled ? (
            <MetricCard
              label={`Elrefusion (${monthFilter === "all" ? "alle" : monthFilter})`}
              value={fmtMoney(homeKwhFiltered * history.refund_rate_kr, currency)}
              sub={`${fmtKwh(homeKwhFiltered)} × ${history.refund_rate_kr.toFixed(2).replace(".", ",")} kr`}
              accent="var(--charge)"
            />
          ) : (
            <MetricCard
              label="Samlet energi"
              value={fmtKwh(history.total_kwh)}
              sub={fmtMoney(history.total_cost, currency)}
            />
          )}
          <MetricCard
            label="Registreret kørsel"
            value={fmtKm(history.total_km)}
            sub={`${history.trips_count} ture i kørebogen`}
          />
        </div>
      )}

      {/* Månedligt forbrug med sammenligning af sidste år */}
      {(history?.months?.length ?? 0) > 0 && (
        <section className="ev-panel p-4 sm:p-5">
          <div className="flex flex-wrap items-center justify-between gap-2 mb-3">
            <div>
              <h2 className="text-base font-semibold">
                Månedligt forbrug ({activeYear} vs. {prevYear})
              </h2>
              <div className="flex flex-wrap items-center gap-x-4 gap-y-1 mt-1 text-xs text-[var(--ink-muted)] tabular">
                <span className="inline-flex items-center gap-1.5">
                  <span className="w-2.5 h-2.5 rounded-sm bg-[var(--charge)]/85 inline-block" />
                  <strong className="text-[var(--ink)]">{activeYear}:</strong>{" "}
                  {fmtKwh(yearComparison.curTotalKwh)} · {fmtMoney(yearComparison.curTotalCost, currency)}
                </span>
                <span className="inline-flex items-center gap-1.5">
                  <span className="w-2.5 h-2.5 rounded-sm bg-[var(--ink-faint)]/45 border border-[var(--line)] inline-block" />
                  <strong className="text-[var(--ink)]">{prevYear}:</strong>{" "}
                  {yearComparison.hasPrevData
                    ? `${fmtKwh(yearComparison.prevTotalKwh)} · ${fmtMoney(yearComparison.prevTotalCost, currency)}`
                    : "Ingen data"}
                </span>
              </div>
            </div>
            <div className="flex items-center gap-1.5 no-print">
              {availableYears.length > 1 && (
                <select
                  aria-label="Vælg år"
                  value={activeYear}
                  onChange={(e) => setSelectedYear(parseInt(e.target.value, 10))}
                  className="px-2.5 py-1.5 rounded-xl bg-[var(--surface-2)] border border-[var(--line)] text-xs font-semibold min-h-[34px]"
                >
                  {availableYears.map((y) => (
                    <option key={y} value={y}>
                      {y} vs. {y - 1}
                    </option>
                  ))}
                </select>
              )}
              <div className="inline-flex items-center p-0.5 rounded-xl bg-[var(--surface-2)] border border-[var(--line)]">
                <button
                  type="button"
                  onClick={() => setChartMetric("kwh")}
                  className={`px-2.5 py-1 rounded-lg text-xs font-semibold ${
                    chartMetric === "kwh" ? "bg-[var(--surface)] text-[var(--ink)] shadow-sm" : "text-[var(--ink-muted)]"
                  }`}
                >
                  kWh
                </button>
                <button
                  type="button"
                  onClick={() => setChartMetric("cost")}
                  className={`px-2.5 py-1 rounded-lg text-xs font-semibold ${
                    chartMetric === "cost" ? "bg-[var(--surface)] text-[var(--ink)] shadow-sm" : "text-[var(--ink-muted)]"
                  }`}
                >
                  {currency}
                </button>
              </div>
            </div>
          </div>

          <div className="grid grid-cols-12 gap-1 sm:gap-2 items-end h-44 pt-5">
            {yearComparison.rows.map((r) => {
              const curVal = chartMetric === "kwh" ? r.cur.kwh : r.cur.cost;
              const prevVal = chartMetric === "kwh" ? r.prev.kwh : r.prev.cost;
              const curPct = curVal > 0 ? Math.max(6, Math.round((curVal / yearComparison.maxVal) * 100)) : 0;
              const prevPct = prevVal > 0 ? Math.max(6, Math.round((prevVal / yearComparison.maxVal) * 100)) : 0;
              const title = `${r.label} ${activeYear}: ${fmtKwh(r.cur.kwh)} · ${fmtMoney(r.cur.cost, currency)}\n${r.label} ${prevYear}: ${fmtKwh(r.prev.kwh)} · ${fmtMoney(r.prev.cost, currency)}`;
              return (
                <div
                  key={r.mm}
                  className="flex flex-col items-center gap-1.5 h-full justify-end min-w-0"
                  title={title}
                >
                  <span className="hidden sm:block text-[10px] font-semibold tabular text-[var(--ink-muted)] truncate max-w-full">
                    {curVal > 0 ? Math.round(curVal) : ""}
                  </span>
                  <div className="w-full flex-1 flex items-end justify-center gap-0.5 sm:gap-1 min-h-0">
                    <div
                      className="flex-1 max-w-[18px] rounded-t-md bg-[var(--ink-faint)]/40 border border-[var(--line)]/80 transition-all"
                      style={{ height: `${prevPct}%`, minHeight: prevVal > 0 ? "4px" : "0px" }}
                    />
                    <div
                      className="flex-1 max-w-[18px] rounded-t-md bg-[var(--charge)]/85 transition-all"
                      style={{ height: `${curPct}%`, minHeight: curVal > 0 ? "4px" : "0px" }}
                    />
                  </div>
                  <span className="text-[10px] sm:text-[11px] tabular text-[var(--ink-faint)]">{r.label}</span>
                </div>
              );
            })}
          </div>
        </section>
      )}

      {/* Fane + filtre */}
      <div className="flex flex-wrap items-center justify-between gap-2 no-print">
        <div className="flex items-center gap-1 p-1 rounded-2xl bg-[var(--surface)] border border-[var(--line)]">
          <button
            type="button"
            onClick={() => setTab("sessions")}
            className={`ev-press px-4 py-2 rounded-xl text-sm font-semibold min-h-[40px] ${
              tab === "sessions" ? "bg-[var(--surface-2)] text-[var(--ink)]" : "text-[var(--ink-muted)]"
            }`}
          >
            Ladninger ({filteredSessions.length})
          </button>
          <button
            type="button"
            onClick={() => setTab("trips")}
            className={`ev-press px-4 py-2 rounded-xl text-sm font-semibold min-h-[40px] ${
              tab === "trips" ? "bg-[var(--surface-2)] text-[var(--ink)]" : "text-[var(--ink-muted)]"
            }`}
          >
            Kørebog ({filteredTrips.length})
          </button>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <select aria-label="Måned"
            value={monthFilter}
            onChange={(e) => setMonthFilter(e.target.value)}
            className="px-3 py-2 rounded-xl bg-[var(--surface)] border border-[var(--line)] text-xs font-semibold min-h-[44px]"
          >
            <option value="all">Alle måneder</option>
            {months.map((m) => (
              <option key={m} value={m}>
                {m}
              </option>
            ))}
          </select>
          {(vehicleNames.length > 1 || hasGuestSessions) && (
            <select aria-label="Bil"
              value={vehicleFilter}
              onChange={(e) => setVehicleFilter(e.target.value)}
              className="px-3 py-2 rounded-xl bg-[var(--surface)] border border-[var(--line)] text-xs font-semibold min-h-[44px]"
            >
              <option value="all">Alle biler & gæster</option>
              {hasGuestSessions && <option value="__guest__">Kun gæsteladninger</option>}
              {vehicleNames.map((n) => (
                <option key={n} value={n}>
                  {n}
                </option>
              ))}
            </select>
          )}
          <div className="relative">
            <Search className="w-3.5 h-3.5 text-[var(--ink-faint)] absolute left-3 top-1/2 -translate-y-1/2" />
            <input
              type="text"
              aria-label="Søg"
              placeholder="Søg..."
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              className="pl-8 pr-3 py-2 rounded-xl bg-[var(--surface)] border border-[var(--line)] text-xs min-h-[44px] w-36"
            />
          </div>
        </div>
      </div>

      {/* Firmakørsels-opgørelse i Kørebog */}
      {tab === "trips" && (
        <section className="ev-panel p-4 flex flex-wrap items-center justify-between gap-3">
          <div className="flex items-center gap-3">
            <div className="w-10 h-10 rounded-xl bg-[var(--warn-soft)] text-[var(--warn)] flex items-center justify-center shrink-0">
              <Briefcase className="w-5 h-5" />
            </div>
            <div>
              <div className="text-sm font-semibold">
                Firmakørsel: {fmtKm(businessKmFiltered)} · {fmtMoney(businessKmFiltered * businessRate, currency)}
              </div>
              <div className="text-xs text-[var(--ink-muted)] tabular">
                Beregnet med {businessRate.toFixed(2).replace(".", ",")} kr/km (ændres under Indstillinger → Økonomi)
              </div>
            </div>
          </div>
          <label className="inline-flex items-center gap-2 text-xs font-semibold cursor-pointer no-print">
            <input
              type="checkbox"
              checked={onlyBusiness}
              onChange={(e) => setOnlyBusiness(e.target.checked)}
              className="w-4 h-4 accent-[var(--warn)]"
            />
            Vis kun erhverv
          </label>
        </section>
      )}

      {/* Elrefusions-banner under Ladninger hvis aktiv */}
      {tab === "sessions" && history?.refund_enabled && (
        <section className="ev-panel p-4 flex items-center gap-3">
          <div className="w-10 h-10 rounded-xl bg-[var(--charge-soft)] text-[var(--charge)] flex items-center justify-center shrink-0">
            <Coins className="w-5 h-5" />
          </div>
          <div>
            <div className="text-sm font-semibold">
              Elrefusion for valgt periode: {fmtMoney(homeKwhFiltered * history.refund_rate_kr, currency)}
            </div>
            <div className="text-xs text-[var(--ink-muted)] tabular">
              {fmtKwh(homeKwhFiltered)} hjemmelader × {history.refund_rate_kr.toFixed(2).replace(".", ",")} kr/kWh
              {guestSummaryFiltered.count > 0 ? ` (inkl. ${fmtKwh(guestSummaryFiltered.kwh)} gæsteladning)` : ""}
            </div>
          </div>
        </section>
      )}

      {/* Gæste-opgørelse hvis der er gæsteladninger i den valgte periode */}
      {tab === "sessions" && guestSummaryFiltered.count > 0 && (
        <section className="ev-panel p-4 flex flex-wrap items-center justify-between gap-3">
          <div className="flex items-center gap-3">
            <div className="w-10 h-10 rounded-xl bg-[var(--charge-soft)] text-[var(--charge)] flex items-center justify-center shrink-0">
              <Users className="w-5 h-5" />
            </div>
            <div>
              <div className="text-sm font-semibold">
                Gæst: {fmtKwh(guestSummaryFiltered.kwh)} · {fmtMoney(guestSummaryFiltered.cost, currency)}
              </div>
              <div className="text-xs text-[var(--ink-muted)] tabular">
                {guestSummaryFiltered.count} {guestSummaryFiltered.count === 1 ? "session" : "sessioner"} i valgt periode
              </div>
            </div>
          </div>
          <button
            type="button"
            onClick={() => setVehicleFilter(vehicleFilter === "__guest__" ? "all" : "__guest__")}
            className="ev-press px-3 py-1.5 rounded-xl text-xs font-semibold bg-[var(--surface-2)] border border-[var(--line)] min-h-[36px] no-print"
          >
            {vehicleFilter === "__guest__" ? "Vis alle" : "Vis kun gæster"}
          </button>
        </section>
      )}

      {loading ? (
        <div className="ev-panel p-6 text-sm text-[var(--ink-muted)]">Henter regnskab...</div>
      ) : tab === "sessions" ? (
        <div className="space-y-2">
          {filteredSessions.map((s) => {
            const avg = s.kwh > 0.05 ? s.cost / s.kwh : null;
            const dur = fmtDuration(s.started_at, s.ended_at);
            const isGuest = s.kind === "guest";
            return (
              <div key={s.id} className="ev-panel p-3.5 sm:p-4 flex items-center justify-between gap-3">
                <div className="min-w-0">
                  <div className="flex items-center gap-2 flex-wrap">
                    <span className="font-semibold text-sm">{s.vehicle_name || (isGuest ? "Gæst" : "Elbil")}</span>
                    <span
                      className={`text-[11px] font-semibold px-2 py-0.5 rounded-full inline-flex items-center gap-1 ${
                        isGuest
                          ? "bg-[var(--charge-soft)] text-[var(--charge)]"
                          : "bg-[var(--drive-soft)] text-[var(--drive)]"
                      }`}
                    >
                      {isGuest && <Users className="w-3 h-3" />}
                      {isGuest ? "Gæst" : s.location_name || (s.kind === "home" ? "Hjemme" : "Ude")}
                    </span>
                  </div>
                  <div className="text-xs text-[var(--ink-muted)] mt-0.5 tabular">
                    {fmtShortDateTime(s.started_at)}
                    {dur ? ` · ${dur}` : ""}
                  </div>
                  {s.start_soc != null && s.end_soc != null && (
                    <div className="text-xs font-medium text-[var(--charge)] mt-0.5 tabular">
                      Batteri: {Math.round(s.start_soc)}% → {Math.round(s.end_soc)}%
                    </div>
                  )}
                </div>
                <div className="text-right shrink-0 tabular">
                  <div className="text-sm font-bold">{fmtMoney(s.cost, s.currency || currency)}</div>
                  <div className="text-xs text-[var(--ink-muted)]">{fmtKwh(s.kwh)}</div>
                  {avg != null && <div className="text-[11px] text-[var(--ink-faint)]">{fmtPrice(avg, s.currency || currency)}</div>}
                </div>
              </div>
            );
          })}
        </div>
      ) : (
        <div className="space-y-2">
          {filteredTrips.map((t) => (
            <div key={t.id} className="ev-panel p-3.5 sm:p-4 flex items-center justify-between gap-3">
              <div className="min-w-0">
                <div className="flex items-center gap-2 flex-wrap">
                  <span className="font-semibold text-sm">{t.vehicle_name || "Elbil"}</span>
                  <span
                    className="text-[11px] font-semibold px-2 py-0.5 rounded-full"
                    style={{
                      background: t.business ? "var(--warn-soft)" : "var(--surface-2)",
                      color: t.business ? "var(--warn)" : "var(--ink-muted)",
                    }}
                  >
                    {t.business ? "Erhverv" : "Privat"}
                  </span>
                  {t.purpose && <span className="text-xs text-[var(--ink-muted)] truncate">· {t.purpose}</span>}
                </div>
                <div className="text-xs text-[var(--ink-muted)] mt-0.5 tabular">
                  {fmtShortDateTime(t.started_at)}
                  {t.start_soc != null && t.end_soc != null ? ` · ${Math.round(t.start_soc)}% → ${Math.round(t.end_soc)}%` : ""}
                  {t.outside_temp_c != null ? ` · ${Math.round(t.outside_temp_c)}°C` : ""}
                </div>
              </div>
              <div className="flex items-center gap-2 shrink-0">
                <div className="text-right tabular">
                  <div className="text-sm font-bold">{fmtKm(t.distance_km)}</div>
                  {t.business && (
                    <div className="text-[11px] text-[var(--warn)]">{fmtMoney(t.distance_km * businessRate, currency)}</div>
                  )}
                </div>
                <button
                  type="button"
                  onClick={() => setEditTrip(t)}
                  className="ev-press p-2 rounded-lg bg-[var(--surface-2)] border border-[var(--line)] min-h-[36px] no-print"
                  title="Redigér formål og type"
                >
                  <Pencil className="w-3.5 h-3.5" />
                </button>
                <button
                  type="button"
                  onClick={async () => {
                    await api.patchTrip(t.id, !t.business, t.purpose || "");
                    setTrips((prev) => prev.map((item) => (item.id === t.id ? { ...item, business: !t.business } : item)));
                    onToast(!t.business ? "Markeret som erhverv" : "Markeret som privat");
                  }}
                  className="ev-press px-3 py-1.5 rounded-lg text-xs font-semibold bg-[var(--surface-2)] border border-[var(--line)] min-h-[36px] no-print"
                >
                  {t.business ? "Privat" : "Erhverv"}
                </button>
              </div>
            </div>
          ))}
        </div>
      )}

      {editTrip && (
        <EditTripModal
          trip={editTrip}
          onClose={() => setEditTrip(null)}
          onSaved={async (biz, purpose) => {
            await api.patchTrip(editTrip.id, biz, purpose);
            setTrips((prev) =>
              prev.map((item) => (item.id === editTrip.id ? { ...item, business: biz, purpose } : item)),
            );
            setEditTrip(null);
            onToast("Køretur opdateret");
          }}
        />
      )}
    </div>
  );
}

function EditTripModal({
  trip,
  onClose,
  onSaved,
}: {
  trip: Trip;
  onClose: () => void;
  onSaved: (business: boolean, purpose: string) => Promise<void>;
}) {
  const [business, setBusiness] = useState(trip.business);
  const [purpose, setPurpose] = useState(trip.purpose || "");
  const [saving, setSaving] = useState(false);

  return (
    <ModalSheet open title="Redigér køretur" onClose={onClose}>
      <div className="space-y-4">
        <div className="text-xs text-[var(--ink-muted)] tabular">
          {trip.vehicle_name} · {fmtShortDateTime(trip.started_at)} · {fmtKm(trip.distance_km)}
        </div>
        <label className="flex items-center justify-between text-sm font-medium cursor-pointer">
          <span>Erhvervskørsel</span>
          <input
            type="checkbox"
            checked={business}
            onChange={(e) => setBusiness(e.target.checked)}
            className="w-4 h-4 accent-[var(--warn)]"
          />
        </label>
        <label className="block space-y-1">
          <span className="block text-xs font-medium text-[var(--ink-muted)]">Formål / note</span>
          <input
            type="text"
            placeholder="fx Kundebesøg i Aarhus"
            value={purpose}
            onChange={(e) => setPurpose(e.target.value)}
            className="w-full px-3.5 py-2.5 rounded-xl bg-[var(--surface-2)] border border-[var(--line)] text-sm min-h-[42px]"
          />
        </label>
        <button
          type="button"
          disabled={saving}
          onClick={async () => {
            setSaving(true);
            try {
              await onSaved(business, purpose.trim());
            } finally {
              setSaving(false);
            }
          }}
          className="ev-press w-full py-3 rounded-xl font-semibold text-sm bg-[var(--charge)] text-white min-h-[44px]"
        >
          {saving ? "Gemmer..." : "Gem ændringer"}
        </button>
      </div>
    </ModalSheet>
  );
}

function MetricCard({ label, value, sub, accent }: { label: string; value: string; sub: string; accent?: string }) {
  return (
    <div className="ev-panel p-4">
      <div className="text-xs text-[var(--ink-muted)]">{label}</div>
      <div className="text-xl font-bold tabular mt-1" style={accent ? { color: accent } : undefined}>
        {value}
      </div>
      <div className="text-xs text-[var(--ink-faint)] mt-0.5 tabular">{sub}</div>
    </div>
  );
}
