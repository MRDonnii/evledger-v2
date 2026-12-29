import { useCallback, useEffect, useState } from "react";
import { BarChart3, Car, FileText, MapPin, PlugZap, Settings, Shield, Zap } from "lucide-react";
import { api, type DashboardState, type User } from "./api/client";
import { fmtPrice } from "./lib/format";
import { DevicesPage } from "./pages/DevicesPage";
import { LedgerPage } from "./pages/LedgerPage";
import { LogsPage } from "./pages/LogsPage";
import { MapPage } from "./pages/MapPage";
import { OverviewPage } from "./pages/OverviewPage";
import { SettingsPage } from "./pages/SettingsPage";

type Tab = "overview" | "map" | "ledger" | "devices" | "logs" | "settings";

export function App() {
  const [user, setUser] = useState<User | null>(null);
  const [setupRequired, setSetupRequired] = useState(false);
  const [authLoaded, setAuthLoaded] = useState(false);
  const [authFailed, setAuthFailed] = useState(false);

  const [state, setState] = useState<DashboardState | null>(null);
  const [tab, setTab] = useState<Tab>("overview");
  const [selectedVehicleId, setSelectedVehicleId] = useState<string>("");
  // Sat, når Ladeplan sender en administrator videre til ugeplanen
  const [weekPlanFor, setWeekPlanFor] = useState<string | null>(null);
  const [sseOnline, setSseOnline] = useState(false);
  const [stale, setStale] = useState(false); // Forbindelsen har været væk i mere end 10 sekunder
  const [toast, setToast] = useState<{ msg: string; err: boolean } | null>(null);

  const [theme, setTheme] = useState<"dark" | "light">(() => {
    const saved = localStorage.getItem("ev2_theme");
    return saved === "light" ? "light" : "dark";
  });

  useEffect(() => {
    document.documentElement.setAttribute("data-theme", theme);
    localStorage.setItem("ev2_theme", theme);
  }, [theme]);

  const showToast = useCallback((msg: string, isError = false) => {
    setToast({ msg, err: isError });
    window.setTimeout(() => setToast((cur) => (cur?.msg === msg ? null : cur)), 3400);
  }, []);

  const loadAuth = useCallback(async () => {
    try {
      const me = await api.authMe();
      setSetupRequired(me.setup_required);
      setUser(me.user);
      setAuthFailed(false);
      setAuthLoaded(true);
    } catch {
      setAuthFailed(true); // Serveren svarer ikke. Det er ikke det samme som at være logget ud.
    }
  }, []);

  const refreshState = useCallback(async () => {
    try {
      const st = await api.state();
      setState(st);
      if (st.vehicles.length > 0) {
        setSelectedVehicleId((cur) => cur || st.vehicles[0].vehicle.id);
      }
    } catch {
      /* håndteres af SSE/auth */
    }
  }, []);

  useEffect(() => {
    void loadAuth();
  }, [loadAuth]);

  useEffect(() => {
    if (!authFailed) return;
    const t = window.setInterval(() => void loadAuth(), 3000);
    return () => window.clearInterval(t);
  }, [authFailed, loadAuth]);

  // Live-strømmen fra serveren. Browseren prøver selv igen, når linjen ryger, men ikke efter et fejlsvar (fx mens
  // serveren opdateres). Derfor åbnes den igen her, og et udløbet login fører til login-siden.
  const userId = user?.id;
  useEffect(() => {
    if (userId == null) return;
    let es: EventSource | null = null;
    let timer = 0;
    let ended = false;
    let heardAt = Date.now();

    const open = () => {
      es?.close();
      const src = new EventSource("/api/v2/events");
      es = src;
      heardAt = Date.now();
      src.onopen = () => {
        heardAt = Date.now();
        setSseOnline(true);
      };
      src.onerror = () => {
        setSseOnline(false);
        if (src.readyState === EventSource.CLOSED) again(3000);
      };
      src.addEventListener("state", (ev) => {
        heardAt = Date.now();
        try {
          const next = JSON.parse((ev as MessageEvent).data) as DashboardState;
          setState(next);
          setSseOnline(true);
          if (next.vehicles.length > 0) {
            setSelectedVehicleId((cur) => cur || next.vehicles[0].vehicle.id);
          }
        } catch {
          /* ignorer malformed frame */
        }
      });
    };

    const again = (wait: number) => {
      window.clearTimeout(timer);
      timer = window.setTimeout(async () => {
        try {
          const me = await api.authMe();
          if (ended) return;
          if (!me.user) {
            setUser(null);
            return;
          }
          open();
        } catch {
          if (!ended) again(3000);
        }
      }, wait);
    };

    // Telefonen kan have sovet, uden at browseren opdager, at linjen er død.
    const check = () => {
      if (document.visibilityState !== "visible") return;
      if (Date.now() - heardAt > 45000 || es?.readyState === EventSource.CLOSED) {
        setSseOnline(false);
        es?.close();
        again(0);
      }
    };

    void refreshState();
    open();
    const watch = window.setInterval(check, 15000);
    document.addEventListener("visibilitychange", check);
    return () => {
      ended = true;
      window.clearTimeout(timer);
      window.clearInterval(watch);
      document.removeEventListener("visibilitychange", check);
      es?.close();
    };
  }, [userId, refreshState]);

  useEffect(() => {
    if (sseOnline) {
      setStale(false);
      return;
    }
    const t = window.setTimeout(() => setStale(true), 10000);
    return () => window.clearTimeout(t);
  }, [sseOnline]);

  if (!authLoaded) {
    return (
      <div className="min-h-[100dvh] flex items-center justify-center text-sm text-[var(--ink-muted)]" role="status">
        {authFailed ? "Kan ikke få forbindelse til EV Ledger. Prøver igen..." : "Indlæser EV Ledger..."}
      </div>
    );
  }

  if (!user) {
    return (
      <AuthScreen
        setupRequired={setupRequired}
        onAuthed={(u) => {
          setUser(u);
          setSetupRequired(false);
        }}
      />
    );
  }

  const navItems: { id: Tab; label: string; icon: typeof Car }[] = [
    { id: "overview", label: "Overblik", icon: Car },
    { id: "map", label: "Kort", icon: MapPin },
    { id: "ledger", label: "Regnskab", icon: BarChart3 },
    { id: "devices", label: "Ladere", icon: PlugZap },
    { id: "logs", label: "Log", icon: FileText },
    { id: "settings", label: "Indstillinger", icon: Settings },
  ];

  return (
    <div className="min-h-[100dvh] flex flex-col md:flex-row">
      {/* Desktop venstre sidebar */}
      <aside className="hidden md:flex md:flex-col md:w-60 md:shrink-0 border-r border-[var(--line)] bg-[var(--surface)] p-4 sticky top-0 h-[100dvh]">
        <div className="flex items-center gap-2.5 px-2 py-1.5 mb-6">
          <img src="/icon.png" alt="EV Ledger" className="w-9 h-9 rounded-xl" />
          <div className="leading-tight">
            <div className="font-bold text-sm tracking-tight">EV Ledger</div>
            <div className="text-[11px] font-semibold text-[var(--charge)]">Smart Charge v2</div>
          </div>
        </div>

        <nav className="space-y-1 flex-1">
          {navItems.map((item) => {
            const Icon = item.icon;
            const active = tab === item.id;
            return (
              <button
                key={item.id}
                type="button"
                onClick={() => {
                  setWeekPlanFor(null);
                  setTab(item.id);
                }}
                className={`w-full flex items-center gap-3 px-3 py-2.5 rounded-xl text-sm font-semibold transition-colors min-h-[42px] ${
                  active
                    ? "bg-[var(--charge-soft)] text-[var(--charge)]"
                    : "text-[var(--ink-muted)] hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
                }`}
              >
                <Icon className="w-4 h-4" />
                <span>{item.label}</span>
              </button>
            );
          })}
        </nav>

        <div className="pt-4 border-t border-[var(--line)] space-y-2 text-xs text-[var(--ink-muted)] px-2">
          {state?.price_now != null && (
            <div className="flex items-center justify-between tabular">
              <span>Elpris nu</span>
              <strong className="text-[var(--ink)]">{fmtPrice(state.price_now, state.currency)}</strong>
            </div>
          )}
          <div className="flex items-center justify-between">
            <span>Forbindelse</span>
            <span className="inline-flex items-center gap-1.5 font-medium" style={{ color: sseOnline ? "var(--charge)" : "var(--warn)" }}>
              <span className="w-2 h-2 rounded-full" style={{ background: sseOnline ? "var(--charge)" : "var(--warn)" }} />
              {sseOnline ? "Live" : "Genopretter"}
            </span>
          </div>
        </div>
      </aside>

      {/* Hovedområde */}
      <div className="flex-1 min-w-0 flex flex-col">
        {/* Mobil top-bar med safe-area */}
        <header
          className="md:hidden sticky top-0 z-40 bg-[var(--surface)] border-b border-[var(--line)] px-4 pb-2.5 flex items-center justify-between gap-2"
          style={{ paddingTop: "calc(0.65rem + env(safe-area-inset-top))" }}
        >
          <div className="flex items-center gap-2">
            <img src="/icon.png" alt="EV Ledger" className="w-7 h-7 rounded-lg" />
            <div className="leading-none">
              <div className="font-bold text-sm">EV Ledger</div>
              <div className="text-[10px] font-semibold text-[var(--charge)]">Smart Charge v2</div>
            </div>
          </div>
          <div className="flex items-center gap-2">
            {state?.price_now != null && (
              <span className="text-xs font-semibold tabular px-2.5 py-1 rounded-full bg-[var(--surface-2)]">
                {fmtPrice(state.price_now, state.currency)}
              </span>
            )}
            <span
              className="w-2.5 h-2.5 rounded-full"
              style={{ background: sseOnline ? "var(--charge)" : "var(--warn)" }}
              title={sseOnline ? "Live forbindelse" : "Forbinder"}
            />
          </div>
        </header>

        {stale && (
          <div role="status" className="bg-[var(--warn-soft)] border-b border-[var(--warn)]/25 px-4 py-2 text-xs text-center text-[var(--ink)]">
            Ingen forbindelse. Tallene kan være gamle.
          </div>
        )}

        {/* Prøvekørsel-banner */}
        {state?.dry_run && (
          <div className="bg-[var(--warn-soft)] border-b border-[var(--warn)]/25 px-4 py-2 text-xs flex items-center justify-center gap-2 text-[var(--ink)]">
            <Shield className="w-4 h-4 text-[var(--warn)] shrink-0" />
            <span>
              <strong>Prøvekørsel</strong> – beregner planerne, men sender intet til ladeboks eller bil.
            </span>
          </div>
        )}

        <main
          className="flex-1 w-full max-w-5xl mx-auto px-4 py-4 sm:px-6 sm:py-6"
          style={{ paddingBottom: "calc(5.5rem + env(safe-area-inset-bottom))" }}
        >
          {!state ? (
            <div className="ev-panel p-8 text-center text-sm text-[var(--ink-muted)]">Henter live data...</div>
          ) : tab === "overview" ? (
            <OverviewPage
              state={state}
              selectedVehicleId={selectedVehicleId}
              onSelectVehicle={setSelectedVehicleId}
              onToast={showToast}
              onRefresh={() => void refreshState()}
              onOpenWeekPlan={
                user.role === "admin"
                  ? () => {
                      setWeekPlanFor(selectedVehicleId || state.vehicles[0]?.vehicle.id || "");
                      setTab("settings");
                      window.scrollTo(0, 0);
                    }
                  : undefined
              }
            />
          ) : tab === "map" ? (
            <MapPage state={state} selectedVehicleId={selectedVehicleId} onToast={showToast} />
          ) : tab === "ledger" ? (
            <LedgerPage currency={state.currency} onToast={showToast} />
          ) : tab === "devices" ? (
            <DevicesPage
              state={state}
              user={user}
              onSelectVehicle={(id) => {
                setSelectedVehicleId(id);
                setTab("overview");
              }}
              onToast={showToast}
              onRefresh={() => void refreshState()}
            />
          ) : tab === "logs" ? (
            <LogsPage />
          ) : (
            <SettingsPage
              weekPlanFor={weekPlanFor}
              state={state}
              user={user}
              theme={theme}
              onThemeChange={setTheme}
              onToast={showToast}
              onRefresh={() => void refreshState()}
              onLogout={async () => {
                await api.logout();
                setUser(null);
                setState(null);
              }}
            />
          )}
        </main>
      </div>

      {/* Mobil bund-navigation med safe-area (ingen backdrop-filter-bug på iOS Safari) */}
      <nav
        className="md:hidden fixed bottom-0 inset-x-0 z-40 bg-[var(--surface)] border-t border-[var(--line)] grid grid-cols-6 px-1 pt-1.5"
        style={{ paddingBottom: "calc(0.45rem + env(safe-area-inset-bottom))" }}
      >
        {navItems.map((item) => {
          const Icon = item.icon;
          const active = tab === item.id;
          return (
            <button
              key={item.id}
              type="button"
              onClick={() => {
                  setWeekPlanFor(null);
                  setTab(item.id);
                }}
              className="flex flex-col items-center justify-center gap-0.5 min-h-[44px] rounded-xl"
              style={{ color: active ? "var(--charge)" : "var(--ink-muted)" }}
            >
              <Icon className="w-5 h-5" />
              <span className="text-[10px] font-semibold">{item.label}</span>
            </button>
          );
        })}
      </nav>

      {/* Toast */}
      {toast && (
        <div
          className="fixed top-4 right-4 left-4 sm:left-auto sm:max-w-sm z-50 px-4 py-3 rounded-2xl border text-sm font-medium shadow-lg"
          style={{
            background: "var(--surface)",
            borderColor: toast.err ? "var(--danger)" : "var(--charge)",
          }}
        >
          {toast.msg}
        </div>
      )}
    </div>
  );
}

