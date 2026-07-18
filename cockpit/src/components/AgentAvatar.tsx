import { cn } from "@/lib/cn";
import { agentColor, agentEmoji } from "@/lib/avatar";

const sizes = { sm: "size-7 text-sm rounded-lg", md: "size-9 text-lg rounded-lg", lg: "size-12 text-2xl rounded-xl" };

/**
 * The recurring identity mark: a color-washed tile carrying the agent's emoji.
 * Color/emoji are deterministic from the name (matches the control plane) unless
 * the agent overrides them. `live` adds the cyan pulse.
 */
export function AgentAvatar({
  name, color, icon, size = "md", live = false, className,
}: {
  name: string; color?: string; icon?: string;
  size?: keyof typeof sizes; live?: boolean; className?: string;
}) {
  const c = agentColor(name, color);
  return (
    <div
      className={cn(
        "grid place-items-center border font-medium leading-none shrink-0",
        sizes[size], live && "pulse-live", className,
      )}
      style={{
        color: c,
        borderColor: `${c}55`,
        background: `linear-gradient(140deg, ${c}22, ${c}0d)`,
      }}
      title={name}
    >
      <span>{agentEmoji(name, icon)}</span>
    </div>
  );
}
