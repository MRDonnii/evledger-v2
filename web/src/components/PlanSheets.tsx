import { useEffect, useState } from "react";
import type { VehicleView } from "../api/client";
import { fmtDayTime, fmtTime } from "../lib/format";
import { ModalSheet } from "./ModalSheet";

const INPUT_CLS =
  "w-full px-3.5 py-2.5 rounded-xl bg-[var(--surface-2)] border border-[var(--line)] text-sm tabular min-h-[44px] disabled:opacity-55";

function ErrorText({ text }: { text: string }) {
  if (!text) return null;
  return (
    <p role="alert" className="text-xs font-semibold rounded-xl px-3.5 py-2.5 bg-[var(--danger-soft)] text-[var(--danger)]">
      {text}
    </p>
  );
}

/** Gælder "Lad kun under X kr"? Ved Lad nu, Stop og Styr selv er det den normale tilstand, der afgør det. */
export function priceLimitOn(v: VehicleView["vehicle"]): boolean {
  return v.charge_mode === "price_cap" || (v.charge_mode !== "smart" && v.default_charge_mode === "price_cap");
}

function planValues(view: VehicleView) {
  const v = view.vehicle;
  const week = v.week_plan_enabled;
  return {
    // Med ugeplan vises det, der gælder nu; ellers de gemte værdier, man kan rette.
    target: Math.round(week ? view.effective_target_soc : v.target_soc),
    readyBy: week && view.deadline ? fmtTime(view.deadline) : v.ready_by || "07:00",
    capOn: priceLimitOn(v),
    price: (v.price_cap ?? 2).toFixed(2).replace(".", ","),
  };
}

