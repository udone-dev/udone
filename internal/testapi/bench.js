// udone:test's bench, as Deno.bench, and what udone test calls in the page
// over the DevTools protocol once the test harness's runFile has loaded the
// file: count, to tell a file of benchmarks alone, and with -bench, list and
// run, which times n calls of one at a time while udone collects garbage,
// profiles and traces in between.

import { definition } from "./test.js";

// The clock as the page had it, before a test or its harness wraps it.
const now = performance.now.bind(performance);
const registered = [];
let selected = [];

// bench takes what Deno.bench takes: (name, fn), (fn), ({ name, fn, group,
// baseline, ignore, only }), (name, options, fn) and (options, fn).
export function bench(a, b, c) {
  registered.push(definition(a, b, c, "bench"));
}

// count is how many benchmarks the file registered.
export function count() {
  return registered.length;
}

// list selects the benchmarks whose names match pattern, those with only if
// any has it, and says of each what udone test needs to run and report it.
export function list(pattern) {
  const match = pattern ? new RegExp(pattern) : null;
  const only = registered.some((d) => d.only);
  selected = registered.filter((d) => (!only || d.only) && (!match || match.test(d.name)));
  return {
    only,
    benches: selected.map((d) => ({
      name: d.name,
      group: d.group ?? "",
      baseline: d.baseline === true,
      ignore: d.ignore === true,
    })),
  };
}

// Timer is the b a benchmark's function receives: b.start() and b.end()
// time part of a call, as in Deno, where start alone times up to the call's
// end, and end alone from its start.
class Timer {
  #from; // when the part being timed began
  #timing = true;
  timed = 0; // ms of the parts timed, summed over the calls
  used = false; // start or end was called
  constructor(from) {
    this.#from = from;
  }
  start() {
    this.used = true;
    this.#timing = true;
    this.#from = now();
  }
  end() {
    if (!this.#timing) throw new Error("b.end() twice without b.start() between");
    this.used = true;
    this.#timing = false;
    this.timed += now() - this.#from;
  }
  // called ends a call and begins the next.
  called() {
    if (this.#timing) this.timed += now() - this.#from;
    this.#timing = true;
    this.#from = now();
  }
}

// run calls the function of the benchmark at index i of the list n times,
// awaiting it if it returns a promise, and returns the milliseconds they
// took, wall, and those of the part timed, timed: the same, unless it calls
// b.start() and b.end(). The run is a performance.measure entry named after
// the benchmark, so that it shows in a trace.
export async function run(i, n) {
  const d = selected[i];
  const start = now();
  const b = new Timer(start);
  for (let k = 0; k < n; k++) {
    const r = d.fn(b);
    if (r && typeof r.then === "function") await r;
    if (b.used) b.called(); // else not: reading the clock costs a quick call dear
  }
  const end = now();
  performance.measure(d.name, { start, end, detail: { iterations: n } });
  return { wall: end - start, timed: b.used ? b.timed : end - start };
}
