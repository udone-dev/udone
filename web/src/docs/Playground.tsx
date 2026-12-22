import { duration, GroupedBarChart, range } from "./components/BarChart.tsx";
import { playground } from "./playground.data.ts";

const engineNames: Record<string, string> = {
  udone: "udone (React)",
  "udone-solid": "udone (Solid)",
  sandpack: "Sandpack",
  webcontainer: "WebContainer",
};

export default function Playground() {
  return (
    <>
      <p data-since="0.6.0">
        An edit updates the preview in place, as <code>udone dev</code> does, so components keep
        their state. Where <code>udone dev</code> would reload the page, such as an edit of{" "}
        <code>index.html</code>, the preview loads anew.
      </p>
      <GroupedBarChart
        title="Browser playground"
        cue="Shorter is better"
        series={[
          { label: "Cold load" },
          { label: "Live edit", striped: true },
        ]}
        rows={playground.engines.map((e) => ({
          label: engineNames[e.name] ?? e.name,
          highlight: e.name === "udone" || e.name === "udone-solid",
          values: [e.cold_ms.median, e.edit_ms.median],
          details: [duration(e.cold_ms.median), duration(e.edit_ms.median)],
          ranges: [range(e.cold_ms.medianRange, duration), range(e.edit_ms.medianRange, duration)],
        }))}
      />
      <p>
        The same counter app in <a href="https://play.udone.dev/">udone's playground</a>, in
        CodeSandbox's Sandpack and in StackBlitz's WebContainer. A cold load runs from opening the
        page to the counter showing, with nothing cached; a live edit from a change in the editor
        to the preview showing it. WebContainer runs Node.js and Vite inside the browser, which
        costs time at the start but runs any Node tooling.
      </p>
    </>
  );
}
