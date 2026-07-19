import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import path from "node:path";

// Product API (Go) — cockpit uses the same seam. Override with WEB_API_URL if needed.
const API_URL = process.env.WEB_API_URL ?? "http://localhost:8080";
const proxy = (p: string) => ({
  [p]: { target: API_URL, changeOrigin: true, ws: true },
});

export default defineConfig({
  base: "/",
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: { "@": path.resolve(__dirname, "./src") },
  },
  server: {
    port: 5290,
    proxy: {
      ...proxy("/api"),
      ...proxy("/oauth"),
      ...proxy("/hooks"),
      ...proxy("/healthz"),
    },
  },
});
