// udone:test's bench, as Deno.bench, and what udone test calls in the page
// over the DevTools protocol once the test harness's runFile has loaded the
// file: count, to tell a file of benchmarks alone, and with -bench, list and
// run, which times n calls of one at a time while udone collects garbage,
// profiles and traces in between.

// The clock as the page had it, before a test or its harness wraps it.
const now = performance.now.bind(performance);
const registered = [];
let selected = [];

// bench takes what Deno.bench takes: (name, fn), (fn), ({ name, fn, group,
// baseline, ignore, only }), (name, options, fn) and (options, fn).
export function bench(a, b, c) {
  let d;
  if (typeof a === "string" && typeof b === "function") d = { name: a, fn: b };
  else if (typeof a === "string" && typeof c === "function") d = { ...b, name: a, fn: c };
  else if (typeof a === "function") d = { name: a.name, fn: a };
  else if (a && typeof b === "function") d = { name: b.name, ...a, fn: b };
  else d = { ...a };
  if (typeof d.fn !== "function") throw new TypeError("bench: no function to run");
  if (!d.name) throw new TypeError("bench: the function has no name; give one");
  registered.push(d);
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
// time part of it, as in Deno.
class Timer {
  #started = -1;
  timed = 0; // ms between start and end, summed over the calls
  used = false; // start was called
  start() {
    this.used = true;
    this.#started = now();
  }
  end() {
    if (this.#started < 0) throw new Error("b.end() before b.start()");
    this.timed += now() - this.#started;
    this.#started = -1;
  }
}

// run calls the function of the benchmark at index i of the list n times,
// awaiting it if it returns a promise, and returns the milliseconds they
// took, wall, and those of the part timed, timed: the same, unless it calls
// b.start() and b.end(). The run is a performance.measure entry named after
// the benchmark, so that it shows in a trace.
export async function run(i, n) {
  const d = selected[i];
  const b = new Timer();
  const start = now();
  for (let k = 0; k < n; k++) {
    const r = d.fn(b);
    if (r && typeof r.then === "function") await r;
  }
  const end = now();
  performance.measure(d.name, { start, end, detail: { iterations: n } });
  return { wall: end - start, timed: b.used ? b.timed : end - start };
}
