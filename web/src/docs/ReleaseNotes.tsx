import { For, Show } from "solid-js";
import type { JSX } from "@solidjs/web";
import CodeBlock from "./components/CodeBlock.tsx";

const changelog = "https://github.com/udone-dev/udone/blob/main/CHANGELOG.md";
const releases = "https://github.com/udone-dev/udone/releases";

const emptyPage = `<!-- 0.7.0 -->
<div id="root"></div>`;

const filledPage = `<!-- 0.8.0 -->
<div id="root">
  <section class="counter">
    <h1>udone + React</h1>
    <button type="button">count: 0</button>
  </section>
</div>`;

interface Release {
  readonly version: string;
  readonly date: string;
  // What someone upgrading from the release before has to do, if anything.
  readonly upgrading?: () => JSX.Element;
  readonly highlights: () => JSX.Element;
}

// notes is newest first. Write the next release's notes at the top before it
// is released: data-since keeps them hidden until it is. Only the top one can
// be unreleased, so the rest show before GitHub says what the latest is.
const notes: readonly Release[] = [
  {
    version: "0.8.1",
    date: "2026-12-26",
    highlights: () => (
      <>
        <p>
          <strong>Update if you use 0.8.0 with React.</strong> Pages of some apps, such as those made
          from TanStack Router's templates, showed but did not react to clicks. They work now, and so
          does adding packages like <code>recharts</code>, which <code>udone tidy</code> could not
          resolve.
        </p>
        <p>
          Run <code>udone upgrade</code>, then <code>udone build</code>. Your app needs no change.
        </p>
        <h3>Also new</h3>
        <p>
          Errors name the line in your source file, and more of them say what to do next.
        </p>
        <p>
          <a href="/from-vite">Moving from Vite</a> keeps the versions of your packages.
        </p>
        <p>
          In Docker, a second image has a browser, so pages built in it show before their JavaScript
          too. <a href="/deploying#docker">Docker</a>
        </p>
      </>
    ),
  },
  {
    version: "0.8.0",
    date: "2026-12-25",
    upgrading: () => (
      <ul>
        <li>
          The first build downloads a browser, about 130 MB, and Solid's compiler if you use Solid.
          If you build with <code>-offline</code>, build once online first.
        </li>
        <li>
          Take <code>udone.prerender</code> and the <code>prerender</code> experiment out of{" "}
          <code>package.json</code>. A page you listed there now needs a link to it in your app.
        </li>
        <li>
          If your app asks another service, such as a sign-in provider, who the visitor is,{" "}
          <a href="/prerendering#content-that-depends-on-the-visitor">have that request wait</a>, or
          the page is written as for someone signed out.
        </li>
        <li>
          <code>udone shot</code> now fails when the page throws an error.
        </li>
      </ul>
    ),
    highlights: () => (
      <>
        <p>
          <strong>Your pages now show before their JavaScript has loaded.</strong> There is nothing
          to set up: run <code>udone upgrade</code>, then <code>udone build</code>.
        </p>
        <p>
          Until now, a visitor got an empty page and waited for your app to fill it in. Now the
          content is already there:
        </p>
        <CodeBlock code={emptyPage} label="The built page, udone 0.7.0" />
        <CodeBlock code={filledPage} label="The built page, udone 0.8.0" />
        <p>
          The title and description your app gives each page are there too, so a link to it shows the
          right preview when someone shares it. What only your server knows, such as the visitor's name,
          loads as it did before, behind your loading state. <a href="/prerendering">Prerendering</a>
        </p>
        <h3>Also new</h3>
        <p>
          <code>udone fmt</code> formats your TypeScript and JavaScript, with no settings to agree
          on. It tidies the spacing and leaves your line breaks where you put them.
        </p>
        <p>
          <code>udone dev</code> shows the errors of the page in your terminal, so you see what broke
          without opening the browser's console.
        </p>
        <p>
          <code>udone tidy</code> is about ten times faster: an app with 73 packages takes 1 second
          instead of 12.
        </p>
        <p>
          And to build in a container, there is now <a href="/deploying#docker">a Docker image</a>. It
          has no browser, so pages built in it start empty, as before.
        </p>
      </>
    ),
  },
  {
    version: "0.7.0",
    date: "2026-12-23",
    upgrading: () => (
      <ul>
        <li>
          <code>build</code> writes URLs from the root of the host. For an app served below a path,
          as <code>https://example.com/app/</code>, build with <code>udone build -base /app/</code>.
          An app at the root of its host needs no change.{" "}
          <a href="/deploying#base-path">Base path</a>
        </li>
      </ul>
    ),
    highlights: () => (
      <ul>
        <li>
          <strong>A page for each subdomain in one app.</strong> <code>docs.index.html</code> beside{" "}
          <code>index.html</code> is the page of <code>docs.</code>, sharing the app's components and
          packages. <a href="/deploying#subdomains">A page for each subdomain</a>
        </li>
        <li>
          <strong>
            More of <code>udone test</code>.
          </strong>{" "}
          Run only the files you name, debug in Chrome's DevTools with <code>-inspect</code>, and
          write benchmarks that <code>-bench</code> runs. <a href="/testing">Testing</a>
        </li>
        <li>
          <strong>Workers in TypeScript, with packages.</strong> <code>dev</code>,{" "}
          <code>test</code> and <code>build</code> bundle the script of{" "}
          <code>new Worker(new URL("./w.ts", import.meta.url))</code> with what it imports.
        </li>
        <li>
          <strong>Large apps split.</strong> <code>build</code> writes a large lazy module to a file
          of its own, loaded when its <code>import()</code> runs.
        </li>
        <li>
          <strong>A strict Content Security Policy.</strong> A built page works under{" "}
          <code>script-src 'self'</code>, and <code>build</code> prints the hash its import map
          needs. <a href="/deploying#content-security-policy">Content Security Policy</a>
        </li>
      </ul>
    ),
  },
  {
    version: "0.6.1",
    date: "2026-12-19",
    upgrading: () => (
      <ul>
        <li>
          Take <code>vite-env</code> and <code>vite-glob</code> out of <code>udone.plugins</code>:
          what they gave is built in. Naming them is only a warning.
        </li>
      </ul>
    ),
    highlights: () => (
      <ul>
        <li>
          <strong>
            <code>import.meta.env</code> and <code>import.meta.glob</code> with no plugin
          </strong>
          , as Vite defines them.
        </li>
        <li>
          <strong>Tailwind in one step.</strong> Write <code>@import "tailwindcss";</code> and run{" "}
          <code>tidy</code>: it turns on the <code>tailwind</code> plugin and declares Tailwind.
        </li>
      </ul>
    ),
  },
  {
    version: "0.6.0",
    date: "2026-12-19",
    upgrading: () => (
      <ul>
        <li>
          An import whose case is not its file's, as <code>"./app"</code> for{" "}
          <code>App.tsx</code>, is an error on every system. Write it in the file's case.
        </li>
      </ul>
    ),
    highlights: () => (
      <ul>
        <li>
          <strong>
            <code>udone test</code>
          </strong>{" "}
          runs the app's tests in a real, headless browser, with no Node.js and no Playwright.{" "}
          <a href="/testing">Testing</a>
        </li>
        <li>
          <strong>
            <code>udone shot</code>
          </strong>{" "}
          writes a screenshot of each route you name, as <code>udone shot / /about</code>.
        </li>
        <li>
          <strong>Local packages and packages from git.</strong> Import a package beside the app by{" "}
          <code>file:</code>, or one from a git tag, private repositories included.{" "}
          <a href="/packages">Package management</a>
        </li>
        <li>
          <strong>Lit and plain TypeScript templates</strong>:{" "}
          <code>udone new -template lit</code> and <code>-template vanilla</code>.
        </li>
        <li>
          <strong>Smaller builds.</strong> <code>build</code> leaves out the code of a package your
          app does not use, when the package says it may, and moves fonts out of the way of the
          first paint.
        </li>
      </ul>
    ),
  },
  {
    version: "0.5.0",
    date: "2026-12-18",
    upgrading: () => (
      <ul>
        <li>
          Turn on your framework's runtime plugin, <code>react</code>, <code>preact</code>,{" "}
          <code>solid</code> or <code>hono</code>, in <code>udone.plugins</code>; <code>tidy</code>{" "}
          names it.
        </li>
        <li>
          Take <code>ts-resolve</code> and <code>css-import</code> out of <code>udone.plugins</code>
          : what they gave is built in.
        </li>
        <li>
          udone reads no aliases: <code>@/</code> is always <code>src/</code>. <code>tidy</code>{" "}
          names each import that uses another.
        </li>
        <li>
          udone writes no <code>tsconfig.json</code>: the editor gets the app's types from{" "}
          <code>udonels</code>. Delete the one udone wrote, and <code>"tsconfig": true</code> and{" "}
          <code>udone.compilerOptions</code> from <code>package.json</code>.
        </li>
        <li>
          The output's files are below <code>udone/</code>, not <code>@udone/</code>: change your
          host's rules to match.
        </li>
      </ul>
    ),
    highlights: () => (
      <ul>
        <li>
          <strong>
            <code>udone check</code>
          </strong>{" "}
          reports type errors with TypeScript 7, with no Node.js and no <code>node_modules</code>,
          and which browsers run the app. <code>udone dev</code> does both in the background.
        </li>
        <li>
          <strong>Moving from Vite.</strong> A guide, a proxy for <code>dev</code> as Vite's{" "}
          <code>server.proxy</code>, and CSS modules. <a href="/from-vite">Moving from Vite</a>
        </li>
        <li>
          <strong>JSR packages</strong>, declared as <code>"jsr:^0.31.0"</code>.
        </li>
        <li>
          <strong>
            <code>-offline</code>
          </strong>{" "}
          works from the cache alone, and names the first thing it lacks.
        </li>
        <li>
          <strong>Prerendering</strong>, as an experiment. <a href="/prerendering">Prerendering</a>
        </li>
      </ul>
    ),
  },
  {
    version: "0.4.0",
    date: "2026-12-11",
    highlights: () => (
      <ul>
        <li>
          <strong>React Fast Refresh.</strong> With the <code>react-refresh</code> plugin, an edit to
          a component keeps its state.
        </li>
        <li>
          <strong>Tailwind CSS 4</strong>, with the <code>tailwind</code> plugin, compiled with no
          Node.js.
        </li>
        <li>
          <strong>Packages from your own host.</strong> <code>build</code> writes the package files
          into the output, minified, instead of loading them from jsDelivr, and names every file by
          its content, so a host can cache it for a year.
        </li>
        <li>
          <strong>Large apps.</strong> An app of 1000 components builds in 1.2 s instead of 41 on
          Windows, and an edit shows in 14 ms instead of 425.
        </li>
        <li>
          <strong>Images and fonts</strong> by import, as{" "}
          <code>import logo from "./logo.svg"</code>, and <code>import.meta.env</code> with the{" "}
          <code>vite-env</code> plugin.
        </li>
      </ul>
    ),
  },
  {
    version: "0.3.0",
    date: "2026-12-10",
    upgrading: () => (
      <ul>
        <li>
          <code>udone update</code> is now <code>udone tidy -u</code>.
        </li>
      </ul>
    ),
    highlights: () => (
      <ul>
        <li>
          <strong>
            <code>udone upgrade</code>
          </strong>{" "}
          replaces udone with the latest release.
        </li>
      </ul>
    ),
  },
  {
    version: "0.2.0",
    date: "2026-12-10",
    highlights: () => (
      <ul>
        <li>
          <strong>Icon libraries load only the icons you import</strong>, and udone warns when an
          import makes the page load a whole package.
        </li>
        <li>Packages whose imports leave out the extension, such as Radix, load.</li>
      </ul>
    ),
  },
  {
    version: "0.1.1",
    date: "2026-12-10",
    highlights: () => (
      <ul>
        <li>
          <code>new</code> and <code>tidy</code> work on Windows when the app and the cache are on
          different drives.
        </li>
      </ul>
    ),
  },
  {
    version: "0.1.0",
    date: "2026-12-10",
    highlights: () => (
      <ul>
        <li>
          The first release: one binary that makes, serves and builds React, Preact and Solid apps
          without Node.js.
        </li>
      </ul>
    ),
  },
];

export default function ReleaseNotes() {
  return (
    <>
      <p class="lead">What each release of udone brings, newest first.</p>
      <For each={notes}>
        {(release, index) => (
          <section data-since={index() === 0 ? release.version : undefined}>
            <h2 id={`v${release.version}`}>udone {release.version}</h2>
            <p>
              <time datetime={release.date}>{release.date}</time> ·{" "}
              <a href={`${releases}/tag/v${release.version}`}>on GitHub</a>
            </p>
            {release.highlights()}
            <Show when={release.upgrading}>
              {(upgrading) => (
                <>
                  <p>
                    <strong>Upgrading from {notes[index() + 1]?.version}:</strong>
                  </p>
                  {upgrading()()}
                </>
              )}
            </Show>
          </section>
        )}
      </For>
      <p>
        Every change, release by release, is in <a href={changelog}>CHANGELOG.md</a>, and each
        release on GitHub lists its pull requests.
      </p>
    </>
  );
}
