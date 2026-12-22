import { duration, GroupedBarChart, range, type GroupedRow } from "./components/BarChart.tsx";
import { large } from "./large.data.ts";

/** The largest app the benchmark starts. */
const modules = Math.max(...large.results.map((r) => r.modules));

function row(label: string, tool: string): GroupedRow {
  const starts = (["first", "again"] as const).map((start) =>
    large.results.find((r) => r.tool === tool && r.modules === modules && r.start === start)
  );
  return {
    label,
    highlight: tool === "udone",
    values: starts.map((s) => s?.totalMs.median ?? 0),
    details: starts.map((s) => (s ? duration(s.totalMs.median) : "–")),
    ranges: starts.map((s) => range(s?.totalMs.medianRange, duration)),
  };
}

export default function Large() {
  return (
    <>
      <GroupedBarChart
        title={`Dev server start to first page, ${modules} components`}
        cue="Shorter is better"
        series={[
          { label: "First start" },
          { label: "Second start", striped: true },
        ]}
        rows={[row("udone", "udone"), row("Vite", "vite")]}
      />
      <p>
        A generated React app of {modules} components, each with its own state: a new dev server,
        then the page in a fresh browser until the whole tree has rendered. On its first start Vite
        pre-bundles the packages into <code>node_modules/.vite</code>, and reuses them on the
        second; udone keeps nothing per app.
      </p>
    </>
  );
}
