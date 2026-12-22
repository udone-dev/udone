// Copied from the Bench workflow's run of bench/worktree;
// docs.udone.dev/benchmarks has the charts and links to the run with the JSON.
export interface Row {
  readonly tool: string;
  readonly warmMs: number;
  readonly bytes: number;
  readonly atOnceMs: number;
}

export interface Bench {
  readonly date: string;
  readonly machine: string;
  readonly worktrees: number;
  readonly rows: readonly Row[];
}

export const bench: Bench = {
  date: "2026-12-18",
  machine: "linux/amd64, 4 cpus",
  worktrees: 10,
  rows: [
    { tool: "udone", warmMs: 199, bytes: 12533, atOnceMs: 956 },
    { tool: "Vite, npm", warmMs: 1142, bytes: 83122020, atOnceMs: 5659 },
    { tool: "Vite, pnpm", warmMs: 815, bytes: 2837558, atOnceMs: 4360 },
    { tool: "Vite, Bun", warmMs: 454, bytes: 2805043, atOnceMs: 2279 },
    { tool: "Vite, Deno", warmMs: 464, bytes: 2808578, atOnceMs: 2454 },
  ],
};
