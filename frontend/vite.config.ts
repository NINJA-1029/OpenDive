import { defineConfig } from "vite";
import tailwind from "@tailwindcss/vite";
export default defineConfig({
  plugins: [tailwind()],
  define: { "process.env.NODE_ENV": '"production"' },
  build: {
    outDir: "bundle",
    lib: {
      entry: "src/App.tsx",
      formats: ["iife"],
      name: "Island",
      fileName: () => "island.js",
      cssFileName: "island",
    },
    target: "chrome110",
  },
});
