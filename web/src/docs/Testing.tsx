import CodeBlock from "./components/CodeBlock.tsx";
import KnownLimits from "./components/KnownLimits.tsx";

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

const coverageOutput = `$ udone test -coverage
ok  	src/chat/parse_test.ts	0.412s
ok  	src/ui/dom.test.ts	0.388s
coverage of lines, in coverage/lcov.info:
  92.3%	src/chat/parse.ts (24/26)
  75.0%	src/ui/Message.tsx (12/16)
  85.7%	total (36/42)`;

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

// CI installs these (docker/test).
const libraries = import.meta.glob("/src/docs/docker/libraries.sh", {
  query: "?raw",
  import: "default",
  eager: true,
})["/src/docs/docker/libraries.sh"]!.trim();

export default function Testing() {
  return (
    <>
      <p class="lead">
        <code>udone test</code> runs your tests in a real browser, so a test can click a button and
        see what your users would. There is no test runner to choose and no DOM to fake.
      </p>

      <h2>Write a test</h2>
      <p>
        Put it beside the code, in a file whose name ends in <code>_test.ts</code>,{" "}
        <code>.test.ts</code> or <code>.spec.ts</code> (or <code>.tsx</code>):
      </p>
      <CodeBlock code={domTest} label="src/ui/dom.test.ts" />
      <CodeBlock code={output} label="Output" />
      <p>
        <code>test</code> works as <code>Deno.test</code> does, with steps by <code>t.step</code>.
        For assertions, use a package you like, such as <code>@std/assert</code>. Packages that only
        tests use go in <code>devDependencies</code>, which you write yourself.
      </p>
      <p>
        Each file has a page and storage of its own, so files cannot disturb each other.
      </p>

      <h2>Run some of the tests</h2>
      <p>
        Name the files, or give a part of the tests' names to <code>-run</code>:
      </p>
      <CodeBlock code={named} label="Some files" />

      <h2>Find out why a test fails</h2>
      <p>
        <code>udone test -inspect</code> opens the tests in your own Chrome or Edge, with DevTools
        open, and waits before they start. Set a breakpoint in your TypeScript, and resume.
      </p>

      <section data-since="0.10.0">
        <h2>See what the tests run</h2>
        <p>
          <code>udone test -coverage</code> also counts the lines of <code>src</code> that the
          tests run, as V8 counts them, and maps them to your TypeScript. It prints the share of
          each file's lines that ran, and writes them as lcov to{" "}
          <code>coverage/lcov.info</code>, which Codecov, Coveralls and editors read:
        </p>
        <CodeBlock code={coverageOutput} label="Output" />
        <p>
          To write it elsewhere, as CI may want, name the file with{" "}
          <code>-coverprofile</code>, which implies <code>-coverage</code>.
        </p>
        <p>
          It counts only the files the tests import, not the tests themselves, packages, or code
          that runs in workers. A line counts as run if any part of it ran.
        </p>
      </section>

      <h2>Test code that waits</h2>
      <p>
        A test of a five-second timer need not take five seconds. With the{" "}
        <a href="https://github.com/udone-dev/synctest">synctest</a> package, the test moves the
        clock itself, for timers, dates, animation frames, audio and workers alike, and your app's
        code stays as it is:
      </p>
      <CodeBlock code={virtual} label="A test on a virtual clock" />

      <h2>In CI</h2>
      <p>
        Install udone and run <code>udone test</code>. It brings its own browser.
      </p>
      <CodeBlock code={workflow} label=".github/workflows/test.yml" />

      <h2>Benchmarks</h2>
      <p>
        To know whether a change made your code faster, write a benchmark in any test file and run{" "}
        <code>udone test -bench</code>:
      </p>
      <CodeBlock code={benchmark} label="src/chat/parse_bench_test.ts" />
      <CodeBlock code={benchOutput} label="Output" />
      <p>
        One run says little, as timings vary. Run each version ten times, and let{" "}
        <a href="https://pkg.go.dev/golang.org/x/perf/cmd/benchstat">benchstat</a> tell a real change
        from noise:
      </p>
      <CodeBlock code={compare} label="Before and after" />
      <p>
        To see where the time goes, or how it feels on a slow phone, see the flags under{" "}
        <a href="/commands#test">Commands</a>.
      </p>

      <h2>Using another browser</h2>
      <p>
        udone downloads a Chrome without a window, about 130 MB, the first time. To use a Chromium
        of your own, start it on the same machine and name its address. On Linux on ARM
        <span data-since="0.10.0">{" "}before udone 0.10.0</span>, udone has none to download, so do this:
      </p>
      <CodeBlock code={remote} label="A browser of your own" />
      <p data-since="0.8.1">
        Or let udone start it: set <code>UDONE_BROWSER</code> to its full path, as{" "}
        <code>/usr/bin/chromium</code>.
      </p>
      <p id="libraries">
        A bare Debian or Ubuntu, as in most container images, lacks libraries that Chrome needs.
        On current ones, install them with:
      </p>
      <CodeBlock code={libraries} label="Shell" />
      <p>
        On Linux systems that forbid it, such as Ubuntu 24.04 and most containers, the browser runs
        without its sandbox, and udone says so. It loads only your tests and the packages you have
        locked.
      </p>

      <KnownLimits>
        <ul>
          <li>Tests cannot read files.</li>
          <li>
            CSS animations do not follow <code>synctest</code>'s clock.
          </li>
        </ul>
      </KnownLimits>
    </>
  );
}
