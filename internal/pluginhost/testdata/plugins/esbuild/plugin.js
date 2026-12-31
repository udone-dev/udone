// React for udone, as someone outside udone would write it, with esbuild's
// WebAssembly build: the same esbuild, at the same version, as udone's
// built-in React compiler (internal/jsx), with the same options, and Fast
// Refresh registered as internal/jsx/refresh.go does it.
import * as esbuild from "esbuild-wasm/esm/browser.js";

const wasmURL = import.meta.resolve("esbuild-wasm/esbuild.wasm");
let started;

// Top-level components, as esbuild prints them: one statement a line.
const declared = /^(?:export (?:default )?)?(?:async )?function\*? ?([A-Z][\w$]*)\s*\(/;
const assignedFunction = /^(?:export )?(?:const|let|var) ([A-Z][\w$]*) = (?:\(|async\b|function\b|[\w$]+ =>|(?:React\.)?(?:memo|forwardRef)\()/;
const anonymousDefault = /^export default (?:async\b\s*)?(?:\(|function\s*\(|[\w$]+\s*=>|(?:React\.)?(?:memo|forwardRef)\()/;
const hookCall = /\buse(?:[A-Z0-9][\w$]*)?\s*\(/g;

function withRefresh(code) {
  const names = [];
  let anonymous = false;
  for (const line of code.split(/(?<=\n)/)) {
    const m = declared.exec(line) ?? assignedFunction.exec(line);
    if (m && !names.includes(m[1])) names.push(m[1]);
    else if (anonymousDefault.test(line)) anonymous = true;
  }
  if (names.length === 0 && !anonymous) return code;
  const hooks = (code.match(hookCall) ?? []).map((call) => call.replace(/[ \t\n(]+$/, ""));
  let out = code;
  out += `import __udoneRuntime from "react-refresh/runtime";\n`;
  out += `const __udoneRefresh = globalThis.__udoneRefresh(__udoneRuntime, import.meta.url, ${JSON.stringify(hooks.join(","))});\n`;
  for (const name of names) out += `if (typeof ${name} !== "undefined") __udoneRefresh.register(${name}, ${JSON.stringify(name)});\n`;
  out += "if (import.meta.hot) __udoneRefresh.accept(import.meta.hot);\n";
  return out;
}

const loader = (id) => (id.endsWith(".ts") ? "ts" : id.endsWith(".jsx") ? "jsx" : "tsx");

export default function react({ command }) {
  const dev = command === "dev";
  return {
    name: "react-esbuild",
    async buildStart() {
      started ??= esbuild.initialize({ wasmURL, worker: false });
      await started;
    },
    transform: {
      filter: { id: /\.[jt]sx$/ },
      async handler(code, id) {
        const out = await esbuild.transform(code, {
          loader: loader(id), sourcefile: id,
          minifyWhitespace: !dev, minifyIdentifiers: !dev, minifySyntax: !dev,
          supported: { decorators: false },
          jsx: "automatic", jsxImportSource: "react", jsxDev: dev,
        });
        return dev ? withRefresh(out.code) : out.code;
      },
    },
  };
}
