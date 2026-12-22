import { For, Show } from "solid-js";
import Window from "../../components/Window.tsx";
import { bench, type Row } from "./bench.data.ts";
import { disk, page } from "./Benchmarks.tsx";

// What a new worktree holds, measured by bench/worktree: the app's own files
// for udone, and the app with its node_modules for Vite with npm.
function row(tool: string): Row {
  const found = bench.rows.find((r) => r.tool === tool);
  if (!found) throw new Error(`bench.data.ts has no row for ${tool}`);
  return found;
}
const udone = row("udone");
const npm = row("Vite, npm");
const others = bench.rows.filter((r) => r !== udone && r !== npm);
const othersDisk = [...new Set(others.map((r) => disk(r.bytes)))].join(" to ");

// One line of a directory listing. Nearly all of the npm worktree is
// node_modules, so its size is the worktree's to the rounding disk does.
interface Entry {
  readonly text: string;
  readonly size?: string;
  readonly heavy?: boolean;
  readonly dim?: boolean;
}

// Only what differs: node_modules, and a few of the packages npm installs
// for Vite. Both apps have the same src/; their few small config files are
// counted in the sizes but left out here.
const viteTree: readonly Entry[] = [
  { text: "my-app/" },
  { text: "├─ node_modules/", size: disk(npm.bytes), heavy: true },
  { text: "│  ├─ lightningcss/", dim: true },
  { text: "│  ├─ react-dom/", dim: true },
  { text: "│  ├─ rolldown/", dim: true },
  { text: "│  ├─ vite/", dim: true },
  { text: "│  └─ …", dim: true },
  { text: "└─ src/" },
];

const udoneTree: readonly Entry[] = [
  { text: "my-app/", size: disk(udone.bytes) },
  { text: "└─ src/" },
];

function Tree(props: { title: string; entries: readonly Entry[] }) {
  return (
    <Window title={props.title}>
      <ul class="tree">
        <For each={props.entries}>
          {(entry) => (
            <li class={{ "tree-heavy": entry.heavy, "tree-dim": entry.dim }}>
              <span>{entry.text}</span>
              <Show when={entry.size}>
                {(size) => <strong>{size()}</strong>}
              </Show>
            </li>
          )}
        </For>
      </ul>
    </Window>
  );
}

// Footprint compares what one new worktree of the same React app holds.
export default function Footprint() {
  return (
    <div class="footprint">
      <div class="footprint-trees">
        <Tree title="Vite with npm" entries={viteTree} />
        <Tree title="udone" entries={udoneTree} />
      </div>
      <div>
        <h3 class="footprint-times">Only your own files on disk</h3>
        <p class="footprint-note">
          A new worktree holds your app and nothing else: no node_modules. Sizes vary with the
          app; for the same React app, {disk(udone.bytes)} with udone, {disk(npm.bytes)} with Vite
          and npm, {othersDisk} with pnpm, Bun or Deno (shared caches not counted). Measured on a
          GitHub Actions runner, {bench.date}: <a href={page}>how</a>.
        </p>
      </div>
    </div>
  );
}
