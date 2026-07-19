import { Card } from "@/components/ui/card";
import { cn } from "@/lib/utils";
import { MetricNumber } from "./MetricNumber";

export function KPICard({
  label,
  value,
  variant = "plain",
  sub,
  accent,
  rise = true,
  className,
}: {
  label: string;
  value: number | string;
  variant?: "cost" | "tokens" | "id" | "plain";
  sub?: string;
  accent?: string;
  rise?: boolean;
  className?: string;
}) {
  return (
    <Card
      className={cn("gap-2 px-5 py-4", rise && "aap-rise", className)}
      style={accent ? { borderColor: `color-mix(in oklab, ${accent} 45%, var(--border))` } : undefined}
    >
      <span className="font-mono text-[11px] uppercase tracking-wider text-muted-foreground">
        {label}
      </span>
      <MetricNumber
        value={value}
        variant={variant}
        className="text-2xl font-semibold text-left"
      />
      {sub && <span className="text-xs text-muted-foreground">{sub}</span>}
    </Card>
  );
}
