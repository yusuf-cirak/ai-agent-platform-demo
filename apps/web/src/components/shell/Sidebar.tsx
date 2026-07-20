import { NavLink } from "react-router-dom";
import { cn } from "@/lib/utils";
import { NAV, NAV_BOTTOM, type NavItem } from "./nav";
import { WorkspaceSwitcher } from "./WorkspaceSwitcher";

function Item({ to, label, icon: Icon, onNavigate }: NavItem & { onNavigate?: () => void }) {
  return (
    <NavLink
      to={to}
      end={to === "/"}
      onClick={onNavigate}
      className={({ isActive }) =>
        cn(
          "flex items-center gap-2.5 rounded-md px-2.5 py-1.5 text-sm transition-colors",
          "text-sidebar-foreground/80 hover:bg-sidebar-accent hover:text-sidebar-foreground",
          isActive && "bg-accent text-primary font-medium hover:bg-accent hover:text-primary",
        )
      }
    >
      <Icon className="size-4 shrink-0" />
      <span className="truncate">{label}</span>
    </NavLink>
  );
}

/** Grouped nav. `onNavigate` closes the mobile drawer on selection. */
export function Sidebar({ onNavigate }: { onNavigate?: () => void }) {
  return (
    <div className="flex h-full flex-col bg-sidebar text-sidebar-foreground">
      {/* wordmark */}
      <div className="flex h-14 items-center gap-2 px-4">
        <span className="grid size-8 place-items-center rounded-lg bg-primary font-mono text-sm font-bold text-primary-foreground">
          A
        </span>
        <span className="font-semibold tracking-tight">AAOP</span>
      </div>

      {/* workspace switcher */}
      <div className="px-3 pb-2">
        <WorkspaceSwitcher />
      </div>

      <nav className="flex-1 space-y-5 overflow-y-auto px-3 py-2">
        {NAV.map((group, i) => (
          <div key={i} className="space-y-1">
            {group.label && (
              <div className="px-2.5 pb-1 font-mono text-[10px] uppercase tracking-widest text-muted-foreground">
                {group.label}
              </div>
            )}
            {group.items.map((it) => (
              <Item key={it.to} {...it} onNavigate={onNavigate} />
            ))}
          </div>
        ))}
      </nav>

      <div className="space-y-1 border-t border-sidebar-border px-3 py-3">
        {NAV_BOTTOM.map((it) => (
          <Item key={it.to} {...it} onNavigate={onNavigate} />
        ))}
      </div>
    </div>
  );
}
