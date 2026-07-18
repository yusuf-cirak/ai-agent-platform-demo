import { useState } from "react";
import { ArrowRight } from "lucide-react";
import { useAuth } from "@/lib/auth";
import { ApiError } from "@/lib/api";
import { Button } from "@/components/ui/Button";
import { Eyebrow } from "@/components/ui/Panel";

export function Login() {
  const { login } = useAuth();
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true); setErr("");
    try {
      await login(email, password);
    } catch (e) {
      setErr(e instanceof ApiError && e.status === 401 ? "Invalid credentials" : "Sign-in failed");
      setBusy(false);
    }
  };

  return (
    <div className="min-h-dvh grid lg:grid-cols-2">
      {/* left: brand panel */}
      <div className="relative hidden lg:flex flex-col justify-between p-10 border-r border-line overflow-hidden">
        <div className="absolute -left-32 -top-32 size-96 rounded-full bg-command/15 blur-3xl" />
        <div className="absolute right-0 bottom-0 size-80 rounded-full bg-live/10 blur-3xl" />
        <div className="relative flex items-center gap-3">
          <div className="grid size-10 place-items-center rounded-xl border border-command/40 bg-command/10 font-mono text-command font-bold">A</div>
          <span className="font-mono text-sm tracking-tight">AAOP · COCKPIT</span>
        </div>
        <div className="relative">
          <h2 className="text-4xl font-semibold leading-tight tracking-tight">
            Mission control<br />for your <span className="text-live">agent fleet</span>.
          </h2>
          <p className="mt-4 max-w-sm text-muted">
            Watch every session live. Approve tools. Talk to your workers by voice.
            One console over the whole autonomous org.
          </p>
        </div>
        <div className="relative font-mono text-[11px] text-faint">v0.1 · dark · terminal</div>
      </div>

      {/* right: form */}
      <div className="flex items-center justify-center p-6">
        <form onSubmit={submit} className="w-full max-w-sm">
          <Eyebrow>Sign in</Eyebrow>
          <h1 className="mt-1 text-2xl font-semibold tracking-tight">Enter the cockpit</h1>

          <label className="mt-6 block">
            <span className="text-xs text-muted">Email</span>
            <input
              type="email" value={email} onChange={(e) => setEmail(e.target.value)} required autoFocus
              className="mt-1 w-full rounded-lg border border-line bg-surface px-3 h-10 text-sm outline-none focus:border-command"
              placeholder="you@org.com"
            />
          </label>
          <label className="mt-4 block">
            <span className="text-xs text-muted">Password</span>
            <input
              type="password" value={password} onChange={(e) => setPassword(e.target.value)} required
              className="mt-1 w-full rounded-lg border border-line bg-surface px-3 h-10 text-sm outline-none focus:border-command"
              placeholder="••••••••"
            />
          </label>

          {err && <div className="mt-3 rounded-lg border border-danger/30 bg-danger/10 px-3 py-2 text-xs text-danger">{err}</div>}

          <Button type="submit" variant="primary" disabled={busy} className="mt-6 w-full justify-center">
            {busy ? "Signing in…" : <>Sign in <ArrowRight className="size-4" /></>}
          </Button>
        </form>
      </div>
    </div>
  );
}
