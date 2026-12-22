// Generated from the -json output of bench/worktree; see the Benchmarks page.
import type { Ranges, Replica } from "./build.data.ts";

interface MedianValues {
  readonly checkoutMs: number;
  readonly installMs: number;
  readonly serverMs: number;
  readonly pageMs: number;
  readonly totalMs: number;
  readonly files: number;
  readonly bytes: number;
}

export type Median = MedianValues & Ranges<MedianValues>;

interface SingleValues {
  readonly tool: string;
  readonly cache: string;
  readonly runs: number;
  readonly median: Median;
  readonly totalCV: number;
  readonly totalMaxMs: number;
}

export type Single = SingleValues & Ranges<SingleValues>;

interface AtOnceValues {
  readonly tool: string;
  readonly worktrees: number;
  readonly runs: number;
  readonly totalMs: number;
  readonly totalCV: number;
  readonly totalMaxMs: number;
  readonly files: number;
  readonly bytes: number;
  readonly cacheBytes: number;
}

export type AtOnce = AtOnceValues & Ranges<AtOnceValues>;

export interface Worktrees {
  readonly date: string;
  readonly commit: string;
  readonly browser: string;
  readonly machine: string;
  readonly single: readonly Single[];
  readonly atOnce: readonly AtOnce[];
  readonly versions: readonly string[];
  readonly replicas?: readonly Replica[];
}

