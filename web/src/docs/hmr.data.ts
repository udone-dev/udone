// Generated from the -json output of bench/hmr; see the Benchmarks page.
import type { Ranges, Replica, Stats } from "./build.data.ts";

interface EditValues {
  readonly tool: string;
  readonly edit: string;
  readonly runs: number;
  readonly ms: Stats;
  readonly kept: number;
}

export type Edit = EditValues & Ranges<EditValues>;

export interface HmrReport {
  readonly date: string;
  readonly commit: string;
  readonly browser: string;
  readonly machine: string;
  readonly results: readonly Edit[];
  readonly versions: readonly string[];
  readonly replicas?: readonly Replica[];
}

export const hmr: HmrReport = {
  "date": "2026-12-18",
  "commit": "204cae0",
  "browser": "Chrome/159.0.8154.58",
  "machine": "linux/amd64, 4 cpus",
  "results": [
    {
      "tool": "udone",
      "edit": "component",
      "runs": 30,
      "ms": {
        "median": 6.8404665,
        "medianRange": [
          5.929933,
          11.8672635
        ],
        "p25": 6.62901475,
        "p25Range": [
          5.86580775,
          7.42152525
        ],
        "p75": 7.3511365,
        "p75Range": [
          5.974456999999999,
          11.95232
        ],
        "cv": 22.775219109708186,
        "cvRange": [
          22.495453183329357,
          109.37946095082843
        ],
        "max": 13.297399,
        "maxRange": [
          11.790537,
          51.988177
        ]
      },
      "kept": 30
    },
    {
      "tool": "udone",
      "edit": "css",
      "runs": 30,
      "ms": {
        "median": 6.2211625,
        "medianRange": [
          6.014825,
          6.423979
        ],
        "p25": 6.15080975,
        "p25Range": [
          5.96077325,
          6.3755904999999995
        ],
        "p75": 6.39046575,
        "p75Range": [
          6.0446395,
          6.4597745
        ],
        "cv": 4.321896378373319,
        "cvRange": [
          1.740361487920305,
          5.395573509759115
        ],
        "max": 7.338612,
        "maxRange": [
          6.778878,
          7.875898
        ]
      },
      "kept": 30
    },
    {
      "tool": "vite",
      "edit": "component",
      "runs": 30,
      "ms": {
        "median": 22.7381805,
        "medianRange": [
          21.871245000000002,
          23.302213000000002
        ],
        "p25": 22.5251655,
        "p25Range": [
          21.83432725,
          23.13341525
        ],
        "p75": 23.342080000000003,
        "p75Range": [
          22.115883,
          23.56081475
        ],
        "cv": 5.639950120178032,
        "cvRange": [
          3.6363647356951163,
          9.851719727977756
        ],
        "max": 28.474881,
        "maxRange": [
          25.052088,
          28.633865
        ]
      },
      "kept": 30
    },
    {
      "tool": "vite",
      "edit": "css",
      "runs": 30,
      "ms": {
        "median": 6.3265815,
        "medianRange": [
          6.0073295,
          6.418172
        ],
        "p25": 6.25020875,
        "p25Range": [
          5.947578,
          6.39483625
        ],
        "p75": 6.401861,
        "p75Range": [
          6.07568575,
          6.53017775
        ],
        "cv": 16.950721769845558,
        "cvRange": [
          4.005504062028031,
          20.09102059698944
        ],
        "max": 10.748255,
        "maxRange": [
          7.426589,
          13.20421
        ]
      },
      "kept": 30
    }
  ],
  "versions": [
    "node v22.14.0",
    "vite vite/8.4.2 linux-x64 node-v22.14.0"
  ],
  "replicas": [
    {
      "replica": 1,
      "run": 50217813345,
      "attempt": 1,
      "runner": "GitHub Actions 1000001758",
      "cpu": "AMD EPYC 9V45 96-Core Processor"
    },
    {
      "replica": 2,
      "run": 50217813345,
      "attempt": 1,
      "runner": "GitHub Actions 1000001759",
      "cpu": "AMD EPYC 7763 64-Core Processor"
    },
    {
      "replica": 3,
      "run": 50217813345,
      "attempt": 1,
      "runner": "GitHub Actions 1000001757",
      "cpu": "AMD EPYC 9V45 96-Core Processor"
    }
  ]
};
