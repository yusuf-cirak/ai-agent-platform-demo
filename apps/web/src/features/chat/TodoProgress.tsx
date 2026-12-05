import { CheckCircle2, Circle, LoaderCircle } from "lucide-react";
import { Progress } from "@/components/ui/progress";
import type { Todo } from "@/features/sessions/transcript";

/** The agent's plan (todo_write) with a progress bar. Renders nothing until a plan exists. */
export function TodoProgress({ todos }: { todos: Todo[] }) {
  if (todos.length === 0) return null;
  const done = todos.filter((t) => t.status === "completed").length;
  return (
    <section
      aria-label="Agent plan"
      className="sticky top-0 z-10 max-w-2xl rounded-xl border bg-background/95 p-3 text-sm backdrop-blur"
    >
      <div className="mb-2 flex items-center gap-3">
        <span className="font-medium">Plan</span>
        <Progress value={(done / todos.length) * 100} aria-label="Plan progress" className="flex-1" />
        <span className="text-xs tabular-nums text-muted-foreground">
          {done}/{todos.length}
        </span>
      </div>
      <ul className="space-y-1">
        {todos.map((t, i) => (
          <li key={i} className="flex items-start gap-2">
            {t.status === "completed" ? (
              <CheckCircle2 aria-hidden className="mt-0.5 size-4 shrink-0 text-[var(--success)]" />
            ) : t.status === "in_progress" ? (
              <LoaderCircle aria-hidden className="mt-0.5 size-4 shrink-0 animate-spin" />
            ) : (
              <Circle aria-hidden className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
            )}
            <span className={t.status === "completed" ? "text-muted-foreground line-through" : undefined}>
              {t.content}
              <span className="sr-only"> ({t.status.replace("_", " ")})</span>
            </span>
          </li>
        ))}
      </ul>
    </section>
  );
}
