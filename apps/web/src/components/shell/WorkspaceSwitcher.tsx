import { useEffect, useMemo, useState } from "react";
import { useNavigate } from "react-router-dom";
import { Building2, Check, ChevronsUpDown, Plus } from "lucide-react";
import { cn } from "@/lib/utils";
import {
  useCreateWorkspace,
  useMe,
  useSwitchWorkspace,
  useWorkspaces,
} from "@/features/workspaces/queries";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";

const WS_KEY = "aap_ws"; // localStorage key read by lib/api.ts (X-Workspace-Id)

/**
 * Tenant/org-style workspace switcher for the top of the sidebar.
 * Active workspace = localStorage("aap_ws") when it still names a real
 * workspace; otherwise falls back to the server's active workspace or the first
 * one, and persists that. Switching/creating reuses the workspaces query hooks,
 * which own the localStorage write + POST /auth/workspace + invalidate-all.
 */
export function WorkspaceSwitcher() {
  const navigate = useNavigate();
  const { data: workspaces } = useWorkspaces();
  const { data: me } = useMe();
  const switchWs = useSwitchWorkspace();
  const createWs = useCreateWorkspace();

  const [activeId, setActiveId] = useState<string | null>(() =>
    localStorage.getItem(WS_KEY),
  );
  const [createOpen, setCreateOpen] = useState(false);
  const [name, setName] = useState("");

  // Reconcile once the list loads: keep the stored id if valid, else default to
  // the server active / first workspace and persist it.
  useEffect(() => {
    if (!workspaces?.length) return;
    const stored = localStorage.getItem(WS_KEY);
    if (stored && workspaces.some((w) => w.id === stored)) {
      if (stored !== activeId) setActiveId(stored);
      return;
    }
    const fallback =
      (me?.active_workspace &&
        workspaces.find((w) => w.id === me.active_workspace)?.id) ||
      workspaces[0].id;
    localStorage.setItem(WS_KEY, fallback);
    setActiveId(fallback);
  }, [workspaces, me, activeId]);

  const active = useMemo(
    () => workspaces?.find((w) => w.id === activeId),
    [workspaces, activeId],
  );

  function select(id: string) {
    if (id === activeId) return;
    setActiveId(id);
    switchWs.mutate(id); // localStorage + POST /auth/workspace + invalidate-all
  }

  function create() {
    const n = name.trim();
    if (!n) return;
    createWs.mutate(n, {
      onSuccess: ({ id }) => {
        setCreateOpen(false);
        setName("");
        select(id); // switch to the freshly created workspace
      },
    });
  }

  const label = active?.name ?? "Select workspace";
  const mark = active?.name?.[0]?.toUpperCase();

  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <button
            className={cn(
              "flex w-full items-center gap-2.5 rounded-md px-2 py-1.5 text-left text-sm outline-none",
              "text-sidebar-foreground transition-colors hover:bg-sidebar-accent focus-visible:bg-sidebar-accent",
            )}
          >
            <span className="grid size-7 shrink-0 place-items-center rounded-md bg-primary/15 text-xs font-semibold text-primary">
              {mark ?? <Building2 className="size-4" />}
            </span>
            <span className="flex-1 truncate font-medium">{label}</span>
            <ChevronsUpDown className="size-4 shrink-0 text-muted-foreground" />
          </button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="start" className="w-[220px]">
          <DropdownMenuLabel className="text-xs text-muted-foreground">
            Workspaces
          </DropdownMenuLabel>
          {workspaces?.map((w) => (
            <DropdownMenuItem
              key={w.id}
              onSelect={() => select(w.id)}
              className="gap-2"
            >
              <span className="flex-1 truncate">{w.name}</span>
              {w.id === activeId && <Check className="size-4 shrink-0" />}
            </DropdownMenuItem>
          ))}
          <DropdownMenuSeparator />
          <DropdownMenuItem
            onSelect={() => setCreateOpen(true)}
            className="gap-2"
          >
            <Plus className="size-4" /> New workspace
          </DropdownMenuItem>
          <DropdownMenuItem
            onSelect={() => navigate("/workspaces")}
            className="gap-2"
          >
            Manage workspaces
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>

      <Dialog open={createOpen} onOpenChange={setCreateOpen}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>New workspace</DialogTitle>
            <DialogDescription>
              Create a workspace and switch to it.
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-1.5 py-2">
            <Label htmlFor="ws-name">Name</Label>
            <Input
              id="ws-name"
              value={name}
              onChange={(e) => setName(e.target.value)}
              onKeyDown={(e) => e.key === "Enter" && create()}
              placeholder="Acme Production"
              autoFocus
            />
          </div>
          <DialogFooter className="gap-2">
            <Button variant="outline" onClick={() => setCreateOpen(false)}>
              Cancel
            </Button>
            <Button
              onClick={create}
              disabled={!name.trim() || createWs.isPending}
            >
              Create
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}
