import { useMemo, useRef, useState } from "react";
import type { ChartPoint } from "../api/client";
import { fmtPrice } from "../lib/format";

interface Props {
  points: ChartPoint[];
  currency: string;
}

/**
 * Interaktiv SVG pris- og ladeplangraf med ægte mobil touch-scrubbing (PointerEvent),
 * synlige Y-akser selv på smal iPhone, sammenhængende "Billigst"-zone (fra backend) og SoC-linje.
 */
export function PricePlanChart({ points, currency }: Props) {
  const [rangeH, setRangeH] = useState<12 | 24 | 36 | 0>(24);
  const [activeIdx, setActiveIdx] = useState<number | null>(null);
  const svgRef = useRef<SVGSVGElement | null>(null);

  const visible = useMemo(() => {
    if (rangeH === 0) return points;
    const maxPts = rangeH * 4; // 15-min slots
    return points.slice(0, maxPts);
  }, [points, rangeH]);

  if (visible.length === 0) {
    return (
      <div className="ev-panel p-5 text-sm text-[var(--ink-muted)]">
        Henter elpriser fra Strømligning / Energi Data Service...
      </div>
    );
  }

  const maxPrice = Math.max(0.8, ...visible.map((p) => p.price)) * 1.18;
  const W = 720;
  const H = 228;
  const padL = 44;
  const padR = 36;
  const padT = 26;
  const padB = 28;
  const plotW = W - padL - padR;
  const plotH = H - padT - padB;
  const stepX = plotW / visible.length;

  const yPrice = (price: number) => padT + plotH - (Math.max(0, price) / maxPrice) * plotH;
  const ySoc = (soc: number) => padT + plotH - (Math.max(0, Math.min(100, soc)) / 100) * plotH;

  // Find sammenhængende Billigst- og Tryg-bånd (direkte fra backend!)
  const bandRange = (pred: (p: ChartPoint) => boolean): [number, number] | null => {
    let first = -1;
    let last = -1;
    visible.forEach((p, i) => {
      if (pred(p)) {
        if (first < 0) first = i;
        last = i;
      }
    });
    return first >= 0 ? [first, last] : null;
  };
  const cheapBand = bandRange((p) => p.is_cheapest);
  const safeBand = bandRange((p) => p.is_safe);

  // SoC-kurve sti
  const socPath = visible
    .map((p, i) => {
      const cx = padL + i * stepX + stepX / 2;
      return `${i === 0 ? "M" : "L"}${cx.toFixed(1)},${ySoc(p.projected_soc).toFixed(1)}`;
    })
    .join(" ");

  const updatePointer = (clientX: number) => {
    const el = svgRef.current;
    if (!el) return;
    const rect = el.getBoundingClientRect();
    const relX = ((clientX - rect.left) / rect.width) * W;
    const idx = Math.floor((relX - padL) / stepX);
    if (idx >= 0 && idx < visible.length) {
      setActiveIdx(idx);
    }
  };

  const active = activeIdx != null ? visible[activeIdx] : null;
  const cheapestPoint = visible.reduce((a, b) => (b.price < a.price ? b : a), visible[0]);

  return (
    <section className="ev-panel p-4 sm:p-5">
      <div className="flex flex-wrap items-center justify-between gap-2 mb-3">
        <div>
          <h2 className="text-base font-semibold tracking-tight">Elpris og ladeplan</h2>
          <p className="text-xs text-[var(--ink-muted)] tabular mt-0.5">
            {active ? (
              <span className="text-[var(--drive)] font-medium">
                Kl. {active.label} · {fmtPrice(active.price, currency)} · Forventet {Math.round(active.projected_soc)} %
                {active.is_planned ? " · Planlagt ladning" : ""}
              </span>
            ) : (
              <span>
                Lavest kl. {cheapestPoint.label} ({fmtPrice(cheapestPoint.price, currency)}) · Træk fingeren over grafen for detaljer
              </span>
            )}
          </p>
        </div>

        <div className="flex items-center gap-1 p-1 rounded-xl bg-[var(--surface-2)] border border-[var(--line)]">
          {([12, 24, 36, 0] as const).map((h) => (
            <button
              key={h}
              type="button"
              onClick={() => setRangeH(h)}
              className={`ev-press px-2.5 py-1 text-xs font-semibold rounded-lg ${
                rangeH === h ? "bg-[var(--surface)] text-[var(--ink)] shadow-sm" : "text-[var(--ink-muted)] hover:text-[var(--ink)]"
              }`}
            >
              {h === 0 ? "Alle" : `${h}t`}
            </button>
          ))}
        </div>
      </div>

      <svg
        ref={svgRef}
        viewBox={`0 0 ${W} ${H}`}
        className="w-full h-auto select-none touch-none"
        role="img"
        aria-label="Elpriser og planlagte ladetimer"
        onPointerDown={(e) => {
          e.currentTarget.setPointerCapture(e.pointerId);
          updatePointer(e.clientX);
        }}
        onPointerMove={(e) => {
          if (e.buttons > 0 || e.pointerType === "mouse") updatePointer(e.clientX);
        }}
        onPointerUp={() => setActiveIdx(null)}
        onPointerLeave={() => setActiveIdx(null)}
      >
        {/* Horisontale prislinjer & Y-akse (altid synlig, også på mobil!) */}
        {[0, 0.5, 1].map((frac) => {
          const val = maxPrice * frac;
          const y = yPrice(val);
          return (
            <g key={frac}>
              <line x1={padL} y1={y} x2={W - padR} y2={y} stroke="var(--line)" strokeDasharray={frac === 0 ? undefined : "4 4"} />
              <text x={padL - 6} y={y + 4} textAnchor="end" fontSize="11" fill="var(--ink-muted)" className="tabular">
                {val.toLocaleString("da-DK", { minimumFractionDigits: 1, maximumFractionDigits: 1 })}
              </text>
            </g>
          );
        })}

        {/* Højre Y-akse: Batteri % */}
        {[0, 50, 100].map((soc) => (
          <text key={soc} x={W - padR + 6} y={ySoc(soc) + 4} textAnchor="start" fontSize="10.5" fill="var(--ink-faint)" className="tabular">
            {soc}%
          </text>
        ))}

        {/* Tryg-bånd (hvis i dag) */}
        {safeBand && (
          <g>
            <rect
              x={padL + safeBand[0] * stepX}
              y={padT}
              width={(safeBand[1] - safeBand[0] + 1) * stepX}
              height={plotH}
              fill="var(--drive)"
              opacity="0.10"
              rx="4"
            />
            <text x={padL + safeBand[0] * stepX + 6} y={padT + 13} fontSize="11" fontWeight="600" fill="var(--drive)">
              Tryg
            </text>
          </g>
        )}

        {/* Billigst sammenhængende 3t-bånd (fra backend) */}
        {cheapBand && (
          <g>
            <rect
              x={padL + cheapBand[0] * stepX}
              y={padT}
              width={(cheapBand[1] - cheapBand[0] + 1) * stepX}
              height={plotH}
              fill="var(--charge)"
              opacity="0.13"
              rx="4"
            />
            <text x={padL + cheapBand[0] * stepX + 6} y={padT + 13} fontSize="11" fontWeight="700" fill="var(--charge)">
              Billigst
            </text>
          </g>
        )}

        {/* Pris-søjler */}
        {visible.map((pt, i) => {
          const x = padL + i * stepX + 0.7;
          const barW = Math.max(2, stepX - 1.4);
          const y = yPrice(pt.price);
          const barH = Math.max(2, padT + plotH - y);
          const fill = pt.is_planned
            ? "var(--charge)"
            : pt.tier === "cheap"
            ? "#0d9488"
            : pt.tier === "expensive"
            ? "var(--danger)"
            : "#64748b";
          const isAct = activeIdx === i;
          return (
            <rect
              key={pt.start}
              x={x}
              y={y}
              width={barW}
              height={barH}
              rx={Math.min(3, barW / 2)}
              fill={fill}
              opacity={isAct ? 1 : pt.is_planned ? 0.96 : pt.estimated ? 0.45 : 0.72}
            />
          );
        })}

        {/* Forventet batteri-kurve (%) */}
        <path d={socPath} fill="none" stroke="var(--drive)" strokeWidth="2.4" strokeLinecap="round" strokeLinejoin="round" />

        {/* Aktiv markør ved touch/hover */}
        {activeIdx != null && (
          <line
            x1={padL + activeIdx * stepX + stepX / 2}
            y1={padT}
            x2={padL + activeIdx * stepX + stepX / 2}
            y2={padT + plotH}
            stroke="var(--ink)"
            strokeWidth="1.2"
            strokeDasharray="3 3"
          />
        )}

        {/* X-akse klokkeslæt */}
        {visible.map((pt, i) => {
          const d = new Date(pt.start);
          const stepH = rangeH === 12 ? 2 : rangeH === 24 ? 3 : rangeH === 36 ? 6 : 12;
          const show = i === 0 || (d.getMinutes() === 0 && d.getHours() % stepH === 0);
          if (!show) return null;
          const cx = padL + i * stepX + stepX / 2;
          return (
            <text
              key={`lbl-${pt.start}`}
              x={cx}
              y={H - 8}
              textAnchor={i === 0 ? "start" : "middle"}
              fontSize="11"
              fontWeight={i === 0 ? "700" : "500"}
              fill={i === 0 ? "var(--drive)" : "var(--ink-muted)"}
              className="tabular"
            >
              {i === 0 ? "Nu" : pt.label}
            </text>
          );
        })}
      </svg>

      <div className="flex flex-wrap items-center gap-x-4 gap-y-1.5 mt-3 pt-3 border-t border-[var(--line)] text-xs text-[var(--ink-muted)]">
        <span className="flex items-center gap-1.5">
          <i className="w-2.5 h-2.5 rounded-full bg-[var(--charge)] inline-block" /> Planlagt ladning
        </span>
        <span className="flex items-center gap-1.5">
          <i className="w-2.5 h-2.5 rounded-full bg-[#0d9488] inline-block" /> Billig strøm
        </span>
        <span className="flex items-center gap-1.5">
          <i className="w-2.5 h-2.5 rounded-full bg-[var(--danger)] inline-block" /> Dyr strøm
        </span>
        <span className="flex items-center gap-1.5">
          <i className="w-3 h-0.5 rounded bg-[var(--drive)] inline-block" /> Forventet batteri (%)
        </span>
      </div>
    </section>
  );
}
