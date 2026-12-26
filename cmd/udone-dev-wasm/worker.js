// The worker that udone dev runs in, for host.js.
import "./wasm_exec.js";
import { Files } from "./files.js";
import { startSolid } from "./solid.js";

const files = new Files();
Object.assign(globalThis.fs, files.fs);

const write = (name, content) => files.write(`/app/${name}`, content);
let request;

globalThis.udoneHost = {
  listening(function_) {
    request = function_;
    postMessage({ type: "ready" });
  },
  update: (message) => postMessage({ type: "update", message }),
  failed: (message) => postMessage({ type: "failed", message }),
};

const start = {
  async start({ app }) {
    for (const [name, content] of Object.entries(app)) write(name, content);
    const [udone, solid] = await Promise.all(
      ["dev.wasm", "solid.wasm"].map((name) => WebAssembly.compileStreaming(fetch(new URL(name, import.meta.url)))),
    );
    const compile = await startSolid(solid);
    globalThis.udoneHost.compileSolid = (name, source) => {
      try {
        return { code: compile(name, source) };
      } catch (error) {
        return { error: String(error?.message ?? error) };
      }
    };
    const go = new globalThis.Go();
    await go.run(await WebAssembly.instantiate(udone, go.importObject));
    globalThis.udoneHost.failed("udone dev ended; its last words are in the console");
  },
  write: ({ name, content }) => write(name, content),
  request: ({ path, port }) => request(path, (status, headers, body) => port.postMessage({ status, headers, body })),
};

onmessage = async ({ data }) => {
  try {
    await start[data.type](data);
  } catch (error) {
    globalThis.udoneHost.failed(String(error?.message ?? error));
  }
};
