import CodeBlock from "./components/CodeBlock.tsx";

const runtimeConfig = `{
  "udone": { "plugins": ["commonjs", "react", "react-refresh"] }
}`;

const tailwindConfig = `{
  "devDependencies": { "tailwindcss": "^4" },
  "udone": { "plugins": ["tailwind"] }
}`;

const tailwindStyles = `@import "tailwindcss";`;

const globExample = `// the blog's posts, as text, from content/ beside src
const posts = import.meta.glob("/content/posts/*/*.md", { query: "?raw", import: "default", eager: true });
// { "/content/posts/en/hello.md": "# Hello\\n", ... }

// partner logos, as URLs build hashes
const logos = import.meta.glob("@/assets/partners/*.{svg,png}", { query: "?url", import: "default", eager: true });

// modules
const pages = import.meta.glob<{ title: string }>("./pages/*.tsx", { eager: true });`;

export default function Plugins() {
  return (
    <>
      <p class="lead">
        Plugins are built into udone and turned on by name in the <code>"udone"</code> field of{" "}
        <code>package.json</code>. udone runs no third-party plugin code, and an unknown name is an
        error.
      </p>

      <h2>What to enable</h2>
      <table>
        <thead>
          <tr>
            <th>You need</th>
            <th>Plugin</th>
          </tr>
        </thead>
        <tbody>
          <tr data-since="0.5.0">
            <td>React, Preact, Solid or Hono JSX</td>
            <td>
              <code>react</code>, <code>preact</code>, <code>solid</code> or <code>hono</code>
            </td>
          </tr>
          <tr>
            <td>CommonJS packages, React included</td>
            <td>
              <code>commonjs</code>
            </td>
          </tr>
          <tr>
            <td>Keep React component state across edits</td>
            <td>
              <code>react-refresh</code>
            </td>
          </tr>
          <tr>
            <td>Use Tailwind CSS</td>
            <td>
              <code>tailwind</code>
            </td>
          </tr>
          <tr>
            <td>Run React code on Preact</td>
            <td>
              <code>preact-compat</code>
            </td>
          </tr>
        </tbody>
      </table>
      <p>
        <code>tidy</code> names every plugin your app needs and prints the field that turns them
        on. A React app's field looks like this:
      </p>
      <CodeBlock code={runtimeConfig} label="package.json (React app)" />

      <h2 data-since="0.5.0">Framework runtimes</h2>
      <p data-since="0.5.0">
        The runtime says which framework your JSX is for: <code>react</code>, <code>preact</code>,{" "}
        <code>solid</code> or <code>hono</code> (for <code>hono/jsx/dom</code>). An app has one at
        most.
      </p>
      <ul data-since="0.5.0">
        <li>
          <code>react</code>, <code>preact</code> and <code>hono</code>: esbuild's automatic JSX
          transform.
        </li>
        <li>
          <code>solid</code>: the Solid compiler.
          <span data-since="0.8.0">
            {" "}
            It is the one Solid publishes on npm. udone downloads it, about 2 MB, the first time
            an app needs it, checks its hash and keeps it in the cache.
          </span>
        </li>
        <li>
          None: TSX only loses its types. Importing <code>react</code>, <code>preact</code>,{" "}
          <code>solid-js</code> or <code>hono/jsx</code> without its runtime is an error that names
          the plugin.
        </li>
      </ul>
      <p data-since="0.6.0">
        Plain TypeScript and Lit need no runtime. Decorators are TC39's: write{" "}
        <code>@property() accessor count = 0</code>.
      </p>

      <h2>commonjs</h2>
      <p>
        Runs CommonJS packages, React among them. In <code>dev</code>, a small loader in the page
        fetches each file with its hash and runs it;{" "}
        <span data-since="0.5.0">
          with the packages in the cache, strict files are served as ES modules instead.
        </span>{" "}
        <code>build</code> needs no loader: it writes each CommonJS file as an ES module and leaves
        out files that only re-export once <code>NODE_ENV</code> is production.
      </p>
      <p data-since="0.5.0">
        Content Security Policy: the loader needs <code>blob:</code> in <code>script-src</code>. In
        a built page, only a file that does not start with <code>"use strict"</code> needs{" "}
        <code>unsafe-eval</code>.
      </p>

      <h2>preact-compat</h2>
      <p>
        Resolves <code>react</code> and <code>react-dom</code> to <code>preact/compat</code>, so
        React code and libraries run on Preact without CommonJS. Needs <code>preact</code> declared
        <span data-since="0.5.0">
          {" "}and the <code>preact</code> runtime on
        </span>
        . What preact/compat lacks, such as <code>useOptimistic</code>, is missing, and a library
        that uses a CommonJS package needs <code>commonjs</code> too.
      </p>

      <h2>react-refresh</h2>
      <p>
        Keeps React state across edits in <code>dev</code>, as React Fast Refresh does.{" "}
        <code>tidy</code> adds the <code>react-refresh</code> package; <code>build</code> leaves it
        out. Needs <code>commonjs</code>
        <span data-since="0.5.0">
          {" "}and the <code>react</code> runtime
        </span>
        .
      </p>
      <p>
        A component is a top-level function, or a <code>const</code> set to a function,{" "}
        <code>memo</code> or <code>forwardRef</code>, whose name starts with a capital letter. A
        module updates in place only if it exports nothing but components; otherwise the page
        reloads. When a module's hook calls change, its components remount and lose their state.
      </p>

      <h2>tailwind</h2>
      <p>
        Compiles the style sheets under <code>src</code> that import Tailwind CSS, directly or
        through a sheet of your own, in <code>dev</code> and <code>build</code>.{" "}
        <span data-since="0.6.1">
          Write the <code>@import</code>, then run <code>udone tidy</code>: it turns the plugin on
          and adds <code>tailwindcss</code> 4 to <code>devDependencies</code>, as below.
        </span>
      </p>
      <div>
        <CodeBlock code={tailwindConfig} label="package.json" />
        <CodeBlock code={tailwindStyles} label="src/app.css" />
      </div>
      <ul>
        <li>
          udone runs Tailwind's standalone executable of the locked version, downloaded once into
          the cache (about 100 MB) and checked against a recorded hash.
        </li>
        <li>
          Tailwind's built-in plugins (forms, typography, aspect-ratio) and your own{" "}
          <code>@plugin</code> or <code>@config</code> files work; a package's JavaScript plugin
          does not. Tailwind 3 is not supported.
        </li>
        <li data-since="0.7.0">
          A package's style sheet that such a sheet <code>@import</code>s, as{" "}
          <code>@import "@fontsource-variable/inter";</code>, Tailwind writes into the sheet; the
          files it names by <code>url()</code>, such as fonts, are served with the packages' files,
          and the <code>url()</code>s point there. Run <code>udone tidy</code> after adding one.
        </li>
      </ul>

      <h2>Vite features</h2>
      <p data-since="0.6.1">
        Every app has these; the old <code>vite-env</code> and <code>vite-glob</code> names in{" "}
        <code>udone.plugins</code> only warn, to be taken out.
      </p>

      <h3>Environment variables: import.meta.env</h3>
      <p>
        Gives your modules <code>import.meta.env</code> as Vite defines it: the <code>VITE_</code>{" "}
        variables from <code>.env</code>, <code>.env.local</code>, <code>.env.[mode]</code>,{" "}
        <code>.env.[mode].local</code> and the environment, which wins, plus <code>MODE</code>,{" "}
        <code>DEV</code>, <code>PROD</code>, <code>SSR</code> and <code>BASE_URL</code>. The mode is{" "}
        <code>development</code> in <code>dev</code> and <code>production</code> in{" "}
        <code>build</code>.
      </p>
      <p>
        The values end up in code anyone can read: put no secret in them. <code>build</code> warns
        of a name with no value; <code>${"{NAME}"}</code> is not expanded.
      </p>

      <h3 data-since="0.5.1">Glob imports: import.meta.glob</h3>
      <p data-since="0.5.1">
        Gives your modules <code>import.meta.glob</code> as Vite defines it, in its eager form: an
        object of the files a pattern matches, keyed by path. Each is the file's module, its text
        with <code>query: "?raw"</code>, or its URL with <code>query: "?url"</code>;{" "}
        <code>import</code> picks one export, such as <code>"default"</code>.
      </p>
      <div data-since="0.5.1">
        <CodeBlock code={globExample} label="src/lib/posts.ts" />
      </div>
      <ul data-since="0.5.1">
        <li>
          A pattern is a literal that starts with <code>./</code>, <code>../</code>, <code>/</code>{" "}
          (the app's root) or <code>@/</code> (<code>src</code>), and stays in the app.{" "}
          <code>*</code>, <code>**</code>, <code>{"{a,b}"}</code> and <code>[...]</code> match as
          in Vite, an array of patterns takes several, and one that starts with <code>!</code>{" "}
          leaves files out.
        </li>
        <li>
          Keys are relative when the pattern is, else from the app's root. Dot files,{" "}
          <code>node_modules</code> and <code>dist</code> never match.
        </li>
        <li>
          udone rewrites each call into what it already serves: an import for each module, the text
          as a string, and <code>new URL(..., import.meta.url)</code> for each URL, which{" "}
          <code>build</code> writes with a hashed name. <code>dev</code> watches what the patterns
          match, wherever it is in the app, and reloads the page when a file changes, comes or
          goes.
        </li>
        <li>
          Only <code>eager: true</code> is taken for now, and the queries <code>?raw</code> and{" "}
          <code>?url</code>.
        </li>
        <li>
          Media a CMS writes, which Markdown names by a fixed URL such as{" "}
          <code>/uploads/x.jpg</code>, can go through it too: import the folder with{" "}
          <code>?url</code>, and replace each fixed URL with the hashed one as the Markdown renders.
        </li>
      </ul>
    </>
  );
}
