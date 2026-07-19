import { createContext, useContext } from "react";

export interface ShellState {
  paletteOpen: boolean;
  setPaletteOpen: (v: boolean) => void;
  assistantOpen: boolean;
  setAssistantOpen: (v: boolean) => void;
  /** seed text for the assistant input (set when opened via ⌘K "Ask assistant") */
  assistantSeed: string;
  setAssistantSeed: (v: string) => void;
  /** mobile sidebar drawer */
  sidebarOpen: boolean;
  setSidebarOpen: (v: boolean) => void;
}

export const ShellContext = createContext<ShellState | null>(null);

export function useShell(): ShellState {
  const ctx = useContext(ShellContext);
  if (!ctx) throw new Error("useShell must be used within <AppShell>");
  return ctx;
}
