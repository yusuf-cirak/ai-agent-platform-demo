import { cn } from "@/lib/utils";

// Dependency-free provider mark: a brand-tinted rounded tile with a short monogram.
// No external assets/network — color carries recognition, the monogram disambiguates.
// ponytail: monogram over per-provider SVG glyphs — same recognizability, a fraction of the code.
const BRAND: Record<string, { color: string; mark: string }> = {
  openai: { color: "#10a37f", mark: "AI" },
  anthropic: { color: "#d97757", mark: "An" },
  gemini: { color: "#4285f4", mark: "G" },
  google: { color: "#4285f4", mark: "G" },
  groq: { color: "#f55036", mark: "gq" },
  mistral: { color: "#fa520f", mark: "Mi" },
  cerebras: { color: "#f97316", mark: "Ce" },
  deepseek: { color: "#4d6bfe", mark: "DS" },
  openrouter: { color: "#6467f2", mark: "OR" },
};

export function ModelLogo({
  provider,
  className,
}: {
  provider: string;
  className?: string;
}) {
  const b = BRAND[provider.toLowerCase()] ?? {
    color: "var(--muted-foreground)",
    mark: provider.slice(0, 2) || "?",
  };
  return (
    <span
      aria-hidden
      className={cn(
        "inline-flex size-9 shrink-0 items-center justify-center rounded-md text-xs font-semibold",
        className,
      )}
      style={{
        background: `color-mix(in oklab, ${b.color} 16%, transparent)`,
        color: b.color,
      }}
    >
      {b.mark}
    </span>
  );
}
