import { useEffect, useState } from "react";
import { Plus, Trash2 } from "lucide-react";
import type { ColumnDef } from "@tanstack/react-table";
import { DataTable } from "@/components/primitives/DataTable";
import { ModelLogo } from "@/components/primitives/ModelLogo";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectLabel,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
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
import { useModels } from "@/features/agents/queries";
import {
  RULE_EFFECTS,
  type PermissionRule,
  type Settings,
  useCreateRule,
  useDeleteRule,
  useGovernance,
  useSaveGovernance,
  useSaveLimits,
  useSystemLimits,
} from "@/features/governance/queries";

// Radix Select forbids "" as an item value — the sentinel stands in for "platform default".
const DEFAULT_MODEL = "__default";

const EFFECT_TONE: Record<string, string> = {
  allow: "var(--success)",
  deny: "var(--danger)",
  ask: "var(--warn)",
};

export function Admin() {
  const gov = useGovernance();

  return (
    <div className="space-y-6">
      <header>
        <h1 className="text-2xl font-semibold tracking-tight">Admin</h1>
        <p className="mt-1 text-sm text-muted-foreground">
          Operations model, concurrency, permission rules, and platform limits.
        </p>
      </header>

      {gov.isLoading ? (
        <Skeleton className="h-96 rounded-xl" />
      ) : gov.isError ? (
        <div className="py-24 text-center text-sm text-muted-foreground">
          Couldn’t load admin settings. Check that the control plane is reachable.
        </div>
      ) : (
        <Tabs defaultValue="ops" className="space-y-4">
          <TabsList>
            <TabsTrigger value="ops">Ops</TabsTrigger>
            <TabsTrigger value="rules">Permission rules</TabsTrigger>
            <TabsTrigger value="limits">System limits</TabsTrigger>
          </TabsList>

          <TabsContent value="ops">
            <OpsSection settings={gov.data!.settings} />
          </TabsContent>
          <TabsContent value="rules">
            <RulesSection rules={gov.data!.rules ?? []} />
          </TabsContent>
          <TabsContent value="limits">
            <LimitsSection />
          </TabsContent>
        </Tabs>
      )}
    </div>
  );
}

