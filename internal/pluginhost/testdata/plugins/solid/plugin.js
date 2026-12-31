// Solid 2 for udone, as someone outside udone would write it: the compiler
// that Solid publishes on npm, run in udone's plugin page. It compiles as
// udone's built-in solid plugin does (internal/wasm/napi.go): for dev, with
// dev checks and Solid's hot reload; for build, without either.
import { SourceError, startSolid } from "./napi.js";

const wasm = import.meta.resolve("@solidjs/compiler-wasm32-wasi/compiler.wasm32-wasi.wasm");

export default function solid({ command }) {
  const dev = command === "dev";
  let module; // the compiled WebAssembly, kept to start the compiler again
  let compile;
  return {
    name: "solid",
    async buildStart() {
      module = await WebAssembly.compileStreaming(fetch(wasm));
      compile = await startSolid(module);
    },
    transform: {
      filter: { id: /\.[jt]sx$/ },
      async handler(code, id) {
        compile ??= await startSolid(module);
        try {
          const compiled = compile("transform", code, {
            filename: id,
            dev,
            lowerShow: !dev, // dev keeps <Show> and its stale-read error
            sourceNames: false,
          });
          if (!dev) return compiled;
          return compile("transformRefresh", compiled, {
            filename: id,
            bundler: "vite", // emits import.meta.hot
            importSource: "solid-js/refresh",
          });
        } catch (e) {
          // After a fault of its own, the compiler is started anew.
          if (!(e instanceof SourceError)) compile = undefined;
          throw e;
        }
      },
    },
  };
}
