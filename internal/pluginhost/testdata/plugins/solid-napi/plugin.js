// Solid 2 for udone, as ./solid does it, but through the browser loader that
// napi-rs generated and Solid publishes, unchanged, instead of a Node-API
// shim of the plugin's own. The loader starts a pool of workers that a
// synchronous transform never uses; the host's page starts them only when
// given work, which they never are (see host.js).
import { transform, transformRefresh } from "@solidjs/compiler-wasm32-wasi";

export default function solid({ command }) {
  const dev = command === "dev";
  return {
    name: "solid-napi",
    transform: {
      filter: { id: /\.[jt]sx$/ },
      handler(code, id) {
        const compiled = transform(code, {
          filename: id,
          dev,
          lowerShow: !dev, // dev keeps <Show> and its stale-read error
          sourceNames: false,
        }).code;
        if (!dev) return compiled;
        return transformRefresh(compiled, {
          filename: id,
          bundler: "vite", // emits import.meta.hot
          importSource: "solid-js/refresh",
        }).code;
      },
    },
  };
}
