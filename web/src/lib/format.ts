export function fmtPrice(v: number | null | undefined, currency = "DKK"): string {
  if (v == null || !Number.isFinite(v)) return "–";
  const num = v.toLocaleString("da-DK", { minimumFractionDigits: 2, maximumFractionDigits: 2 });
  return currency === "DKK" ? `${num} kr/kWh` : `${num} ${currency}/kWh`;
}

export function fmtMoney(v: number | null | undefined, currency = "DKK"): string {
  if (v == null || !Number.isFinite(v)) return "–";
  const num = v.toLocaleString("da-DK", { minimumFractionDigits: 2, maximumFractionDigits: 2 });
  return currency === "DKK" ? `${num} kr` : `${num} ${currency}`;
}

export function fmtKwh(v: number | null | undefined): string {
  if (v == null || !Number.isFinite(v)) return "–";
  return `${v.toLocaleString("da-DK", { minimumFractionDigits: 1, maximumFractionDigits: 2 })} kWh`;
}

export function fmtKw(v: number | null | undefined): string {
  if (v == null || !Number.isFinite(v)) return "0,0 kW";
  return `${v.toLocaleString("da-DK", { minimumFractionDigits: 1, maximumFractionDigits: 1 })} kW`;
}

export function fmtKm(v: number | null | undefined): string {
  if (v == null || !Number.isFinite(v)) return "–";
  return `${Math.round(v).toLocaleString("da-DK")} km`;
}

export function fmtTime(iso: string | null | undefined): string {
  if (!iso) return "–";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "–";
  // Kolon som i serverens statussætninger (da-DK bruger ellers punktum).
  return d.toLocaleTimeString("da-DK", { hour: "2-digit", minute: "2-digit" }).replace(".", ":");
}

/** "fre. 09:00" */
export function fmtDayTime(iso: string | null | undefined): string {
  if (!iso) return "–";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "–";
  return `${d.toLocaleDateString("da-DK", { weekday: "short" })} ${fmtTime(iso)}`;
}

export function fmtShortDateTime(iso: string | null | undefined): string {
  if (!iso) return "–";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "–";
  const day = d.toLocaleDateString("da-DK", { day: "numeric", month: "short" });
  const hm = d.toLocaleTimeString("da-DK", { hour: "2-digit", minute: "2-digit" });
  return `${day} · ${hm}`;
}

export function fmtDuration(startIso?: string, endIso?: string): string {
  if (!startIso || !endIso) return "";
  const ms = new Date(endIso).getTime() - new Date(startIso).getTime();
  if (!Number.isFinite(ms) || ms <= 0) return "";
  const mins = Math.round(ms / 60000);
  const h = Math.floor(mins / 60);
  const m = mins % 60;
  return h > 0 ? `${h}t ${m}m` : `${m}m`;
}
