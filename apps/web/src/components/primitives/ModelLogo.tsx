import type { ReactNode } from "react";
import { cn } from "@/lib/utils";

// Dependency-free provider marks: a brand-tinted rounded tile holding a recognizable inline SVG
// glyph (no external assets/network). Glyphs are monochrome `fill/stroke="currentColor"`, tinted by
// the brand color. A couple of marks that don't reduce to a clean monochrome path fall back to a
// brand-colored lettermark.
const COLOR: Record<string, string> = {
  openai: "#10a37f",
  anthropic: "#d97757",
  gemini: "#4285f4",
  google: "#4285f4",
  groq: "#f55036",
  mistral: "#fa520f",
  cerebras: "#f97316",
  deepseek: "#4d6bfe",
  openrouter: "#6467f2",
};

// Sized in em so the glyph scales with the tile's font-size (callers tune size via className).
const G = "h-[1.5em] w-[1.5em]";

// Gemini/Google — four-pointed sparkle star.
const sparkle = (
  <svg viewBox="0 0 24 24" fill="currentColor" className={G} aria-hidden>
    <path d="M12 2c.4 4.6 5.4 9.6 10 10-4.6.4-9.6 5.4-10 10-.4-4.6-5.4-9.6-10-10 4.6-.4 9.6-5.4 10-10Z" />
  </svg>
);

const GLYPHS: Record<string, ReactNode> = {
  // OpenAI — the blossom/knot mark.
  openai: (
    <svg viewBox="0 0 24 24" fill="currentColor" className={G} aria-hidden>
      <path d="M22.282 9.821a5.985 5.985 0 0 0-.516-4.91 6.046 6.046 0 0 0-6.51-2.9A6.065 6.065 0 0 0 4.981 4.182a5.985 5.985 0 0 0-3.998 2.9 6.046 6.046 0 0 0 .743 7.097 5.98 5.98 0 0 0 .51 4.911 6.051 6.051 0 0 0 6.515 2.9A5.985 5.985 0 0 0 13.26 24a6.056 6.056 0 0 0 5.772-4.206 5.99 5.99 0 0 0 3.998-2.9 6.056 6.056 0 0 0-.747-7.073zm-9.022 12.608a4.476 4.476 0 0 1-2.876-1.04l.142-.08 4.778-2.758a.795.795 0 0 0 .393-.681v-6.737l2.02 1.168a.07.07 0 0 1 .038.052v5.583a4.504 4.504 0 0 1-4.495 4.494zm-9.66-4.125a4.47 4.47 0 0 1-.535-3.014l.142.085 4.783 2.758a.771.771 0 0 0 .78 0l5.843-3.369v2.332a.08.08 0 0 1-.033.062L9.74 19.95a4.499 4.499 0 0 1-6.14-1.646zM2.34 7.896a4.485 4.485 0 0 1 2.366-1.973V11.6a.766.766 0 0 0 .388.677l5.815 3.354-2.02 1.168a.076.076 0 0 1-.071 0l-4.83-2.786A4.504 4.504 0 0 1 2.34 7.872zm16.597 3.855-5.833-3.387L15.12 7.2a.076.076 0 0 1 .071 0l4.83 2.791a4.494 4.494 0 0 1-.676 8.105v-5.678a.79.79 0 0 0-.407-.667zm2.01-3.023-.142-.085-4.774-2.782a.776.776 0 0 0-.785 0L9.41 9.23V6.897a.066.066 0 0 1 .028-.061l4.83-2.787a4.499 4.499 0 0 1 6.68 4.66zM8.307 12.863l-2.02-1.164a.08.08 0 0 1-.038-.057V6.074a4.499 4.499 0 0 1 7.376-3.453l-.142.08L8.704 5.46a.795.795 0 0 0-.393.68zm1.098-2.365 2.602-1.5 2.607 1.5v3l-2.597 1.5-2.607-1.5z" />
    </svg>
  ),
  // Anthropic / Claude — radial sunburst.
  anthropic: (
    <svg viewBox="0 0 24 24" fill="currentColor" className={G} aria-hidden>
      <rect x="10.7" y="2.5" width="2.6" height="19" rx="1.3" />
      <rect x="10.7" y="2.5" width="2.6" height="19" rx="1.3" transform="rotate(45 12 12)" />
      <rect x="10.7" y="2.5" width="2.6" height="19" rx="1.3" transform="rotate(90 12 12)" />
      <rect x="10.7" y="2.5" width="2.6" height="19" rx="1.3" transform="rotate(135 12 12)" />
    </svg>
  ),
  gemini: sparkle,
  google: sparkle,
  // Mistral — pixelated "M".
  mistral: (
    <svg viewBox="0 0 24 24" fill="currentColor" className={G} aria-hidden>
      <rect x="3" y="4" width="3.4" height="16" />
      <rect x="17.6" y="4" width="3.4" height="16" />
      <rect x="7.4" y="4" width="3.2" height="7" />
      <rect x="13.4" y="4" width="3.2" height="7" />
      <rect x="10.4" y="9" width="3.2" height="6" />
    </svg>
  ),
  // OpenRouter — bidirectional routing arrows.
  openrouter: (
    <svg
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="2.2"
      strokeLinecap="round"
      strokeLinejoin="round"
      className={G}
      aria-hidden
    >
      <path d="M4 9h13l-3-3M20 15H7l3 3" />
    </svg>
  ),
  // Cerebras — concentric rings (wafer/chip).
  cerebras: (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" className={G} aria-hidden>
      <circle cx="12" cy="12" r="3.2" />
      <circle cx="12" cy="12" r="8.2" />
    </svg>
  ),
};

// Lettermark fallback for marks without a clean glyph.
const MARK: Record<string, string> = { groq: "gq", deepseek: "DS" };

export function ModelLogo({
  provider,
  className,
}: {
  provider: string;
  className?: string;
}) {
  const key = provider.toLowerCase();
  const color = COLOR[key] ?? "var(--muted-foreground)";
  const glyph = GLYPHS[key];
  return (
    <span
      aria-hidden
      className={cn(
        "inline-flex size-9 shrink-0 items-center justify-center rounded-md text-xs font-semibold",
        className,
      )}
      style={{
        background: `color-mix(in oklab, ${color} 16%, transparent)`,
        color,
      }}
    >
      {glyph ?? MARK[key] ?? (provider.slice(0, 2) || "?")}
    </span>
  );
}