export const worktrees: Worktrees = {
  "date": "2026-12-18",
  "commit": "204cae0",
  "browser": "Chrome/159.0.8154.58",
  "machine": "linux/amd64, 4 cpus",
  "single": [
    {
      "tool": "udone",
      "cache": "cold",
      "runs": 15,
      "median": {
        "checkoutMs": 7.829125,
        "checkoutMsRange": [
          7.224264,
          9.537057
        ],
        "installMs": 0,
        "serverMs": 12.997039,
        "serverMsRange": [
          11.157078,
          21.83389
        ],
        "pageMs": 164,
        "pageMsRange": [
          146.90000000000146,
          174.10000000000582
        ],
        "totalMs": 185.81216800000874,
        "totalMsRange": [
          166.27882999999855,
          206.36418899999708
        ],
        "files": 7,
        "bytes": 12533
      },
      "totalCV": 54.654718673811544,
      "totalCVRange": [
        9.522445360632,
        55.38377649082319
      ],
      "totalMaxMs": 657.6188949999956,
      "totalMaxMsRange": [
        210.07679200000146,
        707.174311
      ]
    },
    {
      "tool": "udone",
      "cache": "warm",
      "runs": 15,
      "median": {
        "checkoutMs": 8.684662,
        "checkoutMsRange": [
          7.561295,
          10.484358
        ],
        "installMs": 0,
        "serverMs": 12.354422,
        "serverMsRange": [
          11.010977,
          21.540333
        ],
        "pageMs": 168.10000000000582,
        "pageMsRange": [
          147.59999999999854,
          176.1999999999971
        ],
        "totalMs": 199.62493599998837,
        "totalMsRange": [
          167.42807700000145,
          200.87044600000002
        ],
        "files": 7,
        "bytes": 12533
      },
      "totalCV": 7.357596468316293,
      "totalCVRange": [
        4.145287816934899,
        9.002432012656582
      ],
      "totalMaxMs": 219.976057,
      "totalMaxMsRange": [
        193.8712399999971,
        238.81876000000872
      ]
    },
    {
      "tool": "vite+npm",
      "cache": "cold",
      "runs": 15,
      "median": {
        "checkoutMs": 5.636712,
        "checkoutMsRange": [
          4.925272,
          6.344456
        ],
        "installMs": 828.812832,
        "installMsRange": [
          708.750095,
          1218.789226
        ],
        "serverMs": 199.397315,
        "serverMsRange": [
          168.029839,
          273.690886
        ],
        "pageMs": 212.29999999998836,
        "pageMsRange": [
          160,
          260
        ],
        "totalMs": 1223.7169000000029,
        "totalMsRange": [
          1046.3732580000087,
          1766.4619110000233
        ],
        "files": 387,
        "bytes": 83122019,
        "bytesRange": [
          83122018,
          83122019
        ]
      },
      "totalCV": 2.6723787776175376,
      "totalCVRange": [
        1.596036251374981,
        3.314991630298405
      ],
      "totalMaxMs": 1341.864886999994,
      "totalMaxMsRange": [
        1069.644646,
        1896.581732999994
      ]
    },
    {
      "tool": "vite+npm",
      "cache": "warm",
      "runs": 15,
      "median": {
        "checkoutMs": 6.317743,
        "checkoutMsRange": [
          5.452195,
          6.90409
        ],
        "installMs": 541.305725,
        "installMsRange": [
          472.923073,
          806.656743
        ],
        "serverMs": 200.829989,
        "serverMsRange": [
          167.951575,
          280.60108
        ],
        "pageMs": 197.89999999999418,
        "pageMsRange": [
          152.6999999999971,
          267.80000000001746
        ],
        "totalMs": 947.4401129999942,
        "totalMsRange": [
          798.2574800000059,
          1362.8784430000057
        ],
        "files": 387,
        "bytes": 83122020
      },
      "totalCV": 2.284020655986346,
      "totalCVRange": [
        2.13427561878057,
        2.937246160305044
      ],
      "totalMaxMs": 975.4654389999885,
      "totalMaxMsRange": [
        827.648192999997,
        1494.1189839999884
      ]
    },
    {
      "tool": "vite+pnpm",
      "cache": "cold",
      "runs": 15,
      "median": {
        "checkoutMs": 5.492722,
        "checkoutMsRange": [
          4.985614,
          6.255282
        ],
        "installMs": 875.287494,
        "installMsRange": [
          835.553624,
          1056.409328
        ],
        "serverMs": 195.104323,
        "serverMsRange": [
          170.762365,
          281.340262
        ],
        "pageMs": 187.60000000000582,
        "pageMsRange": [
          152.39999999999418,
          273.20000000001164
        ],
        "totalMs": 1270.886837999994,
        "totalMsRange": [
          1164.9876039999767,
          1622.4903920000231
        ],
        "files": 395,
        "bytes": 2837558
      },
      "totalCV": 2.537784118149245,
      "totalCVRange": [
        1.2068836750549232,
        3.2450781497568317
      ],
      "totalMaxMs": 1319.5948080000232,
      "totalMaxMsRange": [
        1188.1033110000058,
        1736.6437099999885
      ]
    },
    {
      "tool": "vite+pnpm",
      "cache": "warm",
      "runs": 15,
      "median": {
        "checkoutMs": 5.896347,
        "checkoutMsRange": [
          5.395336,
          6.807589
        ],
        "installMs": 293.536031,
        "installMsRange": [
          253.943505,
          453.912251
        ],
        "serverMs": 194.102091,
        "serverMsRange": [
          168.663903,
          283.567539
        ],
        "pageMs": 185,
        "pageMsRange": [
          154.10000000000582,
          273
        ],
        "totalMs": 691.8256020000058,
        "totalMsRange": [
          588.6535510000058,
          1016.7857660000233
        ],
        "files": 395,
        "bytes": 2837558
      },
      "totalCV": 8.52900345989691,
      "totalCVRange": [
        3.5520310478255737,
        11.12335881476723
      ],
      "totalMaxMs": 816.9635320000175,
      "totalMaxMsRange": [
        796.689012,
        1139.808958
      ]
    },
    {
      "tool": "vite+bun",
      "cache": "cold",
      "runs": 15,
      "median": {
        "checkoutMs": 5.352225,
        "checkoutMsRange": [
          4.932078,
          6.159839
        ],
        "installMs": 169.83158,
        "installMsRange": [
          164.51979,
          195.426481
        ],
        "serverMs": 185.491379,
        "serverMsRange": [
          166.998109,
          278.604817
        ],
        "pageMs": 185.20000000001164,
        "pageMsRange": [
          156.19999999998254,
          261.29999999998836
        ],
        "totalMs": 534.1546410000349,
        "totalMsRange": [
          492.39436000001166,
          746.1480369999883
        ],
        "files": 386,
        "bytes": 2805043
      },
      "totalCV": 6.570664293023594,
      "totalCVRange": [
        3.6177184455039733,
        7.447212897993023
      ],
      "totalMaxMs": 638.0651419999767,
      "totalMaxMsRange": [
        599.8277680000058,
        793.922956
      ]
    },
    {
      "tool": "vite+bun",
      "cache": "warm",
      "runs": 15,
      "median": {
        "checkoutMs": 5.904013,
        "checkoutMsRange": [
          5.398748,
          6.976303
        ],
        "installMs": 9.696833,
        "installMsRange": [
          9.220431,
          13.046798
        ],
        "serverMs": 177.701855,
        "serverMsRange": [
          164.387428,
          283.375263
        ],
        "pageMs": 174.30000000004657,
        "pageMsRange": [
          142.5,
          267.29999999998836
        ],
        "totalMs": 373.0064949999884,
        "totalMsRange": [
          330.2988989999942,
          567.8723010000349
        ],
        "files": 386,
        "bytes": 2805043
      },
      "totalCV": 5.135599453753457,
      "totalCVRange": [
        4.875051916335307,
        6.80423424513737
      ],
      "totalMaxMs": 431.58621400000004,
      "totalMaxMsRange": [
        365.2583419999942,
        622.2126870000117
      ]
    },
    {
      "tool": "vite+deno",
      "cache": "cold",
      "runs": 15,
      "median": {
        "checkoutMs": 5.318055,
        "checkoutMsRange": [
          4.908613,
          6.131738
        ],
        "installMs": 272.768128,
        "installMsRange": [
          262.052321,
          291.408455
        ],
        "serverMs": 189.534406,
        "serverMsRange": [
          169.415889,
          283.129186
        ],
        "pageMs": 167.29999999998836,
        "pageMsRange": [
          148.10000000003492,
          260.5999999999767
        ],
        "totalMs": 654.4525590000117,
        "totalMsRange": [
          599.3175160000233,
          817.1833190000466
        ],
        "files": 409,
        "bytes": 2808578
      },
      "totalCV": 4.207583506974794,
      "totalCVRange": [
        2.625379557773122,
        5.267351938536968
      ],
      "totalMaxMs": 742.6321400000116,
      "totalMaxMsRange": [
        633.3298599999883,
        858.20082
      ]
    },
    {
      "tool": "vite+deno",
      "cache": "warm",
      "runs": 15,
      "median": {
        "checkoutMs": 5.748673,
        "checkoutMsRange": [
          5.441726,
          6.945541
        ],
        "installMs": 13.692887,
        "installMsRange": [
          11.996769,
          17.569145
        ],
        "serverMs": 180.96983,
        "serverMsRange": [
          174.945934,
          284.223335
        ],
        "pageMs": 162,
        "pageMsRange": [
          153.5,
          258.79999999998836
        ],
        "totalMs": 366.234875,
        "totalMsRange": [
          341.54181599997673,
          567.1497890000232
        ],
        "files": 409,
        "bytes": 2808578
      },
      "totalCV": 3.223009517722885,
      "totalCVRange": [
        2.7537184304666793,
        7.341095605778202
      ],
      "totalMaxMs": 446.4061829999767,
      "totalMaxMsRange": [
        358.70245199995344,
        625.2022470000234
      ]
    }
  ],
  "atOnce": [
    {
      "tool": "udone",
      "worktrees": 10,
      "totalMs": 997.1737170000058,
      "totalMsRange": [
        833.923949999997,
        1268.9218640000058
      ],
      "files": 70,
      "bytes": 125330,
      "runs": 5,
      "totalCV": 5.033499030129896,
      "totalCVRange": [
        4.193954557808327,
        6.181860577443884
      ],
      "totalMaxMs": 1042.471785,
      "totalMaxMsRange": [
        886.981562,
        1319.9291689999825
      ],
      "cacheBytes": 0
    },
    {
      "tool": "vite+npm",
      "worktrees": 10,
      "totalMs": 5323.823176999994,
      "totalMsRange": [
        4299.371994000018,
        7074.198306000007
      ],
      "files": 3870,
      "bytes": 831220180,
      "runs": 5,
      "totalCV": 2.960555568774826,
      "totalCVRange": [
        2.7806970998016562,
        5.326590166407699
      ],
      "totalMaxMs": 5432.285869999988,
      "totalMaxMsRange": [
        4513.852464,
        7878.167037000006
      ],
      "cacheBytes": 30395182,
      "cacheBytesRange": [
        30395181,
        30395183
      ]
    },
    {
      "tool": "vite+pnpm",
      "worktrees": 10,
      "totalMs": 3763.3345050000057,
      "totalMsRange": [
        3334.207960000006,
        6107.599687000035
      ],
      "files": 3950,
      "bytes": 28375080,
      "runs": 5,
      "totalCV": 2.116342789731709,
      "totalCVRange": [
        1.6690531713430965,
        5.601831543504348
      ],
      "totalMaxMs": 3863.1480459999943,
      "totalMaxMsRange": [
        3731.4617069999945,
        6139.781543999976
      ],
      "cacheBytes": 80298514
    },
    {
      "tool": "vite+bun",
      "worktrees": 10,
      "totalMs": 2076.1019940000233,
      "totalMsRange": [
        1988.0970720000348,
        3043.394129999977
      ],
      "files": 3860,
      "bytes": 28050410,
      "runs": 5,
      "totalCV": 7.800072253215081,
      "totalCVRange": [
        4.021117705420834,
        13.433577800805345
      ],
      "totalMaxMs": 2498.8725530000233,
      "totalMaxMsRange": [
        2202.9319799999885,
        3173.7576650000233
      ],
      "cacheBytes": 80287021
    },
    {
      "tool": "vite+deno",
      "worktrees": 10,
      "totalMs": 2211.953447000035,
      "totalMsRange": [
        2021.8621420000118,
        3197.447909000035
      ],
      "files": 4090,
      "bytes": 28085760,
      "runs": 5,
      "totalCV": 7.104377792417788,
      "totalCVRange": [
        6.821460733923298,
        10.818297883269217
      ],
      "totalMaxMs": 2394.187388999954,
      "totalMaxMsRange": [
        2375.829826999977,
        3435.108104
      ],
      "cacheBytes": 80315693
    }
  ],
  "versions": [
    "node v22.14.0",
    "npm 10.9.2",
    "pnpm 10.18.2",
    "bun 1.3.14",
    "deno deno 2.9.4 (stable, release, x86_64-unknown-linux-gnu)\nv8 15.0.245.2-rusty\ntypescript 6.0.3",
    "git git version 2.56.1"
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
