import { createSignal } from "solid-js";
import type { Accessor } from "solid-js";

// The roadmap marks an item done when GitHub says its issues are closed. The
// page asks GitHub's API from the browser, as the docs do for the latest
// release. Unauthenticated, the API allows 60 requests an hour from one
// address, so the answer is saved in the browser and stands for a while, a
// request already on its way is joined rather than sent again, a tab that comes
// back waits a moment before asking, and a spent limit is waited out.

const api = "https://api.github.com/repos/udone-dev/udone/issues";

// fresh is how long an answer stands before the page asks again.
const fresh = 10 * 60_000;

// settleDelay is how long a tab that comes back waits before asking, so that
// switching back and forth asks once.
const settleDelay = 1_000;

const savedKey = "udone.dev:roadmap:closed";

/** Fetch is the part of fetch ClosedIssues uses. */
export type Fetch = (url: string) => Promise<Response>;

/** Store is the part of localStorage ClosedIssues uses. */
export interface Store {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
}

/** Clock is time and timers, which a test fakes. */
export interface Clock {
  now(): number;
  setTimeout(run: () => void, ms: number): number;
  clearTimeout(id: number): void;
}

interface Saved {
  // checked is when GitHub gave the answer, in milliseconds since the epoch.
  readonly checked: number;
  readonly closed: readonly number[];
}

/**
 * ClosedIssues holds which issues of some milestones are closed, as GitHub
 * last said.
 */
export class ClosedIssues {
  readonly #closed = createSignal<ReadonlySet<number> | undefined>(undefined);

  /** The closed issues: undefined until known, from this visit or the last. */
  readonly closed: Accessor<ReadonlySet<number> | undefined> = this.#closed[0];

  readonly #milestones: readonly number[];
  readonly #fetch: Fetch;
  readonly #store: Store;
  readonly #clock: Clock;
  #pending: Promise<void> | undefined;
  #timer: number | undefined;
  // limitUntil is when GitHub's spent limit resets, in milliseconds.
  #limitUntil = 0;

  constructor(milestones: readonly number[], fetch: Fetch, store: Store, clock: Clock) {
    this.#milestones = milestones;
    this.#fetch = fetch;
    this.#store = store;
    this.#clock = clock;
  }

  /** Asks again a moment after the tab comes back: a burst of returns asks once. */
  settle(): void {
    if (this.#timer !== undefined) this.#clock.clearTimeout(this.#timer);
    this.#timer = this.#clock.setTimeout(() => {
      this.#timer = undefined;
      void this.refresh();
    }, settleDelay);
  }

  /**
   * Shows the saved answer, from this tab or another, then asks GitHub unless
   * that answer is fresh, the limit is spent, or a request is on its way: then
   * it waits for that one.
   */
  refresh(): Promise<void> {
    if (this.#pending !== undefined) return this.#pending;
    const now = this.#clock.now();
    const saved = this.#read();
    if (saved !== undefined) this.#closed[1](new Set(saved.closed));
    if (saved !== undefined && now - saved.checked < fresh) return Promise.resolve();
    if (now < this.#limitUntil) return Promise.resolve();
    this.#pending = this.#ask().finally(() => {
      this.#pending = undefined;
    });
    return this.#pending;
  }

  /** Stops a refresh that is waiting to settle. */
  stop(): void {
    if (this.#timer !== undefined) this.#clock.clearTimeout(this.#timer);
    this.#timer = undefined;
  }

  async #ask(): Promise<void> {
    let responses: Response[];
    try {
      responses = await Promise.all(
        this.#milestones.map((milestone) =>
          this.#fetch(`${api}?milestone=${milestone}&state=closed&per_page=100`)
        ),
      );
    } catch {
      // reason: offline, or GitHub out of reach; the page keeps what it has.
      return;
    }
    const spent = responses.find((response) => response.headers.get("x-ratelimit-remaining") === "0");
    if (spent !== undefined) {
      const reset = Number(spent.headers.get("x-ratelimit-reset"));
      if (Number.isFinite(reset)) this.#limitUntil = reset * 1000;
    }
    if (!responses.every((response) => response.ok)) return;
    const closed: number[] = [];
    for (const response of responses) {
      const numbers = issueNumbers(await response.json().catch(() => undefined));
      if (numbers === undefined) return;
      closed.push(...numbers);
    }
    const saved: Saved = { checked: this.#clock.now(), closed };
    this.#write(savedKey, JSON.stringify(saved));
    this.#closed[1](new Set(closed));
  }

  #read(): Saved | undefined {
    const value: unknown = parse(this.#get(savedKey));
    if (typeof value !== "object" || value === null) return undefined;
    if (!("checked" in value) || typeof value.checked !== "number") return undefined;
    if (!("closed" in value) || !Array.isArray(value.closed)) return undefined;
    const closed: unknown[] = value.closed;
    if (!closed.every((issue): issue is number => typeof issue === "number")) return undefined;
    return { checked: value.checked, closed };
  }

  #get(key: string): string | null {
    try {
      return this.#store.getItem(key);
    } catch {
      // reason: storage can be off; then nothing is saved between visits.
      return null;
    }
  }

  #write(key: string, value: string): void {
    try {
      this.#store.setItem(key, value);
    } catch {
      // reason: storage can be off or full; the answer still shows this visit.
    }
  }
}

function parse(text: string | null): unknown {
  if (text === null) return undefined;
  try {
    return JSON.parse(text);
  } catch {
    // reason: a saved value that does not parse is as good as none.
    return undefined;
  }
}

// issueNumbers reads the numbers from GitHub's list of issues.
function issueNumbers(value: unknown): readonly number[] | undefined {
  if (!Array.isArray(value)) return undefined;
  const numbers: number[] = [];
  for (const issue of value) {
    if (typeof issue !== "object" || issue === null) return undefined;
    if (!("number" in issue) || typeof issue.number !== "number") return undefined;
    numbers.push(issue.number);
  }
  return numbers;
}
