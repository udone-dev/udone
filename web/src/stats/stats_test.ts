import { test } from "udone:test";
import { assertEquals } from "@std/assert";
import { dataPoints, handle, parseReport } from "./stats.ts";
import type { DataPoint, Dataset } from "./stats.ts";

const now = new Date("2026-12-02T03:04:05Z");

// What cmd/udone/stats.go sends: json.Marshal of a monthTotals.
const sent = '{"month":"2026-11","version":"0.4.0","os":"linux","arch":"amd64",' +
  '"commands":{"build":{"ok":12,"failed":1},"dev":{"ok":30,"failed":0}}}';

class FakeDataset implements Dataset {
  readonly points: DataPoint[] = [];

  writeDataPoint(point: DataPoint): void {
    this.points.push(point);
  }
}

function post(body: string, init: RequestInit = {}): Request {
  return new Request("https://udone.dev/stats", { method: "POST", body, ...init });
}

test("parseReport takes what udone sends", () => {
  assertEquals(parseReport(sent, now), {
    month: "2026-11",
    version: "0.4.0",
    os: "linux",
    arch: "amd64",
    commands: { build: { ok: 12, failed: 1 }, dev: { ok: 30, failed: 0 } },
  });
});

test("parseReport takes a build of dev and the month that is now's in UTC", () => {
  const report = sent.replace('"0.4.0"', '"dev"').replace('"2026-11"', '"2026-12"');
  assertEquals(parseReport(report, now)?.version, "dev");
});

test("parseReport rejects each report that is not exactly udone's", () => {
  const cases: Record<string, string> = {
    "not JSON": "{",
    "an array": "[]",
    "a field more": sent.replace('{"month"', '{"ip":"192.0.2.1","month"'),
    "a field less": sent.replace('"arch":"amd64",', ""),
    "a command udone does not count": sent.replace('"dev"', '"version"'),
    "an outcome more": sent.replace('"failed":0}', '"failed":0,"skipped":1}'),
    "a negative count": sent.replace('"ok":12', '"ok":-1'),
    "a fractional count": sent.replace('"ok":12', '"ok":1.5'),
    "a count as a string": sent.replace('"ok":12', '"ok":"12"'),
    "a count too large": sent.replace('"ok":12', '"ok":1000001'),
    "a version with a v": sent.replace('"0.4.0"', '"v0.4.0"'),
    "a version with a suffix": sent.replace('"0.4.0"', '"0.4.0-rc1"'),
    "an os in capitals": sent.replace('"linux"', '"Linux"'),
    "an arch with a space": sent.replace('"amd64"', '"amd 64"'),
    "month 13": sent.replace('"2026-11"', '"2026-13"'),
    "a month after now": sent.replace('"2026-11"', '"2027-01"'),
    "a month with a day": sent.replace('"2026-11"', '"2026-11-01"'),
    "commands as a list": sent.replace(/"commands":.*}$/, '"commands":[]}'),
  };
  for (const [name, body] of Object.entries(cases)) {
    assertEquals(parseReport(body, now), null, name);
  }
});

test("dataPoints writes one for the report and one for each count above 0", () => {
  const report = parseReport(sent, now);
  if (report === null) throw new Error("the report does not parse");
  const blobs = ["2026-11", "0.4.0", "linux", "amd64"];
  assertEquals(dataPoints(report), [
    { indexes: ["2026-11"], blobs: [...blobs, "", ""], doubles: [1] },
    { indexes: ["2026-11"], blobs: [...blobs, "build", "ok"], doubles: [12] },
    { indexes: ["2026-11"], blobs: [...blobs, "build", "failed"], doubles: [1] },
    { indexes: ["2026-11"], blobs: [...blobs, "dev", "ok"], doubles: [30] },
  ]);
});

test("handle writes a report and answers 204", async () => {
  const dataset = new FakeDataset();
  const response = await handle(post(sent), { STATS: dataset }, now);
  assertEquals(response.status, 204);
  assertEquals(dataset.points.length, 4);
});

test("handle answers 400 and writes nothing for anything else", async () => {
  const cases: Record<string, Request> = {
    "a GET": new Request("https://udone.dev/stats"),
    "another path": new Request("https://udone.dev/stats/x", { method: "POST", body: sent }),
    "a query": new Request("https://udone.dev/stats?x=1", { method: "POST", body: sent }),
    "a body too long": post(sent.replace('"commands"', `"pad":"${"x".repeat(5000)}","commands"`)),
    "a report that does not parse": post("{}"),
  };
  for (const [name, request] of Object.entries(cases)) {
    const dataset = new FakeDataset();
    const response = await handle(request, { STATS: dataset }, now);
    assertEquals([response.status, dataset.points.length], [400, 0], name);
  }
});
