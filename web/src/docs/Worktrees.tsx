import { duration, GroupedBarChart, range } from "./components/BarChart.tsx";
import { worktrees } from "./worktrees.data.ts";

const names: Record<string, string> = {
  udone: "udone",
  "vite+npm": "Vite, npm",
  "vite+pnpm": "Vite, pnpm",
  "vite+bun": "Vite, Bun",
  "vite+deno": "Vite, Deno",
};

function find(cache: string, tool: string) {
  return worktrees.single.find((s) => s.cache === cache && s.tool === tool)?.median;
}

export default function Worktrees() {
  const tools = worktrees.single.filter((s) => s.cache === "warm").map((s) => s.tool);

  return (
    <>
      <GroupedBarChart
        title="New worktree to first page"
        cue="Shorter is better"
        series={[
          { label: "Warm cache" },
          { label: "Cold cache", striped: true },
        ]}
        rows={tools.map((tool) => {
          const runs = [find("warm", tool), find("cold", tool)];
          return {
            label: names[tool] ?? tool,
            highlight: tool === "udone",
            values: runs.map((m) => m?.totalMs ?? 0),
            details: runs.map((m) => (m ? duration(m.totalMs) : "–")),
            ranges: runs.map((m) => range(m?.totalMsRange, duration)),
          };
        })}
      />
      <p>
        From <code>git worktree add</code> to the React counter's first content in a browser:
        checkout, install, dev server and page. A warm cache is one another worktree has filled.
        udone has no install step: its dev server answers from <code>js.lock</code>.
      </p>
    </>
  );
}
