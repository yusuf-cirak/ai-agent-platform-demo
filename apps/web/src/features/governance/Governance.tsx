import { useEffect, useState } from "react";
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
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { Progress } from "@/components/ui/progress";
import { Skeleton } from "@/components/ui/skeleton";
import { usd } from "@/lib/format";
import {
  PERMISSION_MODES,
  type Settings,
  useGovernance,
  useSaveBudget,
  useSaveGovernance,
  useWorkspaceBudget,
} from "./queries";

export function Governance() {
  const gov = useGovernance();

  return (
    <div className="space-y-6">
      <header>
        <h1 className="text-2xl font-semibold tracking-tight">Governance</h1>
        <p className="mt-1 text-sm text-muted-foreground">
          Workspace budget and safety policy.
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
          </TabsList>

          <TabsContent value="budget">
            <BudgetSection />
          </TabsContent>
          <TabsContent value="policy">
            <PolicySection settings={gov.data!.settings} />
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

  return (
    <Card>
      <CardHeader>
        <CardTitle>Safety policy</CardTitle>
        <CardDescription>
          Permission mode and loop prompt for this organization. Requires admin.
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-5">
        <div className="space-y-1.5">
          <Label>Permission mode</Label>
          <Select
            value={f.permission_mode || "auto"}
            onValueChange={(v) => set("permission_mode", v)}
          >
            <SelectTrigger className="sm:w-1/2">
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
