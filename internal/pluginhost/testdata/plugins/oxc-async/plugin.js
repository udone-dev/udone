// oxc's transformer by its async transform, which oxc runs as Node-API async
// work: on the threads of emnapi's async work pool, which are workers. A
// file whose id ends in ?sync goes through transformSync instead, on the
// page's own thread, for the tests to compare.
import { transform, transformSync } from "@oxc-transform/binding-wasm32-wasi";

export default function oxcAsync({ command }) {
  const options = { lang: "tsx", sourceType: "module", jsx: { runtime: "automatic", development: command === "dev" } };
  return {
    name: "oxc-async",
    transform: {
      filter: { id: /\.tsx(\?sync)?$/ },
      async handler(code, id) {
        const [file, query] = id.split("?");
        const out = query === "sync" ? transformSync(file, code, options) : await transform(file, code, options);
        if (out.errors.length > 0) this.error(new Error(`${file}: ${out.errors.map((e) => e.message).join("; ")}`));
        return out.code;
      },
    },
  };
}
