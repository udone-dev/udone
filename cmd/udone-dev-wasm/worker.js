// The worker that udone dev runs in, for host.js.
import "./wasm_exec.js";
import { Files } from "./files.js";
import { SourceError, startSolid } from "./solid.js";

const files = new Files();
Object.assign(globalThis.fs, files.fs);
const write = (name, content) => files.write(`/app/${name}`, content);

const started = Promise.withResolvers(); // the function that answers a request
const waiting = new Set(); // the ports of requests with no answer yet
let ended = false;

function answer(port, status, headers, body) {
  if (waiting.delete(port)) port.postMessage({ status, headers, body });
}

function end(message) {
  if (ended) return; // the first is why
  ended = true;
  for (const port of waiting) answer(port, 503, [], message);
  postMessage({ type: "ended", message });
}

globalThis.udoneHost = {
  ready(request) {
    started.resolve(request);
    postMessage({ type: "ready" });
  },
  update: (message) => postMessage({ type: "update", message }),
  failed: end,
};

async function start(app) {
  for (const [name, content] of Object.entries(app)) write(name, content);
  const [udone, solid] = await Promise.all(
    ["dev.wasm", "solid.wasm"].map((name) => WebAssembly.compileStreaming(fetch(new URL(name, import.meta.url)))),
  );
  let compile = await startSolid(solid);
  globalThis.udoneHost.compileSolid = (name, source) => {
    try {
      return { code: compile(name, source) };
    } catch (error) {
      // After a fault of its own the compiler is started anew.
      if (!(error instanceof SourceError)) startSolid(solid).then((next) => (compile = next), end);
      return { error: String(error?.message ?? error) };
    }
  };
  const go = new globalThis.Go();
  await go.run(await WebAssembly.instantiate(udone, go.importObject));
  end("udone dev ended; its last words are in the console");
}

onmessage = async ({ data }) => {
  if (data.type === "start") {
    start(data.app).catch((error) => end(String(error?.message ?? error)));
  } else if (data.type === "write") {
    write(data.name, data.content);
  } else {
    const { path, range, port } = data;
    waiting.add(port);
    if (ended) return answer(port, 503, [], "udone dev has ended");
    const request = await started.promise;
    if (!ended) request(path, range, (...response) => answer(port, ...response));
  }
};
