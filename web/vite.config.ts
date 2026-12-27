import { defineConfig } from "vite";
import { svelte } from "@sveltejs/vite-plugin-svelte";
import { paraglideVitePlugin } from "@inlang/paraglide-js";

export default defineConfig({
  plugins: [
    svelte(),
    paraglideVitePlugin({
      project: "./project.inlang",
      outdir: "./src/lib/paraglide",
      // The UI language is a per-device preference; no locale in the URL.
      strategy: ["localStorage", "preferredLanguage", "baseLocale"],
      emitTsDeclarations: true,
    }),
  ],
  server: {
    // `npm run dev` talks to a backend on :8090.
    proxy: { "/api": "http://localhost:8090" },
  },
  build: {
    target: "es2022",
    cssCodeSplit: true,
    // Keep licence notices ("/*!" comments) in the bundle.
    rolldownOptions: { output: { comments: { legal: true } } },
  },
});
