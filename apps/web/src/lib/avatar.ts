// Deterministic agent color + emoji from name — MUST match the control plane's
// web/agents.html (hashStr + PALETTE/EMOJI) so an agent looks identical everywhere.
const PALETTE = [
  "#2f81f7", "#3fb950", "#a371f7", "#db61a2", "#e3b341", "#f0883e",
  "#1f6feb", "#56d364", "#bc8cff", "#f85149", "#39c5cf", "#d29922",
];
const EMOJI = [
  "🤖", "🛰️", "🧭", "⚙️", "🔭", "📡", "🧠", "⚡", "🔧", "🚀",
  "🛠️", "📊", "🧩", "🔬", "🗂️", "🎯",
];

function hashStr(s: string): number {
  let h = 0;
  for (const c of s) h = (h * 31 + c.charCodeAt(0)) >>> 0;
  return h;
}

export function agentColor(name: string, override?: string): string {
  return override?.trim() || PALETTE[hashStr(name || "a") % PALETTE.length];
}
export function agentEmoji(name: string, override?: string): string {
  return override?.trim() || EMOJI[hashStr((name || "a") + "x") % EMOJI.length];
}

/** short readable initials fallback when no emoji */
export function initials(name: string): string {
  return (name || "?").trim().slice(0, 2).toUpperCase();
}
