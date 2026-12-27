import { AlertTriangle, CheckCircle2, Info, PlugZap, Radio } from "lucide-react";
import type { DashboardState } from "../api/client";
import { fmtKw, fmtKwh } from "../lib/format";

interface Props {
  state: DashboardState;
  onSelectVehicle: (id: string) => void;
}

export function DevicesPage({ state, onSelectVehicle }: Props) {
  return (
    <div className="space-y-5">
      <div>
        <h1 className="text-2xl font-bold tracking-tight">Biler og ladere</h1>
        <p className="text-sm text-[var(--ink-muted)]">
          Ladebokse, lokal OCPP 1.6J/2.0.1-server og live sundhedstjek
        </p>
      </div>

      {/* Ladebokse */}
      <section className="space-y-3">
        <h2 className="text-base font-semibold">Ladebokse</h2>
        {state.chargers.map((cv) => {
          const ch = cv.charger;
          const tel = cv.telemetry;
          return (
            <div key={ch.id} className="ev-panel p-4 sm:p-5 space-y-3">
              <div className="flex items-start justify-between gap-3">
                <div className="flex items-center gap-3">
                  <div
                    className="w-10 h-10 rounded-xl flex items-center justify-center"
                    style={{
                      background: tel.online ? "var(--charge-soft)" : "var(--danger-soft)",
                      color: tel.online ? "var(--charge)" : "var(--danger)",
                    }}
                  >
                    <PlugZap className="w-5 h-5" />
                  </div>
                  <div>
                    <div className="font-semibold">{ch.name}</div>
                    <div className="text-xs text-[var(--ink-muted)]">
                      {ch.driver.toUpperCase()} · {tel.active_phases} faser · maks {Math.round(ch.max_current)} A
                      {cv.active_vehicle_name ? ` · ${cv.active_vehicle_name}` : ""}
                    </div>
                  </div>
                </div>
                <span
                  className="text-xs font-semibold px-2.5 py-1 rounded-full"
                  style={{
                    background: tel.online ? "var(--charge-soft)" : "var(--danger-soft)",
                    color: tel.online ? "var(--charge)" : "var(--danger)",
                  }}
                >
                  {tel.online ? "Online" : "Offline"}
                </span>
              </div>

              <div className="grid grid-cols-3 gap-2">
                <div className="ev-subpanel p-2.5">
                  <div className="text-[11px] text-[var(--ink-muted)]">Effekt</div>
                  <div className="text-sm font-bold tabular">{fmtKw(tel.power_w / 1000)}</div>
                </div>
                <div className="ev-subpanel p-2.5">
                  <div className="text-[11px] text-[var(--ink-muted)]">Strøm</div>
                  <div className="text-sm font-bold tabular">{tel.current_a.toFixed(1).replace(".", ",")} A</div>
                </div>
                <div className="ev-subpanel p-2.5">
                  <div className="text-[11px] text-[var(--ink-muted)]">Session</div>
                  <div className="text-sm font-bold tabular">{fmtKwh(tel.energy_kwh)}</div>
                </div>
              </div>

              {cv.status_explain && <p className="text-xs text-[var(--ink-muted)]">{cv.status_explain}</p>}
            </div>
          );
        })}
      </section>

      {/* OCPP 1.6J / 2.0.1 Server-status */}
      <section className="ev-panel p-4 sm:p-5 flex flex-wrap items-center justify-between gap-3">
        <div className="flex items-center gap-3">
          <div className="w-10 h-10 rounded-xl bg-[var(--drive-soft)] text-[var(--drive)] flex items-center justify-center">
            <Radio className="w-5 h-5" />
          </div>
          <div>
            <div className="font-semibold text-sm">Indbygget OCPP 1.6J & 2.0.1-server</div>
            <div className="text-xs text-[var(--ink-muted)] tabular">
              Port {state.ocpp_port} · {state.ocpp_connected.length} tilsluttede ladebokse (klar til lokal go-e / KEBA / Alfen)
            </div>
          </div>
        </div>
        <span className="text-xs font-mono px-2.5 py-1 rounded-lg bg-[var(--surface-2)] text-[var(--ink-muted)]">
          ws://&lt;server&gt;:{state.ocpp_port}/ocpp/&lt;id&gt;
        </span>
      </section>

      {/* Biler */}
      <section className="space-y-2.5">
        <h2 className="text-base font-semibold">Biler</h2>
        <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
          {state.vehicles.map((vv) => (
            <button
              key={vv.vehicle.id}
              type="button"
              onClick={() => onSelectVehicle(vv.vehicle.id)}
              className="ev-panel p-4 text-left hover:bg-[var(--surface-2)] transition-colors flex items-center justify-between gap-3"
            >
              <div>
                <div className="font-semibold">{vv.vehicle.name}</div>
                <div className="text-xs text-[var(--ink-muted)] mt-0.5">{vv.activity.label}</div>
                <div className="text-[11px] text-[var(--ink-faint)] mt-1 tabular">
                  Mål {Math.round(vv.effective_target_soc)}% · Klar {vv.vehicle.ready_by} · {fmtKw(vv.plan_power_kw)}
                  {vv.plan_power_learned ? " (lært)" : ""}
                </div>
              </div>
              <div className="text-2xl font-bold tabular text-[var(--charge)]">
                {vv.vehicle.soc != null ? `${Math.round(vv.vehicle.soc)}%` : "–"}
              </div>
            </button>
          ))}
        </div>
      </section>

      {/* Sundhedstjek */}
      <section className="space-y-2.5">
        <h2 className="text-base font-semibold">Sundhedstjek</h2>
        {state.checks.length === 0 ? (
          <div className="ev-panel p-4 flex items-center gap-2.5 text-sm">
            <CheckCircle2 className="w-5 h-5 text-[var(--charge)]" />
            <span>Alt kører uden bemærkninger.</span>
          </div>
        ) : (
          state.checks.map((c) => {
            const Icon = c.severity === "error" || c.severity === "warning" ? AlertTriangle : Info;
            const col = c.severity === "error" ? "var(--danger)" : c.severity === "warning" ? "var(--warn)" : "var(--drive)";
            return (
              <div key={c.id} className="ev-panel p-4 flex items-start gap-3">
                <Icon className="w-5 h-5 shrink-0 mt-0.5" style={{ color: col }} />
                <div>
                  <div className="font-semibold text-sm">{c.title}</div>
                  <p className="text-xs text-[var(--ink-muted)] mt-0.5 leading-relaxed">{c.detail}</p>
                </div>
              </div>
            );
          })
        )}
      </section>
    </div>
  );
}
