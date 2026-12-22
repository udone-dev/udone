import { createSignal, onCleanup } from "solid-js";
import type { Accessor } from "solid-js";

// Routes are plain paths ("/commands"). The host serves index.html for any of
// them (Cloudflare Pages, and udone dev, do so for a path with no extension),
// and links within the site change the path without loading the page again.
function readPath(): string {
  return location.pathname.replace(/\/+$/, "") || "/";
}

// createPath tracks the route. After a change it moves focus to the element
// with mainId, so keyboard and screen reader users land on the content,
// without scrolling the page past the header.
export function createPath(mainId: string): Accessor<string> {
  const [path, setPath] = createSignal(readPath());
  const show = (): void => {
    setPath(readPath());
    window.scrollTo(0, 0);
    document.getElementById(mainId)?.focus({ preventScroll: true });
  };
  const onClick = (e: MouseEvent): void => {
    if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    const link = (e.target as Element).closest("a");
    if (!link || link.target || link.origin !== location.origin || link.hash) return;
    e.preventDefault();
    if (link.pathname !== location.pathname) history.pushState(null, "", link.pathname);
    show();
  };
  document.addEventListener("click", onClick);
  window.addEventListener("popstate", show);
  onCleanup(() => {
    document.removeEventListener("click", onClick);
    window.removeEventListener("popstate", show);
  });
  return path;
}
