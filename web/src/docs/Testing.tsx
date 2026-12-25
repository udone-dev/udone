import CodeBlock from "./components/CodeBlock.tsx";

const test = `import { test } from "udone:test";
import { assertEquals } from "@std/assert";
import { add } from "#/math.ts";

test("adds", () => {
  assertEquals(add(2, 2), 4);
});`;

const domTest = `import { test } from "udone:test";
import { assertEquals } from "@std/assert";
import { renderCounter } from "#/counter.ts";

test("increments on click", () => {
  const root = document.createElement("div");
  document.body.append(root);
  renderCounter(root);
  root.querySelector("button")!.click();
  assertEquals(root.textContent, "Count: 1");
});`;

const named = `udone test src/features/chat/parse_test.ts
udone test src/features/chat/*_test.ts
udone test -run '^parses' my-app my-app/src/parse_test.ts`;

const output = `$ udone test
ok  	src/math_test.ts	0.369s
ok  	src/ui/dom.test.ts	0.406s`;

const virtual = `// package.json
"github.com/udone-dev/synctest": "git:^0.4.0"

// src/timer_test.ts
import { test } from "udone:test";
import { assertEquals } from "@std/assert";
import * as synctest from "github.com/udone-dev/synctest";

test("fires after 5 s", async (t) => {
  await synctest.test(t, async () => {
    let fired = 0;
    setTimeout(() => fired++, 5_000);
    await synctest.sleep(5_000); // no real 5 s
    assertEquals(fired, 1);
  });
});`;

const benchmark = `import { bench } from "udone:test";
import { parse } from "#/parse.ts";

bench("parse a long message", () => {
  parse(longMessage);
});

bench({ name: "parse in place", group: "parse", baseline: true, fn(b) {
  const text = makeText(500); // setup, not timed
  b.start();
  parse(text);
  b.end();
} });

bench("parse by regexp", { group: "parse" }, () => {
  parseByRegExp(longMessage);
});`;

const benchOutput = `$ udone test -bench -benchmem
goos: linux
goarch: amd64
pkg: src/chat/parse_bench_test.ts
browser: HeadlessChrome/159.0.8154.59
Benchmarkparse_a_long_message	  163482	      7342 ns/op	    2311 B/op
Benchmarkparse_in_place      	  412954	      2896 ns/op	     980 B/op
Benchmarkparse_by_regexp     	  103117	     11604 ns/op	    4096 B/op
summary of group parse
  parse in place
     4.01x faster than parse by regexp
ok  	src/chat/parse_bench_test.ts	4.112s`;

const compare = `udone test -bench -count=10 > old.txt
# change the code
udone test -bench -count=10 > new.txt
go run golang.org/x/perf/cmd/benchstat@latest old.txt new.txt`;

const workflow = `steps:
  - uses: actions/checkout@v7
  - run: |
      curl -fsSL https://udone.dev/install.sh | sh
      echo "$HOME/.udone/bin" >> "$GITHUB_PATH"
  - run: udone test`;

const remote = `chromium --headless --remote-debugging-port=9222 \\
  --autoplay-policy=no-user-gesture-required --lang=en-US
UDONE_BROWSER=http://127.0.0.1:9222 udone test`;

