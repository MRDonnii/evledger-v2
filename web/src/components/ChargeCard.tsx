import { Clock, Loader2, BatteryCharging, MapPin, SlidersHorizontal, Square, Users, Zap, Flame } from "lucide-react";
import type { VehicleView } from "../api/client";
import { fmtDayTime, fmtKwh, fmtMoney, fmtTime } from "../lib/format";

export type ChargeButton = "smart" | "now" | "stop";

interface Props {
  view: VehicleView;
  currency: string;
  /** Kablet sidder i hjemme – kun så giver Lad nu og Stop mening. */
  plugged: boolean;
  guestActive: boolean;
  sending: ChargeButton | null;
  /** Fejl eller besked fra det seneste tryk. */
  message: { text: string; error: boolean } | null;
  onPress: (b: ChargeButton) => void;
  onOpenPlan: () => void;
  onOpenTrip: () => void;
  onOpenGuest?: () => void;
}

const BUTTONS = [
  { id: "smart" as const, label: "Smart", icon: Zap, color: "var(--charge)" },
  { id: "now" as const, label: "Lad nu", icon: Flame, color: "var(--warn)" },
  { id: "stop" as const, label: "Stop", icon: Square, color: "var(--danger)" },
];

const LINK_CLS =
  "ev-press px-2 py-2 rounded-xl text-xs font-semibold border min-h-[44px] flex items-center justify-center gap-1.5 text-center leading-tight";

export function ChargeCard({
  view,
  currency,
  plugged,
  guestActive,
  sending,
  message,
  onPress,
  onOpenPlan,
  onOpenTrip,
  onOpenGuest,
}: Props) {
  const v = view.vehicle;
  const code = view.status?.code ?? "";
  const lit = view.status?.button ?? "";
  // Ved stop, gæst, Styr selv og slået fra gælder planen ikke, så den vises ikke.
  const planHidden = lit === "stop" || lit === "manual" || code === "disabled" || code.startsWith("guest_");
  const blocks = planHidden ? [] : (view.blocks ?? []);
  const buttons = plugged ? BUTTONS : BUTTONS.slice(0, 1);
  const linkIdle = "bg-[var(--surface-2)] border-[var(--line)] hover:bg-[var(--surface-hover)]";

  return (
    <section className="ev-panel p-4 sm:p-5 space-y-3" aria-label="Opladning">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="text-base font-semibold">Opladning</h2>
        {!planHidden && view.planned_kwh > 0 && (
          <span className="text-xs font-semibold text-[var(--charge)] tabular">
            Ca. {Math.round(view.planned_cost)} {currency === "DKK" ? "kr" : currency} · {Math.round(view.planned_kwh)} kWh
          </span>
        )}
      </div>

      <p role="status" className="text-sm leading-relaxed">
        {view.status?.text || view.activity.label}
      </p>

      <div className={`grid gap-2.5 ${plugged ? "grid-cols-3" : "grid-cols-1"}`}>
        {buttons.map((b) => {
          const Icon = b.icon;
          const on = lit === b.id;
          return (
            <button
              key={b.id}
              type="button"
              aria-pressed={on}
              disabled={sending !== null}
              onClick={() => onPress(b.id)}
              className="ev-press min-h-[56px] rounded-2xl border-2 text-sm font-bold flex items-center justify-center gap-2 disabled:opacity-60"
              style={{
                background: on ? b.color : "var(--surface-2)",
                borderColor: on ? b.color : "var(--line)",
                color: on ? "var(--surface)" : "var(--ink)",
              }}
            >
              {sending === b.id ? (
                <Loader2 className="w-4 h-4 animate-spin" />
              ) : (
                <Icon className="w-4 h-4" style={{ color: on ? "var(--surface)" : b.color }} />
              )}
              {b.label}
            </button>
          );
        })}
      </div>

      {message && (
        <p
          role={message.error ? "alert" : "status"}
          className={`text-xs font-semibold rounded-xl px-3.5 py-2.5 ${
            message.error ? "bg-[var(--danger-soft)] text-[var(--danger)]" : "bg-[var(--warn-soft)] text-[var(--ink)]"
          }`}
        >
          {message.text}
        </p>
      )}

      <div className={`grid gap-2 ${onOpenGuest ? "grid-cols-3" : "grid-cols-2"}`}>
        <button type="button" onClick={onOpenPlan} className={`${LINK_CLS} ${linkIdle}`}>
          <SlidersHorizontal className="w-3.5 h-3.5 shrink-0" /> Ladeplan
        </button>
        <button
          type="button"
          onClick={onOpenTrip}
          className={`${LINK_CLS} ${
            v.one_time_deadline ? "bg-[var(--drive-soft)] border-[var(--drive)] text-[var(--drive)]" : linkIdle
          }`}
        >
          {v.one_time_deadline ? (
            <span className="flex flex-col items-center tabular">
              <span className="flex items-center gap-1 whitespace-nowrap">
                <Clock className="w-3.5 h-3.5 shrink-0" /> Tur {fmtDayTime(v.one_time_deadline)}
              </span>
              <span className="whitespace-nowrap">{Math.round(v.one_time_target_soc ?? 100)} %</span>
            </span>
          ) : (
            <>
              <MapPin className="w-3.5 h-3.5 shrink-0" /> Engangstur
            </>
          )}
        </button>
        {onOpenGuest && (
          <button
            type="button"
            onClick={onOpenGuest}
            className={`${LINK_CLS} ${
              guestActive ? "bg-[var(--charge-soft)] border-[var(--charge)] text-[var(--charge)]" : linkIdle
            }`}
          >
            <Users className="w-3.5 h-3.5 shrink-0" /> Gæst
          </button>
        )}
      </div>

      {blocks.length > 0 && (
        <div className="space-y-2 pt-2 border-t border-[var(--line)]">
          <p className="text-xs font-medium text-[var(--ink-muted)]">Planlagte ladevinduer</p>
          {blocks.map((b) => (
            <div
              key={`${b.start}-${b.end}`}
              className="ev-subpanel px-3.5 py-2.5 flex items-center justify-between gap-3 text-sm"
            >
              <div className="flex items-center gap-2 tabular font-semibold whitespace-nowrap">
                <BatteryCharging className="w-4 h-4 text-[var(--charge)]" />
                <span>
                  {fmtTime(b.start)} – {fmtTime(b.end)}
                </span>
              </div>
              <span className="text-xs text-[var(--ink-muted)] tabular text-right">
                {fmtKwh(b.kwh)} · {fmtMoney(b.cost, currency)} · {b.amps} A
              </span>
            </div>
          ))}
        </div>
      )}
    </section>
  );
}
