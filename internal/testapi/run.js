// The harness that runs one module for udone run in this page and reports
// to udone over a WebSocket: what the module logs, its default export,
// awaited, and the files it exports.

function describe(e) {
  if (e instanceof Error) return { message: `${e.name}: ${e.message}`, stack: e.stack ?? "" };
  return { message: `Uncaught ${typeof e === "string" ? e : JSON.stringify(e) ?? String(e)}` };
}

function text(args) {
  return args
    .map((a) => {
      if (typeof a === "string") return a;
      if (a instanceof Error) return a.stack ?? String(a);
      try {
        return JSON.stringify(a) ?? String(a);
      } catch {
        return String(a);
      }
    })
    .join(" ");
}

// printed is the default export as udone run prints it: a string as it is,
// anything else as JSON, nothing for undefined.
function printed(value) {
  if (value === undefined) return undefined;
  if (typeof value === "string") return value;
  return JSON.stringify(value, null, 2) ?? String(value);
}

// runModule imports the module file and reports what it gives. udone's
// page calls it; modules do not.
export async function runModule(file) {
  const proto = location.protocol === "https:" ? "wss:" : "ws:";
  const socket = new WebSocket(`${proto}//${location.host}/@udone/test/ws?file=${encodeURIComponent(file)}`);
  await new Promise((resolve, reject) => {
    socket.onopen = resolve;
    socket.onerror = reject;
  });
  const send = (m) => socket.send(JSON.stringify(m));
  addEventListener("error", (event) => send({ type: "uncaught", error: describe(event.error ?? event.message) }));
  // A WebSocket to a host the module may not reach, which udone's
  // Content-Security-Policy stops.
  addEventListener("securitypolicyviolation", (event) => send({ type: "blocked", text: event.blockedURI }));
  addEventListener("unhandledrejection", (event) => send({ type: "uncaught", error: describe(event.reason) }));
  for (const level of ["log", "info", "warn", "error", "debug"]) {
    const original = console[level];
    console[level] = (...args) => {
      send({ type: "console", level, text: text(args) });
      original.apply(console, args);
    };
  }
  try {
    const m = await import(`/${file}`);
    const result = printed(await m.default);
    const files = await m.files;
    if (files !== undefined && (files === null || typeof files !== "object")) {
      throw new TypeError("files: export an object of paths to contents, as { \"src/a.css\": \"…\" }");
    }
    for (const [path, contents] of Object.entries(files ?? {})) {
      if (typeof contents !== "string") throw new TypeError(`files: the contents of ${path} are not a string`);
    }
    for (const [path, contents] of Object.entries(files ?? {})) send({ type: "file", name: path, text: contents });
    if (result !== undefined) send({ type: "result", text: result });
  } catch (e) {
    send({ type: "fail", error: describe(e) });
  }
  send({ type: "done" });
}
