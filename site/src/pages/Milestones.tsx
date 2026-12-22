import { For, Show } from "solid-js";
import ButtonLink from "../components/ButtonLink.tsx";
import Icon from "../components/Icon.tsx";
import type { IconName } from "../components/Icon.tsx";

const repo = "https://github.com/udone-dev/udone";

interface Link {
  readonly href: string;
  readonly label: string;
}

interface Item {
  readonly name: string;
  readonly body: string;
  // done marks an item that is in main, ahead of its release.
  readonly done?: boolean;
  readonly links?: readonly Link[];
}

// A stage says how far along a milestone is. The page shows it in words and in
// the shape of the milestone's mark on the road, never by color alone.
type Stage = "next" | "building" | "planned" | "designing" | "goal";

const stageLabel: Record<Stage, string> = {
  next: "Coming next",
  building: "In progress",
  planned: "Planned",
  designing: "Being designed",
  goal: "The goal",
};

interface Milestone {
  readonly title: string;
  readonly stage: Stage;
  readonly summary: string;
  // link is the release's milestone on GitHub, or what the stop means.
  readonly link: Link;
  readonly items: readonly Item[];
}

interface Principle extends Item {
  readonly icon: IconName;
}

// issues links a release to its milestone on GitHub.
function issues(milestone: number): Link {
  return { href: `${repo}/milestone/${milestone}`, label: "All issues" };
}

interface Release {
  readonly version: string;
  readonly date: string;
}

// releases are the versions out so far, newest first: a release adds a line at
// the top. The newest is the "you are here" mark at the start of the road; the
// two newest are listed under it, with a link to all, and none is a stop.
const releases: readonly [Release, ...Release[]] = [
  { version: "0.6.1", date: "2026-12-19" },
  { version: "0.6.0", date: "2026-12-19" },
  { version: "0.5.0", date: "2026-12-18" },
  { version: "0.4.0", date: "2026-12-11" },
  { version: "0.3.0", date: "2026-12-10" },
  { version: "0.2.0", date: "2026-12-10" },
  { version: "0.1.1", date: "2026-12-10" },
  { version: "0.1.0", date: "2026-12-10" },
];

const released = releases[0];

// direction is what udone stands for: the lines the team holds while it plans.
const direction: readonly Principle[] = [
  {
    icon: "shield",
    name: "Your machine stays yours",
    body:
      "No install scripts, no config files that execute, no test runner with full access: package code runs only in a browser's sandbox.",
    links: [{ href: `${repo}/pull/382`, label: "The rule" }],
  },
  {
    icon: "box",
    name: "Nothing hidden inside",
    body:
      "udone carries no JavaScript engine. When code has to run, a real browser runs it: one udone fetches and verifies, or your own.",
    links: [{ href: `${repo}/discussions/267`, label: "Why" }],
  },
  {
    icon: "globe",
    name: "Web standards, no Node.js",
    body:
      "ES modules, import maps and the npm packages you already use, without node_modules and without the npm CLI.",
    links: [{ href: `${repo}/discussions/374`, label: "Why" }],
  },
  {
    icon: "flask",
    name: "Tests on the real thing",
    body:
      "Your tests run in a real browser, so the DOM, Web Audio and workers behave exactly as they do for your users.",
    links: [{ href: `${repo}/discussions/383`, label: "Why" }],
  },
  {
    icon: "pulse",
    name: "Proven on a live product",
    body:
      "We run udone on the frontend of a production app. Every snag becomes a fix in udone, never a workaround in the app.",
  },
];

