import { BarChart } from "./components/BarChart.tsx";
import { footprint } from "./footprint.data.ts";

const names: Record<string, string> = {
  udone: "udone",
  "vite+npm": "Vite, npm",
};

function megabytes(bytes: number): string {
  return `${(bytes / 1e6).toFixed(bytes < 1e7 ? 1 : 0)} MB`;
}

export default function Footprint() {
  return (
    <>
      <BarChart
        title="Tool and packages on disk"
        cue="Smaller is better"
        items={footprint.tools.map((t) => ({
          label: names[t.name] ?? t.name,
          value: t.toolBytes + t.installBytes,
          highlight: t.name === "udone",
          detail: `${megabytes(t.toolBytes + t.installBytes)}, ${t.packages} packages`,
        }))}
      />
      <p>
        What each puts on the machine for the React counter. For udone: its binary, the Solid
        compiler, and the packages, kept in a cache every app shares. For Vite: the{" "}
        <code>node</code> binary and what npm installs into <code>node_modules</code>.
      </p>
    </>
  );
}
