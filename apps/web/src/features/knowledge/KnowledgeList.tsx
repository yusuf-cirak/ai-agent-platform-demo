import { useState } from "react";
import { useNavigate } from "react-router-dom";
import type { ColumnDef } from "@tanstack/react-table";
import { Plus, Sparkles, Trash2 } from "lucide-react";
import { DataTable } from "@/components/primitives/DataTable";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Badge } from "@/components/ui/badge";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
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
import { useKBs, useCreateKB, useDeleteKB, type KB } from "./queries";

function DeleteKBCell({ kb }: { kb: KB }) {
  const del = useDeleteKB();
  const managed = kb.managed_by === "ai";
  return (
    <AlertDialog>
      <AlertDialogTrigger asChild>
        <Button
          size="icon"
          variant="ghost"
          className="text-muted-foreground hover:text-destructive"
          onClick={(e) => e.stopPropagation()}
          aria-label="Delete knowledge base"
        >
          <Trash2 className="size-4" />
        </Button>
      </AlertDialogTrigger>
      <AlertDialogContent onClick={(e) => e.stopPropagation()}>
        <AlertDialogHeader>
          <AlertDialogTitle>Delete “{kb.name}”?</AlertDialogTitle>
          <AlertDialogDescription>
            {managed
              ? "This knowledge base is maintained by an agent. Deleting it removes all its files and embeddings. This can’t be undone."
              : "This removes all its files and embeddings. This can’t be undone."}
          </AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>Cancel</AlertDialogCancel>
          <AlertDialogAction onClick={() => del.mutate(kb.id)}>Delete</AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}

const columns: ColumnDef<KB, any>[] = [
  {
    accessorKey: "name",
    header: "Name",
    cell: ({ row }) => (
      <div className="flex items-center gap-2">
        <span className="font-medium">{row.original.name}</span>
        {row.original.managed_by === "ai" && (
          <Badge
            variant="ghost"
            className="gap-1 text-xs"
            style={{
              background: "color-mix(in oklab, var(--info) 15%, transparent)",
              color: "var(--info)",
            }}
          >
            <Sparkles className="size-3" /> AI-managed
          </Badge>
        )}
      </div>
    ),
  },
  {
    accessorKey: "chunks",
    header: "Chunks",
    cell: ({ row }) => (
      <Badge variant="secondary" className="font-mono">
        {row.original.chunks}
      </Badge>
    ),
  },
  {
    id: "actions",
    header: "",
    enableSorting: false,
    cell: ({ row }) => (
      <div className="flex justify-end">
        <DeleteKBCell kb={row.original} />
      </div>
    ),
  },
];

export function KnowledgeList() {
  const { data, isLoading, isError } = useKBs();
  const nav = useNavigate();
  const [open, setOpen] = useState(false);

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">Knowledge</h1>
          <p className="text-sm text-muted-foreground">
            Markdown wikis with Obsidian-style links and vector search.
          </p>
        </div>
        <Button onClick={() => setOpen(true)}>
          <Plus className="size-4" /> New KB
        </Button>
      </div>

      {isLoading ? (
        <Skeleton className="h-96 rounded-xl" />
      ) : isError ? (
        <div className="py-24 text-center text-sm text-muted-foreground">
          Couldn’t load knowledge bases. Check that the control plane is reachable.
        </div>
      ) : (
        <DataTable
          columns={columns}
          data={data ?? []}
          filterPlaceholder="Filter knowledge bases…"
          empty="No knowledge bases yet — create one to start a wiki."
          onRowClick={(kb) => nav(`/knowledge/${kb.id}`)}
        />
      )}

      <CreateDialog open={open} onOpenChange={setOpen} />
    </div>
  );
}

function CreateDialog({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (v: boolean) => void;
}) {
  const create = useCreateKB();
  const nav = useNavigate();
  const [name, setName] = useState("");

  const submit = () => {
    if (!name.trim()) return;
    create.mutate(name.trim(), {
      onSuccess: (d) => {
        setName("");
        onOpenChange(false);
        if (d?.id) nav(`/knowledge/${d.id}`);
      },
    });
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>New knowledge base</DialogTitle>
          <DialogDescription>A container for markdown wiki files and their embeddings.</DialogDescription>
        </DialogHeader>
        <div className="space-y-1.5">
          <Label htmlFor="kb-name">Name</Label>
          <Input
            id="kb-name"
            value={name}
            onChange={(e) => setName(e.target.value)}
            onKeyDown={(e) => e.key === "Enter" && submit()}
            placeholder="e.g. Product docs"
            autoFocus
          />
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          <Button onClick={submit} disabled={!name.trim() || create.isPending}>
            {create.isPending ? "Creating…" : "Create"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
