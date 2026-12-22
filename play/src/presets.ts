import type { Framework } from "./compiler.ts";

export const defaultOpenFile = "src/App.tsx";

const appHTML = (title: string) => `<!doctype html>
<html lang="en">
  <head>
    <meta charset="utf-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1" />
    <title>${title}</title>
    <link rel="stylesheet" href="/src/style.css" />
    <!-- importmap -->
  </head>
  <body>
    <div id="root"></div>
    <script type="module" src="/src/main.tsx"></script>
  </body>
</html>
`;

const reactPkg = `{
  "private": true,
  "udone": {
    "plugins": ["commonjs", "react", "react-refresh"]
  },
  "dependencies": {
    "react": "^19.3.1",
    "react-dom": "^19.3.1",
    "react-refresh": "^0.19.0"
  }
}
`;

const solidPkg = `{
  "private": true,
  "udone": {
    "plugins": ["solid"]
  },
  "dependencies": {
    "@solidjs/web": "^2.0.5",
    "solid-js": "^2.0.5"
  }
}
`;

const preactPkg = `{
  "private": true,
  "udone": {
    "plugins": ["preact"]
  },
  "dependencies": {
    "preact": "^11.3.0"
  }
}
`;

function logoComponent(camel: boolean) {
  const cls = camel ? "className" : "class";
  return `export function Logo() {
  return (
    <svg ${cls}="logo" viewBox="0 0 1024 1024" role="img" aria-label="udone">
      <path d="M402,942c-8.8,3.6-20.2,16.9-29.5,22.8c-35.2,22.3-80.2,28.8-119.8,15.3c-21.1-7.1-40.4-21.4-52.8-40c-21.7-32.4-14.5-71.8,7.3-102.1c6-8.3,24.8-25.2,24.8-35c-43.8-12.9-89.2-54.4-115.5-90.7c-32.9-45.2-51-100.9-54.4-156.5C50.5,363.3,206.3,209.7,382.9,164.4c69.3-17.8,143-20.7,213.6-9.2c16,2.6,31.8,5.9,47.4,10c11.3,3,25.7,9.8,37.1,9.8c3.2-10.1,8.7-19.5,13.4-28.9c7.1-14,14.1-28.2,21.2-42.2C724.3,86.4,732.9,69,742,51.8c3.7-7,6.7-15,11.3-21.4c2.4-3.4,7.1-6.5,10.8-8.3c15.4-7.9,58.8,13.7,63.4,29.6c4.4,15.3-5.1,29-12.3,41.4c-20.3,34.7-39.7,69.9-60.6,104.2c-1.7,2.9-5.2,7.3-2.6,10.7c1.1,1.5,25.6,15.8,28,16.6c3,1,6.1-2.7,7.6-4.8c24.3-32.2,49-64.1,73.5-96.1c9.8-12.7,22.4-33.8,34.5-43c5.7-4.3,14.2-6.1,21.1-4.6c3.4,.8,6.7,2.1,9.7,3.9c6.1,3.4,11.6,8.1,17.1,12.4c12.9,10,25,21.2,17.5,39.4c-2.6,6.2-8.5,12-12.9,17.1c-27.3,31.5-54.5,63.2-81.9,94.7C861.7,248.8,845,265,843,270c-1.3,3.1,3.9,8.3,5.8,10.1c28.7,27.8,53.9,58.8,72.6,94.3c63.8,120.9,55,280.3-48.4,376.9c-24.2,22.5-51.7,38.1-81,52.7c2,9.1,9.9,15.8,15.9,22.5c19.1,21.4,30.5,46.8,29.2,75.9c-.7,17.8-10.7,37.5-22.8,50.4C763,1007.3,672.1,991.6,624,942c-4.7,1.6-5.4,5.9-7.5,10c-6.9,13.9-16.6,26.1-28.5,36c-42.3,35.1-108.5,36.6-151.2,1.1c-15.4-12.9-25.9-29.3-34.8-47.1Z" fill="#FBF3E0"/>
      <path d="M402,942c-8.8,3.6-20.2,16.9-29.5,22.8c-35.2,22.3-80.2,28.8-119.8,15.3c-21.1-7.1-40.4-21.4-52.8-40c-21.7-32.4-14.5-71.8,7.3-102.1c6-8.3,24.8-25.2,24.8-35c-43.8-12.9-89.2-54.4-115.5-90.7c-32.9-45.2-51-100.9-54.4-156.5C50.5,363.3,206.3,209.7,382.9,164.4c69.3-17.8,143-20.7,213.6-9.2c16,2.6,31.8,5.9,47.4,10c11.3,3,25.7,9.8,37.1,9.8c3.2-10.1,8.7-19.5,13.4-28.9c7.1-14,14.1-28.2,21.2-42.2C724.3,86.4,732.9,69,742,51.8c3.7-7,6.7-15,11.3-21.4c2.4-3.4,7.1-6.5,10.8-8.3c15.4-7.9,58.8,13.7,63.4,29.6c4.4,15.3-5.1,29-12.3,41.4c-20.3,34.7-39.7,69.9-60.6,104.2c-1.7,2.9-5.2,7.3-2.6,10.7c1.1,1.5,25.6,15.8,28,16.6c3,1,6.1-2.7,7.6-4.8c24.3-32.2,49-64.1,73.5-96.1c9.8-12.7,22.4-33.8,34.5-43c5.7-4.3,14.2-6.1,21.1-4.6c3.4,.8,6.7,2.1,9.7,3.9c6.1,3.4,11.6,8.1,17.1,12.4c12.9,10,25,21.2,17.5,39.4c-2.6,6.2-8.5,12-12.9,17.1c-27.3,31.5-54.5,63.2-81.9,94.7C861.7,248.8,845,265,843,270c-1.3,3.1,3.9,8.3,5.8,10.1c28.7,27.8,53.9,58.8,72.6,94.3c63.8,120.9,55,280.3-48.4,376.9c-24.2,22.5-51.7,38.1-81,52.7c2,9.1,9.9,15.8,15.9,22.5c19.1,21.4,30.5,46.8,29.2,75.9c-.7,17.8-10.7,37.5-22.8,50.4C763,1007.3,672.1,991.6,624,942c-4.7,1.6-5.4,5.9-7.5,10c-6.9,13.9-16.6,26.1-28.5,36c-42.3,35.1-108.5,36.6-151.2,1.1c-15.4-12.9-25.9-29.3-34.8-47.1ZM611,806c11,10.1,11.9,30.7,16.4,44.4c13.9,41.7,47.1,83.7,94.7,84.8c19.6,.4,39-2.7,53.1-17.4c27.1-28.4-4-52.3-20.7-74.2c-10.9-14.2-20.8-31-23.3-49.1c-1.2-8.9,.2-18,7.4-24.3c7.4-6.6,23.8-10.3,33.2-14.5c37.5-16.7,72.6-42.9,96-77C903.2,627,915.4,565,907.7,503.2c-8.3-67.6-38.8-127.7-85.5-176.9c-136.7-144.2-378-164.2-544.7-61.5c-41.8,25.7-80,60.2-107.9,100.7c-25.4,36.9-43.4,78-51.4,122.3c-7.4,41.7-6,85.5,6.7,126c17.6,56.2,54.3,103.5,106.3,131.9c9.8,5.3,20,9.9,30.3,14.1c6.5,2.6,13.8,4.6,19.8,8.2c5.6,3.5,10.5,8.9,11.7,15.6c7.9,41.3-55.2,79.3-55.4,110.7c-.2,37.1,54.2,45.8,81.2,38.4c16.3-4.5,30.2-13.8,42.9-24.6c20.9-17.9,32.1-45,38.8-71.1c2-8,2.9-17.4,7.2-24.5c5.7-9.2,18-13.6,28.2-9.5c6,2.5,11.7,7.5,13.8,13.8c7.8,23.7-12.9,72.8-4.4,100.6c2.7,8.9,9.8,17.9,15.9,24.7c29.3,32.2,91.5,27.5,110.1-14c10.6-23.6,7.1-50.6,3.5-75.4c-1.4-9.5-4.3-21.1-3.1-30.6c2.4-19,24.6-24.5,39.3-16.1ZM284.4,533.8c-32.1-30.1-35.4-86.3-15.2-123.9c10.6-19.5,27.6-34.7,51.1-33.8c76.4,3.2,79.8,153.9,8.6,170.3c-15.8,3.7-32.4-2.4-44.5-12.6ZM714,547c-84.4,5.9-92.6-143.4-25.3-168c11.3-4.1,23.6-3.9,34.8,.6c23.5,9.4,36.1,34.6,41.5,58c8.8,38-6.1,101.1-51,109.4ZM402.7,517.3c8.3-8.3,22.6-12,33.2-5.5c10.5,6.4,12.9,19.6,18.6,29.6c15.4,26.8,48.9,33.1,76.9,26.2c17-4.1,32.4-14.5,40.3-30.3c5.4-10.8,7.4-24.2,21-27.8c9.7-2.6,21.5-.7,28,7.5c8.6,10.9,6,24.5,1,36.3c-34.8,84.2-154.5,91-207.2,21.5c-11.9-15.6-23.6-38.8-11.8-57.5Z" fill="#44342D"/>
    </svg>
  );
}
`;
}

