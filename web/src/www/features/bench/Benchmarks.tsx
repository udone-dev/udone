import { createMemo, For } from "solid-js";
import { bench, type Row } from "./bench.data.ts";

export const page = "https://docs.udone.dev/benchmarks";
const workflow = "https://github.com/udone-dev/udone/blob/main/.github/workflows/bench.yml";

function seconds(ms: number): string {
  return `${(ms / 1000).toFixed(2)} s`;
}

export function disk(bytes: number): string {
  return bytes < 1e6
    ? `${Math.round(bytes / 1000)} kB`
    : `${(bytes / 1e6).toFixed(bytes < 1e7 ? 1 : 0)} MB`;
}

interface Tick {
  /** Where the tick sits along the track, 0 to 100. */
  readonly at: number;
  readonly label: string;
  /** Major ticks keep their label on narrow cards. */
  readonly major: boolean;
}

interface LogScale {
  /** The bar's width for a value: "0%" for zero or less. */
  readonly width: (value: number) => string;
  readonly ticks: readonly Tick[];
  /** The gridlines at the ticks, as a background image for the tracks. */
  readonly lines: string;
}

/** Labels a tick value short: 500, 2k, 10M. */
function compact(n: number): string {
  const units = [[1e9, "G"], [1e6, "M"], [1e3, "k"]] as const;
  const unit = units.find(([size]) => n >= size);
  const scaled = unit ? n / unit[0] : n;
  return `${Number(scaled.toPrecision(3))}${unit ? unit[1] : ""}`;
}

/**
 * A log scale for one chart. It runs from the largest of 1, 2 or 5 times a
 * power of ten at most two thirds of the smallest positive value, so that
 * value's bar still shows, to the smallest such step at or above the largest
 * value. The ticks
 * are those 1-2-5 steps, or only the powers of ten when there are too many.
 */
function logScale(values: readonly number[]): LogScale {
  const positive = values.filter((v) => v > 0 && Number.isFinite(v));
  const min = positive.length > 0 ? Math.min(...positive) : 1;
  const max = positive.length > 0 ? Math.max(...positive) : 10;

  const steps: { readonly value: number; readonly decade: boolean }[] = [];
  for (let e = Math.floor(Math.log10(min)) - 1; e <= Math.ceil(Math.log10(max)); e++) {
    for (const s of [1, 2, 5]) {
      steps.push({ value: Number((s * 10 ** e).toPrecision(1)), decade: s === 1 });
    }
  }
  const below = steps.filter((s) => s.value <= min / 1.5);
  const lo = below[below.length - 1]?.value ?? min / 10;
  const hi = steps.find((s) => s.value >= max)?.value ?? max * 10;
  const span = Math.log10(hi) - Math.log10(lo);
  const at = (v: number) =>
    Math.min(Math.max(((Math.log10(v) - Math.log10(lo)) / span) * 100, 0), 100);

  const inRange = steps.filter((s) => s.value >= lo && s.value <= hi);
  // Narrow cards label the powers of ten (every other one past three), and
  // the ends when no labelled power of ten is within a quarter of the track.
  const powers = inRange.filter((s) => s.decade).map((s) => s.value);
  const labelled = powers.filter((_, i) => powers.length <= 3 || i % 2 === 0);
  const ticks = (inRange.length > 7 ? inRange.filter((s) => s.decade) : inRange).map((s) => ({
    at: at(s.value),
    label: compact(s.value),
    major: labelled.includes(s.value) ||
      ((s.value === lo || s.value === hi) &&
        labelled.every((p) => Math.abs(at(p) - at(s.value)) >= 25)),
  }));

  const stops = ticks
    .filter((t) => t.at > 0 && t.at < 100)
    .map((t) => {
      const x = t.at.toFixed(2);
      return `transparent calc(${x}% - 0.5px), var(--bench-grid) calc(${x}% - 0.5px), var(--bench-grid) calc(${x}% + 0.5px), transparent calc(${x}% + 0.5px)`;
    });

  return {
    width: (v) => (v > 0 ? `${at(v).toFixed(2)}%` : "0%"),
    ticks,
    lines: stops.length > 0 ? `linear-gradient(to right, ${stops.join(", ")})` : "none",
  };
}

function MetricCard(props: {
  readonly title: string;
  readonly cue: string;
  readonly value: (row: Row) => number;
  readonly format: (row: Row) => string;
}) {
  const scale = createMemo(() => logScale(bench.rows.map(props.value)));

  return (
    <section
      class="bench-card card"
      aria-label={props.title}
      style={{ "--bench-lines": scale().lines }}
    >
      <header class="bench-head">
        <h3 class="bench-title">{props.title}</h3>
        <span class="bench-cue">{props.cue}</span>
      </header>
      <div class="bench-rows">
        <For each={bench.rows}>
          {(row) => {
            const label = `${row.tool}: ${props.format(row)}`;
            const val = props.value(row);
            return (
              <div
                class={["bench-row", { "is-udone": row.tool === "udone" }]}
                title={label}
                aria-label={label}
              >
                <span class="bench-label">{row.tool}</span>
                <div class="bench-track">
                  <div
                    class={["bench-bar", { "is-zero": val <= 0 }]}
                    style={{ width: scale().width(val) }}
                  />
                </div>
                <span class="bench-value">{props.format(row)}</span>
              </div>
            );
          }}
        </For>
        <div class="bench-axis" aria-hidden="true">
          <span class="bench-axis-note">log scale</span>
          <div class="bench-axis-ticks">
            <For each={scale().ticks}>
              {(t) => (
                <span
                  class={[
                    "bench-tick",
                    { "is-minor": !t.major, "is-start": t.at === 0, "is-end": t.at === 100 },
                  ]}
                  style={{ left: `${t.at.toFixed(2)}%` }}
                >
                  {t.label}
                </span>
              )}
            </For>
          </div>
        </div>
      </div>
    </section>
  );
}

export default function Benchmarks() {
  return (
    <>
      <div class="bench-charts">
        <MetricCard
          title="First page (warm cache)"
          cue="Shorter is better"
          value={(r) => r.warmMs}
          format={(r) => seconds(r.warmMs)}
        />
        <MetricCard
          title="Disk per worktree"
          cue="Smaller is better"
          value={(r) => r.bytes}
          format={(r) => disk(r.bytes)}
        />
        <MetricCard
          title={`${bench.worktrees} worktrees at once`}
          cue="Shorter is better"
          value={(r) => r.atOnceMs}
          format={(r) => seconds(r.atOnceMs)}
        />
      </div>
      <p class="bench-note">
        Medians from <code>git worktree add</code> to the first page, on a GitHub Actions runner
        ({bench.machine}), {bench.date}. <a href={page}>All benchmarks</a> ·{" "}
        <a href={workflow}>Raw numbers</a>
      </p>
    </>
  );
}
