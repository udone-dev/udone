// udone:test, the test API, and the harness that runs one test file in this
// page and reports to udone test over a WebSocket.
export { bench } from "./bench.js";

const registered = [];

// test takes what Deno.test takes: (name, fn), (fn), ({ name, fn, ignore,
// only }), (name, options, fn) and (options, fn).
export function test(a, b, c) {
  registered.push(definition(a, b, c, "test"));
}

// definition reads the forms test, a step and bench take; what names which.
export function definition(a, b, c, what) {
  let d;
  if (typeof a === "string" && typeof b === "function") d = { name: a, fn: b };
  else if (typeof a === "string" && typeof c === "function") d = { ...b, name: a, fn: c };
  else if (typeof a === "function") d = { name: a.name, fn: a };
  else if (a && typeof b === "function") d = { name: b.name, ...a, fn: b };
  else d = { ...a };
  if (typeof d.fn !== "function") throw new TypeError(`${what}: no function to run`);
  if (!d.name) throw new TypeError(`${what}: the function has no name; give one`);
  return d;
}

let send = () => {};
// errors holds the uncaught errors of the running test, which fail it.
let errors = null;
// The timers and clock globals the page had before runFile or a test wrapped them.
const { setTimeout: later, clearTimeout: cancelLater } = globalThis;
const realPerfNow = performance.now.bind(performance);
// timers are the timeouts a test started that have neither fired nor been
// cleared; the file ends once they have, so that one that throws fails it.
const timers = new Set();
// tracking says whether a test runs whose timeouts count.
let tracking = false;
let timersEnded = () => {};

class Context {
  #steps = new Set(); // the steps begun and not ended
  failedStep = false; // a step of this test or step failed
  constructor(name, parent) {
    this.name = name;
    this.parent = parent;
    this.origin = location.href;
  }
  // step runs a step and reports whether it passed, as Deno's does.
  step(a, b, c) {
    const d = definition(a, b, c, "t.step");
    const step = run(d, `${this.fullName}/${d.name}`, this).then((result) => {
      if (result === "fail") this.failedStep = true;
      return result !== "fail";
    });
    this.#steps.add(step);
    step.finally(() => this.#steps.delete(step));
    return step;
  }
  get fullName() {
    return this.parent ? `${this.parent.fullName}/${this.name}` : this.name;
  }
  // unawaited waits for the steps the test did not await, and says whether
  // there were any.
  async unawaited() {
    if (this.#steps.size === 0) return false;
    while (this.#steps.size > 0) await Promise.allSettled([...this.#steps]);
    return true;
  }
}

async function run(d, fullName, parent) {
  if (d.ignore) {
    send({ type: "ignore", name: fullName });
    return "ignore";
  }
  send({ type: "start", name: fullName });
  const t = new Context(d.name, parent);
  const outer = errors;
  errors = [];
  const tracked = tracking;
  tracking = tracked || (parent === undefined && d.sanitizeOps !== false);
  const start = realPerfNow();
  // threw, not error, says whether it failed: a test may throw null.
  let threw = false;
  let error;
  try {
    await d.fn(t);
  } catch (e) {
    threw = true;
    error = e;
  }
  // A step left running would end after its test, out of order, or after
  // the file, unseen. Deno fails the test; so does this, once it ends.
  const unawaited = await t.unawaited();
  await new Promise((resolve) => later(resolve, 0)); // for a late rejection
  const ms = realPerfNow() - start;
  if (!threw && errors.length > 0) {
    threw = true;
    error = errors[0];
  }
  errors = outer;
  tracking = tracked;
  if (threw) {
    send({ type: "fail", name: fullName, ms, error: describe(error) });
    return "fail";
  }
  if (unawaited) {
    const message = "a step had not ended when the test did: await t.step(…)";
    send({ type: "fail", name: fullName, ms, error: { message } });
    return "fail";
  }
  if (t.failedStep) {
    send({ type: "fail", name: fullName, ms, error: { message: "a step failed" } });
    return "fail";
  }
  send({ type: "pass", name: fullName, ms });
  return "pass";
}

// trackTimers makes setTimeout and clearTimeout keep timers, while a test
// whose timeouts count runs. Deno's op sanitizer, which sanitizeOps: false
// turns off, fails such a test; this only waits for them.
function trackTimers() {
  globalThis.setTimeout = (fn, ms, ...args) => {
    if (!tracking || typeof fn !== "function") return later(fn, ms, ...args);
    const id = later(() => {
      timers.delete(id);
      try {
        fn(...args);
      } finally {
        if (timers.size === 0) timersEnded();
      }
    }, ms);
    timers.add(id);
    return id;
  };
  globalThis.clearTimeout = (id) => {
    cancelLater(id);
    if (timers.delete(id) && timers.size === 0) timersEnded();
  };
}

function describe(e) {
  if (e instanceof Error) return { message: `${e.name}: ${e.message}`, stack: e.stack ?? "" };
  return { message: `Uncaught ${typeof e === "string" ? e : JSON.stringify(e) ?? String(e)}` };
}

function uncaught(e) {
  if (errors !== null) errors.push(e);
  else send({ type: "uncaught", error: describe(e) });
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

// runFile imports the test file file, runs its tests whose names match the
// regular expression pattern, if any, and reports each as it ends; unless
// tests, it runs none, for udone test -bench. udone's harness page calls it;
// tests do not.
export async function runFile(file, pattern, tests = true) {
  const proto = location.protocol === "https:" ? "wss:" : "ws:";
  const socket = new WebSocket(`${proto}//${location.host}/@udone/test/ws?file=${encodeURIComponent(file)}`);
  await new Promise((resolve, reject) => {
    socket.onopen = resolve;
    socket.onerror = reject;
  });
  send = (m) => socket.send(JSON.stringify(m));
  // A pattern RE2 reads but JavaScript does not, as (?i)a, ends the file
  // here rather than when the page times out.
  let match = null;
  try {
    match = pattern ? new RegExp(pattern) : null;
  } catch (e) {
    send({ type: "run", error: describe(e) });
    send({ type: "done" });
    return;
  }
  addEventListener("error", (event) => uncaught(event.error ?? event.message));
  addEventListener("unhandledrejection", (event) => uncaught(event.reason));
  for (const level of ["log", "info", "warn", "error", "debug"]) {
    const original = console[level];
    console[level] = (...args) => {
      send({ type: "console", level, text: text(args) });
      original.apply(console, args);
    };
  }
  trackTimers();
  try {
    await import(`/${file}`);
  } catch (e) {
    send({ type: "load", error: describe(e) });
    send({ type: "done" });
    return;
  }
  if (!tests) registered.length = 0;
  const only = registered.filter((d) => d.only);
  for (const d of only.length > 0 ? only : registered) {
    if (match && !match.test(d.name)) continue;
    await run(d, d.name, undefined);
  }
  if (only.length > 0) send({ type: "only" });
  if (timers.size > 0) {
    // One that throws fails the file, as an error outside any test.
    send({ type: "timers", count: timers.size });
    await new Promise((resolve) => (timersEnded = resolve));
    await new Promise((resolve) => later(resolve, 0)); // for a late rejection
  }
  send({ type: "done" });
}
