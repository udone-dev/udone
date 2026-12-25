import CodeBlock from "./components/CodeBlock.tsx";

const install = `curl -fsSL https://udone.dev/install.sh | sh`;

const installWindows = `irm https://udone.dev/install.ps1 | iex`;

const start = `udone new my-app
cd my-app
udone dev`;

const app = `my-app/
├── index.html          <!-- importmap --> marks where the import map goes
├── package.json        dependencies
├── js.lock             locked versions
├── js.importmap.json   where each import points, and a hash per file
└── src/
    ├── main.tsx        entry point
    ├── Counter.tsx
    ├── Label.tsx
    └── style.css`;

const imports = `import { Counter } from "#/Counter.tsx";   // src/Counter.tsx
import { cn } from "#/lib/utils.ts";       // src/lib/utils.ts
import "#/style.css";                      // adds the sheet to the page
import styles from "#/card.module.css";    // a CSS module's class names`;

const importsField = `{
  "imports": { "#/*": "./src/*" }
}`;

const neovim = `vim.lsp.config("udonels", {
  -- udonels takes the app's directory, where js.lock is.
  cmd = function(dispatchers, config)
    return vim.lsp.rpc.start({ "udonels", config.root_dir }, dispatchers)
  end,
  filetypes = { "typescript", "typescriptreact", "javascript", "javascriptreact", "css", "html" },
  root_markers = { "js.lock" },
})
vim.lsp.enable("udonels")`;

export default function GettingStarted() {
  return (
    <>
      <p class="lead">
        Install udone, create an app and open it in the browser. Apps need no Node.js, Deno, Bun or{" "}
        <code>node_modules</code>.
      </p>

      <h2>1. Install</h2>
      <p>On macOS and Linux:</p>
      <CodeBlock code={install} label="Shell command" />
      <p>On Windows, in PowerShell:</p>
      <CodeBlock code={installWindows} label="PowerShell command" />
      <p>
        The installer puts one binary in <code>~/.udone/bin</code>, checked against the{" "}
        <a href="https://github.com/udone-dev/udone/releases">release</a>'s{" "}
        <code>SHA256SUMS</code>. Set <code>UDONE_VERSION</code>, such as <code>0.1.0</code>, for
        another version. While udone is 0.x, a breaking change raises the minor version.
      </p>

      <h2>2. Create and run an app</h2>
      <CodeBlock code={start} label="Shell commands" />
      <p>
        Open <code>http://127.0.0.1:5199/</code>. You should see the template's counter page.
        Edit a file under <code>src</code> and save: the page updates in place. <code>udone build</code>{" "}
        writes static files to <code>dist</code>.
      </p>
      <p>
        The template is <code>react</code> by default; <code>-template</code> also takes{" "}
        <code>preact</code> and <code>solid</code>
        <span data-since="0.6.0">
          , <code>lit</code> and <code>vanilla</code>
        </span>
        .
      </p>

      <h2>3. Project layout</h2>
      <CodeBlock code={app} label="Directory layout" />
      <p>
        The entry point is the module <code>index.html</code> loads. Refer to files from the app
        root, as <code>/src/main.tsx</code>; <code>build</code> points these URLs at the files it
        writes.
      </p>

      <h2>4. Imports and styles</h2>
      <p>
        Imports resolve as TypeScript's <code>moduleResolution: "bundler"</code>: without the
        extension, a folder for its index file, <code>@/</code> for <code>src/</code>, or from the
        app root as <code>/src/lib/utils</code>. No other alias is read, and no{" "}
        <code>tsconfig.json</code>.
      </p>
      <p>
        Write <code>#/</code> for every file of the app, a neighbour too, as{" "}
        <code>#/login/Button.tsx</code> rather than <code>./Button.tsx</code>: a file then has one
        name, whichever module imports it, so one search finds its uses. It is the standard{" "}
        <code>imports</code> field of <code>package.json</code>, which TypeScript and Node.js read
        too, so the extension is written. Add it to an app that lacks it
        <span data-since="0.8.0">
          ; <code>udone new</code> writes it
        </span>
        :
      </p>
      <CodeBlock code={importsField} label="package.json" />
      <p>
        In a style sheet's <code>@import</code> and <code>url()</code>, and in{" "}
        <code>import.meta.glob</code>, write <code>./</code>: <code>#/</code> does not work there.
      </p>
      <CodeBlock code={imports} label="src/App.tsx" />
      <ul data-since="0.5.0">
        <li>
          A style sheet is added to the page once, however many modules import it. A package's
          style sheet works the same way, as <code>import "react-day-picker/style.css"</code>, and
          a sheet may <code>@import</code> one by package name.
        </li>
        <li>
          Import a CSS module by default: its class names become the file's own, as{" "}
          <code>card_1a2b3c4d_title</code>.
        </li>
        <li>
          <code>composes</code> from another file, Tailwind in a CSS module, and a package whose
          modules import their own style sheet are not supported.
        </li>
      </ul>

      <h2>Optional setup</h2>
      <h3>Framework plugins</h3>
      <p>
        JSX compiles for the runtime plugin in <code>package.json</code>: <code>solid</code>,{" "}
        <code>react</code>, <code>preact</code> or <code>hono</code>. React also needs the{" "}
        <code>commonjs</code> plugin, and <code>react-refresh</code> keeps component state across
        edits. <code>udone new</code> sets these up for you. See <a href="/plugins">Plugins</a>.
      </p>

      <h3 id="type-checking" data-since="0.5.0">Type checking</h3>
      <p data-since="0.5.0">
        <code>udone check</code> prints type errors as <code>path:line:col: message</code> and
        exits with 1 when there are any. It uses <code>udonels</code>, TypeScript 7's compiler,
        which udone downloads the first time; no Node.js, <code>tsconfig.json</code> or{" "}
        <code>node_modules</code>. <code>udone dev</code> checks in the background and prints the
        errors when they change, along with the browsers that run the app;{" "}
        <code>-check=false</code> turns that off.
      </p>

      <h3 data-since="0.5.0">Editor setup</h3>
      <p data-since="0.5.0">
        Point your editor's language server at <code>udonels</code>, started with the app's
        directory (the one with <code>js.lock</code>). Run <code>udone check</code> once so it is
        on your <code>PATH</code>, and restart it after <code>tidy</code> changes packages.
      </p>
      <p data-since="0.5.0">
        The editor shows the errors <code>check</code> prints, opens a package's file in udone's
        cache on go to definition, and shows on hover the Baseline of a web feature (in code, CSS
        and <code>index.html</code>): which browsers support it, and from which version. At the top
        of <code>index.html</code>, a code lens says which browsers run the whole app.
      </p>
      <details data-since="0.5.0">
        <summary>Neovim setup</summary>
        <CodeBlock code={neovim} label="init.lua" />
      </details>
      <p data-since="0.6.0">
        <code>udonels doc PACKAGE [SYMBOL]</code> prints a package's exports with their JSDoc in
        the terminal; a member follows a dot, as <code>Box.get</code>.
      </p>
    </>
  );
}
