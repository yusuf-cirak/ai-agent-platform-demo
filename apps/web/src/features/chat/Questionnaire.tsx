import { useState } from "react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import type { ToolItem } from "@/features/sessions/transcript";

// Pure: turn the checkbox map into the {selected, comment} answer payload.
export function buildAnswer(
  _multi: boolean,
  checked: Record<string, boolean>,
  comment: string,
): { selected: string[]; comment: string } {
  return { selected: Object.keys(checked).filter((k) => checked[k]), comment };
}

interface AskArgs {
  question?: string;
  options?: string[];
  multi?: boolean;
  allow_comment?: boolean;
}

export function Questionnaire({
  item,
  disabled,
  onAnswer,
}: {
  item: ToolItem;
  disabled: boolean;
  onAnswer: (selected: string[], comment: string) => void;
}) {
  const a = (item.args ?? {}) as AskArgs;
  const options = a.options ?? [];
  const multi = !!a.multi;
  const [checked, setChecked] = useState<Record<string, boolean>>({});
  const [comment, setComment] = useState("");

  const toggle = (opt: string) =>
    setChecked((prev) =>
      multi ? { ...prev, [opt]: !prev[opt] } : { [opt]: true }, // single-select: replace
    );

  const submit = () => {
    const { selected, comment: c } = buildAnswer(multi, checked, comment);
    if (!selected.length) return;
    onAnswer(selected, c);
  };

  return (
    <div className="max-w-2xl rounded-xl border border-[var(--warn)]/40 bg-[var(--warn)]/5 p-3">
      <div className="text-sm font-medium">{a.question || "The agent is asking:"}</div>
      <div className="mt-2 space-y-1.5">
        {options.map((opt) => (
          <label key={opt} className="flex cursor-pointer items-center gap-2 text-sm">
            <input
              type={multi ? "checkbox" : "radio"}
              name={`ask-${item.requestId}`}
              checked={!!checked[opt]}
              onChange={() => toggle(opt)}
              disabled={disabled}
            />
            {opt}
          </label>
        ))}
      </div>
      {a.allow_comment && (
        <Input
          className="mt-2 h-9"
          placeholder="Add a note (optional)…"
          value={comment}
          onChange={(e) => setComment(e.target.value)}
          disabled={disabled}
        />
      )}
      <div className="mt-2">
        <Button size="sm" onClick={submit} disabled={disabled}>
          Submit answer
        </Button>
        {disabled && (
          <span className="ml-2 text-xs text-muted-foreground">Acquire control to answer.</span>
        )}
      </div>
    </div>
  );
}
