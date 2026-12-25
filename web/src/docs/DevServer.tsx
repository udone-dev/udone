import CodeBlock from "./components/CodeBlock.tsx";
import KnownLimits from "./components/KnownLimits.tsx";

const urls = `cached:     /@udone/npm/solid-js@2.0.5/dist/solid.dev.js
not cached: https://cdn.jsdelivr.net/npm/solid-js@2.0.5/dist/solid.dev.js`;

const hot = `if (import.meta.hot) {
  import.meta.hot.data;        // kept across updates
  import.meta.hot.accept();    // apply updates in place
  import.meta.hot.dispose(fn); // clean up before the next version
  import.meta.hot.invalidate(); // fall back to a full reload
}`;

const worker = `new Worker(new URL("./mix.ts", import.meta.url), { type: "module" });
await context.audioWorklet.addModule(new URL("./meter.ts", import.meta.url));`;

const calls = `// package.json
"github.com/udone-dev/worker": "git:^0.2.0"

// src/mixer.ts
export function mix(a: Float32Array, b: Float32Array): Float32Array {
  return a.map((x, i) => x + b[i]);
}

// src/mixer.worker.ts
import { exposeWorker } from "github.com/udone-dev/worker";
import * as mixer from "#/mixer.ts";

exposeWorker(mixer);

// src/main.ts
import { importWorker } from "github.com/udone-dev/worker";
import type * as Mixer from "#/mixer.ts";

const mixer = importWorker<typeof Mixer>(
  new Worker(new URL("./mixer.worker.ts", import.meta.url), { type: "module" }),
);
await mixer.mix(new Float32Array([1, 2]), new Float32Array([3, 4]));`;

const proxyConfig = `{
  "udone": {
    "proxy": {
      "/api": "http://127.0.0.1:8080",
      "/ws": "$DEV_WS_BASE"
    }
  }
}`;

export default function DevServer() {
  return (
    <>
      <p class="lead">
        <code>udone dev</code> serves the app at <code>http://127.0.0.1:5199</code> and updates the
        page as you edit. This page covers what it serves, hot updates and proxying an API.
      </p>

      <h2>What it serves</h2>
      <ul>
        <li>
          <code>index.html</code> gets the import map at <code>&lt;!-- importmap --&gt;</code>.
        </li>
        <li>
          Modules under <code>src</code> are compiled on request, one file each; only a worker's
          script is bundled.
        </li>
        <li data-since="0.5.0">
          Other files are served only if <code>build</code> would write them (see{" "}
          <a href="/deploying#what-build-writes">What build writes</a>); the rest is a 404 that says
          why, so what works in dev works built. Dotfiles, <code>package.json</code>, lock files and{" "}
          <code>vite.config.*</code> are never served.
        </li>
        <li>
          Packages come from the cache when it holds them, otherwise from the CDN. Either way the
          browser checks each file against its hash.
        </li>
      </ul>
      <CodeBlock code={urls} label="Package URLs" />

      <section data-since="0.8.0">
        <h2>Errors in the terminal</h2>
        <p>
          The terminal <code>udone dev</code> runs in shows the errors of the open page, so that you, or
          a coding agent, need no DevTools to see that it broke: what the app throws, a promise it
          leaves rejected, and what it gives <code>console.error</code>. Each is printed once until the
          page reloads. The line numbers are those of the module as dev serves it.
        </p>
      </section>

      <h2>Hot updates (HMR)</h2>
      <ul>
        <li>
          Solid: components you did not edit keep their state; the edited one starts over.
        </li>
        <li>
          React: with the <a href="/plugins">react-refresh plugin</a>, components keep their state,
          as with Vite. Without it, and for Preact, an edit reloads the page.
        </li>
        <li>A style sheet is swapped without a reload.</li>
        <li data-since="0.7.0">
          After a reload, the page goes back to where it was once the app has rendered that far.
        </li>
        <li>A module that does not compile shows its error over the page.</li>
      </ul>
      <p>
        Modules can use the part of <code>import.meta.hot</code> that{" "}
        <code>solid-js/refresh</code> needs:
      </p>
      <CodeBlock code={hot} label="import.meta.hot" />

      <h2>Workers and worklets</h2>
      <p>
        Start a worker as Vite and webpack have it, with <code>new URL</code> and{" "}
        <code>import.meta.url</code>:
      </p>
      <CodeBlock code={worker} label="src/main.ts" />
      <p>
        A browser gives a worker no import map, so <code>dev</code> and <code>build</code> bundle
        its script with the packages it imports. An edit to it reloads the page. A{" "}
        <code>.js</code> file is bundled only for a worker with <code>type: "module"</code> or a
        worklet; a service worker is served as it is.
      </p>
      <p>
        A file that a package loads from beside itself, such as a <code>.wasm</code>, is not put
        beside the worker yet: udone warns of it. Copy it into <code>src</code>, and give the
        package its URL if it takes one.
      </p>
      <p>
        TypeScript does not know <code>registerProcessor</code> and the rest of a worklet's globals
        by itself. Add <code>@types/audioworklet</code> to <code>devDependencies</code>, and start
        the worklet's file with <code>{'/// <reference types="audioworklet" />'}</code>.
      </p>
      <p>
        A worker and its page can only send each other messages. The{" "}
        <a href="https://github.com/udone-dev/worker">worker</a> package turns them into calls with
        types, whose errors, cancelling and streams work as those of any async function:
      </p>
      <CodeBlock code={calls} label="Call a worker's functions" />

      <h2 data-since="0.5.0">Proxy to a backend</h2>
      <p data-since="0.5.0">
        <code>udone.proxy</code> sends requests whose path starts with a prefix to a backend, as
        Vite's <code>server.proxy</code> does, so the backend needs no CORS in development.
      </p>
      <div data-since="0.5.0">
        <CodeBlock code={proxyConfig} label="package.json" />
      </div>
      <ul data-since="0.5.0">
        <li>
          Path and query are kept. The longest prefix wins; <code>/api</code> also matches{" "}
          <code>/apix</code>.
        </li>
        <li>
          Any method and WebSocket upgrades pass. The backend gets its own <code>Host</code>, and
          the page's in <code>X-Forwarded-Host</code>.
        </li>
        <li>
          A target is an <code>http</code> or <code>https</code> origin with no path, or{" "}
          <code>"$NAME"</code>, an environment variable; while it is unset, the prefix is not
          proxied.
        </li>
        <li>
          Vite's form, <code>{'{"target": "…", "changeOrigin": true}'}</code>, works too; other
          Vite options such as <code>rewrite</code> are an error.
        </li>
        <li data-since="0.6.0">
          <code>"changeOrigin": false</code> passes the page's <code>Host</code> to the backend.
        </li>
        <li>
          A prefix may not cover <code>/src/</code> or <code>/@udone/</code>. A backend that does
          not answer gives a 502. <code>build</code> ignores the proxy.
        </li>
      </ul>

      <KnownLimits>
        <ul>
          <li>
            Only <code>.tsx</code>, <code>.ts</code>, <code>.jsx</code>, <code>.js</code>,{" "}
            <code>.mjs</code> and <code>.css</code> under <code>src</code>, and{" "}
            <code>index.html</code>, are watched. An edit to a module that is not a component
            reloads the page.
          </li>
          <li>The page does not reconnect after the server stops.</li>
        </ul>
      </KnownLimits>
    </>
  );
}
