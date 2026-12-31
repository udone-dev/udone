// The page udone keeps open for plugins (see pluginhost.go). It imports each
// plugin's module and calls its hooks when udone asks, over the DevTools
// protocol. A plugin's module exports, as its default, a function that takes
// { command: "dev" | "build" } and returns a plugin shaped as Rollup's:
//
//   { name, buildStart?(), transform: { filter: { id: /\.tsx$/ }, handler(code, id) } }
//
// transform may also be a plain function, which then takes every file.

const plugins = []; // by index: { url, make, byCommand: { dev, build } }

// Without real workers (Options.Workers), the page's Worker is NoWorker,
// which runs nothing. Loaders that napi-rs generates (Solid's, oxc's,
// Tailwind's) start a pool of workers as they load and wait for each to say
// "loaded", though a synchronous transform never uses them; their scripts
// would not load anyway, since a worker has no import map. NoWorker says
// "loaded". Any other work it is given, a thread to start or async work,
// fails the hooks from then on with workerError, and never hangs them.
let workerError;
let failWorkers;
const workerAsked = new Promise((_, reject) => (failWorkers = reject));
workerAsked.catch(() => {}); // seen by the hooks it fails

class NoWorker extends EventTarget {
  onmessage = null;
  onerror = null;
  onmessageerror = null;
  #url;

  constructor(url) {
    super();
    this.#url = String(url);
  }

  postMessage(data) {
    const emnapi = data?.__emnapi__;
    if (emnapi?.type === "load") {
      // emnapi's pool waits for this before the module is instantiated.
      queueMicrotask(() => this.#answer({ __emnapi__: { type: "loaded", payload: {} } }));
      return;
    }
    if (data?.__napiRsAddonCrashFlag !== undefined) return; // napi-rs: where to flag a crashed thread
    const what = emnapi ? `"${emnapi.type}"` : "work";
    workerError ??= new Error(
      `this package needs workers: it gave its worker ${this.#url.replace(location.origin, "")} ${what} to do, and plugins get no workers`,
    );
    failWorkers(workerError);
    throw workerError;
  }

  #answer(data) {
    const event = new MessageEvent("message", { data });
    this.dispatchEvent(event);
    this.onmessage?.(event);
  }

  terminate() {}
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
export async function load(urls, { workers = false } = {}) {
  if (!workers) globalThis.Worker = NoWorker;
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
    out = await Promise.race([handler.call(context(plugin.name), code, id), workerAsked]);
  } catch (e) {
    throw workerError ?? e; // what a package without its workers throws says less
  }
  const ms = performance.now() - started;
  if (out == null) return null;
  return { code: typeof out === "string" ? out : out.code, ms };
}

globalThis.__udoneHost = { load, transform };
