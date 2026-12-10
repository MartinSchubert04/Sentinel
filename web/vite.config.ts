import { defineConfig, type Plugin } from "vite";
import { svelte } from "@sveltejs/vite-plugin-svelte";
import { writeFileSync } from "node:fs";

// En desarrollo, /api va al server de Sentinel (SENTINEL_URL, por defecto el puerto local).
// Con datos inventados: `npm run dev:mock` o `VITE_MOCK=1 npm run dev` (ver src/lib/mock).
const target = process.env.SENTINEL_URL ?? "http://127.0.0.1:8787";

// Vite vacía dist antes de compilar y se lleva dist/.gitkeep, que tiene que quedar en el
// repo para que go:embed encuentre la carpeta aunque no se haya compilado la UI.
function keepGitkeep(): Plugin {
  return {
    name: "sentinel-keep-gitkeep",
    apply: "build",
    closeBundle() {
      writeFileSync(new URL("./dist/.gitkeep", import.meta.url), "");
    },
  };
}

export default defineConfig({
  plugins: [svelte(), keepGitkeep()],
  clearScreen: false,
  server: {
    port: 5173,
    proxy: { "/api": { target } },
  },
  build: {
    target: "es2022",
    outDir: "dist",
    emptyOutDir: true,
    chunkSizeWarningLimit: 300,
  },
});
