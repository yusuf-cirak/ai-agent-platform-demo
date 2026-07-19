import { useState } from "react";
import { useNavigate } from "react-router-dom";
import { Sparkles, Bot, Workflow, Activity, BookOpen, type LucideIcon } from "lucide-react";
import {
  CommandDialog,
  CommandInput,
  CommandList,
  CommandEmpty,
  CommandGroup,
  CommandItem,
} from "@/components/ui/command";
import { NAV_FLAT } from "./nav";
import { useShell } from "./ShellContext";
import { useSearch, useDebounced, type SearchType } from "@/features/search/queries";

// type -> icon + destination route. Sessions have a detail page; the rest land on their list.
const TYPE_META: Record<SearchType, { icon: LucideIcon; to: (id: string) => string }> = {
  agent: { icon: Bot, to: () => "/agents" },
  loop: { icon: Workflow, to: () => "/loops" },
  session: { icon: Activity, to: (id) => `/sessions/${id}` },
  kb: { icon: BookOpen, to: () => "/knowledge" },
};

export function CommandPalette() {
  const navigate = useNavigate();
  const { paletteOpen, setPaletteOpen, setAssistantOpen, setAssistantSeed } = useShell();
  const [query, setQuery] = useState("");
  const debounced = useDebounced(query.trim(), 250);
  const { data: hits } = useSearch(debounced);
  const q = query.trim();

  function close() {
    setPaletteOpen(false);
    setQuery("");
  }

  return (
    // cmdk's built-in fuzzy filter stays on: nav items filter by label; result labels
    // always contain the query (server ILIKE'd the same field) so they pass too. The
    // "Ask" item carries the query in its value so it survives the filter.
    <CommandDialog open={paletteOpen} onOpenChange={setPaletteOpen}>
      <CommandInput
        placeholder="Jump to a page or search…"
        value={query}
        onValueChange={setQuery}
      />
      <CommandList>
        <CommandEmpty>No matches.</CommandEmpty>

        <CommandGroup heading="Jump to">
          {NAV_FLAT.map((it) => {
            const Icon = it.icon;
            return (
              <CommandItem
                key={it.to}
                value={it.label}
                onSelect={() => {
                  navigate(it.to);
                  close();
                }}
              >
                <Icon className="size-4" />
                {it.label}
              </CommandItem>
            );
          })}
        </CommandGroup>

        {!!hits?.length && (
          <CommandGroup heading="Results">
            {hits.map((h) => {
              const Icon = TYPE_META[h.type].icon;
              return (
                <CommandItem
                  key={h.type + ":" + h.id}
                  value={`${h.label} ${h.id}`}
                  onSelect={() => {
                    navigate(TYPE_META[h.type].to(h.id));
                    close();
                  }}
                >
                  <Icon className="size-4" />
                  <span className="truncate">{h.label}</span>
                  {h.sublabel && (
                    <span className="ml-auto truncate text-xs text-muted-foreground">
                      {h.sublabel}
                    </span>
                  )}
                </CommandItem>
              );
            })}
          </CommandGroup>
        )}

        <CommandGroup heading="Assistant">
          <CommandItem
            value={`${q} ask the assistant`}
            onSelect={() => {
              setAssistantSeed(q);
              close();
              setAssistantOpen(true);
            }}
          >
            <Sparkles className="size-4" />
            {q ? `Ask the assistant: “${q}”` : "Ask the assistant"}
          </CommandItem>
        </CommandGroup>
      </CommandList>
    </CommandDialog>
  );
}
