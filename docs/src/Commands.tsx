import { For } from "solid-js";
import type { JSX } from "@solidjs/web";
import CodeBlock from "./components/CodeBlock.tsx";

const usage = `udone new [flags] DIR
udone dev [flags] [DIR]
udone build [flags] [DIR]
udone check [flags] [DIR]
udone test [flags] [DIR]
udone shot [flags] [DIR] [ROUTE...]
udone env [flags] [DIR]
udone tidy [flags] [DIR]
udone upgrade
udone version`;

const cache = `Cache-Control: public, max-age=31536000, immutable`;

interface Command {
  readonly name: string;
  readonly body: JSX.Element;
  readonly since?: string;
}

const commands: readonly Command[] = [
  {
    name: "new DIR",
    body: "Writes an app from a template into DIR, which must be missing or empty, then runs tidy on it.",
  },
  {
    name: "dev",
    body: (
      <>
        Starts the dev server. Fails when js.lock is missing or disagrees with package.json, and
        never rewrites it. See <a href="/dev-server">Dev server</a>.
      </>
    ),
  },
  {
    name: "build",
    body: (
      <>
        Writes the app as static files for any host and base path: the app's modules bundled into
        one file per page, and each package file minified into the output, so the page loads
        nothing from a third party. Fails when js.lock or js.importmap.json is out of date; never
        rewrites them. See <a href="/deploying">Deploying</a>.
      </>
    ),
  },
  {
    name: "check",
    body: (
      <>
        Prints the app's type errors and exits with 1 when there are any. With -browsers or
        -baseline, also checks the web features the app uses against Baseline. See{" "}
        <a href="/getting-started">Getting started</a>.
      </>
    ),
    since: "0.5.0",
  },
  {
    name: "test",
    body: (
      <>
        Runs the tests below src in a headless browser. See <a href="/testing">Testing</a>.
      </>
    ),
    since: "0.6.0",
  },
  {
    name: "shot",
    body:
      "Writes a PNG of each route given (/ by default) as the page shows in the browser udone test uses, the full page once it has settled. / is index.png, /docs/a is docs/a.png. In Git Bash, set MSYS_NO_PATHCONV=1 so routes are not rewritten.",
    since: "0.6.0",
  },
  {
    name: "run FILE",
    body: (
      <>
        Runs a module below src, such as src/gen.ts, in the browser udone test uses, not in Node:
        with the app's packages and import map, and the browser's sandbox, so it reads only the
        app's files, as dev serves them, and reaches no other host unless -allow-net lets it.
        console.log prints to stdout and console.error to stderr as the module runs; then the
        default export, awaited, prints to stdout, a string as it is and anything else as JSON.
        The module writes files only by exporting them, as{" "}
        <code>export const files = {"{"} "src/tokens.css": css {"}"}</code>: udone lists them,
        then writes them, only below src or public. A module that throws writes nothing and
        exits with 1. The page opens no other page and has no WebRTC.
        udone has no scripts: <code>udone run build</code> is an error that names udone build.
      </>
    ),
    since: "0.7.0",
  },
  {
    name: "env",
    body:
      "Prints the app as JSON for udonels and other tools: where its packages are in the cache, its JSX types and its plugins.",
    since: "0.5.0",
  },
  {
    name: "tidy",
    body: (
      <>
        Makes package.json's dependencies match what src imports, then fetches, verifies and locks
        them. See <a href="/packages">Package management</a>.
      </>
    ),
  },
  {
    name: "upgrade",
    body:
      "Replaces udone with the latest release, or the one UDONE_VERSION names, checked against the release's SHA256SUMS.",
  },
  {
    name: "version",
    body: "Prints the version and the date it was released.",
  },
];

