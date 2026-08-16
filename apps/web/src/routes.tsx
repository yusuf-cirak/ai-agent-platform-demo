import { createBrowserRouter, Navigate, useParams, type RouteObject } from "react-router-dom";
import { Protected } from "@/lib/clerk";
import { AppShell } from "@/components/shell/AppShell";
import { PagePlaceholder } from "@/components/shell/PagePlaceholder";
import { Dashboard } from "@/features/dashboard/Dashboard";
import { AgentsList } from "@/features/agents/AgentsList";
import { ConnectorsList } from "@/features/connectors/ConnectorsList";
import { ChatScreen } from "@/features/chat/ChatScreen";
import { LoopsList } from "@/features/loops/LoopsList";
import { LoopDetail } from "@/features/loops/LoopDetail";
import { SkillsList } from "@/features/skills/SkillsList";
import { KnowledgeList } from "@/features/knowledge/KnowledgeList";
import { KBDetail } from "@/features/knowledge/KBDetail";
import { ProvidersList } from "@/features/providers/ProvidersList";
import { SecretsList } from "@/features/secrets/SecretsList";
import { TriggersList } from "@/features/triggers/TriggersList";
import { EvalsList } from "@/features/evals/EvalsList";
import { Governance } from "@/features/governance/Governance";
import { Admin } from "@/features/admin/Admin";
import { Workspaces } from "@/features/workspaces/Workspaces";
import { Settings } from "@/features/settings/Settings";
import { Billing } from "@/features/billing/Billing";
import { NAV_FLAT } from "@/components/shell/nav";

// Every non-Dashboard route is a titled placeholder until its phase lands.
const LIVE_ROUTES = new Set(["/", "/agents", "/chat", "/connectors", "/loops", "/skills", "/knowledge", "/providers", "/secrets", "/triggers", "/evals", "/governance", "/admin", "/workspaces", "/settings", "/billing"]);
const placeholders: RouteObject[] = NAV_FLAT.filter((n) => !LIVE_ROUTES.has(n.to)).map((n) => ({
  path: n.to.slice(1),
  element: <PagePlaceholder title={n.label} />,
}));

// Preserve the id when redirecting retired /sessions/:id links to /chat/:id.
function SessionRedirect() {
  const { id } = useParams<{ id: string }>();
  return <Navigate to={`/chat/${id ?? ""}`} replace />;
}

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
      { path: "chat", element: <ChatScreen /> },
      { path: "chat/:id", element: <ChatScreen /> },
      { path: "sessions", element: <Navigate to="/chat" replace /> },
      { path: "sessions/:id", element: <SessionRedirect /> },
      { path: "loops", element: <LoopsList /> },
      { path: "loops/:id", element: <LoopDetail /> },
      { path: "skills", element: <SkillsList /> },
      { path: "knowledge", element: <KnowledgeList /> },
      { path: "knowledge/:id", element: <KBDetail /> },
      { path: "providers", element: <ProvidersList /> },
      { path: "secrets", element: <SecretsList /> },
      { path: "triggers", element: <TriggersList /> },
      { path: "evals", element: <EvalsList /> },
      { path: "governance", element: <Governance /> },
      { path: "admin", element: <Admin /> },
      { path: "workspaces", element: <Workspaces /> },
      { path: "settings", element: <Settings /> },
      { path: "billing", element: <Billing /> },
      ...placeholders,
      { path: "*", element: <NotFound /> },
    ],
  },
]);
