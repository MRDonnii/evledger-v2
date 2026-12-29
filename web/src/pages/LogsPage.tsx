import { useEffect, useState } from "react";
import { RefreshCw } from "lucide-react";
import { api, type EventLogEntry } from "../api/client";
import { fmtShortDateTime } from "../lib/format";

const CATEGORIES: Record<string, string> = {
  dry_run: "Prøvekørsel",
  charge: "Ladning",
  plan: "Plan",
  status: "Status",
  governor: "Venter",
  vehicle: "Bil",
  ocpp: "Ladeboks",
  alert: "Besked",
  climate_plan: "Klima",
  system: "System",
};

// Ældre linjer i loggen har stadig koder som grund
const REASONS: Record<string, string> = {
  session_complete: "",
  startup: "",
  bruger: "",
  dry_run: "prøvekørsel",
  import_v1: "hentet fra den gamle udgave",
  manual_backup: "",
};

export function LogsPage() {
  const [logs, setLogs] = useState<EventLogEntry[]>([]);
  const [filter, setFilter] = useState<string>("all");
  const [loading, setLoading] = useState(true);

  const load = async () => {
    setLoading(true);
    try {
      setLogs(await api.logs(200));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void load();
  }, []);

  const filtered = filter === "all" ? logs : logs.filter((l) => l.category === filter);

  return (
    <div className="space-y-4">
      <div className="flex items-center justify-between gap-2">
        <div>
          <h1 className="text-2xl font-bold tracking-tight">Hændelseslog</h1>
          <p className="text-sm text-[var(--ink-muted)]">Det, EV Ledger har gjort, og hvorfor</p>
        </div>
        <button
          type="button"
          onClick={() => void load()}
          className="px-3.5 py-2 rounded-xl text-xs font-semibold bg-[var(--surface)] border border-[var(--line)] min-h-[40px] inline-flex items-center gap-1.5"
        >
          <RefreshCw className="w-3.5 h-3.5" /> Opdatér
        </button>
      </div>

      <div className="flex items-center gap-1.5 overflow-x-auto pb-1">
        {[["all", "Alle"], ...Object.entries(CATEGORIES)].map(([k, lbl]) => (
          <button
            key={k}
            type="button"
            onClick={() => setFilter(k)}
            className={`px-3 py-1.5 rounded-full text-xs font-semibold border min-h-[44px] whitespace-nowrap ${
              filter === k
                ? "bg-[var(--drive)] text-white border-transparent"
                : "bg-[var(--surface)] text-[var(--ink-muted)] border-[var(--line)]"
            }`}
          >
            {lbl}
          </button>
        ))}
      </div>

      {loading ? (
        <div className="ev-panel p-5 text-sm text-[var(--ink-muted)]">Henter log...</div>
      ) : filtered.length === 0 ? (
        <div className="ev-panel p-5 text-sm text-[var(--ink-muted)]">Ingen hændelser i denne kategori endnu.</div>
      ) : (
        <div className="space-y-2">
          {filtered.map((e) => (
            <div key={e.id} className="ev-panel p-3.5 text-sm space-y-1">
              <div className="flex items-center justify-between gap-2">
                <span className="font-semibold">{e.message}</span>
                <span className="text-[11px] text-[var(--ink-faint)] tabular shrink-0">
                  {fmtShortDateTime(e.timestamp)}
                </span>
              </div>
              <div className="flex flex-wrap items-center gap-2 text-xs text-[var(--ink-muted)]">
                <span className="px-2 py-0.5 rounded bg-[var(--surface-2)] text-[11px]">{CATEGORIES[e.category] ?? e.category}</span>
                {(REASONS[e.reason ?? ""] ?? e.reason) && <span>{REASONS[e.reason ?? ""] ?? e.reason}</span>}
                {e.result && e.result !== "ok" && e.result !== "gemt" && <span>{e.result}</span>}
              </div>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
