import { createMemo, For, onCleanup, Show } from "solid-js";
import FeatureGrid from "../components/FeatureGrid.tsx";
import type { Feature } from "../components/FeatureGrid.tsx";
import { ClosedIssues } from "../features/roadmap/closed.ts";

const repo = "https://github.com/udone-dev/udone";

interface Item {
  readonly name: string;
  // href is where the item's detail is, if not its first issue.
  readonly href?: string;
  // issues are the item's issues in its milestone: it is done once GitHub says
  // all of them are closed.
  readonly issues?: readonly number[];
}

interface Milestone {
  readonly title: string;
  readonly summary: string;
  // milestone is the number of the release's milestone on GitHub.
  readonly milestone: number;
  readonly items: readonly Item[];
}

// released is the version out now, the start of the road: a release changes it.
const released = { version: "0.6.1", date: "2026-12-19" };

// milestones is written by hand, from what the team has decided, not from the
// issue tracker: an item appears here once it is a plan, and moves when the
// plan does. The first is next and the last is the goal; where a stop sits
// says how far off it is.
const milestones: readonly Milestone[] = [
  {
    title: "0.7.0",
    summary: "Tests you can trust.",
    milestone: 3,
    items: [
      { name: "Deterministic tests for workers and audio", href: `${repo}/discussions/383`, issues: [384, 497] },
      { name: "Debug a test in DevTools", issues: [511] },
      { name: "Benchmarks in the browser your users have", issues: [510] },
      { name: "Typed calls into workers", issues: [385] },
      { name: "Fixes from a production app", issues: [498, 499, 528] },
      { name: "Fast as an app grows", issues: [83] },
    ],
  },
  {
    title: "0.8.0",
    summary: "The freeze: what 1.0 keeps is decided.",
    milestone: 4,
    items: [
      { name: "Experiments graduate or go", issues: [536] },
      { name: "Commands and flags settled", issues: [538] },
      { name: "One spelling for each import", issues: [537] },
      { name: "Publish to npm and JSR", issues: [380] },
    ],
  },
  {
    title: "0.9.0",
    summary: "A promise udone can keep. Nothing breaks.",
    milestone: 7,
    items: [
      { name: "Your app names its udone", issues: [539] },
      { name: "Every 0.x app still builds", issues: [540] },
      { name: "A second app from Vite", issues: [542] },
      { name: "Errors that say what to do", issues: [543] },
    ],
  },
  {
    title: "1.0",
    summary: "Stable enough to build a product on.",
    milestone: 6,
    items: [
      { name: "A promise on formats and commands", href: `${repo}/discussions/388` },
      { name: "The whole loop without Node.js" },
      { name: "Proven in production" },
      { name: "Release candidates first" },
    ],
  },
];

// direction is what udone stands for: the lines the team holds while it plans.
const direction: readonly Feature[] = [
  {
    icon: "shield",
    title: "Your machine stays yours",
    body:
      "No install scripts, no config files that execute, no test runner with full access: package code runs only in a browser's sandbox.",
    link: { href: `${repo}/pull/382`, label: "The rule" },
  },
  {
    icon: "box",
    title: "Nothing hidden inside",
    body:
      "udone carries no JavaScript engine. When code has to run, a real browser runs it: one udone fetches and verifies, or your own.",
    link: { href: `${repo}/discussions/267`, label: "Why" },
  },
  {
    icon: "globe",
    title: "Web standards, no Node.js",
    body:
      "ES modules, import maps and the npm packages you already use, without node_modules and without the npm CLI.",
    link: { href: `${repo}/discussions/374`, label: "Why" },
  },
  {
    icon: "flask",
    title: "Tests on the real thing",
    body:
      "Your tests run in a real browser, so the DOM, Web Audio and workers behave exactly as they do for your users.",
    link: { href: `${repo}/discussions/383`, label: "Why" },
  },
  {
    icon: "pulse",
    title: "Proven on a live product",
    body:
      "We run udone on the frontend of a production app. Every snag becomes a fix in udone, never a workaround in the app.",
  },
];

// done reports whether GitHub says all of an item's issues are closed.
function done(item: Item, closed: ReadonlySet<number> | undefined): boolean {
  return closed !== undefined && item.issues !== undefined && item.issues.length > 0 &&
    item.issues.every((issue) => closed.has(issue));
}

