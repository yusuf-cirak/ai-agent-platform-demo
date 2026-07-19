import { useNavigate } from "react-router-dom";
import { Sparkles } from "lucide-react";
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

export function CommandPalette() {
  const navigate = useNavigate();
  const { paletteOpen, setPaletteOpen, setAssistantOpen } = useShell();

  return (
    <CommandDialog open={paletteOpen} onOpenChange={setPaletteOpen}>
      <CommandInput placeholder="Jump to a page or search…" />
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
                  setPaletteOpen(false);
                }}
              >
                <Icon className="size-4" />
                {it.label}
              </CommandItem>
            );
          })}
        </CommandGroup>

        <CommandGroup heading="Search results">
          <CommandItem disabled>Full-text search coming soon…</CommandItem>
        </CommandGroup>

        <CommandGroup heading="Assistant">
          <CommandItem
            value="Ask assistant"
            onSelect={() => {
              setPaletteOpen(false);
              setAssistantOpen(true);
            }}
          >
            <Sparkles className="size-4" />
            Ask the assistant
          </CommandItem>
        </CommandGroup>
      </CommandList>
    </CommandDialog>
  );
}
