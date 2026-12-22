import { Show } from "solid-js";
import { duration, GroupedBarChart, range, type GroupedRow } from "./components/BarChart.tsx";
import { build, type Metric, type PageLoad as Load } from "./build.data.ts";

const noDelay = (p: Load) => p.rttMs === 0 && p.mbps === 0 && !p.repeat;
const afterDeploy = (p: Load) => Boolean(p.changed);

/** The loads the chart shows, of plain udone against Vite, gzipped, by row. */
const shown: readonly { readonly label: string; readonly is: (p: Load) => boolean }[] = [
  { label: "No network delay", is: noDelay },
  { label: "HTTP/2, 50 ms", is: (p) => p.protocol === "h2" && p.rttMs === 50 && !p.repeat },
  { label: "HTTP/1.1, 100 ms", is: (p) => p.protocol === "http/1.1" && p.rttMs === 100 && !p.repeat },
  { label: "Returning visit", is: (p) => Boolean(p.repeat) && !p.changed },
  { label: "Returning after a deploy", is: afterDeploy },
];

function firstContent(is: (p: Load) => boolean): Metric | undefined {
  const load = build.pageLoads.find((p) => p.b === "udone" && p.encoding === undefined && is(p));
  return load?.metrics.find((m) => m.name === "ready");
}

const rows: readonly GroupedRow[] = shown.flatMap((s): GroupedRow[] => {
  const m = firstContent(s.is);
  if (!m) return [];
  return [{
    label: s.label,
    values: [m.b.median, m.a.median],
    details: [duration(m.b.median), duration(m.a.median)],
    ranges: [range(m.b.medianRange, duration), range(m.a.medianRange, duration)],
  }];
});

/** How long udone takes against Vite: "16% longer than", "22% less time than". */
function against(m: Metric): string {
  const n = Math.abs(m.change).toFixed(0);
  return m.change > 0 ? `${n}% longer than` : `${n}% less time than`;
}

export default function PageLoad() {
  return (
    <>
      <GroupedBarChart
        title="First content of the built counter"
        cue="Shorter is better"
        series={[
          { label: "udone", tone: "udone" },
          { label: "Vite", tone: "other" },
        ]}
        rows={rows}
      />
      <p>
        The React counter's production build, loaded in a fresh browser on networks Chrome
        emulates; a returning visit loads it again with the cache of the first.{" "}
        <Show when={firstContent(noDelay)}>
          {(m) => (
            <>
              With no network delay udone takes {against(m())} Vite: it ships the packages as
              separate files, where Vite's output is one bundle.{" "}
            </>
          )}
        </Show>
        <Show when={firstContent(afterDeploy)}>
          {(m) => (
            <>
              Returning after a deploy it takes {against(m())} Vite: the packages keep their file
              names, so the browser reuses them from its cache and downloads only the app's code,
              while Vite's bundle, React inside, is downloaded again.{" "}
            </>
          )}
        </Show>
        The <a href="/experiments">prerender experiment</a> writes the first render into the HTML,
        so content shows before the scripts run.
      </p>
    </>
  );
}
