import { cn } from "@/lib/utils";
import { agentColor, agentEmoji } from "@/lib/avatar";

const SIZE = { sm: 24, md: 32, lg: 44 } as const;

export function AgentAvatar({
  name,
  color,
  icon,
  size = "md",
  live = false,
  className,
}: {
  name: string;
  color?: string;
  icon?: string;
  size?: keyof typeof SIZE;
  live?: boolean;
  className?: string;
}) {
  const c = agentColor(name, color);
  const px = SIZE[size];
  const font = Math.round(px * 0.5);
  return (
    <span
      className={cn(
        "relative inline-grid place-items-center rounded-lg select-none",
        live && "aap-avatar-live",
        className,
      )}
      style={{
        width: px,
        height: px,
        fontSize: font,
        background: `color-mix(in oklab, ${c} 22%, transparent)`,
        // ring color drives the live pulse
        ["--aap-ring" as any]: c,
        boxShadow: `inset 0 0 0 1px color-mix(in oklab, ${c} 45%, transparent)`,
      }}
      title={name}
    >
      {agentEmoji(name, icon)}
    </span>
  );
}
