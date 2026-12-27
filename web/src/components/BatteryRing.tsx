import { Zap } from "lucide-react";

interface Props {
  soc: number;
  targetSoc?: number;
  rangeKm?: number | null;
  charging?: boolean;
  size?: number;
}

export function BatteryRing({ soc, targetSoc, rangeKm, charging, size = 108 }: Props) {
  const stroke = 8;
  const radius = (size - stroke) / 2;
  const circ = 2 * Math.PI * radius;
  const pct = Math.max(0, Math.min(100, Math.round(soc)));
  const offset = circ * (1 - pct / 100);
  const color = charging ? "var(--charge)" : pct <= 15 ? "var(--danger)" : pct <= 30 ? "var(--warn)" : "var(--drive)";

  return (
    <div className="relative flex items-center justify-center shrink-0" style={{ width: size, height: size }}>
      <svg width={size} height={size} className="-rotate-90" aria-label={`Batteri ${pct} procent`}>
        <circle cx={size / 2} cy={size / 2} r={radius} fill="none" stroke="var(--line-strong)" strokeWidth={stroke} />
        <circle
          cx={size / 2}
          cy={size / 2}
          r={radius}
          fill="none"
          stroke={color}
          strokeWidth={stroke}
          strokeLinecap="round"
          strokeDasharray={circ}
          strokeDashoffset={offset}
          style={{ transition: "stroke-dashoffset 450ms ease" }}
        />
      </svg>
      <div className="absolute inset-0 flex flex-col items-center justify-center text-center leading-tight">
        <div className="flex items-baseline gap-0.5 tabular">
          {charging && <Zap className="w-3.5 h-3.5 self-center text-[var(--charge)]" fill="currentColor" />}
          <span className="text-2xl font-bold tracking-tight">{pct}</span>
          <span className="text-xs font-semibold text-[var(--ink-muted)]">%</span>
        </div>
        {rangeKm != null && rangeKm > 0 && (
          <span className="text-xs font-medium text-[var(--ink-muted)] tabular">{Math.round(rangeKm)} km</span>
        )}
        {targetSoc != null && (
          <span className="text-[11px] font-semibold tabular" style={{ color }}>
            Mål {Math.round(targetSoc)} %
          </span>
        )}
      </div>
    </div>
  );
}
