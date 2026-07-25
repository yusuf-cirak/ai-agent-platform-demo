import { useEffect, useState } from "react";
import { Outlet } from "react-router-dom";
import { Sheet, SheetContent, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { ShellContext } from "./ShellContext";
import { Sidebar } from "./Sidebar";
import { TopBar } from "./TopBar";
import { CommandPalette } from "./CommandPalette";
import { AssistantPanel } from "./AssistantPanel";
import { Toaster } from "@/components/ui/sonner";

export function AppShell() {
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [assistantOpen, setAssistantOpen] = useState(false);
  const [assistantSeed, setAssistantSeed] = useState("");
  const [sidebarOpen, setSidebarOpen] = useState(false);

  // Global ⌘K / Ctrl+K opens the command palette.
  useEffect(() => {
    function onKey(e: KeyboardEvent) {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setPaletteOpen((v) => !v);
      }
    }
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  return (
    <ShellContext.Provider
      value={{ paletteOpen, setPaletteOpen, assistantOpen, setAssistantOpen, assistantSeed, setAssistantSeed, sidebarOpen, setSidebarOpen }}
    >
      <div className="flex h-svh overflow-hidden">
        {/* left nav — persistent on md+, drawer below */}
        <aside className="hidden w-60 shrink-0 border-r border-sidebar-border md:block">
          <Sidebar />
        </aside>
        <Sheet open={sidebarOpen} onOpenChange={setSidebarOpen}>
          <SheetContent side="left" className="w-64 p-0">
            <SheetHeader className="sr-only">
              <SheetTitle>Navigation</SheetTitle>
            </SheetHeader>
            <Sidebar onNavigate={() => setSidebarOpen(false)} />
          </SheetContent>
        </Sheet>

        {/* main column */}
        <div className="flex min-w-0 flex-1 flex-col">
          <TopBar />
          <main className="flex-1 overflow-y-auto">
            <div className="mx-auto w-full min-w-0 max-w-6xl overflow-x-hidden px-4 pt-6 pb-16 sm:px-6">
              <Outlet />
            </div>
          </main>
        </div>

        {/* right inbox rail — reserved for P1; column intentionally empty for now */}
        {/* <aside className="hidden w-80 shrink-0 border-l border-border xl:block" /> */}
      </div>

      <CommandPalette />
      <AssistantPanel />
      <Toaster position="bottom-right" richColors />
    </ShellContext.Provider>
  );
}
