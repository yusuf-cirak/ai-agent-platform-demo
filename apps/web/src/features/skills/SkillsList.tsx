import { useState } from "react";
import type { ColumnDef } from "@tanstack/react-table";
import { Plus, Trash2 } from "lucide-react";
import { DataTable } from "@/components/primitives/DataTable";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { Label } from "@/components/ui/label";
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
import { useSkills, useCreateSkill, useDeleteSkill, type Skill } from "./queries";

function makeColumns(onDelete: (id: string) => void): ColumnDef<Skill, any>[] {
  return [
    {
      accessorKey: "name",
      header: "Name",
      cell: ({ row }) => <span className="font-medium">{row.original.name}</span>,
    },
    {
      accessorKey: "is_system",
      header: "Kind",
      cell: ({ getValue }) =>
        getValue() ? (
          <Badge variant="secondary">System</Badge>
        ) : (
          <Badge variant="ghost" className="text-muted-foreground">
            Custom
          </Badge>
        ),
    },
    {
      accessorKey: "prompt",
      header: "Prompt",
      enableSorting: false,
      cell: ({ getValue }) => (
        <span className="line-clamp-2 max-w-md text-sm text-muted-foreground">
          {String(getValue() ?? "")}
        </span>
      ),
    },
    {
      id: "actions",
      header: "",
      enableSorting: false,
      cell: ({ row }) => {
        const s = row.original;
        if (s.is_system) return null; // system skills can't be deleted
        return (
          <AlertDialog>
            <AlertDialogTrigger asChild>
              <Button variant="ghost" size="sm" className="h-8 px-2 text-destructive">
                <Trash2 className="size-4" />
              </Button>
            </AlertDialogTrigger>
            <AlertDialogContent>
              <AlertDialogHeader>
                <AlertDialogTitle>Delete this skill?</AlertDialogTitle>
                <AlertDialogDescription>
                  This permanently removes “{s.name}”. Agents bound to it lose the capability. This
                  can’t be undone.
                </AlertDialogDescription>
              </AlertDialogHeader>
              <AlertDialogFooter>
                <AlertDialogCancel>Cancel</AlertDialogCancel>
                <AlertDialogAction onClick={() => onDelete(s.id)}>Delete</AlertDialogAction>
              </AlertDialogFooter>
            </AlertDialogContent>
          </AlertDialog>
        );
      },
    },
  ];
}

export function SkillsList() {
  const { data, isLoading, isError } = useSkills();
  const del = useDeleteSkill();
  const [open, setOpen] = useState(false);

  const columns = makeColumns((id) => del.mutate(id));

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between">
        <h1 className="text-2xl font-semibold tracking-tight">Skills</h1>
        <Button onClick={() => setOpen(true)}>
          <Plus className="size-4" /> New skill
        </Button>
      </div>

      {isLoading ? (
        <Skeleton className="h-96 rounded-xl" />
      ) : isError ? (
        <div className="py-24 text-center text-sm text-muted-foreground">
          Couldn’t load skills. Check that the control plane is reachable.
        </div>
      ) : (
        <DataTable
          columns={columns}
          data={data ?? []}
          filterPlaceholder="Filter skills…"
          empty="No skills yet — create one to package a reusable prompt."
        />
      )}

      <ComposerDialog open={open} onOpenChange={setOpen} />
    </div>
  );
}

function ComposerDialog({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (v: boolean) => void;
}) {
  const create = useCreateSkill();
  const [name, setName] = useState("");
  const [prompt, setPrompt] = useState("");

  const submit = () => {
    if (!name.trim() || !prompt.trim()) return;
    create.mutate(
      { name: name.trim(), prompt: prompt.trim() },
      {
        onSuccess: () => {
          setName("");
          setPrompt("");
          onOpenChange(false);
        },
      },
    );
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>New skill</DialogTitle>
          <DialogDescription>
            A skill is a named prompt fragment you can bind to any agent.
          </DialogDescription>
        </DialogHeader>

        <div className="space-y-4">
          <div className="space-y-1.5">
            <Label htmlFor="name">Name</Label>
            <Input
              id="name"
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="e.g. Cite sources"
              autoFocus
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="prompt">Prompt</Label>
            <Textarea
              id="prompt"
              value={prompt}
              onChange={(e) => setPrompt(e.target.value)}
              placeholder="The instruction this skill injects…"
              rows={5}
            />
          </div>
        </div>

        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          <Button onClick={submit} disabled={!name.trim() || !prompt.trim() || create.isPending}>
            {create.isPending ? "Creating…" : "Create skill"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