const flags = [
  {
    name: "-template",
    value: "name",
    body: "new only: react, preact or solid. Default: react.",
    more: { text: "Also lit or vanilla.", since: "0.6.0" },
  },
  {
    name: "-addr",
    value: "host:port",
    body: "dev only: where it listens. Default: 127.0.0.1:5199.",
  },
  {
    name: "-cdn",
    value: "url",
    body:
      "dev only: where the browser loads packages that are not cached. Default: https://cdn.jsdelivr.net/npm/.",
  },
  {
    name: "-check",
    value: "=false",
    body: "dev only: do not check types in the background.",
    since: "0.5.0",
  },
  { name: "-out", value: "dir", body: "build only: where it writes. Default: DIR/dist." },
  {
    name: "-browsers",
    value: "",
    body: "check only: print the earliest version of each browser that supports every web feature the app uses.",
  },
  {
    name: "-baseline",
    value: "widely",
    body: "check only: fail for each web feature beyond this Baseline: widely, newly or a year such as 2024. Pass it in CI.",
    since: "0.5.0",
  },
  {
    name: "-run",
    value: "regexp",
    body: "test only: run only the tests whose names match.",
    since: "0.6.0",
  },
  {
    name: "-timeout",
    value: "duration",
    body: "test only: fail a test file that has not ended in this time. Default: 1m; 0 for none.",
    since: "0.6.0",
  },
  {
    name: "-parallel",
    value: "n",
    body: "test only: how many test files run at once. Default: up to 4.",
    since: "0.6.0",
  },
  {
    name: "-o",
    value: "path",
    body: "shot only: the directory for the shots, or a .png file for one route. Default: DIR.",
    since: "0.6.0",
  },
  {
    name: "-width, -height",
    value: "n",
    body: "shot only: the viewport in CSS pixels. Default: 1280 by 800; the shot covers the full page.",
    since: "0.6.0",
  },
  {
    name: "-scale",
    value: "n",
    body: "shot only: the device pixel ratio. Default: 2.",
    since: "0.6.0",
  },
  {
    name: "-dark",
    value: "",
    body: "shot only: prefer the dark color scheme.",
    since: "0.6.0",
  },
  {
    name: "-build",
    value: "",
    body: "shot only: shoot DIR/dist as a static host serves it. Run udone build first.",
    since: "0.6.0",
  },
  {
    name: "-allow-net",
    value: "[=host,…]",
    body:
      "run only: let the module reach the network, as Deno's flag does: alone, every host, and udone.proxy's routes; with hosts, as api.example.com or localhost:8080, only those. Without it, a request to another host fails, and udone names the host and the flag.",
    since: "0.7.0",
  },
  {
    name: "-u",
    value: "",
    body: "tidy only: resolve every package again, to the newest version package.json allows.",
  },
  {
    name: "-min-age",
    value: "duration",
    body: "Skip versions published more recently than this. Default: 24h; 0 turns it off.",
  },
  {
    name: "-cache",
    value: "dir",
    body: "The cache directory, shared by all apps. Default: udone in your user cache directory, or UDONE_CACHE.",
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
] as const;

export default function Commands() {
  return (
    <>
      <CodeBlock code={usage} label="Usage" />
      <p>
        DIR is the app, the current directory by default. Flags come before DIR, as in{" "}
        <code>udone dev -addr :3000 my-app</code>.
      </p>

      <h2>Commands</h2>
      <dl class="def-list">
        <For each={commands}>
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

      <h2>Flags</h2>
      <dl class="def-list">
        <For each={flags}>
          {(flag) => (
            <>
              <dt data-since={"since" in flag ? flag.since : undefined}>
                <code>
                  {flag.name} {flag.value}
                </code>
              </dt>
              <dd data-since={"since" in flag ? flag.since : undefined}>
                {flag.body}
                {"more" in flag && <span data-since={flag.more.since}> {flag.more.text}</span>}
              </dd>
            </>
          )}
        </For>
      </dl>

      <h2>Hashed file names</h2>
      <p>
        <code>build</code> names the app's bundles and style sheets by their content, as{" "}
        <code>src/main.1a2b3c4d.js</code>, and puts the packages below a directory named the same
        way, as <code>udone/npm/1a2b3c4d/</code>. Serve those with the header below and revalidate{" "}
        <code>index.html</code>; a returning visitor then fetches <code>index.html</code> alone.
      </p>
      <CodeBlock code={cache} label="Header for hashed files" />
      <p data-since="0.6.0">
        A style sheet is written with the sheets it <code>@import</code>s joined into it, so the
        page loads its style in one request. On a page that shows something before its scripts
        run, <code>@font-face</code> rules with <code>font-display: swap</code> move to a sheet
        linked at the end of the body, so they do not hold up the first paint.
      </p>

      <h2 data-since="0.5.0">What goes into the output</h2>
      <div data-since="0.5.0">
        <p>
          <code>index.html</code>, what it, the modules and the style sheets refer to (by import,{" "}
          <code>new URL("./logo.svg", import.meta.url)</code>, <code>url()</code>,{" "}
          <code>@import</code>, <code>src</code> or <code>href</code>), the packages, and these
          files beside <code>index.html</code>, which are asked for by a fixed URL:{" "}
          <code>favicon.ico</code>, <code>apple-touch-icon.png</code>, <code>robots.txt</code>,{" "}
          <code>ads.txt</code>, <code>_headers</code>, <code>_redirects</code>,{" "}
          <code>_routes.json</code>, <code>_worker.js</code>, <code>404.html</code>,{" "}
          <code>CNAME</code> and <code>.well-known/</code>.
        </p>
        <p>
          Nothing else: no <code>README.md</code>, tests or other tools' config, and no{" "}
          <code>public</code> directory. Put an image beside the module that uses it. A URL in a
          string is not followed, so register a service worker as{" "}
          <code>{'register(new URL("../sw.js", import.meta.url))'}</code>. <code>dev</code> serves
          the same files and answers the rest with a 404 that says why.
        </p>
        <p>
          <code>build</code> stops when <code>index.html</code> links a file the page will not
          find, as one under Vite's <code>public/</code>, and says where it goes.
        </p>
        <p data-since="0.6.0">
          The packages' license comments are gathered in <code>udone/licenses.txt</code>, which
          the page does not load.
          <span data-since="0.7.0">
            {" "}
            It lists those of the package files whose code is in the output: a file that tree
            shaking leaves out lists none.
          </span>
        </p>
      </div>

      <h2>Not implemented yet</h2>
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