const reactLogo = logoComponent(true);
const standardLogo = logoComponent(false);

const sharedStyleCSS = `:root {
  color-scheme: light dark;
  --bg: #ffffff;
  --panel: #ffffff;
  --line: #e5e5ea;
  --text: #111113;
  --dim: #666670;
  --accent: #111113;
  --on-accent: #ffffff;
  --highlight: #f7d777;
  font-family: system-ui, -apple-system, "Segoe UI", Roboto, sans-serif;
}

@media (prefers-color-scheme: dark) {
  :root {
    --bg: #0a0a0c;
    --panel: #16161a;
    --line: #25252b;
    --text: #f2f2f5;
    --dim: #a1a1aa;
    --accent: #f2f2f5;
    --on-accent: #111113;
  }
}

* { box-sizing: border-box; }

body {
  margin: 0;
  min-height: 100vh;
  display: grid;
  place-items: center;
  padding: 1.5rem;
  background:
    radial-gradient(36rem 22rem at 50% 10%, color-mix(in srgb, var(--highlight) 20%, transparent), transparent 70%),
    var(--bg);
  color: var(--text);
}

.app {
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
  gap: 0.9rem;
}

.logo {
  width: auto;
  height: 6.5rem;
  max-width: 100%;
  filter: drop-shadow(0 14px 28px rgb(0 0 0 / 0.14));
}

h1 {
  margin: 0;
  font-size: 1.85rem;
  letter-spacing: -0.03em;
}

.counter {
  margin-top: 0.25rem;
  padding: 0.65rem 1.35rem;
  border-radius: 999px;
  border: 1px solid var(--line);
  background: var(--accent);
  color: var(--on-accent);
  font: inherit;
  font-size: 0.95rem;
  font-weight: 600;
  cursor: pointer;
  transition: transform 0.12s ease;
}

.counter:hover { transform: translateY(-1px); }
.counter:active { transform: translateY(0); }

.hint {
  margin: 0.25rem 0 0;
  font-size: 0.85rem;
  color: var(--dim);
}

code {
  padding: 0.12rem 0.4rem;
  border-radius: 0.35rem;
  border: 1px solid var(--line);
  background: var(--panel);
  font-family: ui-monospace, "SF Mono", Menlo, Consolas, monospace;
  font-size: 0.85em;
}
`;

