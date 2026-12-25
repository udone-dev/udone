import { For } from "solid-js";
import type { JSX } from "@solidjs/web";
import CodeBlock from "./components/CodeBlock.tsx";

const usage = `udone new [flags] DIR
udone dev [flags] [DIR]
udone build [flags] [DIR]
udone check [flags] [DIR]
udone fmt [-check] [PATH...]
udone test [flags] [DIR] [FILE...]
udone shot [flags] [DIR] [ROUTE...]
udone env [flags] [DIR]
udone tidy [flags] [DIR]
udone upgrade
udone version`;

interface Command {
  readonly name: string;
  readonly body: JSX.Element;
  readonly since?: string;
}

interface CommandGroup {
  readonly title: string;
  readonly items: readonly Command[];
}

const commandGroups: readonly CommandGroup[] = [
  {
    title: "Create and run",
    items: [
      {
        name: "new DIR",
        body: "Writes an app from a template into DIR, which must be missing or empty, then runs tidy on it.",
      },
      {
        name: "dev",
        body: (
          <>
            Starts the dev server. Fails when js.lock is missing or disagrees with package.json, and
            never rewrites it. See <a href="/dev-server">Dev server and HMR (udone dev)</a>.
          </>
        ),
      },
      {
        name: "build",
        body: (
          <>
            Writes the app as static files to dist. Fails when js.lock or js.importmap.json is out
            of date; never rewrites them. See <a href="/deploying">Deploying (udone build)</a>.
          </>
        ),
      },
    ],
  },
  {
    title: "Check and capture",
    items: [
      {
        name: "check",
        body: (
          <>
            Prints the app's type errors and exits with 1 when there are any. With -browsers or
            -baseline, also checks the web features the app uses against Baseline. See{" "}
            <a href="/getting-started#type-checking">Getting started</a>.
          </>
        ),
        since: "0.5.0",
      },
      {
        name: "fmt",
        body: (
          <>
            Formats the app's TypeScript and JavaScript in place, as gofmt formats Go: one format,
            no settings, whitespace only, and it leaves a file as it is rather than change what the
            program reads. <code>-check</code> lists the files whose format differs, and fails.
          </>
        ),
        since: "0.8.0",
      },
      {
        name: "test",
        body: (
          <>
            Runs the tests below src in a headless browser, or only those of each FILE named. See{" "}
            <a href="/testing">Testing (udone test)</a>.
          </>
        ),
        since: "0.6.0",
      },
      {
        name: "shot",
        body: (
          <>
            Writes a PNG of each route given (/ by default) as the page shows in the browser udone test
            uses, the full page once it has settled. / is index.png, /docs/a is docs/a.png.{" "}
            <span data-since="0.8.0">
              A route with a #fragment is the screen it scrolls to, as /docs#install is
              docs.install.png. Pages that honor prefers-reduced-motion are shot as they end, not
              part way through. What the page logs as errors and warnings is printed, and shot fails,
              once the PNGs are written, if a page throws an error that nothing catches.{" "}
            </span>
            In Git Bash, set MSYS_NO_PATHCONV=1 so routes are not rewritten.
          </>
        ),
        since: "0.6.0",
      },
    ],
  },
  {
    title: "Packages and tools",
    items: [
      {
        name: "tidy",
        body: (
          <>
            Makes package.json's dependencies match what src imports, then fetches, verifies and
            locks them. See <a href="/packages">Package management (udone tidy)</a>.
          </>
        ),
      },
      {
        name: "env",
        body:
          "Prints the app as JSON for udonels and other tools: where its packages are in the cache, its JSX types and its plugins.",
        since: "0.5.0",
      },
    ],
  },
  {
    title: "udone itself",
    items: [
      {
        name: "upgrade",
        body:
          "Replaces udone with the latest release, or the one UDONE_VERSION names, checked against the release's SHA256SUMS.",
      },
      {
        name: "version",
        body: "Prints the version and the date it was released.",
      },
    ],
  },
];

interface Flag {
  readonly name: string;
  readonly value: string;
  readonly body: string;
  readonly since?: string;
  readonly more?: { readonly text: string; readonly since: string };
}

interface FlagGroup {
  readonly title: string;
  readonly items: readonly Flag[];
}

