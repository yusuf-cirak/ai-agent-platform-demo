import {
  LayoutDashboard,
  Bot,
  Activity,
  Plug,
  Workflow,
  BookOpen,
  Wrench,
  Server,
  KeyRound,
  ShieldCheck,
  Zap,
  FlaskConical,
  LayoutGrid,
  CreditCard,
  Settings,
  Cog,
  type LucideIcon,
} from "lucide-react";

export interface NavItem {
  to: string;
  label: string;
  icon: LucideIcon;
}

export interface NavGroup {
  label?: string;
  items: NavItem[];
}

// Single source of truth for the sidebar + command-palette "Jump to" list.
export const NAV: NavGroup[] = [
  { items: [{ to: "/", label: "Dashboard", icon: LayoutDashboard }] },
  {
    label: "Operate",
    items: [
      { to: "/agents", label: "Agents", icon: Bot },
      { to: "/sessions", label: "Sessions", icon: Activity },
      { to: "/connectors", label: "Connectors", icon: Plug },
    ],
  },
  {
    label: "Build",
    items: [
      { to: "/loops", label: "Loops", icon: Workflow },
      { to: "/knowledge", label: "Knowledge", icon: BookOpen },
      { to: "/skills", label: "Skills", icon: Wrench },
    ],
  },
  {
    label: "Govern",
    items: [
      { to: "/providers", label: "Providers", icon: Server },
      { to: "/secrets", label: "Secrets", icon: KeyRound },
      { to: "/governance", label: "Governance", icon: ShieldCheck },
      { to: "/triggers", label: "Triggers", icon: Zap },
      { to: "/evals", label: "Evals", icon: FlaskConical },
      { to: "/workspaces", label: "Workspaces", icon: LayoutGrid },
    ],
  },
];

export const NAV_BOTTOM: NavItem[] = [
  { to: "/admin", label: "Admin", icon: Cog },
  { to: "/billing", label: "Billing", icon: CreditCard },
  { to: "/settings", label: "Settings", icon: Settings },
];

/** Flattened list for search / command palette. */
export const NAV_FLAT: NavItem[] = [
  ...NAV.flatMap((g) => g.items),
  ...NAV_BOTTOM,
];