export function PlanSheet({
  open,
  view,
  onClose,
  onSave,
  onOpenWeekPlan,
}: {
  open: boolean;
  view: VehicleView;
  onClose: () => void;
  onSave: (patch: Record<string, unknown>, done: string) => Promise<void>;
  onOpenWeekPlan?: () => void;
}) {
  const v = view.vehicle;
  const [start, setStart] = useState(() => planValues(view));
  const [form, setForm] = useState(start);
  const [busy, setBusy] = useState<"save" | "undo" | "manual" | null>(null);
  const [error, setError] = useState("");

  // Hentes forfra, hver gang vinduet åbnes, og når bilen skifter.
  useEffect(() => {
    const next = planValues(view);
    setStart(next);
    setForm(next);
    setError("");
    setBusy(null);
  }, [open, v.id]);

  const week = v.week_plan_enabled;
  const manualOn = view.status?.button === "manual";
  // Turen bestemmer først, når serverens klar-tid er turens (ikke dage i forvejen).
  const tripDecides =
    !week &&
    Boolean(v.one_time_deadline && view.deadline) &&
    Math.abs(new Date(view.deadline!).getTime() - new Date(v.one_time_deadline!).getTime()) < 60000;

  const send = async (kind: "save" | "undo" | "manual", patch: Record<string, unknown>, done: string) => {
    setBusy(kind);
    setError("");
    try {
      await onSave(patch, done);
      if (kind !== "undo") onClose();
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(null);
    }
  };

  const save = () => {
    const patch: Record<string, unknown> = {};
    if (!week && form.target !== start.target) patch.target_soc = form.target;
    if (!week && form.readyBy !== start.readyBy) {
      if (!form.readyBy) return setError("Vælg et klokkeslæt under Klar senest");
      patch.ready_by = form.readyBy;
    }
    if (form.capOn && (!start.capOn || form.price !== start.price)) {
      const price = Number(form.price.replace(",", "."));
      if (!(price > 0)) return setError("Skriv en pris i kr pr. kWh, fx 2,00");
      patch.price_cap = price;
    }
    if (form.capOn !== start.capOn) {
      const mode = form.capOn ? "price_cap" : "smart";
      patch.default_charge_mode = mode;
      // Kun når planen gælder – et stop eller Lad nu må ikke ophæves af at gemme.
      if (v.charge_mode === "smart" || v.charge_mode === "price_cap") patch.charge_mode = mode;
    }
    // Intet ændret: så sendes der heller ikke noget.
    if (Object.keys(patch).length === 0) return onClose();
    void send("save", patch, "Ladeplan gemt");
  };

  return (
    <ModalSheet open={open} title={`Ladeplan for ${v.name}`} onClose={onClose}>
      <div className="space-y-4">
        {week && (
          <div className="ev-subpanel p-3.5 space-y-2 text-sm">
            <p className="font-semibold">Ugeplanen bestemmer mål og tid</p>
            {onOpenWeekPlan ? (
              <button
                type="button"
                onClick={onOpenWeekPlan}
                className="ev-press w-full min-h-[44px] rounded-xl text-xs font-semibold bg-[var(--drive-soft)] text-[var(--drive)]"
              >
                Åbn ugeplanen
              </button>
            ) : (
              <p className="text-xs text-[var(--ink-muted)]">Ugeplanen rettes under Indstillinger af en administrator.</p>
            )}
          </div>
        )}

        {v.session_target_soc != null && (
          <div className="ev-subpanel p-3 flex items-center justify-between gap-3">
            <span className="text-sm font-semibold tabular">Kun denne gang: {Math.round(v.session_target_soc)} %</span>
            <button
              type="button"
              disabled={busy !== null}
              onClick={() => void send("undo", { clear_session_target: true }, "Fortrudt")}
              className="ev-press px-4 min-h-[44px] rounded-xl text-xs font-semibold bg-[var(--surface)] border border-[var(--line)]"
            >
              {busy === "undo" ? "Sender…" : "Fortryd"}
            </button>
          </div>
        )}

        {tripDecides && (
          <p className="text-xs rounded-xl px-3.5 py-2.5 bg-[var(--drive-soft)]">
            Lige nu bestemmer din engangstur: {Math.round(view.effective_target_soc)} % {fmtDayTime(view.deadline)}. Herunder
            retter du det, der gælder til daglig.
          </p>
        )}

        <div>
          <div className="flex justify-between text-sm font-medium mb-1.5">
            <label htmlFor="plan-target">Mål</label>
            <span className="tabular font-bold text-[var(--charge)]">{form.target} %</span>
          </div>
          <input
            id="plan-target"
            type="range"
            min={50}
            max={100}
            step={5}
            disabled={week}
            value={form.target}
            onChange={(e) => setForm({ ...form, target: Number(e.target.value) })}
            className="w-full min-h-[44px] accent-[var(--charge)] disabled:opacity-55"
          />
          <div className="flex gap-1.5">
            {[60, 80, 90, 100].map((p) => (
              <button
                key={p}
                type="button"
                disabled={week}
                aria-pressed={form.target === p}
                onClick={() => setForm({ ...form, target: p })}
                className={`ev-press flex-1 min-h-[44px] rounded-xl text-xs font-semibold border disabled:opacity-55 ${
                  form.target === p
                    ? "bg-[var(--charge-soft)] border-[var(--charge)] text-[var(--charge)]"
                    : "bg-[var(--surface-2)] border-[var(--line)] text-[var(--ink-muted)]"
                }`}
              >
                {p} %
              </button>
            ))}
          </div>
        </div>

        <label className="block">
          <span className="block text-sm font-medium mb-1.5">Klar senest</span>
          <input
            type="time"
            disabled={week}
            value={form.readyBy}
            onChange={(e) => setForm({ ...form, readyBy: e.target.value })}
            className={INPUT_CLS}
          />
        </label>

        <div className="pt-2 border-t border-[var(--line)] space-y-2">
          <label className="flex items-center justify-between gap-3 min-h-[44px] cursor-pointer text-sm font-medium">
            <span>Lad kun under {form.price || "…"} kr</span>
            <input
              type="checkbox"
              role="switch"
              checked={form.capOn}
              onChange={(e) => setForm({ ...form, capOn: e.target.checked })}
              className="w-6 h-6 shrink-0 accent-[var(--charge)]"
            />
          </label>
          {form.capOn && (
            <input
              type="text"
              inputMode="decimal"
              aria-label="Højeste pris i kr pr. kWh"
              value={form.price}
              onChange={(e) => setForm({ ...form, price: e.target.value })}
              className={INPUT_CLS}
            />
          )}
          <p className="text-xs text-[var(--ink-muted)]">
            Så lader bilen kun, når strømmen koster mindre end det. Den er derfor måske ikke klar til tiden.
          </p>
        </div>

        <ErrorText text={error} />

        <button
          type="button"
          disabled={busy !== null}
          onClick={save}
          className="ev-press w-full py-3 rounded-xl font-semibold text-sm bg-[var(--charge)] text-white min-h-[44px] disabled:opacity-60"
        >
          {busy === "save" ? "Gemmer…" : "Gem ladeplan"}
        </button>

        <button
          type="button"
          aria-pressed={manualOn}
          disabled={busy !== null}
          onClick={() => void send("manual", { charge_mode: "manual" }, "Du styrer selv. Tryk Smart for at følge planen igen")}
          className={`ev-press w-full py-2.5 rounded-xl text-xs font-semibold border min-h-[44px] disabled:opacity-60 ${
            manualOn
              ? "bg-[var(--drive-soft)] border-[var(--drive)] text-[var(--drive)]"
              : "border-[var(--line)] text-[var(--ink-muted)]"
          }`}
        >
          {busy === "manual" ? "Sender…" : "Styr selv, til kablet tages ud"}
        </button>
      </div>
    </ModalSheet>
  );
}