function AuthScreen({ setupRequired, onAuthed }: { setupRequired: boolean; onAuthed: (u: User) => void }) {
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [err, setErr] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setErr(null);
    setBusy(true);
    try {
      const res = setupRequired
        ? await api.setup(username, password, displayName)
        : await api.login(username, password);
      onAuthed(res.user);
    } catch (ex) {
      setErr((ex as Error).message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="min-h-[100dvh] flex items-center justify-center p-5">
      <form onSubmit={submit} className="ev-panel w-full max-w-sm p-6 space-y-4">
        <div className="flex items-center gap-3">
          <div className="w-11 h-11 rounded-2xl bg-[var(--charge-soft)] text-[var(--charge)] flex items-center justify-center">
            <Zap className="w-6 h-6" />
          </div>
          <div>
            <h1 className="text-lg font-bold tracking-tight">EV Ledger – Smart Charge</h1>
            <p className="text-xs text-[var(--ink-muted)]">
              {setupRequired ? "Opret administrator for v2" : "Log ind med din EV Ledger-konto"}
            </p>
          </div>
        </div>

        <div className="space-y-3">
          <div>
            <label className="block text-xs font-medium text-[var(--ink-muted)] mb-1">Brugernavn</label>
            <input
              type="text"
              required
              autoComplete="username"
              value={username}
              onChange={(e) => setUsername(e.target.value)}
              className="w-full px-3.5 py-2.5 rounded-xl bg-[var(--surface-2)] border border-[var(--line)] text-sm min-h-[44px]"
            />
          </div>
          {setupRequired && (
            <div>
              <label className="block text-xs font-medium text-[var(--ink-muted)] mb-1">Visningsnavn</label>
              <input
                type="text"
                value={displayName}
                onChange={(e) => setDisplayName(e.target.value)}
                className="w-full px-3.5 py-2.5 rounded-xl bg-[var(--surface-2)] border border-[var(--line)] text-sm min-h-[44px]"
              />
            </div>
          )}
          <div>
            <label className="block text-xs font-medium text-[var(--ink-muted)] mb-1">Adgangskode</label>
            <input
              type="password"
              required
              autoComplete={setupRequired ? "new-password" : "current-password"}
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              className="w-full px-3.5 py-2.5 rounded-xl bg-[var(--surface-2)] border border-[var(--line)] text-sm min-h-[44px]"
            />
          </div>
        </div>

        {err && <p className="text-xs font-medium text-[var(--danger)]">{err}</p>}

        <button
          type="submit"
          disabled={busy}
          className="w-full py-3 rounded-xl font-semibold text-sm bg-[var(--charge)] text-white min-h-[44px]"
        >
          {busy ? "Logger ind..." : setupRequired ? "Opret konto" : "Log ind"}
        </button>
      </form>
    </div>
  );
}
