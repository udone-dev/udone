import CodeBlock from "./components/CodeBlock.tsx";

const runtimeConfig = `{
  "udone": { "plugins": ["commonjs", "react", "react-refresh"] }
}`;

const tailwindStyles = `@import "tailwindcss";`;

const globExample = `// the blog's posts, as text, from content/ beside src
const posts = import.meta.glob("/content/posts/*/*.md", { query: "?raw", import: "default", eager: true });
// { "/content/posts/en/hello.md": "# Hello\\n", ... }

// partner logos, as URLs build hashes
const logos = import.meta.glob("/src/assets/partners/*.{svg,png}", { query: "?url", import: "default", eager: true });

// modules
const pages = import.meta.glob<{ title: string }>("./pages/*.tsx", { eager: true });`;

export default function Plugins() {
  return (
    <>
      <p class="lead">
        A plugin turns on what your app needs beyond plain TypeScript, such as React or Tailwind
        CSS. You rarely have to choose: <code>udone tidy</code> reads your code and tells you which
        ones to turn on.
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
          <tr>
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
        List them in <code>package.json</code>. This is a React app's:
      </p>
      <CodeBlock code={runtimeConfig} label="package.json (React app)" />
      <p>
        Plugins come with udone. It runs none from anyone else, Vite's included. Lit and plain
        TypeScript need no plugin.
      </p>

      <h2>Tailwind CSS</h2>
      <p>
        Import Tailwind in a style sheet and run <code>udone tidy</code>, which turns the plugin on
        for you:
      </p>
      <CodeBlock code={tailwindStyles} label="src/app.css" />
      <p>
        The first time, udone downloads Tailwind itself, about 100 MB. Tailwind's own plugins and
        your own <code>@plugin</code> and <code>@config</code> files work. Plugins from other
        packages, and Tailwind 3, do not.
      </p>

      <h2>Keeping React state while you edit</h2>
      <p>
        With <code>react-refresh</code>, a file updates in place if it exports nothing but
        components. If your page reloads each time you save, move the other exports, such as
        constants and hooks, to a file of their own.
      </p>

      <h2>React code on Preact</h2>
      <p>
        <code>preact-compat</code>, together with <code>preact</code>, runs React libraries on the
        smaller Preact. What Preact lacks, such as <code>useOptimistic</code>, is missing.
      </p>

      <h2>Vite features</h2>
      <p>These work in every app, with no plugin.</p>

      <h3>Environment variables: import.meta.env</h3>
      <p>
        Put values that differ between development and production in <code>.env</code> files, with
        names that start with <code>VITE_</code>, and read them from <code>import.meta.env</code>.
        The files are the ones Vite reads, such as <code>.env.local</code> and{" "}
        <code>.env.production</code>. A variable set in the environment wins.
      </p>
      <p>
        <strong>Put no secrets in them.</strong> The values end up in code that anyone can read.
      </p>

      <h3>Glob imports: import.meta.glob</h3>
      <p>
        Import a whole folder at once, such as the posts of a blog, as text, as URLs or as modules:
      </p>
      <CodeBlock code={globExample} label="src/lib/posts.ts" />
      <p>
        It works as in Vite, with two limits: write <code>eager: true</code>, and use only the
        queries <code>?raw</code> and <code>?url</code>.
      </p>

      <h2>Content Security Policy in development</h2>
      <p>
        If you set a policy for <code>udone dev</code>, the <code>commonjs</code> plugin needs{" "}
        <code>blob:</code> in <code>script-src</code>. For the built site, see{" "}
        <a href="/deploying#content-security-policy">Deploying</a>.
      </p>
    </>
  );
}
