// Tabular-friendly formatters — no deps.

/** 12_400 → "12.4k", 3_200_000 → "3.2M" */
export function human(n: number): string {
  if (!isFinite(n)) return "—";
  const abs = Math.abs(n);
  if (abs >= 1_000_000) return trim(n / 1_000_000) + "M";
  if (abs >= 1_000) return trim(n / 1_000) + "k";
  return String(n);
}

function trim(n: number): string {
  // one decimal, drop trailing ".0"
  return n.toFixed(1).replace(/\.0$/, "");
}

/** "$"+ 4dp when < $1 (sub-cent detail), else 2dp */
export function usd(n: number): string {
  if (!isFinite(n)) return "$—";
  return "$" + n.toFixed(Math.abs(n) < 1 ? 4 : 2);
}

/** "Jul 19" style short date */
export function shortDate(iso: string): string {
  const d = new Date(iso);
  if (isNaN(d.getTime())) return "—";
  return d.toLocaleDateString(undefined, { month: "short", day: "numeric" });
}

/** relative time: "just now", "5m", "3h", "2d", then short date */
export function ago(iso: string): string {
  const d = new Date(iso);
  if (isNaN(d.getTime())) return "—";
  const s = Math.floor((Date.now() - d.getTime()) / 1000);
  if (s < 45) return "just now";
  const m = Math.floor(s / 60);
  if (m < 60) return m + "m";
  const h = Math.floor(m / 60);
  if (h < 24) return h + "h";
  const days = Math.floor(h / 24);
  if (days < 7) return days + "d";
  return shortDate(iso);
}
