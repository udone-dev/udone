// Generated from the -json output of bench/playground; see the Benchmarks page.
import type { Ranges, Replica } from "./build.data.ts";

interface PlaygroundStatValues {
  readonly median: number;
  readonly min: number;
  readonly max: number;
}

export type PlaygroundStat = PlaygroundStatValues & Ranges<PlaygroundStatValues>;

interface PlaygroundEngineValues {
  readonly name: string;
  readonly coop_coep_required: boolean;
  readonly cold_ms: PlaygroundStat;
  readonly warm_ms: PlaygroundStat;
  readonly edit_ms: PlaygroundStat;
  readonly requests: PlaygroundStat;
  readonly transfer_mb: PlaygroundStat;
  readonly js_heap_mb: PlaygroundStat;
}

export type PlaygroundEngine = PlaygroundEngineValues & Ranges<PlaygroundEngineValues>;

interface PlaygroundReportValues {
  readonly date: string;
  readonly commit: string;
  readonly browser: string;
  readonly machine: string;
  readonly runs: number;
  readonly edits: number;
  readonly timestamp: string;
  readonly runUrl: string;
  readonly engines: readonly PlaygroundEngine[];
  readonly replicas?: readonly Replica[];
}

export type PlaygroundReport = PlaygroundReportValues & Ranges<PlaygroundReportValues>;

export const playground: PlaygroundReport = {
  "date": "2026-12-18",
  "commit": "204cae0",
  "browser": "Chrome/159.0.8154.58",
  "machine": "linux/amd64, 4 cpus",
  "runs": 5,
  "edits": 5,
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
  ],
  "timestamp": "2026-12-18T04:35:50Z",
  "runUrl": "https://github.com/udone-dev/udone/actions/runs/50217813345",
  "engines": [
    {
      "name": "udone",
      "coop_coep_required": false,
      "cold_ms": {
        "median": 714.1,
        "medianRange": [
          665,
          1062.8
        ],
        "min": 709.1,
        "minRange": [
          642.3,
          1017.9
        ],
        "max": 854.5,
        "maxRange": [
          680.7,
          1263.5
        ]
      },
      "warm_ms": {
        "median": 570.7,
        "medianRange": [
          492,
          799.2
        ],
        "min": 548,
        "minRange": [
          463.1,
          794.1
        ],
        "max": 572.5,
        "maxRange": [
          506,
          937.6
        ]
      },
      "edit_ms": {
        "median": 51.4,
        "medianRange": [
          46.2,
          59.3
        ],
        "min": 17.1,
        "minRange": [
          12.2,
          20.2
        ],
        "max": 77.4,
        "maxRange": [
          58.4,
          84.5
        ]
      },
      "requests": {
        "median": 40,
        "min": 39,
        "minRange": [
          38,
          40
        ],
        "max": 41,
        "maxRange": [
          40,
          41
        ]
      },
      "transfer_mb": {
        "median": 4.4,
        "min": 4.4,
        "max": 4.4
      },
      "js_heap_mb": {
        "median": 1,
        "min": 1,
        "max": 1
      }
    },
    {
      "name": "udone-solid",
      "coop_coep_required": false,
      "cold_ms": {
        "median": 850.4,
        "medianRange": [
          760.4,
          1166.5
        ],
        "min": 818.6,
        "minRange": [
          740.1,
          1145.7
        ],
        "max": 966.2,
        "maxRange": [
          840.5,
          1346.5
        ]
      },
      "warm_ms": {
        "median": 608.2,
        "medianRange": [
          533.6,
          888.5
        ],
        "min": 586,
        "minRange": [
          514,
          831
        ],
        "max": 655,
        "maxRange": [
          593.3,
          1701.5
        ]
      },
      "edit_ms": {
        "median": 45,
        "medianRange": [
          27.2,
          52.1
        ],
        "min": 14,
        "minRange": [
          11.6,
          18.5
        ],
        "max": 67.6,
        "maxRange": [
          55.5,
          72
        ]
      },
      "requests": {
        "median": 18,
        "medianRange": [
          17,
          18
        ],
        "min": 17,
        "minRange": [
          16,
          18
        ],
        "max": 18
      },
      "transfer_mb": {
        "median": 5.8,
        "min": 5.8,
        "max": 5.8
      },
      "js_heap_mb": {
        "median": 1,
        "min": 1,
        "max": 1
      }
    },
    {
      "name": "webcontainer",
      "coop_coep_required": true,
      "cold_ms": {
        "median": 8690.3,
        "medianRange": [
          7975.1,
          11426.8
        ],
        "min": 8455.9,
        "minRange": [
          7669.1,
          11245
        ],
        "max": 11040.1,
        "maxRange": [
          10905.8,
          14068.3
        ]
      },
      "warm_ms": {
        "median": 7576.9,
        "medianRange": [
          6690.3,
          10511.7
        ],
        "min": 7277.8,
        "minRange": [
          6653.4,
          10477.3
        ],
        "max": 8361.7,
        "maxRange": [
          6964.8,
          10682.7
        ]
      },
      "edit_ms": {
        "median": 103.6,
        "medianRange": [
          99.4,
          108.6
        ],
        "min": 98.9,
        "minRange": [
          96.8,
          103.4
        ],
        "max": 176.5,
        "maxRange": [
          140.2,
          183.4
        ]
      },
      "requests": {
        "median": 258,
        "medianRange": [
          258,
          260
        ],
        "min": 256,
        "minRange": [
          253,
          257
        ],
        "max": 260,
        "maxRange": [
          260,
          261
        ]
      },
      "transfer_mb": {
        "median": 26.2,
        "min": 25.5,
        "minRange": [
          25.5,
          26.1
        ],
        "max": 26.2
      },
      "js_heap_mb": {
        "median": 1.2,
        "medianRange": [
          1.2,
          1.3
        ],
        "min": 1.2,
        "minRange": [
          1.2,
          1.3
        ],
        "max": 1.3,
        "maxRange": [
          1.3,
          1.4
        ]
      }
    },
    {
      "name": "sandpack",
      "coop_coep_required": false,
      "cold_ms": {
        "median": 948.1,
        "medianRange": [
          811.4,
          1121.9
        ],
        "min": 866.8,
        "minRange": [
          783.6,
          1040.9
        ],
        "max": 1095.1,
        "maxRange": [
          1019.3,
          2032.5
        ]
      },
      "warm_ms": {
        "median": 494,
        "medianRange": [
          443.2,
          695.6
        ],
        "min": 487.5,
        "minRange": [
          425.7,
          680.3
        ],
        "max": 497.7,
        "maxRange": [
          447.3,
          706.5
        ]
      },
      "edit_ms": {
        "median": 64.8,
        "medianRange": [
          63.7,
          66.4
        ],
        "min": 63.9,
        "minRange": [
          63.1,
          65.5
        ],
        "max": 67.4,
        "maxRange": [
          65.3,
          71.2
        ]
      },
      "requests": {
        "median": 39,
        "min": 39,
        "max": 39
      },
      "transfer_mb": {
        "median": 2.9,
        "min": 2.9,
        "max": 2.9
      },
      "js_heap_mb": {
        "median": 1.6,
        "min": 1.6,
        "max": 1.6,
        "maxRange": [
          1.6,
          1.7
        ]
      }
    }
  ]
};
