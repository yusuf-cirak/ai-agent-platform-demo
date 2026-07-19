import { useEffect, useState } from "react";
import { Plus, Trash2 } from "lucide-react";
import type { ColumnDef } from "@tanstack/react-table";
import { DataTable } from "@/components/primitives/DataTable";
import { KPICard } from "@/components/primitives/KPICard";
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
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { Progress } from "@/components/ui/progress";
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
import { usd } from "@/lib/format";
import {
  PERMISSION_MODES,
  RULE_EFFECTS,
  type PermissionRule,
  type Settings,
  useCreateRule,
  useDeleteRule,
  useGovernance,
  useSaveBudget,
  useSaveGovernance,
  useSaveLimits,
  useSystemLimits,
  useWorkspaceBudget,
} from "./queries";

const EFFECT_TONE: Record<string, string> = {
  allow: "var(--success)",
  deny: "var(--danger)",
  ask: "var(--warn)",
};

export function Governance() {
  const gov = useGovernance();

  return (
    <div className="space-y-6">
      <header>
        <h1 className="text-2xl font-semibold tracking-tight">Governance</h1>
        <p className="mt-1 text-sm text-muted-foreground">
          Budget, safety policy, permission rules, and platform limits.
        </p>
      </header>

      {gov.isLoading ? (
        <Skeleton className="h-96 rounded-xl" />
      ) : gov.isError ? (
        <div className="py-24 text-center text-sm text-muted-foreground">
          Couldn’t load governance. Check that the control plane is reachable.
        </div>
      ) : (
        <Tabs defaultValue="budget" className="space-y-4">
          <TabsList>
            <TabsTrigger value="budget">Budget</TabsTrigger>
            <TabsTrigger value="policy">Policy</TabsTrigger>
            <TabsTrigger value="rules">Permission rules</TabsTrigger>
            <TabsTrigger value="limits">System limits</TabsTrigger>
          </TabsList>

          <TabsContent value="budget">
            <BudgetSection />
          </TabsContent>
          <TabsContent value="policy">
            <PolicySection settings={gov.data!.settings} />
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

function BudgetSection() {
  const budget = useWorkspaceBudget();
  const save = useSaveBudget();
  const [value, setValue] = useState("");

  useEffect(() => {
    if (budget.data) setValue(String(budget.data.budget_usd));
  }, [budget.data]);

  if (budget.isLoading) return <Skeleton className="h-56 rounded-xl" />;

  const b = budget.data!;
  const pct = b.budget_usd > 0 ? Math.min(100, (b.spent_usd / b.budget_usd) * 100) : 0;
  const over = b.budget_usd > 0 && b.spent_usd > b.budget_usd;
  const n = Number(value);
  const invalid = value === "" || !isFinite(n) || n < 0;

  return (
    <Card>
      <CardHeader>
        <CardTitle>Workspace budget</CardTitle>
        <CardDescription>
          USD cap for this workspace. Set 0 for unlimited.
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-6">
        <div className="grid gap-4 sm:grid-cols-2">
          <KPICard
            label="Budget"
            value={b.budget_usd > 0 ? usd(b.budget_usd) : "Unlimited"}
          />
          <KPICard
            label="Spent"
            value={usd(b.spent_usd)}
            sub={b.budget_usd > 0 ? `${pct.toFixed(0)}% of budget` : undefined}
            accent={over ? "var(--danger)" : undefined}
          />
        </div>

        {b.budget_usd > 0 && (
          <Progress value={pct} className={over ? "[&>*]:bg-destructive" : undefined} />
        )}

        <div className="flex items-end gap-3">
          <div className="space-y-1.5">
            <Label htmlFor="budget">Budget (USD)</Label>
            <Input
              id="budget"
              type="number"
              min={0}
              step="0.01"
              value={value}
              onChange={(e) => setValue(e.target.value)}
              className="w-40"
            />
          </div>
          <Button
            onClick={() => save.mutate(n)}
            disabled={invalid || save.isPending}
          >
            Set budget
          </Button>
        </div>
      </CardContent>
    </Card>
  );
}

function PolicySection({ settings }: { settings: Settings }) {
  const save = useSaveGovernance();
  const [f, setF] = useState<Settings>(settings);
  useEffect(() => setF(settings), [settings]);

  const set = <K extends keyof Settings>(k: K, v: Settings[K]) =>
    setF((p) => ({ ...p, [k]: v }));

  const num = (v: string) => Math.max(0, Math.floor(Number(v) || 0));

  return (
    <Card>
      <CardHeader>
        <CardTitle>Safety policy</CardTitle>
        <CardDescription>
          Permission mode, loop prompt, ops model, and concurrency caps for this
          organization. Requires admin.
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-5">
        <div className="grid gap-5 sm:grid-cols-2">
          <div className="space-y-1.5">
            <Label>Permission mode</Label>
            <Select
              value={f.permission_mode || "auto"}
              onValueChange={(v) => set("permission_mode", v)}
            >
              <SelectTrigger>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {PERMISSION_MODES.map((m) => (
                  <SelectItem key={m} value={m}>
                    {m}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="ops_model">Ops model</Label>
            <Input
              id="ops_model"
              value={f.ops_model}
              onChange={(e) => set("ops_model", e.target.value)}
              placeholder="(platform default)"
            />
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

        <div className="space-y-1.5">
          <Label htmlFor="loop_prompt">Loop prompt</Label>
          <Textarea
            id="loop_prompt"
            value={f.loop_prompt}
            onChange={(e) => set("loop_prompt", e.target.value)}
            placeholder="Base system prompt injected into every loop container…"
            rows={5}
          />
        </div>

        <div className="flex justify-end">
          <Button onClick={() => save.mutate(f)} disabled={save.isPending}>
            Save policy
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
