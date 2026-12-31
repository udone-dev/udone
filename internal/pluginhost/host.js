// The page udone keeps open for plugins (see pluginhost.go). It imports each
// plugin's module and calls its hooks when udone asks, over the DevTools
// protocol. A plugin's module exports, as its default, a function that takes
// { command: "dev" | "build" } and returns a plugin shaped as Rollup's:
//
//   { name, buildStart?(), transform: { filter: { id: /\.tsx$/ }, handler(code, id) } }
//
// transform may also be a plain function, which then takes every file.

const plugins = []; // by index: { url, make, byCommand: { dev, build } }

// The page's Worker is LazyWorker. Loaders that napi-rs generates (Solid's,
// oxc's, Tailwind's) start a pool of workers as they load and wait for each
// to say "loaded", though a synchronous transform never uses them. A
// LazyWorker says "loaded" at once and keeps what it is sent; only when it
// is given work, a thread to start or async work, does it start the real
// worker, whose script the host serves bundled (see packages.go), send it
// all it kept, in order, and from then on stand for it. The real worker's
// own "loaded", for a "load" already answered, is not passed on.
//
// A worker that cannot start fails the hooks from then on with workerError,
// so that they do not wait for the timeout.
let workerError;
let failWorkers;
const workerFailed = new Promise((_, reject) => (failWorkers = reject));
workerFailed.catch(() => {}); // seen by the hooks it fails

const RealWorker = globalThis.Worker;
let started = 0; // real workers, for the tests

class LazyWorker extends EventTarget {
  #url;
  #options;
  #kept = []; // [message, transfer], until the real worker starts
  #real;
  #ended = false;
  #answered = 0; // "load" messages answered with "loaded"
  #heard = false; // anything from the real worker
  #handlers = {}; // onmessage, onerror, onmessageerror

  constructor(url, options) {
    super();
    this.#url = new URL(url, location.href).href; // throws as Worker's does
    this.#options = options;
  }

  postMessage(message, transfer) {
    if (this.#ended) return;
    const list = Array.isArray(transfer) ? transfer : (transfer?.transfer ?? []);
    if (this.#real) {
      this.#real.postMessage(message, list);
      return;
    }
    // What postMessage would send, now: a copy, with what it transfers taken
    // from the sender.
    const copy = structuredClone({ message, list }, { transfer: list });
    this.#kept.push(copy);
    if (message?.__emnapi__?.type === "load") {
      // emnapi waits for this before the module is instantiated.
      this.#answered++;
      queueMicrotask(() => this.#dispatch(new MessageEvent("message", { data: { __emnapi__: { type: "loaded", payload: {} } } })));
      return;
    }
    if (message?.__napiRsAddonCrashFlag !== undefined) return; // napi-rs: where to flag a crashed thread
    this.#start();
  }

  #start() {
    started++;
    let real;
    try {
      real = new RealWorker(this.#url, this.#options);
    } catch (e) {
      this.#fail(e);
      return;
    }
    this.#real = real;
    real.onmessage = (e) => {
      this.#heard = true;
      if (this.#answered > 0 && e.data?.__emnapi__?.type === "loaded") {
        this.#answered--;
        return;
      }
      this.#dispatch(new MessageEvent("message", { data: e.data, ports: [...e.ports] }));
    };
    real.onmessageerror = () => this.#dispatch(new MessageEvent("messageerror"));
    real.onerror = (e) => {
      if (!this.#heard) this.#fail(new Error(e.message || "its script did not load"));
      const event = new ErrorEvent("error", { message: e.message, filename: e.filename, lineno: e.lineno, colno: e.colno, error: e.error, cancelable: true });
      if (!this.#dispatch(event)) e.preventDefault();
    };
    for (const { message, list } of this.#kept) real.postMessage(message, list);
    this.#kept = null;
  }

  #fail(cause) {
    workerError ??= new Error(`the worker ${this.#url.replace(location.origin, "")} did not start: ${cause.message ?? cause}`);
    failWorkers(workerError);
  }

  /** Dispatches event, and gives false if a listener prevented its default. */
  #dispatch(event) {
    if (this.#ended) return true;
    return this.dispatchEvent(event);
  }

  terminate() {
    this.#ended = true;
    this.#kept = null;
    this.#real?.terminate();
  }

  // Event handler attributes, called in the order listeners were added, as
  // a Worker's are.
  #handler(type) {
    return this.#handlers[type] ?? null;
  }
  #setHandler(type, fn) {
    if (!(type in this.#handlers)) {
      this.addEventListener(type, (e) => this.#handlers[type]?.call(this, e));
    }
    this.#handlers[type] = typeof fn === "function" ? fn : null;
  }
  get onmessage() {
    return this.#handler("message");
  }
  set onmessage(fn) {
    this.#setHandler("message", fn);
  }
  get onerror() {
    return this.#handler("error");
  }
  set onerror(fn) {
    this.#setHandler("error", fn);
  }
  get onmessageerror() {
    return this.#handler("messageerror");
  }
  set onmessageerror(fn) {
    this.#setHandler("messageerror", fn);
  }
}

// What a hook has as this: enough of Rollup's plugin context for the two
// plugins tried.
const context = (name) => ({
  meta: { udone: true },
  error(e) {
    throw e instanceof Error ? e : new Error(`${name}: ${e}`);
  },
  warn(message) {
    console.warn(`${name}: ${message}`);
  },
});

/** The plugin made for command, made and started on first use. */
async function instance(i, command) {
  const p = plugins[i];
  p.byCommand[command] ??= (async () => {
    const plugin = await p.make({ command });
    if (plugin.buildStart) await plugin.buildStart.call(context(plugin.name));
    return plugin;
  })();
  return p.byCommand[command];
}

/**
 * Imports the plugins at urls and gives, for each, its name and the filter
 * of its transform hook, as a RegExp's source and flags, for udone to test
 * the files against before it sends one; null takes every file.
 */
export async function load(urls, { eager = false } = {}) {
  if (!eager) globalThis.Worker = LazyWorker;
  const found = [];
  for (const url of urls) {
    const { default: make } = await import(url);
    if (typeof make !== "function") throw new Error(`${url}: the default export is not a function that makes the plugin`);
    plugins.push({ url, make, byCommand: {} });
    const plugin = await instance(plugins.length - 1, "dev");
    const t = plugin.transform;
    const id = typeof t === "object" ? t.filter?.id : undefined;
    found.push({
      name: plugin.name ?? url,
      transform: t !== undefined,
      filter: id instanceof RegExp ? { source: id.source, flags: id.flags } : null,
    });
  }
  return found;
}

/**
 * Runs plugin i's transform hook, for command, on code of the file id, and
 * gives { code } or null when the plugin leaves the file as it is. ms is how
 * long the hook took in the page.
 */
export async function transform(i, command, code, id) {
  const plugin = await instance(i, command);
  const t = plugin.transform;
  const handler = typeof t === "function" ? t : t.handler;
  const started = performance.now();
  let out;
  try {
    out = await Promise.race([handler.call(context(plugin.name), code, id), workerFailed]);
  } catch (e) {
    throw workerError ?? e; // what a package whose worker failed throws says less
  }
  const ms = performance.now() - started;
  if (out == null) return null;
  return { code: typeof out === "string" ? out : out.code, ms };
}

globalThis.__udoneHost = { load, transform, started: () => started };
