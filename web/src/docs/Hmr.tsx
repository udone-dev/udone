import { For, Show } from "solid-js";
import { duration, GroupedBarChart, range, type GroupedRow } from "./components/BarChart.tsx";
import { hmr } from "./hmr.data.ts";

const tools = ["udone", "vite"] as const;

const toolNames: Record<string, string> = { udone: "udone", vite: "Vite" };

function row(label: string, edit: string): GroupedRow {
  const results = tools.map((tool) => hmr.results.find((r) => r.tool === tool && r.edit === edit));
  return {
    label,
    values: results.map((r) => r?.ms.median ?? 0),
    details: results.map((r) => (r ? duration(r.ms.median) : "–")),
    ranges: results.map((r) => range(r?.ms.medianRange, duration)),
  };
}

export default function Hmr() {
  const keptAll = () => hmr.results.every((r) => r.kept === r.runs);

  return (
    <>
      <GroupedBarChart
        title="Time to show an edit"
        cue="Shorter is better"
        series={[
          { label: "udone", tone: "udone" },
          { label: "Vite", tone: "other" },
        ]}
        rows={[row("Component", "component"), row("Stylesheet", "css")]}
      />
      <p>
        The dev server with the React counter open: from saving a new word in the component, or a
        new color in the stylesheet, until the page shows it.{" "}
        <Show
          when={keptAll()}
          fallback={
            <For each={hmr.results}>
              {(r) => (
                <>
                  {toolNames[r.tool] ?? r.tool} kept the counter's state in {r.kept} of {r.runs}{" "}
                  {r.edit === "css" ? "stylesheet" : "component"} edits.{" "}
                </>
              )}
            </For>
          }
        >
          Both kept the counter's state through every edit.
        </Show>
      </p>
    </>
  );
}
