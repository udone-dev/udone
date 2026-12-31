import { For, Show } from "solid-js";
import BrandIcon, { type BrandName } from "#/www/components/BrandIcon.tsx";
import ButtonLink from "#/www/components/ButtonLink.tsx";
import FeatureGrid from "#/www/components/FeatureGrid.tsx";
import type { Feature } from "#/www/components/FeatureGrid.tsx";
import AgentPrompt from "#/www/features/hero/AgentPrompt.tsx";
import Install from "#/www/features/hero/Install.tsx";
import Terminal from "#/www/features/hero/Terminal.tsx";
import Version from "#/www/features/hero/Version.tsx";
import type { Line } from "#/www/features/hero/Terminal.tsx";
import DemoFrame from "#/www/features/demo/DemoFrame.tsx";
import Benchmarks from "#/www/features/bench/Benchmarks.tsx";
import Dockerfiles from "#/www/features/docker/Dockerfiles.tsx";
import Footprint from "#/www/features/bench/Footprint.tsx";

const repo = "https://github.com/udone-dev/udone";
const docs = "https://docs.udone.dev";

const session: readonly Line[] = [
  { kind: "cmd", text: "udone new my-app" },
  { kind: "out", text: "wrote the react app in my-app" },
  { kind: "ok", text: "added react@^19.3.1" },
  { kind: "ok", text: "added react-dom@^19.3.1" },
  { kind: "out", text: "wrote package.json, js.lock, js.importmap.json" },
  { kind: "cmd", text: "cd my-app && udone dev" },
  { kind: "out", text: "ready  http://127.0.0.1:5199/" },
  { kind: "dim", text: "no node_modules · no install scripts · nothing bundled" },
];

// What udone builds with, in two kinds: the UI frameworks it compiles, named
// alone, and what it works with beside them, with how.
type StackItem = { name: BrandName; note?: string };

const stack: readonly { label: string; items: readonly StackItem[] }[] = [
  {
    label: "UI frameworks",
    items: [
      { name: "React" },
      { name: "Preact" },
      { name: "Solid" },
    ],
  },
  {
    label: "Works with",
    items: [
      { name: "Hono", note: "typed calls to your API" },
      { name: "Tailwind CSS", note: "built in, no Node" },
      { name: "npm", note: "packages as published" },
    ],
  },
];

// Projects built with udone, as listed in ADOPTERS.md.
const adopters = [
  { name: "udone.dev", href: "https://udone.dev" },
  { name: "docs.udone.dev", href: "https://docs.udone.dev" },
  { name: "foalk", href: "https://foalk.app" },
] as const;

const features: readonly Feature[] = [
  {
    icon: "bolt",
    title: "Instant start",
    body:
      "Nothing to pre-bundle. Each module compiles when the browser asks for it.",
  },
  {
    icon: "layers",
    title: "Edits that keep state",
    body:
      "Changes apply in place. Solid components keep their state, and React's with react-refresh.",
  },
  {
    icon: "globe",
    title: "Static, optimized output",
    body:
      "Plain files for any host: your code bundled, each package minified and hashed.",
  },
];

const steps = [
  {
    title: "Write JS or TS, nothing else",
    body:
      "package.json and js.lock are the whole setup.",
  },
  {
    title: "Compiled when the browser asks",
    body:
      "TypeScript and each framework's JSX, compiled inside one binary.",
  },
  {
    title: "Packages served as published",
    body:
      "Never bundled with your code: an import map points to each, with its hash.",
  },
] as const;

const safety: readonly Feature[] = [
  {
    icon: "shield",
    title: "No install scripts, ever",
    body:
      "No postinstall. No package code runs on your machine.",
  },
  {
    icon: "box",
    title: "Every file checked",
    body:
      "npm's sha512 on download, and a hash the browser checks before running it.",
  },
  {
    icon: "globe",
    title: "No telemetry",
    body:
      "udone talks to the npm registry, the CDN and GitHub's releases of udone and Tailwind, and nothing else.",
  },
];

