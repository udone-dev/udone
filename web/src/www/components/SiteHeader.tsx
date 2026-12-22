import { createSignal, onCleanup } from "solid-js";
import Logo from "./Logo.tsx";

export default function SiteHeader() {
  const [hidden, setHidden] = createSignal(false);
  let lastY = window.scrollY;

  const onScroll = () => {
    const y = Math.max(0, window.scrollY);
    if (y <= 64) {
      setHidden(false);
      lastY = y;
      return;
    }
    const delta = y - lastY;
    if (delta > 6) {
      setHidden(true);
      lastY = y;
    } else if (delta < -6) {
      setHidden(false);
      lastY = y;
    }
  };
  window.addEventListener("scroll", onScroll, { passive: true });
  onCleanup(() => window.removeEventListener("scroll", onScroll));

  return (
    <header class={`site-header${hidden() ? " is-hidden" : ""}`}>
      <nav class="site-nav" aria-label="Site">
        <a class="logo" href="/">
          <Logo />
        </a>
        <ul class="nav-links">
          <li>
            <a href="https://docs.udone.dev/">Docs</a>
          </li>
          <li>
            <a href="/milestones">Milestones</a>
          </li>
          <li>
            <a href="https://play.udone.dev/">Playground</a>
          </li>
          <li>
            <a href="https://github.com/udone-dev/udone">GitHub</a>
          </li>
        </ul>
      </nav>
    </header>
  );
}