// link is where an item's detail is: its own href, or its first issue.
function link(item: Item): string | undefined {
  const issue = item.issues?.[0];
  return item.href ?? (issue === undefined ? undefined : `${repo}/issues/${issue}`);
}

// stage names a stop by where it sits on the road.
function stage(index: number): string {
  if (index === milestones.length - 1) return "The goal";
  return index === 0 ? "Next" : "Later";
}

export default function Milestones() {
  document.title = "Milestones · udone";
  // The releases' milestones, not the goal's: its items are what 1.0 promises.
  const closed = new ClosedIssues(
    milestones.slice(0, -1).map((milestone) => milestone.milestone),
    (url) => fetch(url),
    { getItem: (key) => localStorage.getItem(key), setItem: (key, value) => localStorage.setItem(key, value) },
    {
      now: () => Date.now(),
      setTimeout: (run, ms) => window.setTimeout(run, ms),
      clearTimeout: (id) => window.clearTimeout(id),
    },
  );
  // After the component: Solid lets it write no signal, as the saved answer does.
  queueMicrotask(() => void closed.refresh());
  const onVisible = (): void => {
    if (document.visibilityState === "visible") closed.settle();
  };
  document.addEventListener("visibilitychange", onVisible);
  onCleanup(() => {
    document.removeEventListener("visibilitychange", onVisible);
    closed.stop();
  });
  return (
    <>
      <section class="section ms-top" aria-labelledby="milestones-title">
        <p class="kicker">Roadmap</p>
        <h1 id="milestones-title" class="section-title">
          Where udone is going
        </h1>
        <p class="section-lead">
          Each stop is a release on the way to 1.0. A release ships when its work is done, not on a
          date.
        </p>
        <ol class="road" aria-label="Releases to 1.0">
          <li class="road-stop road-stop-now" aria-current="step">
            <span class="road-mark" aria-hidden="true" />
            <p class="kicker road-stage">You are here</p>
            <h2 class="road-version">
              <a href={`${repo}/releases/tag/v${released.version}`}>{released.version}</a>
            </h2>
            <p class="road-summary">
              Out on <time datetime={released.date}>{released.date}</time>.
            </p>
          </li>
          <For each={milestones}>
            {(milestone, index) => {
              const goal = index() === milestones.length - 1;
              const count = createMemo(() => {
                const known = closed.closed();
                if (known === undefined) return undefined;
                return milestone.items.filter((item) => done(item, known)).length;
              });
              return (
                <li class={["road-stop", { "road-stop-goal": goal }]}>
                  <span class="road-mark" aria-hidden="true" />
                  <p class="kicker road-stage">{stage(index())}</p>
                  <h2 class="road-version">
                    <a href={`${repo}/milestone/${milestone.milestone}`}>{milestone.title}</a>
                  </h2>
                  <p class="road-summary">
                    {milestone.summary}
                    <Show when={!goal}>
                      <span class="road-progress">
                        <Show when={count() !== undefined}>
                          {count()} of {milestone.items.length} done
                        </Show>
                      </span>
                    </Show>
                  </p>
                  <ul class="road-items">
                    <For each={milestone.items}>
                      {(item) => {
                        const isDone = createMemo(() => done(item, closed.closed()));
                        return (
                          <li class={{ "road-item-done": isDone() }}>
                            <Show when={isDone()}>
                              <span class="visually-hidden">Done: </span>
                            </Show>
                            <Show when={link(item)} fallback={item.name}>
                              {(href) => <a href={href()}>{item.name}</a>}
                            </Show>
                          </li>
                        );
                      }}
                    </For>
                  </ul>
                </li>
              );
            }}
          </For>
        </ol>
        <p class="road-more">
          Want something on the road? <a href={`${repo}/issues/new`}>Open an issue</a> or{" "}
          <a href={`${repo}/discussions/new?category=ideas`}>start a discussion</a>. Not planned yet:{" "}
          <a href={`${repo}/milestone/5`}>the Backlog</a>.
        </p>
      </section>
      <section class="section ms-stand" aria-labelledby="stand-title">
        <h2 id="stand-title" class="road-heading">
          What we stand for
        </h2>
        <FeatureGrid items={direction} />
      </section>
    </>
  );
}
