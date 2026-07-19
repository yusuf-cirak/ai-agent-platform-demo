import { useQuery, useQueryClient } from "@tanstack/react-query";
import { UserButton } from "@clerk/clerk-react";
import { Menu, Search, Sparkles, Bell } from "lucide-react";
import { api } from "@/lib/api";
import { queryKeys } from "@/lib/query";
import { clerkEnabled } from "@/lib/clerk";
import { initials } from "@/lib/avatar";
import type { Workspace, Me } from "@/types/api";
import { Button } from "@/components/ui/button";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { useShell } from "./ShellContext";

function WorkspaceSwitcher() {
  const qc = useQueryClient();
  const { data: workspaces } = useQuery({
    queryKey: queryKeys.workspaces,
    queryFn: () => api.get<Workspace[]>("/workspaces"),
  });

  const current = localStorage.getItem("aap_ws") ?? undefined;

  if (!workspaces?.length) return null;

  return (
    <Select
      value={current}
      onValueChange={(id) => {
        localStorage.setItem("aap_ws", id);
        qc.invalidateQueries();
      }}
    >
      <SelectTrigger className="h-9 w-[180px] text-sm">
        <SelectValue placeholder="Workspace" />
      </SelectTrigger>
      <SelectContent>
        {workspaces.map((w) => (
          <SelectItem key={w.id} value={w.id}>
            {w.name}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

function UserStub() {
  const { data: me } = useQuery({
    queryKey: queryKeys.me,
    queryFn: () => api.get<Me>("/auth/me"),
  });
  const name = me?.user?.name || me?.user?.email || "?";
  return (
    <span
      className="grid size-8 place-items-center rounded-full bg-accent text-xs font-medium text-accent-foreground"
      title={name}
    >
      {initials(name)}
    </span>
  );
}

export function TopBar() {
  const { setPaletteOpen, setAssistantOpen, setSidebarOpen } = useShell();

  return (
    <header className="sticky top-0 z-30 flex h-14 items-center gap-3 border-b border-border bg-background/80 px-4 backdrop-blur">
      {/* mobile drawer toggle */}
      <Button
        variant="ghost"
        size="icon"
        className="md:hidden"
        onClick={() => setSidebarOpen(true)}
        aria-label="Open navigation"
      >
        <Menu className="size-5" />
      </Button>

      {/* ⌘K search trigger */}
      <button
        onClick={() => setPaletteOpen(true)}
        className="flex h-9 items-center gap-2 rounded-md border border-border bg-card px-3 text-sm text-muted-foreground transition-colors hover:text-foreground"
      >
        <Search className="size-4" />
        <span className="hidden sm:inline">Search…</span>
        <kbd className="ml-2 hidden rounded border border-border bg-muted px-1.5 font-mono text-[10px] sm:inline">
          ⌘K
        </kbd>
      </button>

      <div className="flex-1" />

      <Button
        variant="ghost"
        size="icon"
        onClick={() => setAssistantOpen(true)}
        aria-label="Open assistant"
      >
        <Sparkles className="size-5" />
      </Button>

      <Button variant="ghost" size="icon" aria-label="Notifications">
        <Bell className="size-5" />
      </Button>

      <WorkspaceSwitcher />

      {clerkEnabled ? <UserButton /> : <UserStub />}
    </header>
  );
}
