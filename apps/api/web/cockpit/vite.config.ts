import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import { fileURLToPath, URL } from "node:url";
import { writeFileSync } from "node:fs";

// Cockpit dev server proxies API + WS straight to the Go control plane (:8080),
// so the browser sees one origin and the session cookie flows without CORS.
const CP = process.env.CP_URL || "http://localhost:8080";
const api = (p: string) => ({ [p]: { target: CP, changeOrigin: true, ws: true } });

// The Go api `//go:embed all:cockpit/dist` needs dist/ to always contain ≥1 file, even on a
// fresh checkout before a build. We commit dist/.gitkeep, but Vite's emptyOutDir wipes it each
// build — so re-create it after every bundle. Keeps `go build` working without committing assets.
const keepDist = () => ({
  name: "keep-dist-gitkeep",
  writeBundle() {
    writeFileSync(fileURLToPath(new URL("./dist/.gitkeep", import.meta.url)), "");
  },
});

export default defineConfig({
  base: "/cockpit/",
  plugins: [react(), tailwindcss(), keepDist()],
  resolve: { alias: { "@": fileURLToPath(new URL("./src", import.meta.url)) } },
  server: {
    port: 5273,
    // Product API is namespaced under /api; /oauth, /hooks, /healthz stay public + unprefixed.
    // /cockpit is served by Vite itself in dev, so it is not proxied.
    proxy: {
      ...api("/api"), ...api("/oauth"), ...api("/hooks"), ...api("/healthz"),
    },
  },
});
