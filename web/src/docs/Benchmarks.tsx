import { For, Show } from "solid-js";
import CodeBlock from "./components/CodeBlock.tsx";
import Build from "./Build.tsx";
import Hmr from "./Hmr.tsx";
import Large from "./Large.tsx";
import Worktrees from "./Worktrees.tsx";
import PageLoad from "./PageLoad.tsx";
import Footprint from "./Footprint.tsx";
import Playground from "./Playground.tsx";
import { build, buildLarge } from "./build.data.ts";
import { footprint } from "./footprint.data.ts";
import { hmr } from "./hmr.data.ts";
import { large } from "./large.data.ts";
import { playground } from "./playground.data.ts";
import { worktrees } from "./worktrees.data.ts";

const reproduce = `go build -o udone ./cmd/udone
go run ./bench/hmr -udone ./udone -wasm udone-solid.wasm -json hmr.json`;

const workflow = "https://github.com/udone-dev/udone/blob/main/.github/workflows/bench.yml";

const bench = "https://github.com/udone-dev/udone/tree/main/bench";

/** The workflow runs the numbers on this page come from. */
const runs = [
  ...new Set(
    [build, buildLarge, hmr, large, worktrees, footprint, playground].flatMap((r) =>
      (r.replicas ?? []).map((x) => x.run)
    ),
  ),
];

const replicas = worktrees.replicas?.length ?? 0;

export default function Benchmarks() {
  return (
    <>
      <p>
        udone against Vite on the same apps, and udone's playground against Sandpack and
        WebContainer. How they are measured is at the end.
      </p>

      <div class="bench-key" aria-label="How to read the charts">
        <span class="bench-key-item">
          <span class="chart-swatch tone-udone" aria-hidden="true" />
          <span>
            <strong>udone</strong> / highlighted row
          </span>
        </span>
        <span class="bench-key-item">
          <span class="chart-swatch tone-other" aria-hidden="true" />
          comparison
        </span>
        <span class="bench-key-item">
          <span class="chart-swatch tone-other is-striped" aria-hidden="true" />
          second condition
        </span>
        <span class="bench-key-item">
          <span class="bench-key-range" aria-hidden="true" />
          range across runs
        </span>
      </div>

      <nav class="bench-jump" aria-label="Benchmarks on this page">
        <a href="#build">Build</a>
        <a href="#edits">Edits</a>
        <a href="#dev-start">Dev start</a>
        <a href="#worktree">Worktree</a>
        <a href="#loading">Loading</a>
        <a href="#install">Install</a>
        <a href="#playground">Playground</a>
        <a href="#measured">Method</a>
      </nav>

      <h2 id="build">Production build</h2>
      <Build />

      <h2 id="edits">Showing an edit</h2>
      <Hmr />

      <h2 id="dev-start">Starting the dev server</h2>
      <Large />

      <h2 id="worktree">A new git worktree</h2>
      <Worktrees />

      <h2 id="loading">Loading the built page</h2>
      <PageLoad />

      <h2 id="install">Install size</h2>
      <Footprint />

      <h2 id="playground">Browser playground</h2>
      <Playground />

      <h2 id="measured">How these are measured</h2>
      <p>
        Every number comes from the <a href={workflow}>Bench workflow</a> on GitHub Actions (
        {worktrees.machine}).{" "}
        <Show when={replicas > 1} fallback="Each figure is the median of its runs. ">
          Runners differ in speed, so each benchmark runs on {replicas} at once; a figure is the
          median of their medians, and the thin mark on a bar spans the lowest to the highest.{" "}
        </Show>
        The apps are a React counter and a generated React app of {buildLarge.modules} components;
        pages load in headless {playground.browser}.
        <Show when={runs.length > 0}>
          {" "}The JSON behind every chart is in the artifacts of{" "}
          <For each={runs}>
            {(run, i) => (
              <>
                <Show when={i() > 0}>, </Show>
                <a href={`https://github.com/udone-dev/udone/actions/runs/${run}`}>run {run}</a>
              </>
            )}
          </For>
          .
        </Show>
      </p>

      <h2>Run it yourself</h2>
      <CodeBlock code={reproduce} label="Reproduce" />
      <p>
        Each benchmark is a program in <a href={bench}>bench/</a>; the workflow shows the flags
        each runs with.
      </p>
    </>
  );
}
