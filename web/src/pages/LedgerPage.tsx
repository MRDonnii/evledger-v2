import { useEffect, useState } from "react";
import { Download } from "lucide-react";
import { api, type ChargeSession, type HistoryOverview, type Trip } from "../api/client";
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
  const [loading, setLoading] = useState(true);

  const load = async () => {
    setLoading(true);
    try {
      const [h, s, t] = await Promise.all([api.history(), api.sessions(250), api.trips(250)]);
      setHistory(h);
      setSessions(s);
      setTrips(t);
    } catch (e) {
      onToast((e as Error).message, true);
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void load();
  }, []);

  const months6 = (history?.months ?? []).slice(0, 6).reverse();
  const maxKwh = Math.max(10, ...months6.map((m) => m.kwh));

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h1 className="text-2xl font-bold tracking-tight">Regnskab</h1>
          <p className="text-sm text-[var(--ink-muted)]">Samlet ladehistorik, kørebog og månedsforbrug</p>
        </div>
        <a
          href="/api/v2/export/sessions.csv"
          className="px-3.5 py-2 rounded-xl text-xs font-semibold bg-[var(--surface)] border border-[var(--line)] hover:bg-[var(--surface-2)] min-h-[40px] inline-flex items-center gap-1.5"
        >
          <Download className="w-4 h-4" /> Eksportér CSV
        </a>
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
          <MetricCard
            label="Samlet energi"
            value={fmtKwh(history.total_kwh)}
            sub={fmtMoney(history.total_cost, currency)}
          />
          <MetricCard
            label="Registreret kørsel"
            value={fmtKm(history.total_km)}
            sub={`${history.trips_count} ture i kørebogen`}
          />
        </div>
      )}

      {/* 6-måneders søjlegraf */}
      {months6.length > 0 && (
        <section className="ev-panel p-4 sm:p-5">
          <h2 className="text-base font-semibold mb-3">Månedligt forbrug (seneste 6 måneder)</h2>
          <div className="grid grid-cols-6 gap-2 items-end h-36 pt-4">
            {months6.map((m) => {
              const hPct = Math.max(8, Math.round((m.kwh / maxKwh) * 100));
              return (
                <div key={m.month} className="flex flex-col items-center gap-1.5 h-full justify-end">
                  <span className="text-[11px] font-semibold tabular text-[var(--ink-muted)]">
                    {Math.round(m.kwh)}
                  </span>
                  <div
                    className="w-full max-w-[44px] rounded-t-lg bg-[var(--charge)]/85"
                    style={{ height: `${hPct}%` }}
                    title={`${m.month}: ${fmtKwh(m.kwh)} · ${fmtMoney(m.cost, currency)}`}
                  />
                  <span className="text-[11px] tabular text-[var(--ink-faint)]">{m.month.slice(5)}</span>
                </div>
              );
            })}
          </div>
        </section>
      )}

      {/* Segmenteret vælger */}
      <div className="flex items-center gap-1 p-1 rounded-2xl bg-[var(--surface)] border border-[var(--line)] w-fit">
        <button
          type="button"
          onClick={() => setTab("sessions")}
          className={`px-4 py-2 rounded-xl text-sm font-semibold min-h-[40px] ${
            tab === "sessions" ? "bg-[var(--surface-2)] text-[var(--ink)]" : "text-[var(--ink-muted)]"
          }`}
        >
          Ladninger ({sessions.length})
        </button>
        <button
          type="button"
          onClick={() => setTab("trips")}
          className={`px-4 py-2 rounded-xl text-sm font-semibold min-h-[40px] ${
            tab === "trips" ? "bg-[var(--surface-2)] text-[var(--ink)]" : "text-[var(--ink-muted)]"
          }`}
        >
          Kørebog ({trips.length})
        </button>
      </div>

      {loading ? (
        <div className="ev-panel p-6 text-sm text-[var(--ink-muted)]">Henter regnskab...</div>
      ) : tab === "sessions" ? (
        <div className="space-y-2">
          {sessions.map((s) => {
            const avg = s.kwh > 0.05 ? s.cost / s.kwh : null;
            const dur = fmtDuration(s.started_at, s.ended_at);
            return (
              <div key={s.id} className="ev-panel p-3.5 sm:p-4 flex items-center justify-between gap-3">
                <div className="min-w-0">
                  <div className="flex items-center gap-2 flex-wrap">
                    <span className="font-semibold text-sm">{s.vehicle_name || "Elbil"}</span>
                    <span className="text-[11px] font-semibold px-2 py-0.5 rounded-full bg-[var(--drive-soft)] text-[var(--drive)]">
                      {s.location_name || (s.kind === "home" ? "Hjemme" : "Ude")}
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
          {trips.map((t) => (
            <div key={t.id} className="ev-panel p-3.5 sm:p-4 flex items-center justify-between gap-3">
              <div className="min-w-0">
                <div className="flex items-center gap-2">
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
                </div>
                <div className="text-xs text-[var(--ink-muted)] mt-0.5 tabular">
                  {fmtShortDateTime(t.started_at)}
                  {t.start_soc != null && t.end_soc != null ? ` · ${Math.round(t.start_soc)}% → ${Math.round(t.end_soc)}%` : ""}
                  {t.outside_temp_c != null ? ` · ${Math.round(t.outside_temp_c)}°C` : ""}
                </div>
              </div>
              <div className="flex items-center gap-3 shrink-0">
                <span className="text-sm font-bold tabular">{fmtKm(t.distance_km)}</span>
                <button
                  type="button"
                  onClick={async () => {
                    await api.patchTrip(t.id, !t.business, t.purpose || "");
                    setTrips((prev) => prev.map((item) => (item.id === t.id ? { ...item, business: !t.business } : item)));
                    onToast(!t.business ? "Markeret som erhverv" : "Markeret som privat");
                  }}
                  className="px-3 py-1.5 rounded-lg text-xs font-semibold bg-[var(--surface-2)] border border-[var(--line)] min-h-[36px]"
                >
                  {t.business ? "Privat" : "Erhverv"}
                </button>
              </div>
            </div>
          ))}
        </div>
      )}
    </div>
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
