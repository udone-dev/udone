// The Worker on udone.dev/stats (web/cloudflare/stats.jsonc): it takes the
// month's totals that udone stats sends (cmd/udone/stats.go), checks them,
// and writes them to Workers Analytics Engine. It keeps nothing else of the
// request: no address and no header. .github/workflows/stats.yml publishes
// each month's sums to the stats branch.

// What the request may be at most: a report of every command is about 400 bytes.
const maxBytes = 4096;

// The commands udone counts, as countedCommands in cmd/udone/stats.go.
const commands = ["new", "dev", "build", "check", "fmt", "test", "shot", "tidy"];

// Neither count of one command in a month may be over this.
const maxCount = 1_000_000;

// udone's version is MAJOR.MINOR.PATCH in a release, and dev when built
// another way, such as with go install.
const versionPattern = /^(?:dev|(?:0|[1-9]\d{0,3})\.(?:0|[1-9]\d{0,3})\.(?:0|[1-9]\d{0,3}))$/;

// GOOS and GOARCH: lowercase letters and digits.
const platformPattern = /^[a-z][a-z0-9]{0,15}$/;

const monthPattern = /^\d{4}-(?:0[1-9]|1[0-2])$/;

/** The runs of one command in a month, by how they ended. */
export type Outcomes = { ok: number; failed: number };

/** A month's totals, as udone sends them. */
export type Report = {
  month: string;
  version: string;
  os: string;
  arch: string;
  commands: Record<string, Outcomes>;
};

/** One data point of Analytics Engine, as writeDataPoint takes it. */
export type DataPoint = { indexes: string[]; blobs: string[]; doubles: number[] };

/** The binding of stats.jsonc's dataset. */
export type Dataset = { writeDataPoint(point: DataPoint): void };

export type Env = { STATS: Dataset };

/**
 * parseReport is the report in body, or null if it is not exactly one: other
 * fields, other commands, a count that is not a whole number from 0 to
 * maxCount, a version or platform of another form, or a month after now's.
 */
export function parseReport(body: string, now: Date): Report | null {
  let value: unknown;
  try {
    value = JSON.parse(body);
  } catch {
    return null;
  }
  if (!isRecord(value) || !hasKeys(value, ["month", "version", "os", "arch", "commands"])) {
    return null;
  }
  const { month, version, os, arch, commands: counts } = value;
  if (
    typeof month !== "string" || !monthPattern.test(month) || month > utcMonth(now) ||
    typeof version !== "string" || !versionPattern.test(version) ||
    typeof os !== "string" || !platformPattern.test(os) ||
    typeof arch !== "string" || !platformPattern.test(arch) ||
    !isRecord(counts)
  ) {
    return null;
  }
  const parsed: Record<string, Outcomes> = {};
  for (const [command, outcomes] of Object.entries(counts)) {
    if (
      !commands.includes(command) || !isRecord(outcomes) ||
      !hasKeys(outcomes, ["ok", "failed"]) ||
      !isCount(outcomes.ok) || !isCount(outcomes.failed)
    ) {
      return null;
    }
    parsed[command] = { ok: outcomes.ok, failed: outcomes.failed };
  }
  return { month, version, os, arch, commands: parsed };
}

/**
 * dataPoints are what a report writes: one for the report itself, with no
 * command and no outcome and a count of 1, then one for each command and
 * outcome counted. The blobs are month, version, os, arch, command, outcome.
 */
export function dataPoints(report: Report): DataPoint[] {
  const { month, version, os, arch } = report;
  const point = (command: string, outcome: string, count: number): DataPoint => ({
    indexes: [month],
    blobs: [month, version, os, arch, command, outcome],
    doubles: [count],
  });
  const points = [point("", "", 1)];
  for (const [command, outcomes] of Object.entries(report.commands)) {
    for (const outcome of ["ok", "failed"] as const) {
      if (outcomes[outcome] > 0) points.push(point(command, outcome, outcomes[outcome]));
    }
  }
  return points;
}

/** handle answers a request: 204 for a report written, 400 for anything else. */
export async function handle(request: Request, env: Env, now: Date): Promise<Response> {
  const url = new URL(request.url);
  if (request.method !== "POST" || url.pathname !== "/stats" || url.search !== "") {
    return new Response(null, { status: 400 });
  }
  const declared = Number(request.headers.get("content-length") ?? "0");
  if (!(declared <= maxBytes)) return new Response(null, { status: 400 });
  const body = await readAtMost(request, maxBytes);
  const report = body === null ? null : parseReport(body, now);
  if (report === null) return new Response(null, { status: 400 });
  for (const point of dataPoints(report)) env.STATS.writeDataPoint(point);
  return new Response(null, { status: 204 });
}

export default {
  fetch: (request: Request, env: Env): Promise<Response> => handle(request, env, new Date()),
};

// readAtMost is the body as text, or null if it is longer than limit bytes or
// not UTF-8: Content-Length is not always sent, so the body is counted too.
async function readAtMost(request: Request, limit: number): Promise<string | null> {
  if (request.body === null) return "";
  const reader = request.body.getReader();
  const chunks: Uint8Array[] = [];
  let size = 0;
  for (;;) {
    const { done, value } = await reader.read();
    if (done) break;
    size += value.byteLength;
    if (size > limit) {
      await reader.cancel();
      return null;
    }
    chunks.push(value);
  }
  const bytes = new Uint8Array(size);
  let offset = 0;
  for (const chunk of chunks) {
    bytes.set(chunk, offset);
    offset += chunk.byteLength;
  }
  try {
    return new TextDecoder("utf-8", { fatal: true }).decode(bytes);
  } catch {
    return null;
  }
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

// hasKeys reports whether value has exactly keys, in any order.
function hasKeys(value: Record<string, unknown>, keys: string[]): boolean {
  const own = Object.keys(value);
  return own.length === keys.length && keys.every((key) => Object.hasOwn(value, key));
}

function isCount(value: unknown): value is number {
  return Number.isInteger(value) && (value as number) >= 0 && (value as number) <= maxCount;
}

function utcMonth(now: Date): string {
  return now.toISOString().slice(0, 7);
}
