import { useMemo, useRef, useState } from "react";
import type { ColumnDef } from "@tanstack/react-table";
import { Check, Github, Plus, Trash2, Upload } from "lucide-react";
import { DataTable } from "@/components/primitives/DataTable";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { Label } from "@/components/ui/label";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import {
  Card,
  CardContent,
  CardDescription,
  CardFooter,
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
import {
  useAddFromCatalog,
  useCreateSkill,
  useDeleteSkill,
  useImportSkill,
  useSkillCatalog,
  useSkills,
  useUploadSkill,
  type Skill,
  type SkillCatalogEntry,
} from "./queries";

// Distinct tones per provenance. System skills read as their own thing (undeletable).
function OriginBadge({ skill }: { skill: Skill }) {
  if (skill.is_system) return <Badge variant="secondary">System</Badge>;
  const origin = skill.origin || "custom";
  if (origin === "catalog") return <Badge variant="default">Catalog</Badge>;
  if (origin === "import") return <Badge variant="outline">Import</Badge>;
  return (
    <Badge variant="ghost" className="text-muted-foreground">
      Custom
    </Badge>
  );
}

function makeColumns(onDelete: (id: string) => void): ColumnDef<Skill, any>[] {
  return [
    {
      accessorKey: "name",
      header: "Name",
      cell: ({ row }) => <span className="font-medium">{row.original.name}</span>,
    },
    {
      accessorKey: "origin",
      header: "Origin",
      cell: ({ row }) => <OriginBadge skill={row.original} />,
    },
    {
      id: "files",
      header: "Files",
      enableSorting: false,
      cell: ({ row }) => {
        const n = Object.keys(row.original.files ?? {}).length;
        if (!n) return <span className="text-xs text-muted-foreground">—</span>;
        return (
          <Badge variant="secondary" className="font-mono text-[10px]">
            {n} file{n === 1 ? "" : "s"}
          </Badge>
        );
      },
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
  const [tab, setTab] = useState("mine");

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between">
        <h1 className="text-2xl font-semibold tracking-tight">Skills</h1>
      </div>

      <Tabs value={tab} onValueChange={setTab}>
        <TabsList>
          <TabsTrigger value="mine">My skills</TabsTrigger>
          <TabsTrigger value="catalog">Catalog</TabsTrigger>
          <TabsTrigger value="import">Import</TabsTrigger>
        </TabsList>

        <TabsContent value="mine" className="mt-6">
          <MySkills />
        </TabsContent>
        <TabsContent value="catalog" className="mt-6">
          <CatalogTab />
        </TabsContent>
        <TabsContent value="import" className="mt-6">
          <ImportTab onDone={() => setTab("mine")} />
        </TabsContent>
      </Tabs>
    </div>
  );
}

function MySkills() {
  const { data, isLoading, isError } = useSkills();
  const del = useDeleteSkill();
  const [open, setOpen] = useState(false);

  const columns = makeColumns((id) => del.mutate(id));

  return (
    <div className="space-y-4">
      <div className="flex justify-end">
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
          empty="No skills yet — create one, add from the catalog, or import."
        />
      )}

      <ComposerDialog open={open} onOpenChange={setOpen} />
    </div>
  );
}

function CatalogTab() {
  const { data, isLoading, isError } = useSkillCatalog();
  const skills = useSkills();
  const add = useAddFromCatalog();

  // Slugs already present in the workspace — used to disable "Add".
  const owned = useMemo(
    () => new Set((skills.data ?? []).map((s) => s.slug).filter(Boolean) as string[]),
    [skills.data],
  );

  if (isLoading) {
    return (
      <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
        {Array.from({ length: 6 }).map((_, i) => (
          <Skeleton key={i} className="h-48 rounded-xl" />
        ))}
      </div>
    );
  }
  if (isError)
    return (
      <p className="py-24 text-center text-sm text-muted-foreground">Couldn’t load the catalog.</p>
    );
  if (!data?.length)
    return <p className="py-24 text-center text-sm text-muted-foreground">The catalog is empty.</p>;

  return (
    <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
      {data.map((e) => (
        <CatalogCard
          key={e.slug}
          entry={e}
          owned={owned.has(e.slug)}
          pending={add.isPending && add.variables === e.slug}
          onAdd={() => add.mutate(e.slug)}
        />
      ))}
    </div>
  );
}

