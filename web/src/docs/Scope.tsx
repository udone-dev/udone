import { For, Show } from "solid-js";

const repo = "https://github.com/udone-dev/udone";

interface NotHandled {
  readonly name: string;
  readonly body: string;
  readonly link?: { readonly href: string; readonly label: string };
}

const notHandled: readonly NotHandled[] = [
  {
    name: "Install scripts",
    body:
      "A package that has to build itself when it is installed does not work. This keeps package code off your machine.",
  },
  {
    name: "Third-party build plugins",
    body: "Vite plugins included. udone has its own for React, Solid, Preact, Hono and Tailwind CSS.",
  },
  { name: "Node's built-in modules", body: "Your app runs in the browser, which has none of them." },
  {
    name: "Server Components and Server Functions",
    body: "Your app runs in the browser, and talks to your server through an API.",
    link: { href: `${repo}/discussions/36`, label: "Why" },
  },
  {
    name: "Server-side rendering",
    body:
      "Pages are written once, when you build, and not for each visitor. Your server can be in any language.",
    link: { href: `${repo}/discussions/248`, label: "Why" },
  },
  {
    name: "Some uses of CSS",
    body:
      "In CSS modules, Tailwind and composes from another file. Also packages whose code imports its own style sheet.",
  },
  {
    name: "Lint rules a linter already has",
    body:
      "udone check reports type errors and what only udone can see, such as web features beyond your Baseline. For rules such as accessibility, run Biome beside udone: it needs no Node.js either.",
    link: { href: `${repo}/issues/561`, label: "Why" },
  },
  {
    name: "Two versions of one package",
    body: "An app has one version of each package, for now.",
    link: { href: `${repo}/issues/23`, label: "Issue" },
  },
];

export default function Scope() {
  return (
    <>
      <p class="lead">
        udone is for web apps that run in the browser, with a server in any language or none. It
        replaces the tools around such an app: the dev server, the package manager, the type checker,
        the test runner, the formatter and the bundler.
      </p>

      <h2>Check whether your app fits</h2>
      <p>If you depend on one of these, udone is not for you yet:</p>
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

      <h2>What works with no setup</h2>
      <ul>
        <li>TypeScript and JSX</li>
        <li>Style sheets, CSS modules, images and workers</li>
        <li>
          Packages from <a href="/packages">npm, JSR, git and your own repository</a>
        </li>
        <li>
          <a href="/prerendering">Pages that show before their JavaScript</a>
        </li>
        <li>
          Small downloads: a build leaves out the parts of a package that you do not use. An app that
          only calls <code>z.string()</code> loads 22 kB of zod, not 92.
        </li>
      </ul>
      <p>
        React, Tailwind CSS and a few others need a <a href="/plugins">plugin</a>, which{" "}
        <code>udone tidy</code> names for you.
      </p>

      <h2>What you can count on</h2>
      <ul>
        <li>
          <strong>Your packages work as published.</strong> udone has no special fixes for one library
          or another, so what works for a popular package works for yours.
        </li>
        <li>
          <strong>You can see what it decided.</strong> Which file each import loads is in{" "}
          <code>js.importmap.json</code>, and what a build left out is in <code>shaken.json</code>.
        </li>
        <li>
          <strong>It says so when something does not work.</strong> You get an error with the reason,
          not a guess.
        </li>
      </ul>
    </>
  );
}
