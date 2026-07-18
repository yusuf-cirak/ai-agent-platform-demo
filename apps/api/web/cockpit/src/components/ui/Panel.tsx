import type { HTMLAttributes, ReactNode } from "react";
import { cn } from "@/lib/cn";

export function Panel({ className, ...props }: HTMLAttributes<HTMLDivElement>) {
  return (
    <div
      className={cn(
        "rounded-xl border border-line bg-panel/70 backdrop-blur-sm",
        "shadow-[0_1px_0_rgba(255,255,255,.02)_inset,0_8px_24px_-16px_rgba(0,0,0,.8)]",
        className,
      )}
      {...props}
    />
  );
}

/** Uppercase mono micro-label — the console header idiom. */
export function Eyebrow({ children, className }: { children: ReactNode; className?: string }) {
  return (
    <div className={cn("font-mono text-[10px] uppercase tracking-[0.18em] text-faint", className)}>
      {children}
    </div>
  );
}
