import { useState } from "react";
import { Info } from "lucide-react";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import type { CatalogEntry } from "@/types/api";
import { useAddConnector, type AddConnectorBody } from "./queries";

// An app entry with no params + an OAuth hint = one-click add; the token is granted later
// on the Integrations page (its provider key isn't carried on the catalog entry).
function isOAuthApp(e: CatalogEntry) {
  return e.transport === "app" && e.params.length === 0 && /oauth/i.test(e.description ?? "");
}

// --- catalog entry form: one input per param (secret => password) ---
function CatalogForm({ entry, onDone }: { entry: CatalogEntry; onDone: () => void }) {
  const add = useAddConnector();
  const [params, setParams] = useState<Record<string, string>>({});
  const oauth = isOAuthApp(entry);
  const missing = entry.params.some((p) => !params[p.key]?.trim());

  function submit() {
    add.mutate({ catalog_key: entry.key, params }, { onSuccess: onDone });
  }

  return (
    <div className="space-y-4">
      {entry.params.map((p) => (
        <div key={p.key} className="space-y-1.5">
          <Label htmlFor={p.key}>{p.label}</Label>
          <Input
            id={p.key}
            type={p.secret ? "password" : "text"}
            value={params[p.key] ?? ""}
            placeholder={p.placeholder}
            onChange={(e) => setParams((prev) => ({ ...prev, [p.key]: e.target.value }))}
          />
        </div>
      ))}

      {oauth && (
        <p className="flex items-start gap-2 rounded-md bg-muted/50 p-3 text-xs text-muted-foreground">
          <Info className="mt-0.5 size-3.5 shrink-0" />
          This app authorizes via OAuth. Add it here, then connect your account on the
          Integrations page to grant access.
        </p>
      )}
      {!oauth && entry.params.length === 0 && (
        <p className="text-sm text-muted-foreground">
          No configuration required — add it to make it available to your agents.
        </p>
      )}

      <div className="flex justify-end">
        <Button onClick={submit} disabled={missing || add.isPending}>
          {add.isPending ? "Adding…" : "Add connector"}
        </Button>
      </div>
    </div>
  );
}

// --- raw / custom MCP server (manual http | sse | stdio) ---
function CustomForm({ onDone }: { onDone: () => void }) {
  const add = useAddConnector();
  const [transport, setTransport] = useState("http");
  const [name, setName] = useState("");
  const [url, setUrl] = useState("");
  const [command, setCommand] = useState("");
  const [args, setArgs] = useState("");

  const remote = transport === "http" || transport === "sse";
  const invalid = !name.trim() || (remote ? !url.trim() : !command.trim());

  function submit() {
    const body: AddConnectorBody = remote
      ? { name: name.trim(), transport, url: url.trim() }
      : { name: name.trim(), transport, command: command.trim(), args: args.split(/\s+/).filter(Boolean) };
    add.mutate(body, { onSuccess: onDone });
  }

  return (
    <Tabs value={transport} onValueChange={setTransport} className="space-y-4">
      <TabsList>
        <TabsTrigger value="http">HTTP</TabsTrigger>
        <TabsTrigger value="sse">SSE</TabsTrigger>
        <TabsTrigger value="stdio">stdio</TabsTrigger>
      </TabsList>

      <div className="space-y-1.5">
        <Label htmlFor="c-name">Name</Label>
        <Input id="c-name" value={name} onChange={(e) => setName(e.target.value)} placeholder="my-server" />
      </div>

      <TabsContent value="http" className="space-y-1.5">
        <Label htmlFor="c-url">Server URL</Label>
        <Input id="c-url" value={url} onChange={(e) => setUrl(e.target.value)} placeholder="https://…/mcp" />
      </TabsContent>
      <TabsContent value="sse" className="space-y-1.5">
        <Label htmlFor="c-url-sse">Server URL</Label>
        <Input id="c-url-sse" value={url} onChange={(e) => setUrl(e.target.value)} placeholder="https://…/sse" />
      </TabsContent>
      <TabsContent value="stdio" className="space-y-4">
        <div className="space-y-1.5">
          <Label htmlFor="c-cmd">Command</Label>
          <Input id="c-cmd" value={command} onChange={(e) => setCommand(e.target.value)} placeholder="uvx" />
        </div>
        <div className="space-y-1.5">
          <Label htmlFor="c-args">Args</Label>
          <Input id="c-args" value={args} onChange={(e) => setArgs(e.target.value)} placeholder="mcp-server-fetch" />
        </div>
      </TabsContent>

      <div className="flex justify-end">
        <Button onClick={submit} disabled={invalid || add.isPending}>
          {add.isPending ? "Adding…" : "Add connector"}
        </Button>
      </div>
    </Tabs>
  );
}

export function ConnectorAddForm({
  entry,
  onDone,
}: {
  entry: CatalogEntry | null;
  onDone: () => void;
}) {
  return entry ? <CatalogForm entry={entry} onDone={onDone} /> : <CustomForm onDone={onDone} />;
}