// milestones is written by hand, from what the team has decided, not from the
// issue tracker: an item appears here once it is a plan, and moves when the
// plan does.
const milestones: readonly Milestone[] = [
  {
    title: "0.7.0",
    stage: "next",
    link: issues(3),
    summary: "Tests you can trust.",
    items: [
      {
        name: "Deterministic tests for workers and audio",
        body:
          "One virtual clock across the page, its workers and its audio: no flaky timers, no waiting.",
        done: true,
        links: [{ href: `${repo}/discussions/383`, label: "Discussion" }],
      },
      {
        name: "Debug a test in DevTools",
        body: "One flag opens the test in a browser window, stopped before it runs, with your TypeScript ready for breakpoints.",
        done: true,
        links: [{ href: `${repo}/pull/515`, label: "Pull request" }],
      },
      {
        name: "Benchmarks in the browser your users have",
        body:
          "Measure your code where it runs, compare before and after with benchstat, and open the profile in Chrome DevTools.",
        done: true,
        links: [
          { href: `${repo}/issues/510`, label: "Issue" },
          { href: `${repo}/pull/516`, label: "Pull request" },
        ],
      },
      {
        name: "Typed calls into workers",
        body: "Call a worker like a function, with types, and no hand-written postMessage.",
        done: true,
        links: [{ href: `${repo}/issues/385`, label: "Issue" }],
      },
      {
        name: "Fixes from a production app",
        body:
          "What moving a live Solid app from Vite turned up: deep routes behind an SPA fallback, a strict Content Security Policy, a package's fonts through Tailwind.",
        links: [
          { href: `${repo}/issues/498`, label: "Routes" },
          { href: `${repo}/issues/528`, label: "CSP" },
          { href: `${repo}/issues/499`, label: "Fonts" },
        ],
      },
      {
        name: "Fast as an app grows",
        body:
          "A build of a large app that loads like a bundle, and a dev server that stops walking the whole app on every edit.",
        links: [
          { href: `${repo}/issues/83`, label: "Build" },
          { href: `${repo}/issues/335`, label: "Dev" },
        ],
      },
    ],
  },
  {
    title: "0.8.0",
    stage: "planned",
    link: issues(4),
    summary: "The freeze: what 1.0 keeps is decided.",
    items: [
      {
        name: "Experiments graduate or go",
        body:
          "Git dependencies with udone release, and prerendering: each becomes part of udone, or leaves before 1.0.",
        links: [{ href: `${repo}/issues/536`, label: "Issue" }],
      },
      {
        name: "Commands and flags settled",
        body:
          "The command set decided in the open, with the last renames done: old spellings warn until 1.0.",
        links: [
          { href: `${repo}/discussions/396`, label: "Discussion" },
          { href: `${repo}/issues/538`, label: "Issue" },
        ],
      },
      {
        name: "One spelling for each import",
        body: "Decide whether a file of the app is always @/…, before 1.0 makes it a promise.",
        links: [{ href: `${repo}/issues/537`, label: "Issue" }],
      },
      {
        name: "Publish to npm and JSR",
        body:
          "udone release sends your package to npm and JSR too, with provenance, and runs no third-party code to do it.",
        links: [{ href: `${repo}/issues/380`, label: "Issue" }],
      },
    ],
  },
  {
    title: "0.9.0",
    stage: "designing",
    link: issues(7),
    summary: "A promise udone can keep. Nothing breaks.",
    items: [
      {
        name: "Your app names its udone",
        body:
          "As go.mod's go line: an app states the udone it was written for, so a newer one keeps its behaviour.",
        links: [{ href: `${repo}/issues/539`, label: "Issue" }],
      },
      {
        name: "Every 0.x app still builds",
        body:
          "Apps as each release wrote them are kept in CI: udone reads them, or tidy moves them forward.",
        links: [{ href: `${repo}/issues/540`, label: "Issue" }],
      },
      {
        name: "A second app from Vite",
        body: "Another app moves from Vite with the docs alone; every snag becomes a fix in udone.",
        links: [{ href: `${repo}/issues/542`, label: "Issue" }],
      },
      {
        name: "Errors that say what to do",
        body: "Each error names the file or import at fault and the next step, not only what failed.",
        links: [{ href: `${repo}/issues/543`, label: "Issue" }],
      },
    ],
  },
  {
    title: "1.0",
    stage: "goal",
    summary: "Stable enough to build a product on.",
    link: issues(6),
    items: [
      {
        name: "A promise on formats and commands",
        body:
          "Your settings, lock files and documented commands keep working through 1.x; any change comes with a migration udone tidy does for you.",
        links: [
          { href: `${repo}/discussions/388`, label: "What 1.0 means" },
          { href: `${repo}/issues/541`, label: "In the docs" },
        ],
      },
      {
        name: "The whole loop without Node.js",
        body: "Start, dev, build, check, test and ship a package.",
      },
      {
        name: "Proven in production",
        body: "Real apps run on udone, the live product it is grown on among them.",
      },
      {
        name: "Release candidates first",
        body: "After 0.9.0, release candidates with nothing breaking between them and 1.0.",
      },
    ],
  },
];

function ItemLinks(props: { readonly item: Item }) {
  return (
    <Show when={props.item.links}>
      {(links) => (
        <p class="road-links">
          <For each={links()}>
            {(link) => (
              <a class="road-link" href={link.href} aria-label={`${link.label}: ${props.item.name}`}>
                {link.label}
              </a>
            )}
          </For>
        </p>
      )}
    </Show>
  );
}

// Progress shows how many of a release's items are done, in words and as one
// segment per item. The goal has none: its items are what 1.0 promises, not
// work to be done.
function Progress(props: { readonly items: readonly Item[] }) {
  const done = () => props.items.filter((item) => item.done).length;
  return (
    <p class="road-progress">
      <span class="road-bar" aria-hidden="true">
        <For each={props.items}>
          {(item) => <span class={["road-seg", { "road-seg-done": item.done }]} />}
        </For>
      </span>
      {done()} of {props.items.length} done
    </p>
  );
}

