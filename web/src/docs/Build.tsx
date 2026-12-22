import { duration, GroupedBarChart, range, type GroupedRow } from "./components/BarChart.tsx";
import { build, buildLarge, type BuildReport } from "./build.data.ts";

/** The builds the chart compares, in the order of its series. */
const tools = ["udone", "udone-cached", "vite"] as const;

function row(label: string, report: BuildReport): GroupedRow {
  const builds = tools.map((tool) => report.builds.find((b) => b.tool === tool));
  return {
    label,
    values: builds.map((b) => b?.medianMs ?? 0),
    details: builds.map((b) => (b ? duration(b.medianMs) : "–")),
    ranges: builds.map((b) => range(b?.medianMsRange, duration)),
  };
}

export default function Build() {
  return (
    <>
      <GroupedBarChart
        title="Production build"
        cue="Shorter is better"
        series={[
          { label: "udone, cache cleared", tone: "udone" },
          { label: "udone, rebuild with its cache", tone: "udone-alt" },
          { label: "Vite", tone: "other" },
        ]}
        rows={[
          row("Counter", build),
          row(`${buildLarge.modules} components`, buildLarge),
        ]}
      />
      <p>
        udone keeps what it compiled in a cache, so a rebuild redoes only what changed; it is
        timed with that cache cleared, and again with it kept and the app unchanged. Vite has no
        such cache and builds everything each time.
      </p>
    </>
  );
}
