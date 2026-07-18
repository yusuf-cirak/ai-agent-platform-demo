import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import { fileURLToPath, URL } from "node:url";

// Cockpit dev server proxies API + WS straight to the Go control plane (:8080),
// so the browser sees one origin and the session cookie flows without CORS.
const CP = process.env.CP_URL || "http://localhost:8080";
const api = (p: string) => ({ [p]: { target: CP, changeOrigin: true, ws: true } });

export default defineConfig({
  base: "/cockpit/",
  plugins: [react(), tailwindcss()],
  resolve: { alias: { "@": fileURLToPath(new URL("./src", import.meta.url)) } },
  server: {
    port: 5273,
    proxy: {
      ...api("/auth"), ...api("/dashboard"), ...api("/report"), ...api("/agents"),
      ...api("/connectors"), ...api("/sessions"), ...api("/reports"), ...api("/groups"),
      ...api("/loops"), ...api("/triggers"), ...api("/evals"), ...api("/providers"),
      ...api("/models"), ...api("/kb"), ...api("/skills"), ...api("/secrets"),
      ...api("/oauth"), ...api("/governance"), ...api("/workspaces"), ...api("/healthz"),
    },
  },
});
