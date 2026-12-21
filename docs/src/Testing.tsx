import CodeBlock from "./components/CodeBlock.tsx";

const test = `import { test } from "udone:test";
import { assertEquals } from "@std/assert";
import { add } from "./math.ts";

test("adds", () => {
  assertEquals(add(2, 2), 4);
});`;

const domTest = `import { test } from "udone:test";
import { assertEquals } from "@std/assert";
import { renderCounter } from "./counter.ts";

test("increments on click", () => {
  const root = document.createElement("div");
  document.body.append(root);
  renderCounter(root);
  root.querySelector("button")!.click();
  assertEquals(root.textContent, "Count: 1");
});`;

const output = `$ udone test
ok  	src/math_test.ts	0.369s
ok  	src/ui/dom.test.ts	0.406s`;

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
