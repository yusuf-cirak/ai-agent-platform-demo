import { Badge } from "@/components/ui/badge";
import { cn } from "@/lib/utils";

// LOCKED status pattern: tinted-bg badge (no border) + colored dot + always a label.
type Tone = "info" | "success" | "danger" | "warn" | "muted";

const TONE: Record<Tone, string> = {
  info: "var(--info)",
  success: "var(--success)",
  danger: "var(--danger)",
  warn: "var(--warn)",
  muted: "var(--muted-foreground)",
};

function toneFor(status: string): Tone {
  switch (status) {
    case "running":
    case "active":
    case "in_progress":
      return "info";
    case "completed":
    case "succeeded":
    case "success":
      return "success";
    case "failed":
    case "error":
      return "danger";
    case "suspended":
    case "paused":
    case "needs_input":
      return "warn";
    default:
      return "muted";
  }
}

export function StatusBadge({
  status,
  label,
  className,
}: {
  status: string;
  label?: string;
  className?: string;
}) {
  const c = TONE[toneFor(status)];
  return (
    <Badge
      variant="ghost"
      className={cn("gap-1.5 font-medium", className)}
      style={{
        background: `color-mix(in oklab, ${c} 15%, transparent)`,
        color: c,
      }}
    >
      <span
        className="size-1.5 rounded-full"
        style={{ background: c }}
        aria-hidden
      />
      {label ?? status.replace(/_/g, " ")}
    </Badge>
  );
}