const flagGroups: readonly FlagGroup[] = [
  {
    title: "All commands but upgrade and version",
    items: [
      {
        name: "-min-age",
        value: "duration",
        body: "Skip versions published more recently than this. Default: 24h; 0 turns it off.",
      },
      {
        name: "-cache",
        value: "dir",
        body:
          "The cache directory, shared by all apps. Default: udone in your user cache directory, or UDONE_CACHE.",
      },
      {
        name: "-offline",
        value: "",
        body:
          "Make no request: use only the cache, and fail naming the first thing missing. Run the command once online first.",
        since: "0.5.0",
      },
      {
        name: "-v",
        value: "",
        body: "Also log every request and fetched package.",
        more: { text: "With test: print each test as it runs, and what it logs.", since: "0.6.0" },
      },
    ],
  },
  {
    title: "new",
    items: [
      {
        name: "-template",
        value: "name",
        body: "react, preact or solid. Default: react.",
        more: { text: "Also lit or vanilla.", since: "0.6.0" },
      },
    ],
  },
  {
    title: "dev",
    items: [
      {
        name: "-addr",
        value: "host:port",
        body: "Where it listens. Default: 127.0.0.1:5199.",
      },
      {
        name: "-cdn",
        value: "url",
        body:
          "Where the browser loads packages that are not cached. Default: https://cdn.jsdelivr.net/npm/.",
      },
      {
        name: "-check",
        value: "=false",
        body: "Do not check types in the background.",
        since: "0.5.0",
      },
    ],
  },
  {
    title: "build",
    items: [
      {
        name: "-out",
        value: "dir",
        body: "Where the output goes. Default: DIR/dist.",
      },
      {
        name: "-base",
        value: "path",
        body:
          "The path the output is served at, which the page's URLs start with, as /app/; ./ writes them relative to index.html. Default: /. See Deploying.",
        since: "0.7.0",
      },
      {
        name: "-allow-unrendered",
        value: "",
        body:
          "With udone.prerender set, write a page that does not render as it was built, with a warning, rather than fail. See Prerendering.",
        since: "0.8.0",
      },
    ],
  },
  {
    title: "check",
    items: [
      {
        name: "-browsers",
        value: "",
        body:
          "Print the earliest version of each browser that supports every web feature the app uses.",
      },
      {
        name: "-baseline",
        value: "widely",
        body:
          "Fail for each web feature beyond this Baseline: widely, newly or a year such as 2024. Pass it in CI.",
        since: "0.5.0",
      },
    ],
  },
  {
    title: "test",
    items: [
      {
        name: "-run",
        value: "regexp",
        body: "Run only the tests whose names match.",
        since: "0.6.0",
      },
      {
        name: "-timeout",
        value: "duration",
        body: "Fail a test file that has not ended in this time. Default: 1m; 0 for none.",
        since: "0.6.0",
      },
      {
        name: "-parallel",
        value: "n",
        body: "How many test files run at once. Default: up to 4.",
        since: "0.6.0",
      },
      {
        name: "-inspect",
        value: "",
        body:
          "Run in a Chrome or Edge window with DevTools open, one file at a time with no timeout, each waiting before its tests.",
        since: "0.7.0",
      },
      {
        name: "-bench",
        value: "",
        body: "Run the benchmarks, not the tests, one file at a time. -timeout is 10m with it.",
        since: "0.7.0",
      },
      {
        name: "-benchtime",
        value: "duration",
        body: "With -bench: how long each benchmark runs, or how many times, as 100x. Default: 1s.",
        since: "0.7.0",
      },
      {
        name: "-count",
        value: "n",
        body: "With -bench: run each benchmark n times, a line each, for benchstat. Default: 1.",
        since: "0.7.0",
      },
      {
        name: "-benchmem",
        value: "",
        body: "With -bench: also print the bytes each call allocates.",
        since: "0.7.0",
      },
      {
        name: "-cpu-throttle",
        value: "n",
        body: "With -bench: slow the CPU n times. Default: 1.",
        since: "0.7.0",
      },
      {
        name: "-cpuprofile, -trace",
        value: "file",
        body:
          "With -bench: write a CPU profile, or a trace, of the benchmarks of one test file to file, for Chrome DevTools' Performance panel.",
        since: "0.7.0",
      },
    ],
  },
  {
    title: "shot",
    items: [
      {
        name: "-o",
        value: "path",
        body: "The directory for the shots, or a .png file for one route. Default: DIR.",
        since: "0.6.0",
      },
      {
        name: "-width, -height",
        value: "n",
        body: "The viewport in CSS pixels. Default: 1280 by 800; the shot covers the full page.",
        since: "0.6.0",
      },
      {
        name: "-scale",
        value: "n",
        body: "The device pixel ratio. Default: 2.",
        since: "0.6.0",
      },
      {
        name: "-dark",
        value: "",
        body: "Prefer the dark color scheme.",
        since: "0.6.0",
      },
      {
        name: "-build",
        value: "",
        body: "Shoot DIR/dist as a static host serves it. Run udone build first.",
        since: "0.6.0",
      },
      {
        name: "-screens",
        value: "",
        body: "Shoot each screen a reader scrolls through, from the top, or from the route's #fragment, down, as index.1.png, index.2.png and so on, in place of the full page.",
        since: "0.8.0",
      },
    ],
  },
  {
    title: "tidy",
    items: [
      {
        name: "-u",
        value: "",
        body: "Resolve every package again, to the newest version package.json allows.",
      },
    ],
  },
];

export default function Commands() {
  return (
    <>
      <p class="lead">
        Run a command from the app directory, or pass its directory as DIR. Flags come before DIR,
        as in <code>udone dev -addr :3000 my-app</code>.
      </p>
      <CodeBlock code={usage} label="Usage" />

      <h2>Commands</h2>
      <For each={commandGroups}>
        {(group) => (
          <>
            <h3>{group.title}</h3>
            <dl class="def-list">
              <For each={group.items}>
                {(command) => (
                  <>
                    <dt data-since={command.since}>
                      <code>{command.name}</code>
                    </dt>
                    <dd data-since={command.since}>{command.body}</dd>
                  </>
                )}
              </For>
            </dl>
          </>
        )}
      </For>

      <h2>Flags</h2>
      <For each={flagGroups}>
        {(group) => (
          <>
            <h3>{group.title}</h3>
            <dl class="def-list">
              <For each={group.items}>
                {(flag) => (
                  <>
                    <dt data-since={flag.since}>
                      <code>
                        {flag.name} {flag.value}
                      </code>
                    </dt>
                    <dd data-since={flag.since}>
                      {flag.body}
                      {flag.more && (
                        <span data-since={flag.more.since}> {flag.more.text}</span>
                      )}
                    </dd>
                  </>
                )}
              </For>
            </dl>
          </>
        )}
      </For>

      <h2>Not yet supported</h2>
      <ul>
        <li>
          <code>add &lt;package&gt;</code>, and <code>tidy -u</code> for a single package
        </li>
        <li>
          Source maps in the output of <code>build</code>
        </li>
      </ul>
    </>
  );
}
