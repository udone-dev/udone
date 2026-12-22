// Generated from the -json output of bench/footprint; see the Benchmarks page.
import type { Ranges, Replica } from "./build.data.ts";

interface ToolValues {
  readonly name: string;
  readonly toolBytes: number;
  readonly packages: number;
  readonly installFiles: number;
  readonly installBytes: number;
  readonly inApp: boolean;
  readonly installScripts: readonly string[];
}

export type Tool = ToolValues & Ranges<ToolValues>;

export interface FootprintReport {
  readonly date: string;
  readonly commit: string;
  readonly machine: string;
  readonly tools: readonly Tool[];
  readonly versions: readonly string[];
  readonly replicas?: readonly Replica[];
}

export const footprint: FootprintReport = {
  "date": "2026-12-18",
  "commit": "204cae0",
  "machine": "linux/amd64, 4 cpus",
  "tools": [
    {
      "name": "udone",
      "toolBytes": 29138111,
      "packages": 7,
      "installFiles": 99,
      "installBytes": 9734081,
      "inApp": false,
      "installScripts": []
    },
    {
      "name": "vite+npm",
      "toolBytes": 120177224,
      "packages": 46,
      "installFiles": 365,
      "installBytes": 80300726,
      "inApp": true,
      "installScripts": [
        "fsevents"
      ]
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
