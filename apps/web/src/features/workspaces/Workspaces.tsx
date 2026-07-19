import { useEffect, useState } from "react";
import { Check, Plus, Trash2, Users } from "lucide-react";
import type { ColumnDef } from "@tanstack/react-table";
import type { Workspace } from "@/types/api";
import { DataTable } from "@/components/primitives/DataTable";
import { StatusBadge } from "@/components/primitives/StatusBadge";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { cn } from "@/lib/utils";
import {
  MEMBER_ROLES,
  type Member,
  useAddMember,
  useCreateWorkspace,
  useMembers,
  useRemoveMember,
  useSwitchWorkspace,
  useWorkspaces,
} from "./queries";

export function Workspaces() {
  const workspaces = useWorkspaces();
  const switchWs = useSwitchWorkspace();
  const [active, setActive] = useState<string | null>(() =>
    localStorage.getItem("aap_ws"),
  );
  const [selected, setSelected] = useState<Workspace | null>(null);

  const list = workspaces.data ?? [];
  useEffect(() => {
    if (!selected && list.length) {
      setSelected(list.find((w) => w.id === active) ?? list[0]);
    }
  }, [list, selected, active]);

  return (
    <div className="space-y-6">
      <header className="flex items-start justify-between gap-4">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">Workspaces</h1>
          <p className="mt-1 text-sm text-muted-foreground">
            Workspaces in your organization and their members.
          </p>
        </div>
        <NewWorkspaceDialog />
      </header>

      {workspaces.isLoading ? (
        <Skeleton className="h-96 rounded-xl" />
      ) : workspaces.isError ? (
        <div className="py-24 text-center text-sm text-muted-foreground">
          Couldn’t load workspaces. Check that the control plane is reachable.
        </div>
      ) : list.length === 0 ? (
        <div className="py-24 text-center text-sm text-muted-foreground">
          No workspaces yet — create one.
        </div>
      ) : (
        <>
          <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
            {list.map((w) => (
              <Card
                key={w.id}
                onClick={() => setSelected(w)}
                className={cn(
                  "cursor-pointer gap-3 transition-colors hover:border-primary/40",
                  selected?.id === w.id && "border-primary/60",
                )}
              >
                <CardHeader>
                  <div className="flex items-center justify-between gap-2">
                    <CardTitle className="truncate">{w.name}</CardTitle>
                    {active === w.id && (
                      <StatusBadge status="active" label="active" />
                    )}
                  </div>
                  <CardDescription className="font-mono text-xs">
                    {w.slug}
                  </CardDescription>
                </CardHeader>
                <CardContent>
                  <Button
                    variant={active === w.id ? "outline" : "secondary"}
                    size="sm"
                    disabled={active === w.id || switchWs.isPending}
                    onClick={(e) => {
                      e.stopPropagation();
                      switchWs.mutate(w.id, {
                        onSuccess: () => setActive(w.id),
                      });
                    }}
                  >
                    {active === w.id ? (
                      <>
                        <Check className="size-4" /> Active
                      </>
                    ) : (
                      "Switch"
                    )}
                  </Button>
                </CardContent>
              </Card>
            ))}
          </div>

          {selected && <MembersSection workspace={selected} />}
        </>
      )}
    </div>
  );
}