export default function Testing() {
  return (
    <>
      <p class="lead">
        <code>udone test</code> runs the files below <code>src</code> named as{" "}
        <code>a_test.ts</code>, <code>a.test.tsx</code> or <code>a.spec.ts</code> in a headless
        browser, compiled as <code>dev</code> serves the app, so the DOM, <code>fetch</code> and
        the rest are real.
      </p>

      <h2>Write a test</h2>
      <CodeBlock code={test} label="src/math_test.ts" />
      <p>
        <code>test</code> from <code>"udone:test"</code> takes what <code>Deno.test</code> takes,{" "}
        <code>t.step</code> included; bring your own assertions, such as <code>@std/assert</code>.
        The DOM, <code>fetch</code> and <code>localStorage</code> are the browser's own:
      </p>
      <CodeBlock code={domTest} label="src/ui/dom.test.ts" />
      <CodeBlock code={output} label="Output" />
      <p>
        Each file runs in its own page, with its own storage, up to four at once. A test fails as
        in <code>deno test</code>: it throws, leaves a step unawaited, or a timer it started throws
        after it ended. Tests cannot read the file system yet.
      </p>
      <p data-since="0.7.0">
        To run some files only, name them after the app's directory, if any, as a shell completes
        them; a glob covers a directory. udone reads no other file. <code>-run</code> still narrows
        by name within them, and <code>-inspect</code> pauses only on them. A name that is not a
        test file of the app is an error.
      </p>
      <CodeBlock code={named} label="Some files" />

      <h2>Timers, workers and audio</h2>
      <p>
        To test code that waits, put the test on a virtual clock with the{" "}
        <a href="https://github.com/udone-dev/synctest">synctest</a> package, as Go's{" "}
        <code>testing/synctest</code> does. Inside <code>synctest.test(t, fn)</code>, timers,{" "}
        <code>Date</code>, <code>performance.now</code>, <code>requestAnimationFrame</code>,{" "}
        <code>AudioContext</code> and <code>OfflineAudioContext</code> share one clock across the
        page and every worker it starts, without changing the app's code.{" "}
        <code>synctest.sleep(ms)</code> moves the clock and fires the timers due, in order;{" "}
        <code>synctest.wait()</code> waits until the workers' messages and the promises settle,
        without moving it. Other tests stay on real time. CSS animations do not follow the clock.
      </p>
      <CodeBlock code={virtual} label="A test on a virtual clock" />

      <h2 data-since="0.7.0">Benchmarks</h2>
      <div data-since="0.7.0">
        <p>
          <code>bench</code> from <code>"udone:test"</code> takes what <code>Deno.bench</code>{" "}
          takes: a name, a function, and <code>group</code>, <code>baseline</code>,{" "}
          <code>ignore</code> and <code>only</code>; <code>b.start()</code> and{" "}
          <code>b.end()</code> time part of the call. Call it in any test file, as Go has
          benchmarks in any <code>_test.go</code>; to keep them apart, name the file as{" "}
          <code>parse_bench_test.ts</code>. <code>udone test</code> runs the tests and not the
          benchmarks; <code>udone test -bench</code> runs the benchmarks and not the tests, one file
          at a time, in pages that are cross-origin isolated, where <code>performance.now</code> is
          precise to 5 µs. A test file that, with all it imports, never imports{" "}
          <code>bench</code> gets no page. <code>-run</code> narrows either by name.
        </p>
        <CodeBlock code={benchmark} label="src/chat/parse_bench_test.ts" />
        <p>
          Each benchmark runs as <code>go test -bench</code> runs one: once, then more calls at
          each run until a run lasts <code>-benchtime</code> (<code>1s</code>, or a count such as{" "}
          <code>100x</code>); the runs before the last warm it up, and garbage is collected before
          each. The output is Go's benchmark format, with the benchmarks of each group compared as{" "}
          <code>deno bench</code> does.
        </p>
        <CodeBlock code={benchOutput} label="Output" />
        <p>
          udone keeps no results. To compare two versions of the code, run each with{" "}
          <code>-count</code> and give both outputs to{" "}
          <a href="https://pkg.go.dev/golang.org/x/perf/cmd/benchstat">benchstat</a>, which tells
          a change from noise.
        </p>
        <CodeBlock code={compare} label="Before and after" />
        <ul>
          <li>
            <code>-benchmem</code> adds the bytes each call allocates on the JavaScript heap, as
            V8's sampling heap profiler estimates them, from one more run. They count the whole
            call, setup too, and are close once a run allocates some megabytes: with{" "}
            <code>-benchtime=10x</code>, less so.
          </li>
          <li>
            <code>-cpu-throttle=4</code> slows the CPU four times, as DevTools does, for numbers
            nearer a slow phone's.
          </li>
          <li>
            <code>-cpuprofile=cpu.cpuprofile</code> writes a CPU profile of the benchmarks, and{" "}
            <code>-trace=trace.json</code> a trace with layout, style and paint; open either in
            Chrome DevTools' Performance panel, a trace also in{" "}
            <a href="https://ui.perfetto.dev">ui.perfetto.dev</a>. Each run is a{" "}
            <code>performance.measure</code> named after its benchmark, so the trace shows it as a
            span. They cover one test file: when more than one would run benchmarks, name the one, as in{" "}
            <code>udone test -bench -cpuprofile=cpu.cpuprofile src/chat/parse_bench_test.ts</code>.
          </li>
        </ul>
      </div>

      <h2>Browser</h2>
      <p>
        By default, tests run in <code>chrome-headless-shell</code> from{" "}
        <a href="https://googlechromelabs.github.io/chrome-for-testing/">Chrome for Testing</a>, at
        a version udone pins with its SHA-256. The first run downloads it (about 130 MB) into the
        cache; <code>-offline</code> uses that one. It runs in English, with autoplay allowed, and
        is stopped when the tests end. Linux on ARM has no such build.
      </p>
      <p>
        To use a Chromium of your own, set <code>UDONE_BROWSER</code> to its DevTools endpoint ({" "}
        <code>http://host:port</code> or <code>ws://…</code>). Start it on the same machine with
        the flags your tests need:
      </p>
      <CodeBlock code={remote} label="A browser of your own" />

      <h2 data-since="0.7.0">Debugging in DevTools</h2>
      <p data-since="0.7.0">
        <code>udone test -inspect</code> runs the tests in a window of the Chrome, Chromium or Edge
        installed on the machine, with DevTools open on each file's page, as{" "}
        <code>node --inspect-brk</code> does: each page waits before its tests, once the modules it
        imports have loaded, so you can set breakpoints in the app's TypeScript, which DevTools
        shows through the source maps udone serves, and resume. The files run one at a time, with
        no timeout. chrome-headless-shell has no window, so it is not used.
      </p>
      <p data-since="0.7.0">
        udone also prints each page's DevTools URL; paste it into Chrome's address bar to debug the
        page from there. With <code>UDONE_BROWSER</code>, udone opens no window and that URL is the
        way in. On a machine with no display, as in CI, <code>-inspect</code> fails unless{" "}
        <code>UDONE_BROWSER</code> is set.
      </p>

      <h2>In CI</h2>
      <p>
        Install udone and run <code>udone test</code>; it downloads the browser itself. Caching
        the browser between jobs does not pay off.
      </p>
      <CodeBlock code={workflow} label=".github/workflows/test.yml" />

      <h2>Linux sandbox</h2>
      <p>
        Where the system forbids unprivileged user namespaces (Ubuntu 24.04 and GitHub's{" "}
        <code>ubuntu-latest</code>), or udone runs as root or in a Docker container, udone starts
        the browser with <code>--no-sandbox</code> and says so. It runs only your tests and the
        packages in your <code>js.lock</code>. To keep the sandbox, allow the namespaces:{" "}
        <code>sudo sysctl -w kernel.apparmor_restrict_unprivileged_userns=0</code>.
      </p>
      <p>
        If the browser exits at once, as in a slim container missing a library, udone prints what
        it said.
      </p>
    </>
  );
}
