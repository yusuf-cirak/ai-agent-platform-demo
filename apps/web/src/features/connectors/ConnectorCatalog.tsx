import { useEffect, useState } from "react";
import { ChevronLeft, SlidersHorizontal } from "lucide-react";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import type { CatalogEntry } from "@/types/api";
import { useCatalog } from "./queries";
import { ConnectorAddForm } from "./ConnectorAddForm";

// "custom" is the sentinel for the raw (manual http/sse/stdio) form.
type Selected = CatalogEntry | "custom" | null;

function CatalogGrid({
  source,
  onPick,
}: {
  source: string;
  onPick: (e: CatalogEntry) => void;
}) {
  const { data, isLoading, isError } = useCatalog(source);
  if (isLoading) return <Skeleton className="h-72 rounded-lg" />;
  if (isError)
    return (
      <p className="py-12 text-center text-sm text-muted-foreground">Couldn’t load the catalog.</p>
    );
  if (!data?.length)
    return <p className="py-12 text-center text-sm text-muted-foreground">Nothing here yet.</p>;
  return (
    <div className="grid max-h-[52vh] gap-2 overflow-y-auto pr-1 sm:grid-cols-2">
      {data.map((e) => (
        <button
          key={e.key}
          type="button"
          onClick={() => onPick(e)}
          className="flex items-start gap-3 rounded-lg border p-3 text-left transition-colors hover:border-ring hover:bg-accent/40"
        >
          <span className="text-xl leading-none">{e.icon || "🧩"}</span>
          <div className="min-w-0 flex-1">
            <div className="flex items-center gap-2">
              <span className="truncate font-medium">{e.name}</span>
              <Badge variant="secondary" className="font-mono text-[10px]">
                {e.transport}
              </Badge>
            </div>
            {e.description && (
              <p className="mt-0.5 line-clamp-2 text-xs text-muted-foreground">{e.description}</p>
            )}
          </div>
        </button>
      ))}
    </div>
  );
}

export function ConnectorCatalog({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (v: boolean) => void;
}) {
  const [source, setSource] = useState("app");
  const [selected, setSelected] = useState<Selected>(null);

  // Reset the picker each time it opens so it never reopens mid-form.
  useEffect(() => {
    if (open) {
      setSource("app");
      setSelected(null);
    }
  }, [open]);

  const inForm = selected !== null;

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[90vh] gap-0 overflow-y-auto sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            {inForm && (
              <Button variant="ghost" size="icon" className="size-6" onClick={() => setSelected(null)}>
                <ChevronLeft className="size-4" />
              </Button>
            )}
            {selected === "custom"
              ? "Custom connector"
              : selected
                ? `Add ${selected.name}`
                : "Add a connector"}
          </DialogTitle>
          <DialogDescription>
            {inForm
              ? "Provide the credentials this integration needs."
              : "Pick an integration from the catalog, or add a custom MCP server."}
          </DialogDescription>
        </DialogHeader>

        <div className="py-4">
          {inForm ? (
            <ConnectorAddForm
              entry={selected === "custom" ? null : selected}
              onDone={() => onOpenChange(false)}
            />
          ) : (
            <div className="space-y-4">
              <div className="flex items-center justify-between gap-2">
                <Tabs value={source} onValueChange={setSource}>
                  <TabsList>
                    <TabsTrigger value="app">App connectors</TabsTrigger>
                    <TabsTrigger value="remote">Remote MCP</TabsTrigger>
                    <TabsTrigger value="registry">Registry</TabsTrigger>
                  </TabsList>
                </Tabs>
                <Button variant="outline" size="sm" onClick={() => setSelected("custom")}>
                  <SlidersHorizontal className="size-3.5" /> Custom
                </Button>
              </div>
              <CatalogGrid source={source} onPick={setSelected} />
            </div>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}
