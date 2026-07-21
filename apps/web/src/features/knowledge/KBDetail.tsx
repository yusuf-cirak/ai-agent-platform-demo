import { useEffect, useMemo, useRef, useState } from "react";
import { Link, useParams } from "react-router-dom";
import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";
import {
  ArrowLeft,
  Eye,
  FileText,
  Network,
  Pencil,
  Plus,
  Search,
  Trash2,
  Upload,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { Skeleton } from "@/components/ui/skeleton";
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
import { cn } from "@/lib/utils";
import { KBGraphView } from "./KBGraphView";
import {
  useDeleteFile,
  useKBFile,
  useKBFiles,
  useKBGraph,
  useKBs,
  useKBSearch,
  useUpload,
  useUpsertFile,
  type KFile,
  type KHit,
} from "./queries";

// [[wikilink|alias]] / [[wikilink]] -> markdown links with a wiki: scheme the renderer intercepts.
function preprocessWikilinks(md: string): string {
  return md.replace(/\[\[([^\]|#]+)(?:#[^\]|]*)?(?:\|([^\]]+))?\]\]/g, (_m, target, alias) => {
    const t = String(target).trim();
    return `[${(alias ?? t).trim()}](wiki:${encodeURIComponent(t)})`;
  });
}

// Resolve a wikilink target to an existing file path (exact, +.md, or basename).
function resolveTarget(target: string, files: KFile[]): string | undefined {
  const base = (p: string) => (p.includes("/") ? p.slice(p.lastIndexOf("/") + 1) : p);
  const noExt = (p: string) => p.replace(/\.md$/i, "").toLowerCase();
  const exact = files.find((f) => f.path === target || f.path === target + ".md");
  if (exact) return exact.path;
  const byBase = files.find((f) => noExt(base(f.path)) === noExt(base(target)));
  return byBase?.path;
}

export function KBDetail() {
  const { id = "" } = useParams();
  const kbs = useKBs();
  const kb = kbs.data?.find((k) => k.id === id);
  const files = useKBFiles(id);
  const graph = useKBGraph(id);

  const [view, setView] = useState<"wiki" | "graph">("wiki");
  const [path, setPath] = useState<string | null>(null);
  const [editing, setEditing] = useState(false);

  // Default to the first file once loaded.
  useEffect(() => {
    if (!path && files.data?.length) setPath(files.data[0].path);
  }, [files.data, path]);

  const openFile = (p: string) => {
    setPath(p);
    setEditing(false);
    setView("wiki");
  };

  return (
    <div className="flex h-[calc(100vh-8rem)] flex-col gap-4">
      <div className="flex items-center justify-between">
        <div className="flex items-center gap-3">
          <Button asChild variant="ghost" size="sm" className="h-8 px-2">
            <Link to="/knowledge">
              <ArrowLeft className="size-4" />
            </Link>
          </Button>
          <div>
            <h1 className="text-xl font-semibold tracking-tight">{kb?.name ?? "Knowledge base"}</h1>
            <p className="text-xs text-muted-foreground">
              {files.data?.length ?? 0} file{files.data?.length === 1 ? "" : "s"} · {kb?.chunks ?? 0}{" "}
              chunks
            </p>
          </div>
        </div>
        <div className="flex rounded-lg border p-0.5">
          <button
            onClick={() => setView("wiki")}
            className={cn(
              "flex items-center gap-1.5 rounded-md px-3 py-1.5 text-sm",
              view === "wiki" ? "bg-muted font-medium" : "text-muted-foreground",
            )}
          >
            <FileText className="size-4" /> Wiki
          </button>
          <button
            onClick={() => setView("graph")}
            className={cn(
              "flex items-center gap-1.5 rounded-md px-3 py-1.5 text-sm",
              view === "graph" ? "bg-muted font-medium" : "text-muted-foreground",
            )}
          >
            <Network className="size-4" /> Graph
          </button>
        </div>
      </div>

      {view === "graph" ? (
        <div className="min-h-0 flex-1 rounded-xl border bg-card/40">
          {graph.isLoading ? (
            <Skeleton className="h-full w-full rounded-xl" />
          ) : (
            <KBGraphView graph={graph.data ?? { nodes: [], edges: [] }} onOpen={openFile} />
          )}
        </div>
      ) : (
        <div className="grid min-h-0 flex-1 grid-cols-[260px_1fr] gap-4">
          <FilePane
            kbId={id}
            files={files.data ?? []}
            loading={files.isLoading}
            active={path}
            onOpen={openFile}
          />
          <FileView
            kbId={id}
            path={path}
            files={files.data ?? []}
            editing={editing}
            setEditing={setEditing}
            onOpenWiki={openFile}
            onDeleted={() => setPath(null)}
          />
        </div>
      )}
    </div>
  );
}

function FilePane({
  kbId,
  files,
  loading,
  active,
  onOpen,
}: {
  kbId: string;
  files: KFile[];
  loading: boolean;
  active: string | null;
  onOpen: (p: string) => void;
}) {
  const [q, setQ] = useState("");
  const [hits, setHits] = useState<KHit[] | null>(null);
  const [newOpen, setNewOpen] = useState(false);
  const search = useKBSearch();
  const upload = useUpload(kbId);
  const fileInput = useRef<HTMLInputElement>(null);

  const runSearch = () => {
    if (!q.trim()) {
      setHits(null);
      return;
    }
    search.mutate({ query: q.trim(), kb_ids: [kbId] }, { onSuccess: (h) => setHits(h) });
  };

  return (
    <div className="flex min-h-0 flex-col rounded-xl border bg-card/40">
      <div className="flex items-center gap-1.5 border-b p-2">
        <div className="relative flex-1">
          <Search className="pointer-events-none absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-muted-foreground" />
          <Input
            value={q}
            onChange={(e) => setQ(e.target.value)}
            onKeyDown={(e) => e.key === "Enter" && runSearch()}
            placeholder="Search…"
            className="h-8 pl-8 text-sm"
          />
        </div>
        <Button
          variant="ghost"
          size="sm"
          className="h-8 px-2"
          title="Upload .md or .zip"
          onClick={() => fileInput.current?.click()}
          disabled={upload.isPending}
        >
          <Upload className="size-4" />
        </Button>
        <Button variant="ghost" size="sm" className="h-8 px-2" title="New file" onClick={() => setNewOpen(true)}>
          <Plus className="size-4" />
        </Button>
        <input
          ref={fileInput}
          type="file"
          multiple
          accept=".md,.zip"
          hidden
          onChange={(e) => {
            if (e.target.files?.length) upload.mutate(e.target.files);
            e.target.value = "";
          }}
        />
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto p-1.5">
        {hits ? (
          <div className="space-y-1">
            <div className="flex items-center justify-between px-1.5 py-1 text-xs text-muted-foreground">
              <span>{hits.length} result{hits.length === 1 ? "" : "s"}</span>
              <button className="hover:text-foreground" onClick={() => { setHits(null); setQ(""); }}>
                clear
              </button>
            </div>
            {hits.length === 0 && (
              <p className="px-1.5 py-2 text-xs text-muted-foreground">No matches.</p>
            )}
            {hits.map((h, i) => (
              <button
                key={i}
                onClick={() => onOpen(h.path)}
                className="block w-full rounded-md px-2 py-1.5 text-left hover:bg-muted"
              >
                <div className="truncate text-sm font-medium">{h.path}</div>
                {h.heading && <div className="truncate text-xs text-muted-foreground">{h.heading}</div>}
              </button>
            ))}
          </div>
        ) : loading ? (
          <div className="space-y-1.5 p-1.5">
            {Array.from({ length: 5 }).map((_, i) => (
              <Skeleton key={i} className="h-7 rounded-md" />
            ))}
          </div>
        ) : files.length === 0 ? (
          <p className="px-2 py-6 text-center text-xs text-muted-foreground">
            No files — create one or upload markdown.
          </p>
        ) : (
          files.map((f) => (
            <button
              key={f.path}
              onClick={() => onOpen(f.path)}
              className={cn(
                "flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-sm hover:bg-muted",
                active === f.path && "bg-muted font-medium",
              )}
            >
              <FileText className="size-3.5 shrink-0 text-muted-foreground" />
              <span className="truncate">{f.path}</span>
            </button>
          ))
        )}
      </div>

      <NewFileDialog kbId={kbId} open={newOpen} onOpenChange={setNewOpen} onCreated={onOpen} />
    </div>
  );
}

function FileView({
  kbId,
  path,
  files,
  editing,
  setEditing,
  onOpenWiki,
  onDeleted,
}: {
  kbId: string;
  path: string | null;
  files: KFile[];
  editing: boolean;
  setEditing: (v: boolean) => void;
  onOpenWiki: (p: string) => void;
  onDeleted: () => void;
}) {
  const file = useKBFile(kbId, path ?? undefined);
  const upsert = useUpsertFile(kbId);
  const del = useDeleteFile(kbId);
  const [draft, setDraft] = useState("");

  const content = file.data?.content ?? "";
  useEffect(() => {
    setDraft(content);
  }, [content, path]);

  const rendered = useMemo(() => preprocessWikilinks(content), [content]);

  if (!path) {
    return (
      <div className="grid place-items-center rounded-xl border bg-card/40 text-sm text-muted-foreground">
        Select a file, or create one to start writing.
      </div>
    );
  }

  return (
    <div className="flex min-h-0 flex-col rounded-xl border bg-card/40">
      <div className="flex items-center justify-between border-b p-2">
        <div className="flex items-center gap-2 truncate px-1 text-sm font-medium">
          <FileText className="size-4 shrink-0 text-muted-foreground" />
          <span className="truncate">{path}</span>
        </div>
        <div className="flex items-center gap-1.5">
          <Button variant="ghost" size="sm" className="h-8 px-2" onClick={() => setEditing(!editing)}>
            {editing ? <Eye className="size-4" /> : <Pencil className="size-4" />}
            <span className="ml-1 text-xs">{editing ? "View" : "Edit"}</span>
          </Button>
          {editing && (
            <Button
              size="sm"
              className="h-8"
              disabled={upsert.isPending || draft === content}
              onClick={() =>
                upsert.mutate({ path, content: draft }, { onSuccess: () => setEditing(false) })
              }
            >
              {upsert.isPending ? "Saving…" : "Save"}
            </Button>
          )}
          <AlertDialog>
            <AlertDialogTrigger asChild>
              <Button variant="ghost" size="sm" className="h-8 px-2 text-destructive">
                <Trash2 className="size-4" />
              </Button>
            </AlertDialogTrigger>
            <AlertDialogContent>
              <AlertDialogHeader>
                <AlertDialogTitle>Delete this file?</AlertDialogTitle>
                <AlertDialogDescription>
                  This permanently removes “{path}” and its embeddings. This can’t be undone.
                </AlertDialogDescription>
              </AlertDialogHeader>
              <AlertDialogFooter>
                <AlertDialogCancel>Cancel</AlertDialogCancel>
                <AlertDialogAction onClick={() => del.mutate(path, { onSuccess: onDeleted })}>
                  Delete
                </AlertDialogAction>
              </AlertDialogFooter>
            </AlertDialogContent>
          </AlertDialog>
        </div>
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto">
        {file.isLoading ? (
          <div className="space-y-3 p-6">
            <Skeleton className="h-6 w-1/3" />
            <Skeleton className="h-4 w-full" />
            <Skeleton className="h-4 w-5/6" />
          </div>
        ) : editing ? (
          <Textarea
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            className="h-full resize-none rounded-none border-0 font-mono text-sm focus-visible:ring-0"
            placeholder="# Markdown… link notes with [[other-file]]"
          />
        ) : (
          <div className="p-6">
            <Markdown source={rendered} files={files} onOpenWiki={onOpenWiki} />
          </div>
        )}
      </div>
    </div>
  );
}

// Minimal markdown styling (no typography plugin) + wiki: link interception.
function Markdown({
  source,
  files,
  onOpenWiki,
}: {
  source: string;
  files: KFile[];
  onOpenWiki: (p: string) => void;
}) {
  return (
    <div className="space-y-3 break-words text-sm leading-relaxed">
      <ReactMarkdown
        remarkPlugins={[remarkGfm]}
        components={{
          h1: ({ children }) => <h1 className="mt-2 text-2xl font-semibold">{children}</h1>,
          h2: ({ children }) => <h2 className="mt-4 text-xl font-semibold">{children}</h2>,
          h3: ({ children }) => <h3 className="mt-3 text-lg font-semibold">{children}</h3>,
          p: ({ children }) => <p className="text-foreground/90">{children}</p>,
          ul: ({ children }) => <ul className="ml-5 list-disc space-y-1">{children}</ul>,
          ol: ({ children }) => <ol className="ml-5 list-decimal space-y-1">{children}</ol>,
          code: ({ children }) => (
            <code className="rounded bg-muted px-1 py-0.5 font-mono text-[0.85em] break-words">{children}</code>
          ),
          pre: ({ children }) => (
            <pre className="overflow-x-auto rounded-lg bg-muted p-3 font-mono text-xs">{children}</pre>
          ),
          blockquote: ({ children }) => (
            <blockquote className="border-l-2 border-border pl-3 text-muted-foreground">
              {children}
            </blockquote>
          ),
          table: ({ children }) => (
            <div className="overflow-x-auto">
              <table className="w-full border-collapse text-sm">{children}</table>
            </div>
          ),
          th: ({ children }) => <th className="border border-border px-2 py-1 text-left">{children}</th>,
          td: ({ children }) => <td className="border border-border px-2 py-1">{children}</td>,
          a: ({ href, children }) => {
            if (href?.startsWith("wiki:")) {
              const target = decodeURIComponent(href.slice(5));
              const resolved = resolveTarget(target, files);
              return (
                <button
                  onClick={() => resolved && onOpenWiki(resolved)}
                  className={cn(
                    "font-medium underline decoration-dotted underline-offset-2",
                    resolved ? "text-[var(--info)]" : "text-muted-foreground line-through",
                  )}
                  title={resolved ? `Open ${resolved}` : "Unresolved link"}
                >
                  {children}
                </button>
              );
            }
            return (
              <a
                href={href}
                target="_blank"
                rel="noreferrer"
                className="text-[var(--info)] underline underline-offset-2"
              >
                {children}
              </a>
            );
          },
        }}
      >
        {source}
      </ReactMarkdown>
    </div>
  );
}

function NewFileDialog({
  kbId,
  open,
  onOpenChange,
  onCreated,
}: {
  kbId: string;
  open: boolean;
  onOpenChange: (v: boolean) => void;
  onCreated: (p: string) => void;
}) {
  const upsert = useUpsertFile(kbId);
  const [path, setPath] = useState("");
  const [content, setContent] = useState("");

  const normalize = (p: string) => (p.toLowerCase().endsWith(".md") ? p : p + ".md");

  const submit = () => {
    const p = normalize(path.trim());
    if (!p || p === ".md") return;
    upsert.mutate(
      { path: p, content: content || `# ${path.trim().replace(/\.md$/i, "")}\n` },
      {
        onSuccess: () => {
          setPath("");
          setContent("");
          onOpenChange(false);
          onCreated(p);
        },
      },
    );
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>New file</DialogTitle>
          <DialogDescription>
            A markdown note. Link others with [[filename]]. “.md” is added if you omit it.
          </DialogDescription>
        </DialogHeader>
        <div className="space-y-4">
          <div className="space-y-1.5">
            <Label htmlFor="fpath">Path</Label>
            <Input
              id="fpath"
              value={path}
              onChange={(e) => setPath(e.target.value)}
              placeholder="e.g. guides/intro.md"
              autoFocus
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="fcontent">Content (optional)</Label>
            <Textarea
              id="fcontent"
              value={content}
              onChange={(e) => setContent(e.target.value)}
              placeholder="# Title…"
              rows={5}
              className="font-mono text-sm"
            />
          </div>
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          <Button onClick={submit} disabled={!path.trim() || upsert.isPending}>
            {upsert.isPending ? "Creating…" : "Create file"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
