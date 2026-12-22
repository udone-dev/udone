import { test } from "udone:test";
import { assertEquals } from "@std/assert";
import { ClosedIssues } from "./closed.ts";
import type { Clock, Store } from "./closed.ts";

// FakeFetch answers from a queue: each call takes the next entry, the last one
// repeats, and an empty queue answers an empty list. An Error entry rejects.
class FakeFetch {
  answers: (() => Response | Error)[] = [];
  urls: string[] = [];

  readonly fetch = (url: string): Promise<Response> => {
    this.urls.push(url);
    const answer = (this.answers.length > 1 ? this.answers.shift() : this.answers[0])?.() ??
      issues();
    return answer instanceof Error ? Promise.reject(answer) : Promise.resolve(answer);
  };
}

class FakeStore implements Store {
  readonly values = new Map<string, string>();

  getItem(key: string): string | null {
    return this.values.get(key) ?? null;
  }

  setItem(key: string, value: string): void {
    this.values.set(key, value);
  }
}

// FakeClock runs a timer when advance passes its time.
class FakeClock implements Clock {
  time = 1_000_000;
  #next = 1;
  readonly #timers = new Map<number, { readonly at: number; readonly run: () => void }>();

  now(): number {
    return this.time;
  }

  setTimeout(run: () => void, ms: number): number {
    const id = this.#next++;
    this.#timers.set(id, { at: this.time + ms, run });
    return id;
  }

  clearTimeout(id: number): void {
    this.#timers.delete(id);
  }

  advance(ms: number): void {
    this.time += ms;
    for (const [id, timer] of [...this.#timers]) {
      if (timer.at > this.time) continue;
      this.#timers.delete(id);
      timer.run();
    }
  }
}

function issues(...numbers: number[]): Response {
  return new Response(JSON.stringify(numbers.map((number) => ({ number }))));
}

function saved(checked: number, closed: number[]): string {
  return JSON.stringify({ checked, closed });
}

const minute = 60_000;

function setup() {
  const fetch = new FakeFetch();
  const store = new FakeStore();
  const clock = new FakeClock();
  const closed = new ClosedIssues([3], fetch.fetch, store, clock);
  return { fetch, store, clock, closed };
}

test("keeps the closed issues GitHub lists", async () => {
  const { fetch, closed } = setup();
  fetch.answers = [() => issues(83, 510)];

  await closed.refresh();

  assertEquals(closed.closed(), new Set([83, 510]));
});

test("asks for the closed issues of each milestone", async () => {
  const { fetch, closed } = setup();

  await closed.refresh();

  assertEquals(fetch.urls, [
    "https://api.github.com/repos/udone-dev/udone/issues?milestone=3&state=closed&per_page=100",
  ]);
});

test("shows a fresh saved answer without asking", async () => {
  const { fetch, store, clock, closed } = setup();
  store.setItem("udone.dev:roadmap:closed", saved(clock.time - minute, [385]));

  await closed.refresh();

  assertEquals({ closed: closed.closed(), asked: fetch.urls.length }, {
    closed: new Set([385]),
    asked: 0,
  });
});

test("asks again once the saved answer is stale", async () => {
  const { fetch, store, clock, closed } = setup();
  store.setItem("udone.dev:roadmap:closed", saved(clock.time - 11 * minute, [385]));
  fetch.answers = [() => issues(385, 510)];

  await closed.refresh();

  assertEquals(closed.closed(), new Set([385, 510]));
});

test("joins a request already on its way", async () => {
  const { fetch, closed } = setup();

  await Promise.all([closed.refresh(), closed.refresh()]);

  assertEquals(fetch.urls.length, 1);
});

test("asks once for a burst of returns to the tab", async () => {
  const { fetch, clock, closed } = setup();

  closed.settle();
  clock.advance(500);
  closed.settle();
  clock.advance(500);
  closed.settle();
  clock.advance(1_000);
  await closed.refresh();

  assertEquals(fetch.urls.length, 1);
});

test("waits out a spent limit", async () => {
  const { fetch, clock, closed } = setup();
  const reset = Math.ceil((clock.time + 30 * minute) / 1000);
  fetch.answers = [() =>
    new Response("{}", {
      status: 403,
      headers: { "x-ratelimit-remaining": "0", "x-ratelimit-reset": String(reset) },
    })
  ];
  await closed.refresh();
  clock.advance(20 * minute);

  await closed.refresh();

  assertEquals(fetch.urls.length, 1);
});

test("keeps the saved answer when GitHub is out of reach", async () => {
  const { fetch, store, clock, closed } = setup();
  store.setItem("udone.dev:roadmap:closed", saved(clock.time - 11 * minute, [385]));
  fetch.answers = [() => new Error("offline")];

  await closed.refresh();

  assertEquals(closed.closed(), new Set([385]));
});

test("stays unknown when GitHub answers an error", async () => {
  const { fetch, closed } = setup();
  fetch.answers = [() => new Response("{}", { status: 500 })];

  await closed.refresh();

  assertEquals(closed.closed(), undefined);
});
