import { useEffect, useRef, useState } from "react";
import { Sparkles, SendHorizontal, Loader2 } from "lucide-react";
import { api } from "@/lib/api";
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { useShell } from "./ShellContext";

interface Msg {
  role: "user" | "assistant";
  content: string;
}

export function AssistantPanel() {
  const { assistantOpen, setAssistantOpen, assistantSeed, setAssistantSeed } = useShell();
  const [msgs, setMsgs] = useState<Msg[]>([]);
  const [input, setInput] = useState("");
  const [loading, setLoading] = useState(false);
  const scrollRef = useRef<HTMLDivElement>(null);

  // Seed the input when opened via ⌘K "Ask assistant" (consume the seed once).
  useEffect(() => {
    if (assistantOpen && assistantSeed) {
      setInput(assistantSeed);
      setAssistantSeed("");
    }
  }, [assistantOpen, assistantSeed, setAssistantSeed]);

  // Keep the thread pinned to the latest turn.
  useEffect(() => {
    scrollRef.current?.scrollTo({ top: scrollRef.current.scrollHeight });
  }, [msgs, loading]);

  async function send() {
    const question = input.trim();
    if (!question || loading) return;
    setInput("");
    const next = [...msgs, { role: "user" as const, content: question }];
    setMsgs(next);
    setLoading(true);
    try {
      // multi-turn: send the running thread; the server grounds it in live fleet facts.
      const res = await api.post<{ reply?: string; summary?: string }>("/report", {
        messages: next,
      });
      const reply = res.reply || res.summary || "(no answer)";
      setMsgs((m) => [...m, { role: "assistant", content: reply }]);
    } catch {
      setMsgs((m) => [
        ...m,
        { role: "assistant", content: "Sorry — the assistant is unavailable right now." },
      ]);
    } finally {
      setLoading(false);
    }
  }

  return (
    <Sheet open={assistantOpen} onOpenChange={setAssistantOpen}>
      <SheetContent side="right" className="flex w-full flex-col gap-0 p-0 sm:max-w-md">
        <SheetHeader className="border-b border-border">
          <SheetTitle className="flex items-center gap-2">
            <Sparkles className="size-4" /> Assistant
          </SheetTitle>
        </SheetHeader>

        <div ref={scrollRef} className="flex-1 space-y-3 overflow-y-auto p-4">
          {msgs.length === 0 && !loading && (
            <div className="grid h-full place-items-center text-center text-sm text-muted-foreground">
              Ask about your fleet…
            </div>
          )}
          {msgs.map((m, i) => (
            <div
              key={i}
              className={
                m.role === "user"
                  ? "ml-auto max-w-[85%] whitespace-pre-wrap rounded-lg bg-primary px-3 py-2 text-sm text-primary-foreground"
                  : "mr-auto max-w-[85%] whitespace-pre-wrap rounded-lg bg-card px-3 py-2 font-mono text-sm"
              }
            >
              {m.content}
            </div>
          ))}
          {loading && (
            <div className="mr-auto flex items-center gap-2 rounded-lg bg-card px-3 py-2 text-sm text-muted-foreground">
              <Loader2 className="size-4 animate-spin" /> Thinking…
            </div>
          )}
        </div>

        <form
          className="flex items-center gap-2 border-t border-border p-3"
          onSubmit={(e) => {
            e.preventDefault();
            send();
          }}
        >
          <Input
            value={input}
            onChange={(e) => setInput(e.target.value)}
            placeholder="Ask about your fleet…"
            disabled={loading}
          />
          <Button type="submit" size="icon" disabled={loading || !input.trim()}>
            <SendHorizontal className="size-4" />
          </Button>
        </form>
      </SheetContent>
    </Sheet>
  );
}
