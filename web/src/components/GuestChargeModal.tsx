import { useEffect, useState } from "react";
import { Check, Loader2, PlugZap, Square, Users, Zap } from "lucide-react";
import { api, type ChargerView, type GuestChargeState } from "../api/client";
import { ModalSheet } from "./ModalSheet";
import { fmtKw, fmtKwh, fmtMoney, fmtPrice, fmtTime } from "../lib/format";

interface ModalProps {
  open: boolean;
  chargers: ChargerView[];
  initialChargerId?: string;
  priceNow: number | null;
  currency: string;
  onClose: () => void;
  onStarted: (msg: string) => void;
  onError: (msg: string) => void;
}

const QUICK_NAMES = ["Gæst", "Familie", "Besøg", "Håndværker"];
const QUICK_LIMITS: { label: string; value: number | null }[] = [
  { label: "Ubegrænset", value: null },
  { label: "10 kWh", value: 10 },
  { label: "20 kWh", value: 20 },
  { label: "30 kWh", value: 30 },
  { label: "50 kWh", value: 50 },
];

export function GuestChargeModal({
  open,
  chargers,
  initialChargerId,
  priceNow,
  currency,
  onClose,
  onStarted,
  onError,
}: ModalProps) {
  const defaultCharger =
    (initialChargerId ? chargers.find((c) => c.charger.id === initialChargerId) : undefined) ??
    chargers.find((c) => c.charger.enabled) ??
    chargers[0];
  const [chargerId, setChargerId] = useState<string>(defaultCharger?.charger.id ?? "");
  const [guestName, setGuestName] = useState<string>("Gæst");
  const [amps, setAmps] = useState<number>(Math.round(defaultCharger?.charger.max_current ?? 16));
  const [maxKwh, setMaxKwh] = useState<number | null>(null);
  const [useFixedPrice, setUseFixedPrice] = useState<boolean>(false);
  const [fixedPrice, setFixedPrice] = useState<string>("2,50");
  const [autoStop, setAutoStop] = useState<boolean>(true);
  const [busy, setBusy] = useState<boolean>(false);
  const [error, setError] = useState<string>("");

  useEffect(() => {
    if (!open) return;
    setError("");
    const ch =
      (initialChargerId ? chargers.find((c) => c.charger.id === initialChargerId) : undefined) ??
      chargers.find((c) => c.charger.enabled) ??
      chargers[0];
    if (ch) {
      setChargerId(ch.charger.id);
      setAmps(Math.round(ch.charger.max_current || 16));
    }
    // Kun når vinduet åbnes – ellers ville hver ny tilstand fra serveren nulstille det, man har valgt.
  }, [open, initialChargerId]);

  const selectedCh = chargers.find((c) => c.charger.id === chargerId) ?? defaultCharger;
  const minA = Math.max(6, Math.round(selectedCh?.charger.min_current ?? 6));
  const maxA = Math.max(minA, Math.round(selectedCh?.charger.max_current ?? 16));

  const submit = async () => {
    const parsedPrice = useFixedPrice ? Number(fixedPrice.trim().replace(",", ".")) : null;
    if (parsedPrice != null && !(parsedPrice > 0)) return setError("Skriv en pris i kr pr. kWh, fx 2,50");
    setBusy(true);
    setError("");
    try {
      await api.startGuestCharge({
        charger_id: chargerId || undefined,
        guest_name: guestName.trim() || "Gæst",
        amps,
        max_kwh: maxKwh,
        price_override: parsedPrice,
        auto_stop_on_unplug: autoStop,
      });
      onStarted("Gæst er slået til. Ladningen begynder, når kablet sidder i");
      onClose();
    } catch (e) {
      setError(`Det lykkedes ikke: ${(e as Error).message}`);
      onError((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <ModalSheet open={open} title="Gæst" onClose={onClose}>
      <div className="space-y-4">
        <p className="text-xs text-[var(--ink-muted)] leading-relaxed">
          Til en andens bil på din ladeboks. Din egen plan venter så længe, og gæstens forbrug gemmes for sig som{" "}
          <strong>Gæst</strong> i Regnskab.
        </p>

        {/* Gæstens navn */}
        <div className="space-y-1.5">
          <label className="text-xs font-semibold text-[var(--ink-muted)]">Hvem lader? (vises på kvittering)</label>
          <input
            type="text"
            aria-label="Hvem lader?"
            value={guestName}
            onChange={(e) => setGuestName(e.target.value)}
            placeholder="Fx Søren, Familie eller Gæst"
            className="w-full px-3.5 py-2.5 rounded-xl bg-[var(--surface-2)] border border-[var(--line)] text-sm min-h-[44px]"
          />
          <div className="flex flex-wrap gap-1.5">
            {QUICK_NAMES.map((n) => (
              <button
                key={n}
                type="button"
                onClick={() => setGuestName(n)}
                className={`ev-press min-h-[44px] px-2.5 py-1 rounded-lg text-[11px] font-semibold border ${
                  guestName === n
                    ? "bg-[var(--drive-soft)] text-[var(--drive)] border-[var(--drive)]/45"
                    : "bg-[var(--surface-2)] text-[var(--ink-muted)] border-[var(--line)]"
                }`}
              >
                {n}
              </button>
            ))}
          </div>
        </div>

        {/* Ladeboks (hvis flere) */}
        {chargers.length > 1 && (
          <div className="space-y-1.5">
            <label className="text-xs font-semibold text-[var(--ink-muted)]">Ladeboks</label>
            <select
              aria-label="Ladeboks"
              value={chargerId}
              onChange={(e) => setChargerId(e.target.value)}
              className="w-full px-3.5 py-2.5 rounded-xl bg-[var(--surface-2)] border border-[var(--line)] text-sm min-h-[44px]"
            >
              {chargers.map((c) => (
                <option key={c.charger.id} value={c.charger.id}>
                  {c.charger.name} ({c.telemetry.online ? "Online" : "Offline"})
                </option>
              ))}
            </select>
          </div>
        )}

        {/* Ladestrøm */}
        <div className="ev-subpanel p-3.5 space-y-2">
          <div className="flex items-center justify-between text-xs">
            <span className="font-semibold">Ladestrøm</span>
            <span className="font-bold tabular text-[var(--charge)]">
              {amps} A · ca. {((amps * 230 * (selectedCh?.charger.phases ?? 3)) / 1000).toFixed(1).replace(".", ",")} kW
            </span>
          </div>
          <input
            type="range" aria-label="Ladestrøm i ampere"
            min={minA}
            max={maxA}
            step={1}
            value={amps}
            onChange={(e) => setAmps(Number(e.target.value))}
            className="w-full accent-[var(--charge)]"
          />
          <div className="flex gap-1.5">
            {[6, 10, 13, 16]
              .filter((a) => a >= minA && a <= maxA)
              .map((a) => (
                <button
                  key={a}
                  type="button"
                  onClick={() => setAmps(a)}
                  className={`ev-press min-h-[44px] px-2.5 py-1 rounded-lg text-[11px] font-semibold border ${
                    amps === a
                      ? "bg-[var(--charge)] text-white border-transparent"
                      : "bg-[var(--surface)] border-[var(--line)] text-[var(--ink-muted)]"
                  }`}
                >
                  {a} A
                </button>
              ))}
          </div>
        </div>

        {/* Valgfrit kWh-loft */}
        <div className="space-y-1.5">
          <label className="text-xs font-semibold text-[var(--ink-muted)]">Energiloft (valgfrit)</label>
          <div className="flex flex-wrap gap-1.5">
            {QUICK_LIMITS.map((opt) => {
              const active = maxKwh === opt.value;
              return (
                <button
                  key={opt.label}
                  type="button"
                  onClick={() => setMaxKwh(opt.value)}
                  className={`ev-press min-h-[44px] px-2.5 py-1.5 rounded-xl text-xs font-semibold border ${
                    active
                      ? "bg-[var(--charge-soft)] text-[var(--charge)] border-[var(--charge)]/45"
                      : "bg-[var(--surface-2)] text-[var(--ink-muted)] border-[var(--line)]"
                  }`}
                >
                  {opt.label}
                </button>
              );
            })}
          </div>
        </div>

        {/* Afregningspris */}
        <div className="ev-subpanel p-3.5 space-y-2.5">
          <div className="flex items-center justify-between gap-2 text-xs">
            <span className="font-semibold">Afregningspris</span>
            <span className="text-[var(--ink-muted)] tabular">Aktuel elpris: {fmtPrice(priceNow, currency)}</span>
          </div>
          <div className="grid grid-cols-2 gap-2">
            <button
              type="button"
              onClick={() => setUseFixedPrice(false)}
              className={`ev-press min-h-[44px] py-2 px-2.5 rounded-xl text-xs font-semibold border ${
                !useFixedPrice
                  ? "bg-[var(--drive-soft)] text-[var(--drive)] border-[var(--drive)]/45"
                  : "bg-[var(--surface)] text-[var(--ink-muted)] border-[var(--line)]"
              }`}
            >
              Følg elprisen
            </button>
            <button
              type="button"
              onClick={() => setUseFixedPrice(true)}
              className={`ev-press min-h-[44px] py-2 px-2.5 rounded-xl text-xs font-semibold border ${
                useFixedPrice
                  ? "bg-[var(--drive-soft)] text-[var(--drive)] border-[var(--drive)]/45"
                  : "bg-[var(--surface)] text-[var(--ink-muted)] border-[var(--line)]"
              }`}
            >
              Fast kr/kWh
            </button>
          </div>
          {useFixedPrice && (
            <div className="flex items-center gap-2">
              <input
                type="text"
                inputMode="decimal"
                aria-label="Fast pris i kr pr. kWh"
                value={fixedPrice}
                onChange={(e) => setFixedPrice(e.target.value)}
                className="w-28 px-3 py-2 rounded-xl bg-[var(--surface)] border border-[var(--line)] text-sm font-bold tabular"
              />
              <span className="text-xs text-[var(--ink-muted)]">{currency}/kWh</span>
            </div>
          )}
        </div>

        <label className="flex items-center gap-2.5 text-xs text-[var(--ink)] cursor-pointer select-none">
          <input
            type="checkbox"
            checked={autoStop}
            onChange={(e) => setAutoStop(e.target.checked)}
            className="w-4 h-4 accent-[var(--charge)]"
          />
          <span>Slå Gæst fra, når gæstens kabel tages ud</span>
        </label>

        {error && (
          <p role="alert" className="text-xs font-semibold rounded-xl px-3.5 py-2.5 bg-[var(--danger-soft)] text-[var(--danger)]">
            {error}
          </p>
        )}

        <div className="flex items-center justify-end gap-2 pt-2 border-t border-[var(--line)]">
          <button
            type="button"
            onClick={onClose}
            className="ev-press px-4 py-2.5 rounded-xl text-xs font-semibold bg-[var(--surface-2)] border border-[var(--line)] min-h-[44px]"
          >
            Annullér
          </button>
          <button
            type="button"
            disabled={busy || chargers.length === 0}
            onClick={() => void submit()}
            className="ev-press px-4 py-2.5 rounded-xl text-xs font-semibold bg-[var(--charge)] text-white min-h-[44px] inline-flex items-center gap-1.5 disabled:opacity-55"
          >
            {busy ? <Loader2 className="w-4 h-4 animate-spin" /> : <Zap className="w-4 h-4" />}
            <span>{busy ? "Sender…" : "Slå Gæst til"}</span>
          </button>
        </div>
      </div>
    </ModalSheet>
  );
}

interface BannerProps {
  guest: GuestChargeState;
  armed: boolean;
  armedSeconds: number;
  armedToken: number;
  stopping: boolean;
  onStopClick: () => void;
  /** Ladeboksens statussætning fra serveren. */
  statusText?: string;
  error?: string;
}

export function ActiveGuestBanner({ guest, armed, armedSeconds, armedToken, stopping, onStopClick, statusText, error }: BannerProps) {
  const pct =
    guest.max_kwh && guest.max_kwh > 0
      ? Math.min(100, Math.round((guest.kwh_delivered / guest.max_kwh) * 100))
      : null;

  return (
    <section
      className="ev-panel p-4 sm:p-5 border-2 space-y-3"
      style={{
        borderColor: "color-mix(in srgb, var(--charge) 55%, transparent)",
        background: "linear-gradient(135deg, color-mix(in srgb, var(--charge) 12%, var(--surface)), var(--surface))",
      }}
    >
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex items-center gap-3 min-w-0">
          <div className="w-10 h-10 rounded-xl bg-[var(--charge)] text-white flex items-center justify-center shrink-0 shadow-sm">
            <Users className="w-5 h-5" />
          </div>
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-2">
              <h2 className="text-base font-bold truncate">
                {guest.guest_name && guest.guest_name.toLowerCase() !== "gæst"
                  ? `Gæst · ${guest.guest_name}`
                  : "Gæst"}
              </h2>
              <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[11px] font-semibold bg-[var(--charge-soft)] text-[var(--charge)]">
                <span className="w-1.5 h-1.5 rounded-full bg-[var(--charge)] animate-pulse" />
                Aktiv på {guest.charger_name || "ladeboks"}
              </span>
            </div>
            <p className="text-xs text-[var(--ink-muted)] mt-0.5 tabular">
              Startet kl. {guest.started_at ? fmtTime(guest.started_at) : "nu"} · {guest.amps || 16} A
              {guest.price_override != null
                ? ` · Fast ${fmtPrice(guest.price_override, guest.currency || "DKK")}`
                : " · Følger elprisen"}
              {guest.auto_stop_on_unplug ? " · Slås fra, når kablet tages ud" : ""}
            </p>
          </div>
        </div>

        <button
          type="button"
          disabled={stopping}
          onClick={onStopClick}
          className={`ev-press relative overflow-hidden px-4 py-2.5 rounded-xl text-xs font-semibold min-h-[44px] inline-flex items-center gap-2 border transition-colors ${
            armed
              ? "ev-armed bg-[var(--warn-soft)] text-[var(--warn)] border-[var(--warn)]"
              : "bg-[var(--danger-soft)] text-[var(--danger)] border-[var(--danger)]/40 hover:bg-[var(--danger)] hover:text-white"
          }`}
        >
          {stopping ? (
            <Loader2 className="w-4 h-4 animate-spin" />
          ) : armed ? (
            <Check className="w-4 h-4" />
          ) : (
            <Square className="w-3.5 h-3.5 fill-current" />
          )}
          <span>{stopping ? "Stopper…" : armed ? "Bekræft stop" : "Stop Gæst"}</span>
          {armed && armedSeconds > 0 && (
            <span className="px-1.5 py-0.5 rounded-full bg-[var(--warn)] text-[#090e16] text-[10px] font-extrabold tabular leading-none">
              {armedSeconds}s
            </span>
          )}
          {armed && (
            <span
              key={armedToken}
              className="ev-countdown-bar absolute left-0 right-0 bottom-0 h-[3px] bg-[var(--warn)] pointer-events-none"
            />
          )}
        </button>
      </div>

      {statusText && <p className="text-sm leading-relaxed">{statusText}</p>}
      {error && (
        <p role="alert" className="text-xs font-semibold text-[var(--danger)]">
          {error}
        </p>
      )}

      {/* Live nøgletal for gæstens ladning */}
      <div className="grid grid-cols-3 gap-2.5">
        <div className="ev-subpanel px-3 py-2">
          <div className="text-[11px] text-[var(--ink-muted)] flex items-center gap-1">
            <PlugZap className="w-3 h-3 text-[var(--charge)]" /> Effekt nu
          </div>
          <div className="text-sm sm:text-base font-bold tabular text-[var(--charge)] mt-0.5">
            {fmtKw(guest.power_kw)}
          </div>
        </div>
        <div className="ev-subpanel px-3 py-2">
          <div className="text-[11px] text-[var(--ink-muted)]">Leveret</div>
          <div className="text-sm sm:text-base font-bold tabular mt-0.5">
            {fmtKwh(guest.kwh_delivered)}
            {guest.max_kwh ? <span className="text-xs font-normal text-[var(--ink-faint)]"> / {guest.max_kwh} kWh</span> : null}
          </div>
        </div>
        <div className="ev-subpanel px-3 py-2">
          <div className="text-[11px] text-[var(--ink-muted)]">Beløb</div>
          <div className="text-sm sm:text-base font-bold tabular text-[var(--drive)] mt-0.5">
            {fmtMoney(guest.cost_accrued, guest.currency || "DKK")}
          </div>
        </div>
      </div>

      {pct != null && (
        <div className="space-y-1">
          <div className="flex justify-between text-[11px] text-[var(--ink-muted)] tabular">
            <span>Fremskridt mod energiloft</span>
            <span className="font-semibold text-[var(--charge)]">{pct} %</span>
          </div>
          <div className="h-2 rounded-full bg-[var(--surface-2)] overflow-hidden">
            <div className="h-full rounded-full bg-[var(--charge)] transition-all duration-500" style={{ width: `${pct}%` }} />
          </div>
        </div>
      )}
    </section>
  );
}
