import { forwardRef, type ButtonHTMLAttributes } from "react";
import { cn } from "@/lib/cn";

type Variant = "primary" | "ghost" | "outline" | "danger" | "live";
type Size = "sm" | "md" | "icon";

const variants: Record<Variant, string> = {
  primary: "bg-command text-white hover:bg-command/85 shadow-[0_1px_0_rgba(255,255,255,.08)_inset]",
  ghost: "text-muted hover:text-fg hover:bg-elevated",
  outline: "border border-line-bright text-fg hover:border-command hover:bg-elevated",
  danger: "bg-danger/15 text-danger border border-danger/30 hover:bg-danger/25",
  live: "bg-live/15 text-live border border-live/40 hover:bg-live/25",
};
const sizes: Record<Size, string> = {
  sm: "h-8 px-3 text-[13px] gap-1.5",
  md: "h-9 px-4 text-sm gap-2",
  icon: "h-9 w-9 justify-center",
};

interface Props extends ButtonHTMLAttributes<HTMLButtonElement> {
  variant?: Variant;
  size?: Size;
}

export const Button = forwardRef<HTMLButtonElement, Props>(
  ({ className, variant = "ghost", size = "md", ...props }, ref) => (
    <button
      ref={ref}
      className={cn(
        "inline-flex items-center rounded-lg font-medium transition-colors select-none",
        "focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-command/60 focus-visible:ring-offset-2 focus-visible:ring-offset-bg",
        "disabled:opacity-40 disabled:pointer-events-none cursor-pointer",
        variants[variant], sizes[size], className,
      )}
      {...props}
    />
  ),
);
Button.displayName = "Button";
