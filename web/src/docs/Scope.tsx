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

interface Rule {
  readonly rule: string;
  readonly body: string;
  readonly link?: { readonly href: string; readonly label: string };
}

// Each rule is one a user can check against their app, and each error that
// tidy, dev, build or test stops with on something in the app comes from one.
const rules: readonly Rule[] = [
  {
    rule: "A package's install script does not run.",
    body:
      "udone uses a package as it was published. js.lock marks a package that has one with scripts; if the package needs it to work, it does not.",
  },
  {
    rule: "udone runs no build plugin but its own.",
    body:
      "Plugins run code at build time that udone cannot check. udone.plugins in package.json takes udone's own, and an import of a Vite package stops tidy.",
  },
  {
    rule: "An app imports no module of Node.js.",
    body:
      "A browser has none. An import of node:fs, or of any node: module, stops tidy: remove it, or do that work on a server.",
  },
  {
    rule: "An app has one version of each package.",
    body:
      "One version is what the import map gives each name. When no version satisfies all that ask for a package, tidy stops and says who asks for what.",
    link: { href: `${repo}/issues/23`, label: "Issue" },
  },
  {
    rule: "An app uses one runtime framework.",
    body: "Its JSX compiles for one of React, Preact, Solid or Hono. Imports of two stop tidy.",
  },
  {
    rule: "A package's code is read as a browser reads it.",
    body:
      "What only bundlers make of a package stops tidy: code that imports a style sheet, image or JSON file, a CSS module, a style sheet that @imports another package's, and a module its browser field maps to false.",
  },
  {
    rule: "A CSS module is plain CSS.",
    body:
      "It does not use Tailwind, and composes only from classes of its own file. Use Tailwind in a plain style sheet.",
  },
  {
    rule: "What the page loads is below src.",
    body:
      'An import of a file outside src, or of a test, stops. udone has no aliases such as @/: import the app\'s own files as "#/...", with "imports": { "#/*": "./src/*" } in package.json.',
  },
  {
    rule: "udone compiles TypeScript, JSX and CSS.",
    body: "An import of a .scss or .less file stops. Compile it with its own tool first, and import what it makes.",
  },
  {
    rule: "package.json names a package by an npm range, jsr:, file: or a git host.",
    body:
      "udone reads no workspace ranges and no npm aliases but those of JSR packages. A local package, file:, is in dependencies, beside the app, and holds modules and style sheets: an image or CSS module in it stops, for now.",
    link: { href: `${repo}/issues/251`, label: "Issue" },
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

      <h2>What udone does not do, and why</h2>
      <p>
        From your app's source you can tell what udone will do with it. udone resolves what the page
        loads, and nothing else:
      </p>
      <ul>
        <li>
          The modules that <code>index.html</code> loads, what they import, and what that imports in
          turn, are resolved.
        </li>
        <li data-since="1.0.0">
          A package that only a style sheet <code>@import</code>s has its style sheets fetched, and
          those they <code>@import</code>, but not its JavaScript dependencies.
        </li>
        <li>
          A package in <code>devDependencies</code> that nothing in <code>src</code> mentions, such as
          a linter, is left alone.
        </li>
      </ul>
      <p>
        These are the rules beyond it. When udone stops on something in your app, the error names one
        of them and says what to do:
      </p>
      <dl class="def-list">
        <For each={rules}>
          {(item) => (
            <>
              <dt>{item.rule}</dt>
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
      <p>
        An error that comes from none of these rules is a bug in udone, or a rule we have yet to
        write: <a href={`${repo}/issues`}>tell us</a>.
      </p>
    </>
  );
}
