import { useState } from "react";
import { Check, ExternalLink, KeyRound, Trash2, X, Zap } from "lucide-react";
import { ModelLogo } from "@/components/primitives/ModelLogo";
import { StatusBadge } from "@/components/primitives/StatusBadge";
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
import { Card, CardContent, CardFooter, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { cn } from "@/lib/utils";
import {
  useDeleteKey,
  useProviders,
  useSaveKey,
  useTestProvider,
  type Provider,
  type TestResult,
} from "./queries";

// ✓/✗ + detail — shared by the card Test button and the dialog Test button.
function TestResultLine({ r }: { r: TestResult }) {
  return (
    <span
      className={cn(
        "inline-flex items-center gap-1 text-xs",
        r.ok ? "text-[var(--success)]" : "text-[var(--danger)]",
      )}
      title={r.detail}
    >
      {r.ok ? <Check className="size-3.5" /> : <X className="size-3.5" />}
      <span className="max-w-[16rem] truncate">{r.ok ? "Key valid" : r.detail || "Invalid"}</span>
    </span>
  );
}

function KeyDialog({
  p,
  open,
  onOpenChange,
}: {
  p: Provider;
  open: boolean;
  onOpenChange: (v: boolean) => void;
}) {
  const [key, setKey] = useState("");
  const save = useSaveKey(p.name);
  const test = useTestProvider(p.name);

  function submit() {
    if (!key.trim()) return;
    save.mutate(key.trim(), {
      onSuccess: () => {
        setKey("");
        onOpenChange(false);
      },
    });
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <ModelLogo provider={p.name} className="size-7 text-[10px]" />
            {p.configured ? "Update" : "Add"} {p.label} key
          </DialogTitle>
          <DialogDescription>
            Stored encrypted and used server-side only — it is never shown again.
          </DialogDescription>
        </DialogHeader>

        <div className="space-y-2 py-2">
          <Label htmlFor="byok-key">API key</Label>
          <Input
            id="byok-key"
            type="password"
            autoComplete="off"
            value={key}
            onChange={(e) => setKey(e.target.value)}
            placeholder="sk-…"
          />
          {test.data && (
            <div className="pt-1">
              <TestResultLine r={test.data} />
            </div>
          )}
          {p.signup_url && (
            <a
              href={p.signup_url}
              target="_blank"
              rel="noreferrer"
              className="inline-flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground"
            >
              Get a key <ExternalLink className="size-3" />
            </a>
          )}
        </div>

        <DialogFooter className="gap-2 sm:justify-between">
          <Button
            type="button"
            variant="outline"
            disabled={!key.trim() || test.isPending}
            onClick={() => test.mutate(key.trim())}
          >
            <Zap className="size-3.5" /> {test.isPending ? "Testing…" : "Test"}
          </Button>
          <div className="flex gap-2">
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="button" onClick={submit} disabled={!key.trim() || save.isPending}>
              Save
            </Button>
          </div>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function ProviderCard({ p }: { p: Provider }) {
  const [open, setOpen] = useState(false);
  const test = useTestProvider(p.name);
  const del = useDeleteKey(p.name);

  return (
    <Card className="flex flex-col gap-4">
      <CardHeader className="flex flex-row items-center gap-3 space-y-0">
        <ModelLogo provider={p.name} className="size-10 text-sm" />
        <div className="min-w-0 flex-1">
          <CardTitle className="truncate text-base">{p.label}</CardTitle>
          <div className="mt-1">
            <StatusBadge
              status={!p.configured ? "muted" : p.verified ? "success" : "warn"}
              label={!p.configured ? "No key" : p.verified ? "Verified" : "Unverified"}
            />
          </div>
        </div>
      </CardHeader>

      <CardContent className="mt-auto min-h-5 py-0">
        {test.data ? (
          <TestResultLine r={test.data} />
        ) : p.configured ? null : p.signup_url ? (
          <a
            href={p.signup_url}
            target="_blank"
            rel="noreferrer"
            className="inline-flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground"
          >
            Get a key <ExternalLink className="size-3" />
          </a>
        ) : null}
      </CardContent>

      <CardFooter className="flex-wrap gap-2">
        <Button size="sm" variant={p.configured ? "outline" : "default"} onClick={() => setOpen(true)}>
          <KeyRound className="size-3.5" /> {p.configured ? "Update key" : "Add key"}
        </Button>
        <Button size="sm" variant="outline" disabled={test.isPending} onClick={() => test.mutate(undefined)}>
          <Zap className="size-3.5" /> {test.isPending ? "Testing…" : "Test"}
        </Button>
        {p.configured && (
          <AlertDialog>
            <AlertDialogTrigger asChild>
              <Button size="sm" variant="ghost" className="text-destructive">
                <Trash2 className="size-3.5" /> Remove
              </Button>
            </AlertDialogTrigger>
            <AlertDialogContent>
              <AlertDialogHeader>
                <AlertDialogTitle>Remove the {p.label} key?</AlertDialogTitle>
                <AlertDialogDescription>
                  Agents relying on {p.label} will fall back to a platform key or fail until a new
                  key is added.
                </AlertDialogDescription>
              </AlertDialogHeader>
              <AlertDialogFooter>
                <AlertDialogCancel>Cancel</AlertDialogCancel>
                <AlertDialogAction onClick={() => del.mutate()}>Remove</AlertDialogAction>
              </AlertDialogFooter>
            </AlertDialogContent>
          </AlertDialog>
        )}
      </CardFooter>

      {/* key remounts the dialog per open so its typed key never leaks between cards */}
      {open && <KeyDialog key={p.name} p={p} open={open} onOpenChange={setOpen} />}
    </Card>
  );
}

export function ProvidersList() {
  const { data, isLoading, isError } = useProviders();

  return (
    <div className="space-y-6">
      <div>
        <h1 className="text-2xl font-semibold tracking-tight">Providers</h1>
        <p className="mt-1 text-sm text-muted-foreground">
          Bring your own API keys. Keys are encrypted at rest and never leave the server.
        </p>
      </div>

      {isLoading ? (
        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
          {Array.from({ length: 6 }).map((_, i) => (
            <Skeleton key={i} className="h-40 rounded-xl" />
          ))}
        </div>
      ) : isError ? (
        <div className="py-24 text-center text-sm text-muted-foreground">
          Couldn’t load providers. Check that the control plane is reachable.
        </div>
      ) : !data?.length ? (
        <div className="py-24 text-center text-sm text-muted-foreground">
          No providers in the catalog.
        </div>
      ) : (
        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
          {data.map((p) => (
            <ProviderCard key={p.name} p={p} />
          ))}
        </div>
      )}
    </div>
  );
}
