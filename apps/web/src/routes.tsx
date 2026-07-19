import { createBrowserRouter, type RouteObject } from "react-router-dom";
import { Protected } from "@/lib/clerk";
import { AppShell } from "@/components/shell/AppShell";
import { PagePlaceholder } from "@/components/shell/PagePlaceholder";
import { Dashboard } from "@/features/dashboard/Dashboard";
import { AgentsList } from "@/features/agents/AgentsList";
import { ConnectorsList } from "@/features/connectors/ConnectorsList";
import { SessionsList } from "@/features/sessions/SessionsList";
import { SessionWatch } from "@/features/sessions/SessionWatch";
import { NAV_FLAT } from "@/components/shell/nav";

// Every non-Dashboard route is a titled placeholder until its phase lands.
const placeholders: RouteObject[] = NAV_FLAT.filter(
  (n) => n.to !== "/" && n.to !== "/agents" && n.to !== "/sessions" && n.to !== "/connectors",
).map((n) => ({
  path: n.to.slice(1),
  element: <PagePlaceholder title={n.label} />,
}));

function NotFound() {
  return (
    <div className="py-24 text-center">
      <p className="font-mono text-5xl font-bold text-muted-foreground">404</p>
      <p className="mt-3 text-sm text-muted-foreground">This page doesn’t exist.</p>
    </div>
  );
}

export const router = createBrowserRouter([
  {
    element: (
      <Protected>
        <AppShell />
      </Protected>
    ),
    children: [
      { index: true, element: <Dashboard /> },
      { path: "agents", element: <AgentsList /> },
      { path: "connectors", element: <ConnectorsList /> },
      { path: "sessions", element: <SessionsList /> },
      { path: "sessions/:id", element: <SessionWatch /> },
      ...placeholders,
      { path: "*", element: <NotFound /> },
    ],
  },
]);
