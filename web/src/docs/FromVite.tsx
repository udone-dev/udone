import { For } from "solid-js";
import CodeBlock from "./components/CodeBlock.tsx";

type Change = "removed" | "new" | "changed" | "moved";

interface Entry {
  /** The tree drawing before the name, such as "├── ". */
  readonly branch: string;
  readonly name: string;
  readonly change?: Change;
  readonly note?: string;
}

const vite: readonly Entry[] = [
  { branch: "", name: "my-app/" },
  { branch: "├── ", name: "index.html" },
  { branch: "├── ", name: "package.json" },
  { branch: "├── ", name: "package-lock.json", change: "removed" },
  { branch: "├── ", name: "node_modules/", change: "removed" },
  { branch: "├── ", name: "vite.config.ts", change: "removed" },
  { branch: "├── ", name: "public/", change: "removed" },
  { branch: "│   └── ", name: "favicon.ico", change: "moved" },
  { branch: "└── ", name: "src/" },
  { branch: "    ├── ", name: "main.tsx" },
  { branch: "    └── ", name: "App.tsx" },
];

const udone: readonly Entry[] = [
  { branch: "", name: "my-app/" },
  { branch: "├── ", name: "index.html", change: "changed", note: "<!-- importmap -->" },
  { branch: "├── ", name: "package.json", change: "changed", note: "\"udone\" field" },
  { branch: "├── ", name: "js.lock", change: "new", note: "from tidy" },
  { branch: "├── ", name: "js.importmap.json", change: "new", note: "from tidy" },
  { branch: "├── ", name: "favicon.ico", change: "moved", note: "from public/" },
  { branch: "└── ", name: "src/", note: "as it was" },
  { branch: "    ├── ", name: "main.tsx" },
  { branch: "    └── ", name: "App.tsx" },
];

function Tree(props: { readonly title: string; readonly entries: readonly Entry[] }) {
  return (
    <figure class="tree">
      <figcaption>{props.title}</figcaption>
      <ul>
        <For each={props.entries}>
          {(entry) => (
            <li class={entry.change ? `is-${entry.change}` : undefined}>
              <span class="tree-branch" aria-hidden="true">{entry.branch}</span>
              <span class="tree-name">{entry.name}</span>
              {entry.change && <span class="tree-change">{entry.change}</span>}
              {entry.note && <span class="tree-note">{entry.note}</span>}
            </li>
          )}
        </For>
      </ul>
    </figure>
  );
}

const marker = `<head>
  <!-- importmap -->
  <script type="module" src="/src/main.tsx"></script>
</head>`;

export default function FromVite() {
  return (
    <>
      <p class="lead">
        udone runs a Vite app's <code>index.html</code> and <code>src</code> as they are: TSX, CSS
        imports, CSS modules, and <code>import.meta.env</code> (with the <code>vite-env</code>{" "}
        plugin before 0.6.1). Moving takes a few steps, and udone names each one that is missing.
      </p>
      <div class="tree-compare">
        <Tree title="Vite" entries={vite} />
        <Tree title="udone" entries={udone} />
      </div>
      <p data-since="0.6.0">
        A Solid app must move to Solid 2 (<code>solid-js</code> 2 and <code>@solidjs/web</code>)
        first: udone has Solid 2's compiler only. React and Preact apps move as they are.
      </p>

      <h2>1. Run tidy, and turn on the plugins it names</h2>
      <p>
        Run <code>udone tidy</code>. It prints the <code>"udone"</code> field with the plugins the
        app needs: for React, <code>commonjs</code> and <code>react</code>; add{" "}
        <code>react-refresh</code> for what <code>@vitejs/plugin-react</code> did. Put the field in{" "}
        <code>package.json</code> and run <code>tidy</code> again to write <code>js.lock</code> and{" "}
        <code>js.importmap.json</code>.
      </p>
      <p>
        <code>tidy</code> skips Vite's own packages, such as <code>vite</code> and{" "}
        <code>@vitejs/plugin-react</code>, and names them for you to remove.
      </p>
      <h2>2. Mark where the import map goes</h2>
      <p>
        Add <code>&lt;!-- importmap --&gt;</code> inside <code>&lt;head&gt;</code>, before any module
        script. <code>dev</code> and <code>build</code> put the import map there.
      </p>
      <CodeBlock code={marker} label="index.html" />

      <h2>3. Move what is in public</h2>
      <p>
        udone has no <code>public</code> directory. Move an image beside the module that uses it
        and import it. Files asked for by a fixed URL, such as <code>favicon.ico</code> and{" "}
        <code>robots.txt</code>, go beside <code>index.html</code>.
      </p>

      <h2>What stays behind</h2>
      <p>
        <code>vite.config.*</code> is not read. A <code>server.proxy</code> moves to{" "}
        <code>udone.proxy</code> in the same form (see{" "}
        <a href="/dev-server">Dev server and HMR (udone dev)</a>). A
        Vite plugin moves only if a <a href="/plugins">udone plugin</a> does its work; see{" "}
        <a href="/scope">What udone does</a>.
      </p>
      <p>
        <code>@/</code> means <code>src/</code> with nothing to declare, so imports that use it stay
        as they are. Other aliases and <code>tsconfig.json</code>'s <code>paths</code> are not
        read: <code>tidy</code> names each import to rewrite, with <code>#/</code> (see{" "}
        <a href="/getting-started">Getting started</a>).
      </p>
      <p data-since="0.6.0">
        Decorators are TC39's; <code>experimentalDecorators</code> is ignored with a warning. In
        Lit, write <code>@property() accessor count = 0</code>.
      </p>

      <h2 data-since="0.6.0">With a coding agent</h2>
      <p data-since="0.6.0">
        For what <code>vite.config.*</code> holds beyond these steps, the{" "}
        <a href="https://github.com/udone-dev/udone/tree/main/skills/move-to-udone">
          move-to-udone
        </a>{" "}
        skill tells an agent such as Claude Code how each part moves. Put it in the app's{" "}
        <code>.claude/skills/</code> and ask the agent to move the app.
      </p>
    </>
  );
}
