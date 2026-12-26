import { createRoot } from "react-dom/client";

const pages: Record<string, string> = { "/": "Home", "/about": "About" };

createRoot(document.getElementById("root")!).render(
  <main>
    <h1>{pages[location.pathname] ?? `Route ${location.pathname}`}</h1>
    <a href="/about">About</a>
  </main>,
);
