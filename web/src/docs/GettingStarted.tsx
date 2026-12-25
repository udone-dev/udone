import CodeBlock from "./components/CodeBlock.tsx";

const install = `curl -fsSL https://udone.dev/install.sh | sh`;

const installWindows = `irm https://udone.dev/install.ps1 | iex`;

const start = `udone new my-app
cd my-app
udone dev`;

const imports = `import { Counter } from "#/Counter.tsx";   // src/Counter.tsx
import { cn } from "#/lib/utils.ts";       // src/lib/utils.ts
import "#/style.css";                      // adds the sheet to the page
import styles from "#/card.module.css";    // a CSS module's class names`;

const addPackage = `import { nanoid } from "nanoid";`;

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
        udone is one program that runs, checks, tests and builds your web app. Install it, and you
        have an app in the browser a minute later. There is nothing else to install.
      </p>

      <h2>1. Install</h2>
      <p>On macOS and Linux:</p>
      <CodeBlock code={install} label="Shell command" />
      <p>On Windows, in PowerShell:</p>
      <CodeBlock code={installWindows} label="PowerShell command" />

      <h2>2. Create an app</h2>
      <CodeBlock code={start} label="Shell commands" />
      <p>
        Open <code>http://127.0.0.1:5199/</code>, change something under <code>src</code> and save:
        the page updates in place.
      </p>
      <p>
        This is a React app. For another kind, add <code>-template</code> with{" "}
        <code>preact</code>, <code>solid</code>, <code>lit</code> or <code>vanilla</code>. If you
        have a Vite app already, see <a href="/from-vite">Moving from Vite</a>.
      </p>

      <h2>3. Add a package</h2>
      <p>Import it where you need it:</p>
      <CodeBlock code={addPackage} label="src/Counter.tsx" />
      <p>
        Then run <code>udone tidy</code>, which finds the import and adds the package to{" "}
        <code>package.json</code>, and start <code>udone dev</code> again. More in{" "}
        <a href="/packages">Package management</a>.
      </p>

      <h2>4. Publish it</h2>
      <p>
        <code>udone build</code> writes the site to <code>dist</code>. Copy that directory to any
        web host. <a href="/deploying">Deploying</a> has the steps for the common ones.
      </p>

      <h2>Good to know</h2>

      <h3>Importing your own files</h3>
      <p>
        Start the path with <code>#/</code>, which means <code>src/</code>, wherever the importing
        file is. A file then has one name in the whole app, so it is easy to find and to move.
      </p>
      <CodeBlock code={imports} label="src/App.tsx" />
      <p>
        New apps are set up for this. In an older one, add this to <code>package.json</code>:
      </p>
      <CodeBlock code={importsField} label="package.json" />
      <p>
        Inside a style sheet, and in <code>import.meta.glob</code>, write <code>./</code> instead.
      </p>

      <h3 id="type-checking">Type checking</h3>
      <p>
        <code>udone dev</code> prints type errors as you work, and <code>udone check</code> prints
        them once and fails if there are any, for CI. You need no <code>tsconfig.json</code>.
      </p>

      <h3>Editor setup</h3>
      <p>
        Set <code>udonels</code> as your editor's TypeScript language server, started with the app's
        directory. It comes with the first <code>udone check</code>. The editor then shows the same
        errors, and which browsers support a feature when you hover it. Restart it after{" "}
        <code>tidy</code> changes your packages.
      </p>
      <details>
        <summary>Neovim setup</summary>
        <CodeBlock code={neovim} label="init.lua" />
      </details>
    </>
  );
}
