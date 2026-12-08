import { defineConfig } from "vite";
import vue from "@vitejs/plugin-vue";
import { mkdirSync, writeFileSync } from "node:fs";
import { resolve } from "node:path";

// Keep web/dist/.gitkeep after the build (docs/spec/09-ui.md).
function keepGitkeep() {
  return {
    name: "solarview-keep-gitkeep",
    closeBundle() {
      const dir = resolve(__dirname, "dist");
      mkdirSync(dir, { recursive: true });
      writeFileSync(resolve(dir, ".gitkeep"), "");
    },
  };
}

export default defineConfig({
  plugins: [vue(), keepGitkeep()],
  build: {
    outDir: "dist",
    emptyOutDir: true,
  },
  server: {
    port: 5173,
    proxy: {
      "/api": "http://localhost:8080",
    },
  },
});
