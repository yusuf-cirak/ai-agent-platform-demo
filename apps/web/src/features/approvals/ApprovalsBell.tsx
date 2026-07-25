import { Link } from "react-router-dom";
import { Bell } from "lucide-react";
import { AgentAvatar } from "@/components/primitives/AgentAvatar";
import { Button } from "@/components/ui/button";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { usePendingApprovals } from "./queries";

// TopBar notification bell: a live badge of gated tool calls awaiting a human decision,
// with a dropdown inbox that jumps to the session where the approval is pending.
export function ApprovalsBell() {
  const { data } = usePendingApprovals();
  const items = data ?? [];
  const count = items.length;

  return (
    <Popover>
      <PopoverTrigger asChild>
        <Button variant="ghost" size="icon" className="relative" aria-label="Notifications">
          <Bell className="size-5" />
          {count > 0 && (
            <span className="absolute -right-0.5 -top-0.5 grid min-w-4 place-items-center rounded-full bg-[var(--warn)] px-1 text-[10px] font-medium leading-4 text-black">
              {count > 9 ? "9+" : count}
            </span>
          )}
        </Button>
      </PopoverTrigger>
      <PopoverContent align="end" className="w-80 p-0">
        <div className="border-b px-3 py-2 text-sm font-medium">
          Approvals {count > 0 && <span className="text-muted-foreground">· {count}</span>}
        </div>
        {count === 0 ? (
          <div className="px-3 py-6 text-center text-sm text-muted-foreground">
            No pending approvals.
          </div>
        ) : (
          <ul className="max-h-80 overflow-y-auto py-1">
            {items.map((a) => (
              <li key={`${a.session_id}-${a.request_id}`}>
                <Link
                  to={`/sessions/${a.session_id}`}
                  className="flex items-start gap-2.5 px-3 py-2 hover:bg-muted/50"
                >
                  <AgentAvatar name={a.agent_name || "agent"} color={a.agent_color} icon={a.agent_icon} size="sm" />
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center gap-1.5 text-sm">
                      <span className="truncate font-medium">{a.agent_name || "Agent"}</span>
                      <code className="rounded bg-muted px-1 py-0.5 font-mono text-[11px]">{a.tool}</code>
                    </div>
                    {a.args_preview && (
                      <div className="truncate font-mono text-[11px] text-muted-foreground">{a.args_preview}</div>
                    )}
                  </div>
                  <span className="shrink-0 text-[10px] text-[var(--warn)]">awaiting</span>
                </Link>
              </li>
            ))}
          </ul>
        )}
      </PopoverContent>
    </Popover>
  );
}
