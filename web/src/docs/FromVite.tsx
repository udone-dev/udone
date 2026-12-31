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
        Most of your code stays as it is. You turn on what the app needs, mark one line in{" "}
        <code>index.html</code>, and move the files in <code>public</code>.
      </p>
      <div class="tree-compare">
        <Tree title="Vite" entries={vite} />
        <Tree title="udone" entries={udone} />
      </div>
      <p>Three things in your code may have to change:</p>
      <ul>
        <li>
          <strong>JSON imports</strong> say what they are:{" "}
          <code>{'import data from "./data.json" with { type: "json" }'}</code>. Import the whole
          file, as here: <code>{'import { users } from "./data.json"'}</code> does not work.
        </li>
        <li>
          <strong>
            <code>import.meta.glob</code>
          </strong>{" "}
          needs <code>eager: true</code>. Load routes lazily with an <code>import()</code> for each.
        </li>
        <li>
          <strong>Solid</strong> has to be Solid 2 (<code>solid-js</code> 2 and{" "}
          <code>@solidjs/web</code>).
        </li>
      </ul>

      <h2>1. Run tidy</h2>
      <p>
        <code>udone tidy</code> reads your code and prints the <code>"udone"</code> field that the
        app needs. Put it in <code>package.json</code> and run <code>tidy</code> again. For React,
        add <code>react-refresh</code> to the list, so that components keep their state when you
        edit them.
      </p>
      <p>
        It also names Vite's own packages, which you can now remove.
      </p>
      <p data-since="0.8.1">
        Your packages stay at the versions in <code>package-lock.json</code> or{" "}
        <code>pnpm-lock.yaml</code> where they can. Linters and other tools in{" "}
        <code>devDependencies</code> that your code does not import are left alone: run them with
        Node.js, as before.
      </p>
      <p data-since="0.9.0">
        Biome needs no Node.js: it is one binary, as udone is, and runs beside it. udone neither
        serves nor builds <code>biome.json</code> or <code>eslint.config.js</code>. Have one tool
        format: Biome with <code>"formatter": {"{"} "enabled": false {"}"}</code> in{" "}
        <code>biome.json</code> leaves it to <code>udone fmt</code>, or skip{" "}
        <code>udone fmt</code> and let Biome format. Leave Biome's{" "}
        <code>noUnresolvedImports</code> off, as it is by default: with no{" "}
        <code>node_modules</code>, it finds neither your packages nor <code>@/</code>.{" "}
        <code>udone check</code> reports an import that does not resolve.
      </p>

      <h2>2. Mark where the import map goes</h2>
      <p>
        Add <code>&lt;!-- importmap --&gt;</code> to <code>&lt;head&gt;</code>, before your script:
      </p>
      <CodeBlock code={marker} label="index.html" />

      <h2>3. Empty the public directory</h2>
      <p>
        Put files that browsers ask for by name, such as <code>favicon.ico</code> and{" "}
        <code>robots.txt</code>, beside <code>index.html</code>. Move images next to the code that
        uses them, and import them there.
      </p>
      <p>
        Run <code>udone dev</code>. If something is still missing, it says what.
      </p>

      <h2>What was in vite.config</h2>
      <p>udone does not read it. Most of it has a place:</p>
      <ul>
        <li>
          <strong>
            <code>server.proxy</code>
          </strong>{" "}
          moves to <a href="/dev-server#proxy-to-a-backend">udone.proxy</a>, in the same form.
        </li>
        <li>
          <strong>
            The <code>@/</code> alias
          </strong>{" "}
          works with no setup, and is deprecated: write <code>#/</code>, with{" "}
          <code>"imports": {"{"} "#/*": "./src/*" {"}"}</code> in <code>package.json</code>. For other
          aliases, <code>tidy</code> names each import to change.
        </li>
        <li>
          <strong>Plugins</strong> move only if udone has <a href="/plugins">one that does the same</a>.
          Check this first if your app depends on others: <a href="/scope">What udone does</a> lists
          what it leaves out. If a plugin only writes files into <code>src</code>, such as TanStack
          Router's <code>routeTree.gen.ts</code>, commit them, and run its own command when they
          have to change.
        </li>
        <li>
          <strong>Vitest</strong> still runs your tests, with Node.js.{" "}
          <a href="/testing">udone test</a> runs only tests written for it.
        </li>
        <li>
          <strong>Decorators</strong> are the standard ones, not{" "}
          <code>experimentalDecorators</code>. In Lit, write{" "}
          <code>@property() accessor count = 0</code>.
        </li>
      </ul>

      <h2>With a coding agent</h2>
      <p>
        An agent such as Claude Code can do the move for you. Put the{" "}
        <a href="https://github.com/udone-dev/udone/tree/main/skills/move-to-udone">
          move-to-udone
        </a>{" "}
        skill in the app's <code>.claude/skills/</code> and ask it to move the app.
      </p>
    </>
  );
}