export default function Home() {
  return (
    <>
      <section class="hero">
        <div class="hero-copy">
          <p class="eyebrow">
            <Version /> A browser-native frontend toolchain
          </p>
          <h1 class="hero-title">
            Instant web apps.
            <br />
            <span class="accent-text">Just add code.</span>
          </h1>
          <p class="hero-lead">No Node.js. No node_modules. The browser does the rest.</p>
          <div class="hero-actions">
            <ButtonLink variant="primary" href={docs}>
              Get started
            </ButtonLink>
            <ButtonLink variant="ghost" href={repo}>
              View on GitHub
            </ButtonLink>
          </div>
        </div>
        <div class="hero-start">
          <Install />
          <p class="start-or">or</p>
          <AgentPrompt />
        </div>
        <div class="hero-terminal">
          <Terminal title="~/projects" lines={session} />
        </div>
      </section>

      <section class="frameworks" aria-label="Frameworks and tools">
        <For each={stack}>
          {(group) => (
            <>
              <p>{group.label}</p>
              <ul>
                <For each={group.items}>
                  {(item) => (
                    <li>
                      <strong>
                        <BrandIcon name={item.name} />
                        {item.name}
                      </strong>
                      <Show when={item.note}>{(note) => <span>{note()}</span>}</Show>
                    </li>
                  )}
                </For>
              </ul>
            </>
          )}
        </For>
      </section>

      <section class="section" aria-labelledby="dx-title">
        <p class="kicker">Developer experience</p>
        <h2 id="dx-title" class="section-title">npm packages, without node_modules</h2>
        <Footprint />
        <FeatureGrid items={features} />
      </section>

      <section class="section" id="demo" aria-labelledby="demo-title">
        <DemoFrame>
          <p class="kicker">Live</p>
          <h2 id="demo-title" class="section-title">One app, three frameworks</h2>
          <p class="section-lead">The same task app, live from this site. Add a task.</p>
        </DemoFrame>
      </section>

      <section class="section" aria-labelledby="bench-title">
        <p class="kicker">Measured</p>
        <h2 id="bench-title" class="section-title">Ten agents, ten copies of your app, no waiting</h2>
        <p class="section-lead">
          Each coding agent works in its own git worktree. With npm, each one installs
          node_modules again.
        </p>
        <Benchmarks />
      </section>

      <section class="section" id="docker" aria-labelledby="docker-title">
        <p class="kicker">In containers</p>
        <h2 id="docker-title" class="section-title">Take Node.js out of your Dockerfile</h2>
        <Dockerfiles />
      </section>

      <section class="section" aria-labelledby="how-title">
        <p class="kicker">How it works</p>
        <h2 id="how-title" class="section-title">From your code to the browser, with nothing between</h2>
        <ol class="steps">
          <For each={steps}>
            {(step, i) => (
              <li class="step">
                <p class="step-number">0{i() + 1}</p>
                <h3>{step.title}</h3>
                <p>{step.body}</p>
              </li>
            )}
          </For>
        </ol>
        <pre class="code" aria-label="The import map udone writes into index.html">
          <code>
            <span class="t-punct">&lt;</span>
            <span class="t-tag">script</span> <span class="t-attr">type</span>
            <span class="t-punct">=</span>
            <span class="t-str">"importmap"</span>
            <span class="t-punct">&gt;</span>
            {"\n{\n  "}
            <span class="t-key">"imports"</span>
            {": {\n    "}
            <span class="t-key">"react"</span>
            {": "}
            <span class="t-str">"/@udone/cjs/react.js"</span>
            {",\n    "}
            <span class="t-key">"nanoid"</span>
            {": "}
            <span class="t-str">"https://cdn.jsdelivr.net/npm/nanoid@5.1.5/index.browser.js"</span>
            {"\n  },\n  "}
            <span class="t-key">"integrity"</span>
            {": {\n    "}
            <span class="t-str">"https://cdn.jsdelivr.net/…/index.browser.js"</span>
            {": "}
            <span class="t-str">"sha384-…"</span>
            {"\n  }\n}\n"}
            <span class="t-punct">&lt;/</span>
            <span class="t-tag">script</span>
            <span class="t-punct">&gt;</span>
          </code>
        </pre>
      </section>

      <section class="section" aria-labelledby="safe-title">
        <p class="kicker">Safe by default</p>
        <h2 id="safe-title" class="section-title">Nothing runs that you did not write</h2>
        <p class="section-lead">Package code runs only in the browser, after the browser checks it.</p>
        <FeatureGrid items={safety} cards />
      </section>

      <section class="section oss" aria-labelledby="oss-title">
        <div>
          <p class="kicker">Free to use</p>
          <h2 id="oss-title" class="section-title">Open source, built in the open</h2>
          <p class="section-lead">
            MIT licensed. Every design decision is an ADR in GitHub Discussions. Come and argue.
          </p>
        </div>
        <div class="oss-links">
          <ButtonLink variant="ghost" href={repo}>
            GitHub
          </ButtonLink>
          <ButtonLink variant="ghost" href={`${repo}/discussions`}>
            Discussions
          </ButtonLink>
          <ButtonLink variant="ghost" href="https://discord.gg/Wzc9tfnwZ6">
            <BrandIcon name="Discord" />
            Discord
          </ButtonLink>
        </div>
      </section>

      <section class="adopters" aria-labelledby="adopters-title">
        <p id="adopters-title">Used by</p>
        <ul>
          <For each={adopters}>
            {(adopter) => (
              <li>
                <a href={adopter.href}>{adopter.name}</a>
              </li>
            )}
          </For>
        </ul>
        <a class="adopters-add" href={`${repo}/blob/main/ADOPTERS.md`}>
          Add your project
        </a>
      </section>

      <section class="cta" aria-labelledby="cta-title">
        <h2 id="cta-title">Start building with udone</h2>
        <p>Hot, simple, and nothing in the bowl you did not ask for.</p>
        <div class="hero-actions">
          <ButtonLink variant="primary" href={docs}>
            Get started
          </ButtonLink>
        </div>
      </section>
    </>
  );
}
