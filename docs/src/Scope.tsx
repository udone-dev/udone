import { For, Show } from "solid-js";
import type { JSX } from "@solidjs/web";

const repo = "https://github.com/udone-dev/udone";

const rules = [
  "Package code does what it was published to do. udone may change where an import points, add a small module of its own, or, in a build, minify, join and shake package files.",
  "No fixes for one particular library: what udone handles follows a web or npm convention any package can use.",
  "A different way of running packages is a plugin you turn on by name.",
  "What udone decides about your packages is written where you can read it: js.importmap.json, and, for build, shaken.json in the output.",
  "Package code never runs with your machine's rights, only in a browser.",
  "What does not fit these rules is an error that says why, not a workaround.",
] as const;

interface NotHandled {
  readonly name: string;
  readonly body: string;
  readonly link?: { readonly href: string; readonly label: string };
}

const notHandled: readonly NotHandled[] = [
  {
    name: "Install scripts",
    body:
      "udone never runs code from a package on your machine, so a package that must build itself on install does not work.",
  },
  {
    name: "Third-party build plugins",
    body: "udone runs no third-party plugin code, Vite plugins included.",
  },
  { name: "Node's built-in modules", body: "The app runs in a browser, which has none of them." },
  {
    name: "Server Components and Server Functions",
    body: "They need a bundler that splits the app between server and browser.",
    link: { href: `${repo}/discussions/36`, label: "Why" },
  },
  {
    name: "Server-side rendering",
    body:
      "udone has no JavaScript runtime on the server. Your server, in any language, serves the built files and its API, and fills in a page's first HTML from its own templates.",
    link: { href: `${repo}/discussions/248`, label: "ADR 0014" },
  },
  {
    name: "Two versions of one package",
    body: "An error for now.",
    link: { href: `${repo}/issues/23`, label: "Issue" },
  },
];

interface HandledItem {
  readonly body: JSX.Element;
  readonly since?: string;
}

interface HandledGroup {
  readonly title: string;
  readonly items: readonly HandledItem[];
}

const handledGroups: readonly HandledGroup[] = [
  {
    title: "Your code",
    items: [
      {
        body: (
          <>
            <strong>TypeScript and JSX</strong>, compiled for the runtime plugin the app turns on:
            on request in <code>dev</code>, ahead of time by <code>build</code>.
          </>
        ),
      },
      {
        since: "0.5.0",
        body: (
          <>
            <strong>Imports as TypeScript resolves them</strong>: without extensions,{" "}
            <code>@/</code> for <code>src</code>, or from the app root. Only your app's imports are
            rewritten.
          </>
        ),
      },
      {
        since: "0.5.0",
        body: (
          <>
            <strong>Style sheets, CSS modules, images</strong>:{" "}
            <code>import "./index.css"</code>,{" "}
            <code>import styles from "./card.module.css"</code> and{" "}
            <code>import logo from "./logo.svg"</code> work with no plugin.
          </>
        ),
      },
    ],
  },
  {
    title: "Packages",
    items: [
      {
        body: (
          <>
            <strong>Package imports</strong>: an import map points each name at a file of the
            locked version, with its hash, and redirects a missing extension or folder index. It
            also defines <code>process.env.NODE_ENV</code>, and nothing else of Node.
          </>
        ),
      },
      {
        body: (
          <>
            <strong>
              Barrel entries, in packages marked <code>"sideEffects": false</code>
            </strong>
            : the name points at a small module that re-exports just what your app imports. When a
            package still means 100 files or more, <code>tidy</code>, <code>dev</code> and{" "}
            <code>build</code> warn and say why.
          </>
        ),
      },
      {
        since: "0.6.0",
        body: (
          <>
            <strong>JSR, git and local packages</strong>, declared in <code>package.json</code>;
            local packages are bundled with the app's modules and their style sheets joined in. See{" "}
            <a href="/packages">Package management (udone tidy)</a>.
          </>
        ),
      },
      {
        body: (
          <>
            <strong>Packages in a build</strong>: written into the output, minified, apart from the
            app's code, so the page loads them from its own host. CommonJS files become ES modules,
            and files only one entry reaches are joined into it.
          </>
        ),
      },
      {
        since: "0.6.0",
        body: (
          <>
            <strong>Tree shaking in a build</strong>: for packages that declare{" "}
            <code>"sideEffects"</code>, each module keeps only the code the imported names need: an
            app that only calls <code>z.string()</code> loads 22 kB of zod, not 92.{" "}
            <code>shaken.json</code> in the output says what each module kept and why.
          </>
        ),
      },
    ],
  },
  {
    title: "Plugins and more",
    items: [
      {
        body: (
          <>
            <strong>Plugins</strong>: CommonJS, React on Preact, React Fast Refresh, Tailwind CSS
            <span data-since="0.6.1"> and built-in Vite features</span>. See{" "}
            <a href="/plugins">Plugins</a>.
          </>
        ),
      },
    ],
  },
];

export default function Scope() {
  return (
    <>
      <p class="lead">
        udone runs your app's source directly in the browser and serves packages through an import
        map; it bundles only when you build. Here is what it changes on the way, and what it leaves
        to your server or another tool.
      </p>
      <p>
        Moving a Vite app? Start with <a href="/from-vite">Moving from Vite</a>; the parts that stay
        behind are listed below.
      </p>

      <h2>Check whether your app fits</h2>
      <p>These are the things udone does not do:</p>
      <dl class="def-list">
        <For each={notHandled}>
          {(item) => (
            <>
              <dt>{item.name}</dt>
              <dd>
                {item.body}{" "}
                <Show when={item.link}>
                  {(link) => <a href={link().href}>{link().label}</a>}
                </Show>
              </dd>
            </>
          )}
        </For>
      </dl>

      <h2>What udone does</h2>
      <For each={handledGroups}>
        {(group) => (
          <>
            <h3>{group.title}</h3>
            <ul>
              <For each={group.items}>
                {(item) => <li data-since={item.since}>{item.body}</li>}
              </For>
            </ul>
          </>
        )}
      </For>

      <h2>How udone draws the line</h2>
      <ol>
        <For each={rules}>{(rule) => <li>{rule}</li>}</For>
      </ol>
    </>
  );
}
