import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider } from "react-router-dom";
import { ThemeProvider } from "next-themes";
import { AuthProvider } from "./lib/clerk";
import { queryClient } from "./lib/query";
import { router } from "./routes";
import "./index.css";

// AuthProvider wraps ClerkProvider when VITE_CLERK_PUBLISHABLE_KEY is set, else dev-bypass.
// ThemeProvider drives the .dark/.light class on <html> (dark is the default).
createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <AuthProvider>
      <ThemeProvider attribute="class" defaultTheme="dark" enableSystem disableTransitionOnChange>
        <QueryClientProvider client={queryClient}>
          <RouterProvider router={router} />
        </QueryClientProvider>
      </ThemeProvider>
    </AuthProvider>
  </StrictMode>,
);