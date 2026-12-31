// React for udone, as someone outside udone would write it, with oxc's
// transformer: the WebAssembly binding that oxc publishes, through the
// browser loader that napi-rs generated, unchanged. It strips TypeScript,
// compiles JSX for React's automatic runtime and, for dev, runs oxc's own
// Fast Refresh transform, whose signatures are joined into one for udone's
// refresh runtime as the SWC and Babel plugins do (see ../swc/plugin.js).
// The loader starts workers that transformSync never uses: the host's page
// gives it workers that run nothing.
import { transformSync } from "@oxc-transform/binding-wasm32-wasi";

function refreshFor(code) {
  const signatures = [...code.matchAll(/\b_s\d*\(\s*[\w$]+,\s*("(?:[^"\\]|\\.)*")/g)].map((m) => JSON.parse(m[1]));
  return [
    `import __udoneRuntime from "react-refresh/runtime";`,
    `const __udoneRefresh = globalThis.__udoneRefresh?.(__udoneRuntime, import.meta.url, ${JSON.stringify(signatures.join(","))});`,
    `const $RefreshReg$ = (type, id) => __udoneRefresh?.register(type, id);`,
    `const $RefreshSig$ = __udoneRefresh ? __udoneRuntime.createSignatureFunctionForTransform : () => (type) => type;`,
    code,
    `if (import.meta.hot && __udoneRefresh) __udoneRefresh.accept(import.meta.hot);`,
  ].join("\n");
}

const lang = (id) => (id.endsWith(".ts") ? "ts" : id.endsWith(".jsx") ? "jsx" : id.endsWith(".js") ? "js" : "tsx");

export default function react({ command }) {
  const dev = command === "dev";
  return {
    name: "react-oxc",
    transform: {
      filter: { id: /\.[jt]sx$/ },
      handler(code, id) {
        const out = transformSync(id, code, {
          lang: lang(id),
          sourceType: "module",
          target: "es2022",
          jsx: { runtime: "automatic", importSource: "react", development: dev, refresh: dev },
        });
        if (out.errors.length > 0) this.error(new Error(`${id}: ${out.errors.map((e) => e.message).join("; ")}`));
        if (dev && out.code.includes("$RefreshReg$(")) return refreshFor(out.code);
        return out.code;
      },
    },
  };
}