function NewWorkspaceDialog() {
  const create = useCreateWorkspace();
  const [open, setOpen] = useState(false);
  const [name, setName] = useState("");

  const submit = () => {
    if (!name.trim()) return;
    create.mutate(name.trim(), {
      onSuccess: () => {
        setName("");
        setOpen(false);
      },
    });
  };

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button>
          <Plus className="size-4" /> New workspace
        </Button>
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>New workspace</DialogTitle>
          <DialogDescription>
            A workspace groups agents, secrets, and members under one budget.
          </DialogDescription>
        </DialogHeader>
        <div className="space-y-1.5 py-2">
          <Label htmlFor="ws_name">Name</Label>
          <Input
            id="ws_name"
            value={name}
            onChange={(e) => setName(e.target.value)}
            onKeyDown={(e) => e.key === "Enter" && submit()}
            placeholder="Growth Team"
          />
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={() => setOpen(false)}>
            Cancel
          </Button>
          <Button onClick={submit} disabled={!name.trim() || create.isPending}>
            Create
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function MembersSection({ workspace }: { workspace: Workspace }) {
  const members = useMembers(workspace.id);
  const remove = useRemoveMember(workspace.id);

  const columns: ColumnDef<Member, any>[] = [
    {
      accessorKey: "email",
      header: "Email",
      cell: ({ row }) => (
        <div>
          <div className="font-medium">{row.original.email}</div>
          {row.original.name && (
            <div className="text-xs text-muted-foreground">{row.original.name}</div>
          )}
        </div>
      ),
    },
    {
      accessorKey: "role",
      header: "Role",
      cell: ({ row }) => (
        <Badge variant="secondary" className="font-medium capitalize">
          {row.original.role}
        </Badge>
      ),
    },
    {
      id: "actions",
      header: "",
      cell: ({ row }) => (
        <div className="flex justify-end">
          <AlertDialog>
            <AlertDialogTrigger asChild>
              <Button variant="ghost" size="icon" className="text-destructive">
                <Trash2 className="size-4" />
              </Button>
            </AlertDialogTrigger>
            <AlertDialogContent>
              <AlertDialogHeader>
                <AlertDialogTitle>Remove this member?</AlertDialogTitle>
                <AlertDialogDescription>
                  Removes {row.original.email} from {workspace.name}. They lose
                  access to this workspace.
                </AlertDialogDescription>
              </AlertDialogHeader>
              <AlertDialogFooter>
                <AlertDialogCancel>Cancel</AlertDialogCancel>
                <AlertDialogAction onClick={() => remove.mutate(row.original.user_id)}>
                  Remove
                </AlertDialogAction>
              </AlertDialogFooter>
            </AlertDialogContent>
          </AlertDialog>
        </div>
      ),
    },
  ];

  return (
    <Card>
      <CardHeader>
        <div className="flex items-center justify-between gap-4">
          <div>
            <CardTitle className="flex items-center gap-2">
              <Users className="size-4" /> {workspace.name} members
            </CardTitle>
            <CardDescription>
              {members.data?.length ?? 0} member
              {(members.data?.length ?? 0) === 1 ? "" : "s"}
            </CardDescription>
          </div>
          <InviteMemberDialog wsId={workspace.id} />
        </div>
      </CardHeader>
      <CardContent>
        {members.isLoading ? (
          <Skeleton className="h-56 rounded-xl" />
        ) : members.isError ? (
          <div className="py-12 text-center text-sm text-muted-foreground">
            Couldn’t load members.
          </div>
        ) : (
          <DataTable
            columns={columns}
            data={members.data ?? []}
            filterPlaceholder="Filter members…"
            empty="No members yet."
          />
        )}
      </CardContent>
    </Card>
  );
}

function InviteMemberDialog({ wsId }: { wsId: string }) {
  const add = useAddMember(wsId);
  const [open, setOpen] = useState(false);
  const [email, setEmail] = useState("");
  const [role, setRole] = useState<string>("member");

  const submit = () => {
    if (!email.trim()) return;
    add.mutate(
      { email: email.trim(), role },
      {
        onSuccess: () => {
          setEmail("");
          setRole("member");
          setOpen(false);
        },
      },
    );
  };

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button size="sm">
          <Plus className="size-4" /> Invite member
        </Button>
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Invite member</DialogTitle>
          <DialogDescription>
            The person must already have signed up. Requires workspace admin.
          </DialogDescription>
        </DialogHeader>
        <div className="space-y-4 py-2">
          <div className="space-y-1.5">
            <Label htmlFor="member_email">Email</Label>
            <Input
              id="member_email"
              type="email"
              value={email}
              onChange={(e) => setEmail(e.target.value)}
              onKeyDown={(e) => e.key === "Enter" && submit()}
              placeholder="teammate@example.com"
            />
          </div>
          <div className="space-y-1.5">
            <Label>Role</Label>
            <Select value={role} onValueChange={setRole}>
              <SelectTrigger>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {MEMBER_ROLES.map((r) => (
                  <SelectItem key={r} value={r} className="capitalize">
                    {r}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={() => setOpen(false)}>
            Cancel
          </Button>
          <Button onClick={submit} disabled={!email.trim() || add.isPending}>
            Invite
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
