import { cn } from "@/lib/utils";
import { human, usd } from "@/lib/format";

type Variant = "cost" | "tokens" | "id" | "plain";

export function MetricNumber({
  value,
  variant = "plain",
  className,
}: {
  value: number | string;
  variant?: Variant;
  className?: string;
}) {
  let text: string;
  switch (variant) {
    case "cost":
      text = usd(Number(value));
      break;
    case "tokens":
      text = human(Number(value));
      break;
    case "id":
      text = String(value);
      break;
    default:
      text = String(value);
  }

  return (
    <span
      className={cn(
        "font-mono tabular-nums",
        (variant === "cost" || variant === "tokens") && "text-right",
        variant === "id" && "truncate text-muted-foreground",
        className,
      )}
      title={variant === "id" ? String(value) : undefined}
    >
      {text}
    </span>
  );
}