export const templates: Record<Framework, Record<string, string>> = {
  react: {
    "index.html": appHTML("udone + React"),
    "package.json": reactPkg,
    "src/main.tsx": `import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import App from "./App.tsx";

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
`,
    "src/App.tsx": `import { Counter } from "./components/Counter.tsx";
import { Logo } from "./components/Logo.tsx";

export default function App() {
  return (
    <main className="app">
      <Logo />
      <h1>udone + React</h1>
      <Counter />
      <p className="hint">
        Edit <code>src/App.tsx</code> to see live updates.
      </p>
    </main>
  );
}
`,
    "src/components/Logo.tsx": reactLogo,
    "src/components/Counter.tsx": `import { useState } from "react";

export function Counter() {
  const [count, setCount] = useState(0);

  return (
    <button
      type="button"
      className="counter"
      onClick={() => setCount((c) => c + 1)}
    >
      count is {count}
    </button>
  );
}
`,
    "src/style.css": sharedStyleCSS,
  },

  solid: {
    "index.html": appHTML("udone + Solid"),
    "package.json": solidPkg,
    "src/main.tsx": `import { render } from "@solidjs/web";
import App from "./App.tsx";

render(() => <App />, document.getElementById("root")!);
`,
    "src/App.tsx": `import { Counter } from "./components/Counter.tsx";
import { Logo } from "./components/Logo.tsx";

export default function App() {
  return (
    <main class="app">
      <Logo />
      <h1>udone + Solid</h1>
      <Counter />
      <p class="hint">
        Edit <code>src/App.tsx</code> to see live updates.
      </p>
    </main>
  );
}
`,
    "src/components/Logo.tsx": standardLogo,
    "src/components/Counter.tsx": `import { createSignal } from "solid-js";

export function Counter() {
  const [count, setCount] = createSignal(0);

  return (
    <button
      type="button"
      class="counter"
      onClick={() => setCount((c) => c + 1)}
    >
      count is {count()}
    </button>
  );
}
`,
    "src/style.css": sharedStyleCSS,
  },

  preact: {
    "index.html": appHTML("udone + Preact"),
    "package.json": preactPkg,
    "src/main.tsx": `import { render } from "preact";
import App from "./App.tsx";

render(<App />, document.getElementById("root")!);
`,
    "src/App.tsx": `import { Counter } from "./components/Counter.tsx";
import { Logo } from "./components/Logo.tsx";

export default function App() {
  return (
    <main className="app">
      <Logo />
      <h1>udone + Preact</h1>
      <Counter />
      <p className="hint">
        Edit <code>src/App.tsx</code> to see live updates.
      </p>
    </main>
  );
}
`,
    "src/components/Logo.tsx": reactLogo,
    "src/components/Counter.tsx": `import { useState } from "preact/hooks";

export function Counter() {
  const [count, setCount] = useState(0);

  return (
    <button
      type="button"
      className="counter"
      onClick={() => setCount((c) => c + 1)}
    >
      count is {count}
    </button>
  );
}
`,
    "src/style.css": sharedStyleCSS,
  },
};
