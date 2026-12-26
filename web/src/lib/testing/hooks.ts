// Lets `node --test` load the app's modules as they are: compiles the runes in
// .svelte.ts files, resolves extension-less imports and stands in for the
// generated paraglide files (absent on a fresh checkout, and tests shouldn't
// depend on the wording). A `?page=N` query on a module is handed on to
// everything it imports, so each test page gets its own singletons.
// Only tests import this; it is not part of the app.
import { existsSync, readFileSync, statSync } from "node:fs";
import { registerHooks } from "node:module";
import { fileURLToPath } from "node:url";
// Comes with Vite, which compiles the app with it too. TypeScript 7 has no such function.
import { transformSync } from "rolldown/utils";
import { compileModule } from "svelte/compiler";

const lib = new URL("../", import.meta.url).href;
const testing = new URL("./", import.meta.url).href;
const compiled = new Map<string, string>();

// A message becomes its key and arguments, e.g. `play_failed {"title":"Song 1"}`.
const stubs: Record<string, string> = {
  "stub:messages": `export const m = new Proxy({}, { get: (_, key) => (args) => (args ? key + " " + JSON.stringify(args) : key) });`,
  "stub:runtime": `export const getLocale = () => "en"; export const locales = ["de", "en"]; export const setLocale = () => {};`,
};

const isApp = (url: string | undefined) => !!url && url.startsWith(lib) && !url.startsWith(testing);

function compile(path: string): string {
  let code = compiled.get(path);
  if (code === undefined) {
    const result = transformSync(path, readFileSync(path, "utf8"), { target: "es2022", typescript: { onlyRemoveTypeImports: true } });
    if (result.errors.length > 0) throw result.errors[0];
    code = result.code;
    if (path.endsWith(".svelte.ts")) code = compileModule(code, { filename: path, generate: "client" }).js.code;
    compiled.set(path, code);
  }
  return code;
}

registerHooks({
  resolve(specifier, context, nextResolve) {
    const parent = context.parentURL;
    if (!isApp(parent) || !specifier.startsWith(".")) return nextResolve(specifier, context);
    const paraglide = /\/paraglide\/(messages|runtime)\.js$/.exec(specifier);
    if (paraglide) return { url: `stub:${paraglide[1]}`, shortCircuit: true };
    const url = new URL(specifier, parent);
    const path = fileURLToPath(url);
    if (!existsSync(path)) url.pathname += ".ts";
    else if (statSync(path).isDirectory()) url.pathname += "/index.ts";
    url.search = new URL(parent!).search;
    return { url: url.href, shortCircuit: true };
  },
  load(url, context, nextLoad) {
    if (url in stubs) return { format: "module", source: stubs[url], shortCircuit: true };
    if (!isApp(url) || !new URL(url).pathname.endsWith(".ts")) return nextLoad(url, context);
    return { format: "module", source: compile(fileURLToPath(url)), shortCircuit: true };
  },
});
