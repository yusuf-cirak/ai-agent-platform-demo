import { type ReactNode } from "react";
import { NavLink, useLocation } from "react-router-dom";
import {
  LayoutDashboard, Radio, Bot, Plug, GitBranch, Bell, ChevronDown, LogOut,
} from "lucide-react";
import { cn } from "@/lib/cn";
import { useAuth } from "@/lib/auth";
import { Button } from "./ui/Button";

const NAV = [
  { to: "/", label: "Home", icon: LayoutDashboard, end: true },
  { to: "/fleet", label: "Fleet", icon: Radio },
  { to: "/agents", label: "Agents", icon: Bot },
  { to: "/connectors", label: "Connectors", icon: Plug },
  { to: "/loops", label: "Loops", icon: GitBranch },
];

function WorkspaceMenu() {
  const { me, activeWorkspace, switchWorkspace } = useAuth();
  const ws = activeWorkspace();
  const many = (me?.memberships.length ?? 0) > 1;
  return (
    <div className="relative group">
      <button className="flex items-center gap-2 rounded-lg border border-line px-2.5 h-8 text-sm hover:border-line-bright">
        <span className="size-2 rounded-sm bg-command" />
        <span className="max-w-[10rem] truncate">{ws?.workspace_name ?? "workspace"}</span>
        {many && <ChevronDown className="size-3.5 text-faint" />}
      </button>
      {many && (
        <div className="absolute right-0 top-9 z-30 hidden min-w-[12rem] flex-col gap-0.5 rounded-lg border border-line-bright bg-elevated p-1 shadow-2xl group-hover:flex">
          {me!.memberships.map((m) => (
            <button
              key={m.workspace_id}
              onClick={() => switchWorkspace(m.workspace_id)}
              className={cn(
                "flex items-center justify-between rounded-md px-2.5 py-1.5 text-left text-sm hover:bg-panel",
                m.workspace_id === ws?.workspace_id && "text-command",
              )}
            >
              <span className="truncate">{m.workspace_name}</span>
              <span className="font-mono text-[10px] text-faint">{m.role}</span>
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

export function Shell({ title, actions, children }: { title: string; actions?: ReactNode; children: ReactNode }) {
  const { me, logout } = useAuth();
  const loc = useLocation();
  return (
    <div className="min-h-dvh flex">
      {/* left icon rail — desktop */}
      <aside className="hidden lg:flex w-16 shrink-0 flex-col items-center gap-1 border-r border-line py-4 bg-surface/40">
        <div className="mb-4 grid size-9 place-items-center rounded-xl border border-command/40 bg-command/10 font-mono text-command text-sm font-bold">
          A
        </div>
        {NAV.map((n) => (
          <NavLink key={n.to} to={n.to} end={n.end}
            className={({ isActive }) => cn(
              "grid size-11 place-items-center rounded-xl text-faint transition-colors relative group",
              isActive ? "text-command bg-command/10" : "hover:text-fg hover:bg-elevated",
            )}
          >
            <n.icon className="size-5" />
            <span className="pointer-events-none absolute left-14 z-40 whitespace-nowrap rounded-md border border-line-bright bg-elevated px-2 py-1 text-xs opacity-0 group-hover:opacity-100 transition-opacity">
              {n.label}
            </span>
          </NavLink>
        ))}
      </aside>

      <div className="flex-1 flex flex-col min-w-0">
        {/* top bar */}
        <header className="sticky top-0 z-20 flex h-14 items-center gap-3 border-b border-line bg-bg/80 px-4 backdrop-blur-md">
          <h1 className="font-mono text-sm tracking-tight text-fg">{title}</h1>
          <div className="ml-auto flex items-center gap-2">
            {actions}
            <WorkspaceMenu />
            <Button size="icon" variant="ghost" aria-label="alerts"><Bell className="size-4" /></Button>
            <div className="flex items-center gap-2 pl-1">
              <div className="grid size-8 place-items-center rounded-full border border-line-bright bg-elevated font-mono text-xs">
                {(me?.user.name || me?.user.email || "?").slice(0, 1).toUpperCase()}
              </div>
              <Button size="icon" variant="ghost" onClick={logout} aria-label="log out"><LogOut className="size-4" /></Button>
            </div>
          </div>
        </header>

        <main className="flex-1 overflow-y-auto scroll-slim p-4 lg:p-6 pb-24 lg:pb-6">{children}</main>
      </div>

      {/* bottom tabs — mobile */}
      <nav className="lg:hidden fixed bottom-0 inset-x-0 z-30 flex h-16 items-stretch border-t border-line bg-surface/95 backdrop-blur-md pb-[env(safe-area-inset-bottom)]">
        {NAV.map((n) => {
          const active = n.end ? loc.pathname === n.to : loc.pathname.startsWith(n.to);
          return (
            <NavLink key={n.to} to={n.to} end={n.end}
              className={cn("flex-1 flex flex-col items-center justify-center gap-1 text-[10px]",
                active ? "text-command" : "text-faint")}
            >
              <n.icon className="size-5" />
              {n.label}
            </NavLink>
          );
        })}
      </nav>
    </div>
  );
}