function toLocalInput(d: Date): string {
  return new Date(d.getTime() - d.getTimezoneOffset() * 60000).toISOString().slice(0, 16);
}

export function OneTimeTripSheet({
  open,
  view,
  onClose,
  onSave,
}: {
  open: boolean;
  view: VehicleView;
  onClose: () => void;
  onSave: (patch: Record<string, unknown>, done: string) => Promise<void>;
}) {
  const v = view.vehicle;
  const [dtLocal, setDtLocal] = useState("");
  const [target, setTarget] = useState(100);
  const [busy, setBusy] = useState<"save" | "clear" | null>(null);
  const [error, setError] = useState("");

  useEffect(() => {
    const saved = v.one_time_deadline ? new Date(v.one_time_deadline) : null;
    setDtLocal(toLocalInput(saved ?? new Date(Date.now() + 14 * 3600 * 1000)));
    setTarget(Math.round(v.one_time_target_soc ?? 100));
    setError("");
    setBusy(null);
  }, [open, v.id]);

  const stopped = view.status?.button === "stop" || view.status?.button === "manual";

  const send = async (kind: "save" | "clear", patch: Record<string, unknown>, done: string) => {
    setBusy(kind);
    setError("");
    try {
      await onSave(patch, done);
      onClose();
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(null);
    }
  };

  const save = () => {
    const when = new Date(dtLocal);
    if (Number.isNaN(when.getTime())) return setError("Vælg en dag og et klokkeslæt");
    if (when.getTime() <= Date.now()) return setError("Tidspunktet er allerede passeret");
    void send("save", { one_time_deadline: when.toISOString(), one_time_target_soc: target }, "Engangstur gemt");
  };

  return (
    <ModalSheet open={open} title="Engangstur" onClose={onClose}>
      <div className="space-y-4">
        {stopped && (
          <p className="text-xs font-semibold rounded-xl px-3.5 py-2.5 bg-[var(--warn-soft)]">
            Bilen er stoppet. Tryk Smart, så den lader til turen
          </p>
        )}
        <label className="block">
          <span className="block text-sm font-medium mb-1.5">Afgang</span>
          <input
            type="datetime-local"
            min={toLocalInput(new Date())}
            value={dtLocal}
            onChange={(e) => setDtLocal(e.target.value)}
            className={INPUT_CLS}
          />
        </label>
        <div>
          <div className="flex justify-between text-sm font-medium mb-1.5">
            <label htmlFor="trip-target">Mål til turen</label>
            <span className="tabular font-bold text-[var(--drive)]">{target} %</span>
          </div>
          <input
            id="trip-target"
            type="range"
            min={50}
            max={100}
            step={5}
            value={target}
            onChange={(e) => setTarget(Number(e.target.value))}
            className="w-full min-h-[44px] accent-[var(--drive)]"
          />
        </div>

        <ErrorText text={error} />

        <button
          type="button"
          disabled={busy !== null}
          onClick={save}
          className="ev-press w-full py-3 rounded-xl font-semibold text-sm bg-[var(--drive)] text-white min-h-[44px] disabled:opacity-60"
        >
          {busy === "save" ? "Gemmer…" : "Gem engangstur"}
        </button>
        {v.one_time_deadline && (
          <button
            type="button"
            disabled={busy !== null}
            onClick={() => void send("clear", { clear_one_time: true }, "Engangstur slettet")}
            className="ev-press w-full py-2.5 rounded-xl font-semibold text-sm text-[var(--danger)] bg-[var(--danger-soft)] min-h-[44px] disabled:opacity-60"
          >
            {busy === "clear" ? "Sletter…" : "Slet turen"}
          </button>
        )}
      </div>
    </ModalSheet>
  );
}