export default function Milestones() {
  document.title = "Milestones · udone";
  return (
    <>
      <section class="section ms-top" aria-labelledby="milestones-title">
        <div class="ms-intro">
          <div>
            <p class="kicker">Roadmap</p>
            <h1 id="milestones-title" class="section-title">Where udone is going</h1>
          </div>
          <p class="section-lead ms-lead">
            A frontend toolchain that needs no Node.js, runs no package code on your machine, and gets
            lighter with every release. Here is what is shipping and what comes next, chosen by the
            team.
          </p>
        </div>

        <h2 class="road-heading">What we stand for</h2>
        <ul class="principles">
          <For each={direction}>
            {(principle) => (
              <li class="principle">
                <Icon name={principle.icon} />
                <div>
                  <h3 class="principle-name">{principle.name}</h3>
                  <p>{principle.body}</p>
                  <ItemLinks item={principle} />
                </div>
              </li>
            )}
          </For>
        </ul>
      </section>

      <section class="section ms-road" aria-labelledby="road-title">
        <h2 id="road-title" class="road-heading">The road ahead</h2>
        <p class="road-lead">
          Each stop is a release, on the way to 1.0. A release ships when its work is done, not on a
          date. Open an item to read more; items move along the road as the plan does.
        </p>
        <ol class="road">
          <li class="road-stop road-stop-now" aria-current="step">
            <span class="road-mark" aria-hidden="true" />
            <p class="road-stage">You are here</p>
            <h3 class="road-version">{released.version}</h3>
            <p class="road-summary">Out now.</p>
            <ul class="road-releases" aria-label="Releases">
              <For each={releases.slice(0, 2)}>
                {(release) => (
                  <li>
                    <a href={`${repo}/releases/tag/v${release.version}`}>{release.version}</a>{" "}
                    <time datetime={release.date}>{release.date}</time>
                  </li>
                )}
              </For>
            </ul>
            <a class="road-link" href={`${repo}/releases`}>
              All releases
            </a>
          </li>
          <For each={milestones}>
            {(milestone) => (
              <li class={`road-stop road-stop-${milestone.stage}`}>
                <span class="road-mark" aria-hidden="true" />
                <p class="road-stage">{stageLabel[milestone.stage]}</p>
                <h3 class="road-version">{milestone.title}</h3>
                <p class="road-summary">{milestone.summary}</p>
                <Show when={milestone.stage !== "goal"}>
                  <Progress items={milestone.items} />
                </Show>
                <a
                  class="road-link road-all"
                  href={milestone.link.href}
                  aria-label={`${milestone.link.label}: ${milestone.title}`}
                >
                  {milestone.link.label}
                </a>
                <ul class="road-items">
                  <For each={milestone.items}>
                    {(item) => (
                      <li class={["road-item", { "road-item-done": item.done }]}>
                        <details>
                          <summary>
                            <Show when={item.done}>
                              <span class="road-check" aria-hidden="true" />
                              <span class="visually-hidden">Done: </span>
                            </Show>
                            <span>{item.name}</span>
                          </summary>
                          <p>{item.body}</p>
                          <ItemLinks item={item} />
                        </details>
                      </li>
                    )}
                  </For>
                </ul>
                <Show when={milestone.stage === "goal"}>
                  <a class="road-idea" href="#contribute">
                    + Your idea
                  </a>
                </Show>
              </li>
            )}
          </For>
        </ol>
        <section id="contribute" class="invite" aria-labelledby="contribute-title">
          <p class="kicker">Before 1.0</p>
          <h2 id="contribute-title" class="invite-title">Something you want on the road?</h2>
          <p class="invite-lead">
            Features, bug reports and pull requests are welcome. What the team takes on gets a place on
            this page.
          </p>
          <div class="hero-actions">
            <ButtonLink variant="primary" href={`${repo}/issues/new`}>
              Open an issue
            </ButtonLink>
            <ButtonLink variant="ghost" href={`${repo}/discussions/new?category=ideas`}>
              Start a discussion
            </ButtonLink>
            <ButtonLink variant="ghost" href={`${repo}/blob/main/CONTRIBUTING.md`}>
              Contribute a pull request
            </ButtonLink>
          </div>
        </section>
        <p class="road-more">
          Not planned for a release yet: <a href={`${repo}/milestone/5`}>the Backlog</a>. Ideas:{" "}
          <a href={`${repo}/discussions`}>Discussions</a>.
        </p>
      </section>
    </>
  );
}