function CatalogCard({
  entry,
  owned,
  pending,
  onAdd,
}: {
  entry: SkillCatalogEntry;
  owned: boolean;
  pending: boolean;
  onAdd: () => void;
}) {
  return (
    <Card className="gap-3 py-4">
      <CardHeader className="px-4">
        <div className="flex items-center gap-2">
          <CardTitle className="truncate">{entry.name}</CardTitle>
          <Badge variant="secondary" className="shrink-0 text-[10px]">
            {entry.category}
          </Badge>
        </div>
        <CardDescription className="line-clamp-3">{entry.description}</CardDescription>
      </CardHeader>
      <CardContent className="px-4 text-xs text-muted-foreground">
        {entry.file_count > 0
          ? `${entry.file_count} bundled file${entry.file_count === 1 ? "" : "s"}`
          : "Prompt only"}
      </CardContent>
      <CardFooter className="px-4">
        {owned ? (
          <Button variant="outline" size="sm" disabled className="w-full">
            <Check className="size-4" /> Added
          </Button>
        ) : (
          <Button size="sm" className="w-full" onClick={onAdd} disabled={pending}>
            {pending ? "Adding…" : "Add"}
          </Button>
        )}
      </CardFooter>
    </Card>
  );
}

function ImportTab({ onDone }: { onDone: () => void }) {
  const importSkill = useImportSkill();
  const upload = useUploadSkill();
  const [source, setSource] = useState("paste");
  const [content, setContent] = useState("");
  const [url, setUrl] = useState("");
  const [file, setFile] = useState<File | null>(null);
  const fileInput = useRef<HTMLInputElement>(null);

  const submitPaste = () => {
    if (!content.trim()) return;
    importSkill.mutate({ source: "paste", content }, { onSuccess: () => { setContent(""); onDone(); } });
  };
  const submitGithub = () => {
    if (!url.trim()) return;
    importSkill.mutate({ source: "github", url: url.trim() }, { onSuccess: () => { setUrl(""); onDone(); } });
  };
  const submitUpload = () => {
    if (!file) return;
    upload.mutate(file, { onSuccess: () => { setFile(null); onDone(); } });
  };

  return (
    <Card className="mx-auto max-w-2xl">
      <CardHeader>
        <CardTitle>Import a skill</CardTitle>
        <CardDescription>
          Bring in a SKILL.md by pasting it, pulling it from GitHub, or uploading a bundle.
        </CardDescription>
      </CardHeader>
      <CardContent>
        <Tabs value={source} onValueChange={setSource}>
          <TabsList>
            <TabsTrigger value="paste">Paste</TabsTrigger>
            <TabsTrigger value="github">GitHub</TabsTrigger>
            <TabsTrigger value="upload">Upload .zip</TabsTrigger>
          </TabsList>

          <TabsContent value="paste" className="mt-4 space-y-3">
            <div className="space-y-1.5">
              <Label htmlFor="paste">SKILL.md contents</Label>
              <Textarea
                id="paste"
                value={content}
                onChange={(e) => setContent(e.target.value)}
                placeholder={"---\nname: my-skill\n---\n\n# Instructions…"}
                rows={10}
                className="font-mono text-sm"
              />
            </div>
            <div className="flex justify-end">
              <Button onClick={submitPaste} disabled={!content.trim() || importSkill.isPending}>
                {importSkill.isPending ? "Importing…" : "Import"}
              </Button>
            </div>
          </TabsContent>

          <TabsContent value="github" className="mt-4 space-y-3">
            <div className="space-y-1.5">
              <Label htmlFor="gh-url">Raw file URL</Label>
              <Input
                id="gh-url"
                value={url}
                onChange={(e) => setUrl(e.target.value)}
                placeholder="https://raw.githubusercontent.com/owner/repo/main/SKILL.md"
              />
              <p className="text-xs text-muted-foreground">
                Only <code className="font-mono">raw.githubusercontent.com</code> URLs are accepted.
              </p>
            </div>
            <div className="flex justify-end">
              <Button onClick={submitGithub} disabled={!url.trim() || importSkill.isPending}>
                <Github className="size-4" />
                {importSkill.isPending ? "Importing…" : "Import"}
              </Button>
            </div>
          </TabsContent>

          <TabsContent value="upload" className="mt-4 space-y-3">
            <div className="space-y-1.5">
              <Label>Skill bundle (.zip)</Label>
              <div className="flex items-center gap-3">
                <Button
                  type="button"
                  variant="outline"
                  onClick={() => fileInput.current?.click()}
                  disabled={upload.isPending}
                >
                  <Upload className="size-4" /> Choose file
                </Button>
                <span className="truncate text-sm text-muted-foreground">
                  {file ? file.name : "A .zip containing SKILL.md and its files."}
                </span>
                <input
                  ref={fileInput}
                  type="file"
                  accept=".zip"
                  hidden
                  onChange={(e) => {
                    setFile(e.target.files?.[0] ?? null);
                    e.target.value = "";
                  }}
                />
              </div>
            </div>
            <div className="flex justify-end">
              <Button onClick={submitUpload} disabled={!file || upload.isPending}>
                {upload.isPending ? "Uploading…" : "Upload"}
              </Button>
            </div>
          </TabsContent>
        </Tabs>
      </CardContent>
    </Card>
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
