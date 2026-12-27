import { useEffect, useState } from "react";
import { Copy, Database, KeyRound, Moon, ShieldAlert, Sun, Trash2 } from "lucide-react";
import { api, type APIKey, type DashboardState, type User } from "../api/client";
import { ModalSheet } from "../components/ModalSheet";

interface Props {
  state: DashboardState;
  user: User;
  theme: "dark" | "light";
  onThemeChange: (t: "dark" | "light") => void;
  onToast: (msg: string, isError?: boolean) => void;
  onRefresh: () => void;
  onLogout: () => void;
}

export function SettingsPage({ state, user, theme, onThemeChange, onToast, onRefresh, onLogout }: Props) {
  const [keys, setKeys] = useState<APIKey[]>([]);
  const [newKeyName, setNewKeyName] = useState("");
  const [newKeyRole, setNewKeyRole] = useState("admin");
  const [createdRawKey, setCreatedRawKey] = useState<string | null>(null);
  const [confirmLiveOpen, setConfirmLiveOpen] = useState(false);
  const [backingUp, setBackingUp] = useState(false);

  const isAdmin = user.role === "admin";

  useEffect(() => {
    if (!isAdmin) return;
    api.apiKeys().then(setKeys).catch(() => {});
  }, [isAdmin]);

  const toggleDryRun = async (enableDryRun: boolean) => {
    if (!enableDryRun) {
      setConfirmLiveOpen(true);
      return;
    }
    try {
      await api.patchSettings({ dry_run: true });
      onToast("Prøvekørsel (Dry-Run) aktiveret");
      onRefresh();
    } catch (e) {
      onToast((e as Error).message, true);
    }
  };

  const confirmGoLive = async () => {
    try {
      await api.patchSettings({ dry_run: false });
      setConfirmLiveOpen(false);
      onToast("Live styring aktiveret i EV Ledger v2");
      onRefresh();
    } catch (e) {
      onToast((e as Error).message, true);
    }
  };

  return (
    <div className="space-y-5">
      <div>
        <h1 className="text-2xl font-bold tracking-tight">Indstillinger</h1>
        <p className="text-sm text-[var(--ink-muted)]">
          Udseende, sikker prøvekørsel, API-nøgler og backup
        </p>
      </div>

      {/* Udseende */}
      <section className="ev-panel p-4 sm:p-5 flex items-center justify-between gap-4">
        <div>
          <h2 className="text-base font-semibold">Udseende</h2>
          <p className="text-xs text-[var(--ink-muted)]">Skift mellem mørk og lys farveskala</p>
        </div>
        <div className="flex items-center gap-1 p-1 rounded-xl bg-[var(--surface-2)] border border-[var(--line)]">
          <button
            type="button"
            onClick={() => onThemeChange("dark")}
            className={`px-3 py-2 rounded-lg text-xs font-semibold flex items-center gap-1.5 min-h-[38px] ${
              theme === "dark" ? "bg-[var(--surface)] text-[var(--ink)]" : "text-[var(--ink-muted)]"
            }`}
          >
            <Moon className="w-3.5 h-3.5" /> Mørk
          </button>
          <button
            type="button"
            onClick={() => onThemeChange("light")}
            className={`px-3 py-2 rounded-lg text-xs font-semibold flex items-center gap-1.5 min-h-[38px] ${
              theme === "light" ? "bg-[var(--surface)] text-[var(--ink)]" : "text-[var(--ink-muted)]"
            }`}
          >
            <Sun className="w-3.5 h-3.5" /> Lys
          </button>
        </div>
      </section>

      {/* Dry-Run / Live styring */}
      {isAdmin && (
        <section className="ev-panel p-4 sm:p-5 space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div>
              <h2 className="text-base font-semibold">Prøvekørsel (Dry-Run)</h2>
              <p className="text-xs text-[var(--ink-muted)] max-w-xl mt-0.5 leading-relaxed">
                Mens prøvekørsel er slået til, beregner EV Ledger v2 alle ladeplaner og logger sine beslutninger, men sender
                ingen kommandoer til ladeboks eller bil. Slå kun prøvekørsel fra, når v1 er stoppet.
              </p>
            </div>
            <button
              type="button"
              onClick={() => void toggleDryRun(!state.dry_run)}
              className="px-4 py-2.5 rounded-xl text-xs font-semibold min-h-[42px]"
              style={{
                background: state.dry_run ? "var(--warn-soft)" : "var(--charge-soft)",
                color: state.dry_run ? "var(--warn)" : "var(--charge)",
              }}
            >
              {state.dry_run ? "Prøvekørsel aktiv · Skift til live" : "Live styring aktiv · Slå prøvekørsel til"}
            </button>
          </div>
        </section>
      )}

      {/* API-nøgler (til iOS-app, Home Assistant & AI-agenter) */}
      {isAdmin && (
        <section className="ev-panel p-4 sm:p-5 space-y-4">
          <div>
            <h2 className="text-base font-semibold flex items-center gap-2">
              <KeyRound className="w-4 h-4 text-[var(--drive)]" /> API-nøgler
            </h2>
            <p className="text-xs text-[var(--ink-muted)] mt-0.5">
              Bruges af iOS-appen, Home Assistant og skrivebeskyttede AI-agenter.
            </p>
          </div>

          <div className="flex flex-wrap gap-2">
            <input
              type="text"
              placeholder="Navn (fx iPhone App eller Home Assistant)"
              value={newKeyName}
              onChange={(e) => setNewKeyName(e.target.value)}
              className="flex-1 min-w-[180px] px-3.5 py-2.5 rounded-xl bg-[var(--surface-2)] border border-[var(--line)] text-sm min-h-[42px]"
            />
            <select
              value={newKeyRole}
              onChange={(e) => setNewKeyRole(e.target.value)}
              className="px-3 py-2.5 rounded-xl bg-[var(--surface-2)] border border-[var(--line)] text-sm min-h-[42px]"
            >
              <option value="admin">Admin</option>
              <option value="family">Familie</option>
              <option value="agent">AI-agent (læs)</option>
            </select>
            <button
              type="button"
              onClick={async () => {
                try {
                  const res = await api.createApiKey(newKeyName || "EV Ledger Nøgle", newKeyRole);
                  setCreatedRawKey(res.api_key);
                  setNewKeyName("");
                  setKeys(await api.apiKeys());
                  onToast("Ny API-nøgle oprettet");
                } catch (e) {
                  onToast((e as Error).message, true);
                }
              }}
              className="px-4 py-2.5 rounded-xl text-sm font-semibold bg-[var(--charge)] text-white min-h-[42px]"
            >
              Opret nøgle
            </button>
          </div>

          {createdRawKey && (
            <div className="ev-subpanel p-3.5 space-y-2 border-[var(--charge)]">
              <div className="text-xs font-semibold text-[var(--charge)]">
                Kopiér nøglen nu (vises kun denne ene gang):
              </div>
              <div className="flex items-center gap-2">
                <code className="text-xs font-mono break-all flex-1">{createdRawKey}</code>
                <button
                  type="button"
                  onClick={() => {
                    void navigator.clipboard.writeText(createdRawKey);
                    onToast("API-nøgle kopieret");
                  }}
                  className="px-3 py-2 rounded-lg bg-[var(--surface)] border border-[var(--line)] text-xs font-semibold inline-flex items-center gap-1"
                >
                  <Copy className="w-3.5 h-3.5" /> Kopiér
                </button>
              </div>
            </div>
          )}

          <div className="space-y-2">
            {keys.map((k) => (
              <div key={k.id} className="ev-subpanel px-3.5 py-2.5 flex items-center justify-between gap-2 text-sm">
                <div>
                  <span className="font-semibold">{k.name}</span>
                  <span className="ml-2 text-xs font-mono text-[var(--ink-muted)]">{k.prefix}…</span>
                  <span className="ml-2 text-xs text-[var(--ink-faint)]">({k.role})</span>
                </div>
                <button
                  type="button"
                  aria-label={`Slet ${k.name}`}
                  onClick={async () => {
                    await api.deleteApiKey(k.id);
                    setKeys((prev) => prev.filter((x) => x.id !== k.id));
                    onToast("API-nøgle slettet");
                  }}
                  className="p-2 text-[var(--ink-muted)] hover:text-[var(--danger)]"
                >
                  <Trash2 className="w-4 h-4" />
                </button>
              </div>
            ))}
          </div>
        </section>
      )}

      {/* Drift, Backup & OpenAPI */}
      <section className="ev-panel p-4 sm:p-5 space-y-3">
        <h2 className="text-base font-semibold">Server og backup</h2>
        <div className="grid grid-cols-1 sm:grid-cols-3 gap-2.5 text-sm">
          <div className="ev-subpanel p-3">
            <div className="text-xs text-[var(--ink-muted)]">Version</div>
            <div className="font-semibold tabular mt-0.5">v{state.version} (Go)</div>
          </div>
          <div className="ev-subpanel p-3">
            <div className="text-xs text-[var(--ink-muted)]">Priskilde</div>
            <div className="font-semibold truncate mt-0.5">{state.price_source || "–"}</div>
          </div>
          <div className="ev-subpanel p-3">
            <div className="text-xs text-[var(--ink-muted)]">Logget ind som</div>
            <div className="font-semibold mt-0.5">
              {user.display_name || user.username} ({user.role})
            </div>
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2 pt-1">
          {isAdmin && (
            <button
              type="button"
              disabled={backingUp}
              onClick={async () => {
                setBackingUp(true);
                try {
                  const res = await api.backupNow();
                  onToast(`Backup gemt: ${res.file}`);
                } catch (e) {
                  onToast((e as Error).message, true);
                } finally {
                  setBackingUp(false);
                }
              }}
              className="px-4 py-2.5 rounded-xl text-xs font-semibold bg-[var(--surface-2)] border border-[var(--line)] min-h-[42px] inline-flex items-center gap-1.5"
            >
              <Database className="w-4 h-4" /> {backingUp ? "Gemmer backup..." : "Tag backup nu"}
            </button>
          )}
          <a
            href="/openapi.json"
            target="_blank"
            rel="noreferrer"
            className="px-4 py-2.5 rounded-xl text-xs font-semibold bg-[var(--surface-2)] border border-[var(--line)] min-h-[42px] inline-flex items-center"
          >
            Åbn OpenAPI 3.1 kontrakt
          </a>
          <button
            type="button"
            onClick={onLogout}
            className="ml-auto px-4 py-2.5 rounded-xl text-xs font-semibold text-[var(--danger)] bg-[var(--danger-soft)] min-h-[42px]"
          >
            Log ud
          </button>
        </div>
      </section>

      <ModalSheet open={confirmLiveOpen} title="Aktivér live styring i v2?" onClose={() => setConfirmLiveOpen(false)}>
        <div className="space-y-4">
          <div className="flex items-start gap-3 p-3 rounded-xl bg-[var(--danger-soft)] text-sm">
            <ShieldAlert className="w-5 h-5 text-[var(--danger)] shrink-0 mt-0.5" />
            <p className="leading-relaxed">
              Sørg for at din gamle EV Ledger v1 er stoppet eller sat i Dry-Run først, så v1 og v2 aldrig sender modstridende
              kommandoer til den samme ladeboks.
            </p>
          </div>
          <div className="flex gap-2">
            <button
              type="button"
              onClick={() => setConfirmLiveOpen(false)}
              className="flex-1 py-2.5 rounded-xl text-sm font-semibold bg-[var(--surface-2)] min-h-[44px]"
            >
              Behold prøvekørsel
            </button>
            <button
              type="button"
              onClick={() => void confirmGoLive()}
              className="flex-1 py-2.5 rounded-xl text-sm font-semibold bg-[var(--danger)] text-white min-h-[44px]"
            >
              Aktivér live styring
            </button>
          </div>
        </div>
      </ModalSheet>
    </div>
  );
}
