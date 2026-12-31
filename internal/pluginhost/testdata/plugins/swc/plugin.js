// React for udone, as someone outside udone would write it, with SWC's
// WebAssembly build: JSX for React's automatic runtime and, for dev, SWC's
// own Fast Refresh transform, joined into one signature for udone's refresh
// runtime as the Babel plugin does (see ../react/plugin.js).
import init, { transformSync } from "@swc/wasm-web/wasm.js";

const wasm = import.meta.resolve("@swc/wasm-web/wasm_bg.wasm");
let started;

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

export default function react({ command }) {
  const dev = command === "dev";
  return {
    name: "react-swc",
    async buildStart() {
      started ??= init({ module_or_path: wasm });
      await started;
    },
    transform: {
      filter: { id: /\.[jt]sx$/ },
      handler(code, id) {
        const out = transformSync(code, {
          filename: id,
          minify: !dev,
          jsc: {
            parser: { syntax: "typescript", tsx: !id.endsWith(".ts") },
            target: "es2022",
            minify: dev ? undefined : { compress: true, mangle: true },
            transform: { react: { runtime: "automatic", importSource: "react", development: dev, refresh: dev } },
          },
          module: { type: "es6" },
        });
        if (dev && out.code.includes("$RefreshReg$(")) return refreshFor(out.code);
        return out.code;
      },
    },
  };
}
