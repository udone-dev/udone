import CodeBlock from "./components/CodeBlock.tsx";
import KnownLimits from "./components/KnownLimits.tsx";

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
        Leave <code>udone dev</code> running while you work. Save a file, and the page at{" "}
        <code>http://127.0.0.1:5199</code> shows the change.
      </p>

      <h2>What happens when you save</h2>
      <ul>
        <li>
          <strong>A component</strong> updates in place. In React, components keep their state, with
          the <a href="/plugins">react-refresh plugin</a> that new apps have. In Solid, all but the
          one you edited do. In Preact, the page reloads.
        </li>
        <li>
          <strong>A style sheet</strong> is swapped, with no reload.
        </li>
        <li>
          <strong>Any other module</strong> reloads the page, which returns to where you had
          scrolled.
        </li>
      </ul>

      <h2>When something breaks</h2>
      <p>
        A file that does not compile shows its error over the page. Errors while the app runs,
        and what it gives <code>console.error</code>, appear in the terminal, so you, or a coding
        agent, can see them without opening the browser's console.
        <span data-since="0.8.1">
          {" "}
          Each names the line of your source file. So do the errors that <code>udone test</code> and{" "}
          <code>udone shot</code> print.
        </span>
      </p>

      <h2>Proxy to a backend</h2>
      <p>
        If your app calls an API, name the paths and where they go. The browser then sees one
        site, so the backend needs no CORS setup:
      </p>
      <CodeBlock code={proxyConfig} label="package.json" />
      <p>
        <code>"$DEV_WS_BASE"</code> is read from the environment, for an address that differs from
        one machine to the next. WebSockets work too. The proxy is for development only: once
        published, your own server or host answers these paths.
      </p>
      <ul>
        <li>
          A prefix matches everything that starts with it: <code>/api</code> also matches{" "}
          <code>/apix</code>. The longest one wins.
        </li>
        <li>
          A target has no path of its own, and <code>rewrite</code> and Vite's other options are not
          supported. <code>{'{"target": "…", "changeOrigin": false}'}</code> passes on the page's{" "}
          <code>Host</code>.
        </li>
      </ul>

      <h2>Workers and worklets</h2>
      <p>
        Write a worker in TypeScript, import packages in it, and start it with{" "}
        <code>new URL</code>:
      </p>
      <CodeBlock code={worker} label="src/main.ts" />
      <p>
        Instead of sending messages by hand, you can call a worker's functions as if they were in
        the page, with their types, using the{" "}
        <a href="https://github.com/udone-dev/worker">worker</a> package:
      </p>
      <CodeBlock code={calls} label="Call a worker's functions" />
      <p>
        For the types of an audio worklet, add <code>@types/audioworklet</code> to{" "}
        <code>devDependencies</code>, and start its file with{" "}
        <code>{'/// <reference types="audioworklet" />'}</code>.
      </p>

      <KnownLimits>
        <ul>
          <li>
            Reload the page yourself after you edit a JSON file or an image, or restart the server.
          </li>
          <li>
            A package that loads a file of its own from a worker, such as a <code>.wasm</code>, does
            not find it. Copy the file into <code>src</code> and give the package its URL.
          </li>
        </ul>
      </KnownLimits>
    </>
  );
}