function OpsSection({ settings }: { settings: Settings }) {
  const save = useSaveGovernance();
  const modelGroups = useModels().data ?? [];
  const [f, setF] = useState<Settings>(settings);
  useEffect(() => setF(settings), [settings]);

  const set = <K extends keyof Settings>(k: K, v: Settings[K]) =>
    setF((p) => ({ ...p, [k]: v }));

  const num = (v: string) => Math.max(0, Math.floor(Number(v) || 0));

  return (
    <Card>
      <CardHeader>
        <CardTitle>Ops</CardTitle>
        <CardDescription>
          Operations model and concurrency caps for this organization. Requires
          admin.
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-5">
        <div className="grid gap-5 sm:grid-cols-2">
          <div className="space-y-1.5">
            <Label>Ops model</Label>
            <Select
              value={f.ops_model || DEFAULT_MODEL}
              onValueChange={(v) => set("ops_model", v === DEFAULT_MODEL ? "" : v)}
            >
              <SelectTrigger>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value={DEFAULT_MODEL}>(default)</SelectItem>
                {modelGroups.map((mg) => (
                  <SelectGroup key={mg.provider}>
                    <SelectLabel className="flex items-center gap-2">
                      <ModelLogo provider={mg.provider} className="size-5 text-[0.6rem]" />
                      {mg.label}
                    </SelectLabel>
                    {mg.models.map((m) => (
                      <SelectItem key={m.id} value={m.id}>
                        {m.name}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                ))}
              </SelectContent>
            </Select>
            {modelGroups.length === 0 && (
              <p className="text-xs text-muted-foreground">
                No provider keys configured — the platform default model is used.
              </p>
            )}
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="max_workers">Max concurrent sessions</Label>
            <Input
              id="max_workers"
              type="number"
              min={0}
              value={f.max_workers}
              onChange={(e) => set("max_workers", num(e.target.value))}
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="max_loops">Max concurrent loops</Label>
            <Input
              id="max_loops"
              type="number"
              min={0}
              value={f.max_loops}
              onChange={(e) => set("max_loops", num(e.target.value))}
            />
          </div>
        </div>

        <div className="flex justify-end">
          <Button onClick={() => save.mutate(f)} disabled={save.isPending}>
            Save ops
          </Button>
        </div>
      </CardContent>
    </Card>
  );
}

function RulesSection({ rules }: { rules: PermissionRule[] }) {
  const create = useCreateRule();
  const del = useDeleteRule();
  const [pattern, setPattern] = useState("");
  const [effect, setEffect] = useState<string>("allow");

  const columns: ColumnDef<PermissionRule, any>[] = [
    {
      accessorKey: "pattern",
      header: "Pattern",
      cell: ({ row }) => (
        <span className="font-mono text-sm">{row.original.pattern}</span>
      ),
    },
    {
      accessorKey: "effect",
      header: "Effect",
      cell: ({ row }) => {
        const c = EFFECT_TONE[row.original.effect] ?? "var(--muted-foreground)";
        return (
          <Badge
            variant="ghost"
            className="font-medium"
            style={{
              background: `color-mix(in oklab, ${c} 15%, transparent)`,
              color: c,
            }}
          >
            {row.original.effect}
          </Badge>
        );
      },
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
                <AlertDialogTitle>Remove this rule?</AlertDialogTitle>
                <AlertDialogDescription>
                  Removes <span className="font-mono">{row.original.pattern}</span>{" "}
                  ({row.original.effect}). This can’t be undone.
                </AlertDialogDescription>
              </AlertDialogHeader>
              <AlertDialogFooter>
                <AlertDialogCancel>Cancel</AlertDialogCancel>
                <AlertDialogAction onClick={() => del.mutate(row.original.id)}>
                  Remove
                </AlertDialogAction>
              </AlertDialogFooter>
            </AlertDialogContent>
          </AlertDialog>
        </div>
      ),
    },
  ];

  const add = () => {
    if (!pattern.trim()) return;
    create.mutate(
      { pattern: pattern.trim(), effect },
      { onSuccess: () => setPattern("") },
    );
  };

  return (
    <Card>
      <CardHeader>
        <CardTitle>Permission rules</CardTitle>
        <CardDescription>
          Glob rules matched against tool names (e.g. <code>conn_*</code>).
          Requires admin.
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        <div className="flex items-end gap-3">
          <div className="flex-1 space-y-1.5">
            <Label htmlFor="pattern">Pattern</Label>
            <Input
              id="pattern"
              value={pattern}
              onChange={(e) => setPattern(e.target.value)}
              onKeyDown={(e) => e.key === "Enter" && add()}
              placeholder="conn_*"
              className="font-mono"
            />
          </div>
          <div className="space-y-1.5">
            <Label>Effect</Label>
            <Select value={effect} onValueChange={setEffect}>
              <SelectTrigger className="w-32">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {RULE_EFFECTS.map((e) => (
                  <SelectItem key={e} value={e}>
                    {e}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <Button onClick={add} disabled={!pattern.trim() || create.isPending}>
            <Plus className="size-4" /> Add rule
          </Button>
        </div>

        <DataTable
          columns={columns}
          data={rules}
          filter={false}
          pageSize={0}
          empty="No permission rules — the default policy applies."
        />
      </CardContent>
    </Card>
  );
}

function LimitsSection() {
  const limits = useSystemLimits();
  const save = useSaveLimits();
  const [maxWorkers, setMaxWorkers] = useState(0);
  const [maxLoops, setMaxLoops] = useState(0);

  useEffect(() => {
    if (limits.data) {
      setMaxWorkers(limits.data.max_workers);
      setMaxLoops(limits.data.max_loops);
    }
  }, [limits.data]);

  if (limits.isLoading) return <Skeleton className="h-56 rounded-xl" />;

  const num = (v: string) => Math.max(0, Math.floor(Number(v) || 0));

  return (
    <Card>
      <CardHeader>
        <CardTitle>System limits</CardTitle>
        <CardDescription>
          Platform-wide caps across every tenant (0 = unlimited). Ops-managed:
          writable only when the server enables it, and only by an owner.
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-5">
        <div className="grid gap-5 sm:grid-cols-2">
          <div className="space-y-1.5">
            <Label htmlFor="sys_workers">Max workers</Label>
            <Input
              id="sys_workers"
              type="number"
              min={0}
              value={maxWorkers}
              onChange={(e) => setMaxWorkers(num(e.target.value))}
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="sys_loops">Max loops</Label>
            <Input
              id="sys_loops"
              type="number"
              min={0}
              value={maxLoops}
              onChange={(e) => setMaxLoops(num(e.target.value))}
            />
          </div>
        </div>
        <div className="flex justify-end">
          <Button
            onClick={() => save.mutate({ max_workers: maxWorkers, max_loops: maxLoops })}
            disabled={save.isPending}
          >
            Save limits
          </Button>
        </div>
      </CardContent>
    </Card>
  );
}
