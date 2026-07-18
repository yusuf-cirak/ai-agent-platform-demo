import { cn } from "@/lib/cn";
import { isRunning } from "@/lib/api";

const tone: Record<string, string> = {
  running: "text-live border-live/40 bg-live/10",
  completed: "text-ok border-ok/30 bg-ok/10",
  failed: "text-danger border-danger/30 bg-danger/10",
  suspended: "text-warn border-warn/30 bg-warn/10",
  cancelled: "text-faint border-line-bright bg-elevated",
};

function toneFor(status: string): string {
  if (isRunning(status)) return tone.running;
  return tone[status] ?? tone.cancelled;
}

/** Status pill; live states get the pulsing dot — the signature. */
export function StatusPill({ status, className }: { status: string; className?: string }) {
  const live = isRunning(status);
  return (
    <span
      className={cn(
        "inline-flex items-center gap-1.5 rounded-full border px-2 py-0.5 font-mono text-[11px] tracking-tight",
        toneFor(status), className,
      )}
    >
      <span className={cn("size-1.5 rounded-full bg-current", live && "pulse-live")} />
      {status}
    </span>
  );
}
