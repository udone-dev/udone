import { SourceError, startSolid } from "./wasm/solid.js";

let goReadyPromise = null;
let solidPromise = null;
let latestId = 0;

async function fetchWasmBytes(url) {
  const res = await fetch(url);
  if (!res.ok) throw new Error(`Failed to fetch ${url}: ${res.status} ${res.statusText}`);
  return res;
}

async function ensureGoWasm() {
  if (globalThis.__udone) return globalThis.__udone;
  if (goReadyPromise) return goReadyPromise;

  goReadyPromise = (async () => {
    postMessage({ type: "status", status: "loading-go" });
    // By URL, as the wasm below: it is generated, and a static import would
    // keep udone from the other sites of this app where it is not.
    await import(new URL("./wasm/wasm_exec.js", import.meta.url).href);
    const go = new globalThis.Go();
    let resolveReady;
    let rejectReady;
    let settled = false;
    const ready = new Promise((resolve, reject) => {
      resolveReady = (v) => {
        settled = true;
        resolve(v);
      };
      rejectReady = (err) => {
        settled = true;
        reject(err);
      };
    });
    globalThis.__udoneReady = resolveReady;

    const url = new URL("./wasm/udone.wasm", import.meta.url);
    const res = await fetchWasmBytes(url);
    const contentType = res.headers.get("content-type") || "";
    let instantiated;
    if (typeof WebAssembly.instantiateStreaming === "function" && contentType.includes("application/wasm")) {
      instantiated = await WebAssembly.instantiateStreaming(res, go.importObject);
    } else {
      const buf = await res.arrayBuffer();
      instantiated = await WebAssembly.instantiate(buf, go.importObject);
    }

    go.run(instantiated.instance)
      .then(() => {
        globalThis.__udone = undefined;
        goReadyPromise = null;
        if (!settled) rejectReady(new Error("udone.wasm exited before ready"));
      })
      .catch((err) => {
        globalThis.__udone = undefined;
        goReadyPromise = null;
        if (!settled) rejectReady(err);
        postMessage({ type: "status", status: "error", error: String(err) });
      });
    await ready;
    postMessage({ type: "status", status: "ready" });
    return globalThis.__udone;
  })().catch((err) => {
    goReadyPromise = null;
    postMessage({ type: "status", status: "error", error: String((err && err.message) || err) });
    throw err;
  });

  return goReadyPromise;
}

async function ensureSolid() {
  if (solidPromise) return solidPromise;

  solidPromise = (async () => {
    postMessage({ type: "status", status: "loading-solid" });
    const url = new URL("./wasm/solid.wasm", import.meta.url);
    const res = await fetchWasmBytes(url);
    const contentType = res.headers.get("content-type") || "";
    let mod;
    if (typeof WebAssembly.compileStreaming === "function" && contentType.includes("application/wasm")) {
      mod = await WebAssembly.compileStreaming(res);
    } else {
      const buf = await res.arrayBuffer();
      mod = await WebAssembly.compile(buf);
    }
    const compile = await startSolid(mod);
    postMessage({ type: "status", status: "ready" });
    return compile;
  })().catch((err) => {
    solidPromise = null;
    postMessage({ type: "status", status: "error", error: String((err && err.message) || err) });
    throw err;
  });

  return solidPromise;
}

function isSolidSource(name) {
  return name.endsWith(".tsx") || name.endsWith(".jsx");
}

async function precompileSolid(files) {
  const entries = Object.entries(files)
    .filter(([name]) => isSolidSource(name))
    .sort(([a], [b]) => a.localeCompare(b));
  if (entries.length === 0) return {};

  const compile = await ensureSolid();
  const out = {};
  for (const [name, source] of entries) {
    try {
      out[name] = compile(name, source);
    } catch (err) {
      // After a fault of its own the compiler is started anew.
      if (!(err instanceof SourceError)) solidPromise = null;
      throw new Error(`${name}: ${err.message}`);
    }
  }
  return out;
}

onmessage = async (event) => {
  const { id, req } = event.data;
  latestId = id;
  const started = performance.now();
  try {
    const udone = await ensureGoWasm();
    if (id !== latestId) return;
    let payload = req;
    if (req.framework === "solid") {
      const precompiled = await precompileSolid(req.files || {});
      if (id !== latestId) return;
      payload = { ...req, precompiled };
    }
    const raw = udone.build(JSON.stringify(payload));
    const result = JSON.parse(raw);
    postMessage({
      id,
      type: "result",
      durationMs: Math.round(performance.now() - started),
      result,
    });
  } catch (err) {
    postMessage({
      id,
      type: "result",
      durationMs: Math.round(performance.now() - started),
      result: { ok: false, error: String((err && err.message) || err) },
    });
  }
};

// Warm up udone.wasm immediately on worker startup.
ensureGoWasm().catch((err) => {
  postMessage({ type: "status", status: "error", error: String(err) });
});
