import path from "node:path";
import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";

export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: {
      "@": path.resolve(import.meta.dirname, "./src"),
    },
  },
  build: {
    outDir: "../internal/webui/dist",
    emptyOutDir: true,
    rolldownOptions: {
      output: {
        codeSplitting: {
          groups: [
            { name: "vendor-router", test: /node_modules[\\/]@tanstack[\\/]react-(router|query)/ },
            { name: "vendor-connect", test: /node_modules[\\/]@(connectrpc|bufbuild)[\\/]/ },
            { name: "vendor-icons", test: /node_modules[\\/](@phosphor-icons|lucide-react)[\\/]/ },
          ],
        },
      },
    },
  },
  server: {
    proxy: {
      "/float.v1.LedgerService": "http://localhost:8080",
      "/api": "http://localhost:8080",
    },
  },
});
