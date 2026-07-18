import type { ReactNode } from "react";
import { cn } from "@/lib/cn";
import { Panel, Eyebrow } from "./ui/Panel";

/** Big tabular metric, mono, with an optional accent + delta/unit tail. */
export function Metric({ value, unit, accent, className }: {
  value: ReactNode; unit?: string; accent?: string; className?: string;
}) {
  return (
    <div className={cn("font-mono tnum leading-none", className)}>
      <span className="text-3xl font-semibold" style={accent ? { color: accent } : undefined}>{value}</span>
      {unit && <span className="ml-1 text-sm text-faint">{unit}</span>}
    </div>
  );
}

export function KPICard({ label, value, unit, accent, sub, icon }: {
  label: string; value: ReactNode; unit?: string; accent?: string;
  sub?: ReactNode; icon?: ReactNode;
}) {
  return (
    <Panel className="p-4 rise">
      <div className="flex items-start justify-between">
        <Eyebrow>{label}</Eyebrow>
        {icon && <span className="text-faint">{icon}</span>}
      </div>
      <div className="mt-3">
        <Metric value={value} unit={unit} accent={accent} />
      </div>
      {sub && <div className="mt-1.5 text-xs text-muted">{sub}</div>}
    </Panel>
  );
}

/** compact human number: 12_400 -> 12.4k */
export function human(n: number): string {
  if (n < 1000) return String(n);
  if (n < 1_000_000) return (n / 1000).toFixed(n < 10_000 ? 1 : 0) + "k";
  return (n / 1_000_000).toFixed(1) + "M";
}
export const usd = (n: number) => "$" + (n < 1 ? n.toFixed(4) : n.toFixed(2));
