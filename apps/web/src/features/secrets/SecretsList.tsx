import { useState } from "react";
import type { ColumnDef } from "@tanstack/react-table";
import { Check, KeyRound, Plus, Trash2, X } from "lucide-react";
import { DataTable } from "@/components/primitives/DataTable";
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
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { ago } from "@/lib/format";
import {
  useCreateSecret,
  useDeleteSecret,
  useSecretAccess,
  useSecrets,
  type Secret,
  type SecretAccess,
} from "./queries";

const KINDS = ["generic", "api_key", "token", "password", "webhook", "database"];

function SecretForm({ open, onOpenChange }: { open: boolean; onOpenChange: (v: boolean) => void }) {
  const [name, setName] = useState("");
  const [kind, setKind] = useState("generic");
  const [value, setValue] = useState("");
  const create = useCreateSecret();

  function submit() {
    if (!name.trim() || !value.trim()) return;
    create.mutate(
      { name: name.trim(), kind, value },
      {
        onSuccess: () => {
          setName("");
          setKind("generic");
          setValue("");
          onOpenChange(false);
        },
      },
    );
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>New secret</DialogTitle>
          <DialogDescription>
            Stored encrypted and injected into agent runs by name. The value is never shown again.
          </DialogDescription>
        </DialogHeader>

        <div className="space-y-4 py-2">
          <div className="space-y-1.5">
            <Label htmlFor="secret-name">Name</Label>
            <Input
              id="secret-name"
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="STRIPE_API_KEY"
              className="font-mono"
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="secret-kind">Kind</Label>
            <Select value={kind} onValueChange={setKind}>
              <SelectTrigger id="secret-kind" className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {KINDS.map((k) => (
                  <SelectItem key={k} value={k}>
                    {k}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="secret-value">Value</Label>
            <Input
              id="secret-value"
              type="password"
              autoComplete="off"
              value={value}
              onChange={(e) => setValue(e.target.value)}
              placeholder="••••••••"
            />
          </div>
        </div>

        <DialogFooter className="gap-2">
          <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          <Button
            type="button"
            onClick={submit}
            disabled={!name.trim() || !value.trim() || create.isPending}
          >
            Save
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function DeleteSecretCell({ secret }: { secret: Secret }) {
  const del = useDeleteSecret();
  return (
    <AlertDialog>
      <AlertDialogTrigger asChild>
        <Button
          size="icon"
          variant="ghost"
          className="text-muted-foreground hover:text-destructive"
          onClick={(e) => e.stopPropagation()}
        >
          <Trash2 className="size-4" />
        </Button>
      </AlertDialogTrigger>
      <AlertDialogContent onClick={(e) => e.stopPropagation()}>
        <AlertDialogHeader>
          <AlertDialogTitle>Delete “{secret.name}”?</AlertDialogTitle>
          <AlertDialogDescription>
            Agents referencing this secret will fail to resolve it. This can’t be undone.
          </AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>Cancel</AlertDialogCancel>
          <AlertDialogAction onClick={() => del.mutate(secret.id)}>Delete</AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}

const secretColumns: ColumnDef<Secret, any>[] = [
  {
    accessorKey: "name",
    header: "Name",
    cell: ({ row }) => (
      <div className="flex items-center gap-3">
        <KeyRound className="size-4 text-muted-foreground" />
        <span className="truncate font-mono text-sm">{row.original.name}</span>
      </div>
    ),
  },
  {
    accessorKey: "kind",
    header: "Kind",
    cell: ({ getValue }) => (
      <Badge variant="secondary" className="font-mono text-xs">
        {String(getValue() || "generic")}
      </Badge>
    ),
  },
  {
    accessorKey: "updated_at",
    header: "Updated",
    cell: ({ getValue }) => (
      <span className="text-sm text-muted-foreground">{ago(String(getValue()))}</span>
    ),
  },
  {
    id: "actions",
    header: "",
    enableSorting: false,
    cell: ({ row }) => (
      <div className="flex justify-end">
        <DeleteSecretCell secret={row.original} />
      </div>
    ),
  },
];

const accessColumns: ColumnDef<SecretAccess, any>[] = [
  {
    accessorKey: "name",
    header: "Secret",
    cell: ({ getValue }) => <span className="font-mono text-sm">{String(getValue())}</span>,
  },
  {
    id: "used_by",
    header: "Used by",
    enableSorting: false,
    cell: ({ row }) => {
      const a = row.original;
      const ref = a.agent_id
        ? `agent ${a.agent_id.slice(0, 8)}`
        : a.session_id
          ? `session ${a.session_id.slice(0, 8)}`
          : "—";
      return <span className="font-mono text-xs text-muted-foreground">{ref}</span>;
    },
  },
  {
    accessorKey: "found",
    header: "Result",
    cell: ({ getValue }) =>
      getValue() ? (
        <span className="inline-flex items-center gap-1 text-xs text-[var(--success)]">
          <Check className="size-3.5" /> resolved
        </span>
      ) : (
        <span className="inline-flex items-center gap-1 text-xs text-[var(--danger)]">
          <X className="size-3.5" /> missing
        </span>
      ),
  },
  {
    accessorKey: "at",
    header: "When",
    cell: ({ getValue }) => (
      <span className="text-sm text-muted-foreground">{ago(String(getValue()))}</span>
    ),
  },
];

export function SecretsList() {
  const secrets = useSecrets();
  const access = useSecretAccess();
  const [open, setOpen] = useState(false);

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">Secrets</h1>
          <p className="mt-1 text-sm text-muted-foreground">
            An encrypted vault. Values are write-only — no screen or API ever reveals them.
          </p>
        </div>
        <Button onClick={() => setOpen(true)}>
          <Plus className="size-4" /> New secret
        </Button>
      </div>

      <Tabs defaultValue="vault" className="space-y-4">
        <TabsList>
          <TabsTrigger value="vault">Vault</TabsTrigger>
          <TabsTrigger value="access">Access log</TabsTrigger>
        </TabsList>

        <TabsContent value="vault">
          {secrets.isLoading ? (
            <Skeleton className="h-80 rounded-xl" />
          ) : secrets.isError ? (
            <div className="py-24 text-center text-sm text-muted-foreground">
              Couldn’t load secrets. Check that the control plane is reachable.
            </div>
          ) : (
            <DataTable
              columns={secretColumns}
              data={secrets.data ?? []}
              filterPlaceholder="Filter secrets…"
              empty="No secrets yet — add one."
            />
          )}
        </TabsContent>

        <TabsContent value="access">
          {access.isLoading ? (
            <Skeleton className="h-80 rounded-xl" />
          ) : access.isError ? (
            <div className="py-24 text-center text-sm text-muted-foreground">
              Couldn’t load the access log.
            </div>
          ) : (
            <DataTable
              columns={accessColumns}
              data={access.data ?? []}
              filterPlaceholder="Filter by secret…"
              empty="No secret accesses recorded yet."
            />
          )}
        </TabsContent>
      </Tabs>

      <SecretForm open={open} onOpenChange={setOpen} />
    </div>
  );
}
