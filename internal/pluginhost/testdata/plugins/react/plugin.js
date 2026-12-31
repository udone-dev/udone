// React for udone, as someone outside udone would write it, with Babel's
// browser build: JSX for React's automatic runtime, and, for dev, Fast
// Refresh through react-refresh's own Babel plugin, wired to the refresh
// runtime that udone's dev page has (internal/hot/refresh.js).
import "@babel/standalone/babel.js"; // a UMD script: it sets globalThis.Babel

const { Babel } = globalThis;

// react-refresh's Babel plugin is CommonJS only: run as such, with no
// require, so that it keeps each signature whole rather than hashing it
// with Node's crypto.
async function commonJS(specifier) {
  const source = await (await fetch(import.meta.resolve(specifier))).text();
  const module = { exports: {} };
  new Function("module", "exports", "process", source)(module, module.exports, { env: { NODE_ENV: "development" } });
  return module.exports;
}

// What the module's components register with. udone's runtime takes one
// signature for a whole module, so that of each component is joined into it.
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

export default async function react({ command }) {
  const dev = command === "dev";
  const refresh = dev ? await commonJS("react-refresh/cjs/react-refresh-babel.development.js") : null;
  return {
    name: "react",
    transform: {
      filter: { id: /\.[jt]sx$/ },
      handler(code, id) {
        const out = Babel.transform(code, {
          filename: id,
          sourceType: "module",
          babelrc: false,
          configFile: false,
          presets: ["typescript", ["react", { runtime: "automatic", development: dev, importSource: "react" }]],
          plugins: dev ? [[refresh, { skipEnvCheck: true }]] : [],
        });
        if (dev && out.code.includes("$RefreshReg$(")) return refreshFor(out.code);
        return out.code;
      },
    },
  };
}
