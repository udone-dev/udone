import { createEffect, createMemo, Show } from "solid-js";
import SiteHeader from "./components/SiteHeader.tsx";
import SiteFooter from "./components/SiteFooter.tsx";
import NotFound from "./NotFound.tsx";
import DocsLayout from "./DocsLayout.tsx";
import { docsPage } from "./pages.tsx";
import { createPath } from "./router.tsx";

const mainId = "main";

export default function App() {
  const path = createPath(mainId);
  const doc = createMemo(() => docsPage(path()));
  createEffect(
    () => `${doc()?.title ?? "Page not found"} - udone docs`,
    (value) => {
      document.title = value;
    },
  );

  return (
    <>
      <a class="skip-link" href={`#${mainId}`} onClick={(e) => {
        // The router leaves links with a hash alone; focus the content here.
        e.preventDefault();
        document.getElementById(mainId)?.focus();
      }}>
        Skip to content
      </a>
      <SiteHeader />
      <main id={mainId} tabindex="-1" class="site-main">
        <Show when={doc()} fallback={<NotFound />}>
          {(page) => <DocsLayout page={page()} />}
        </Show>
      </main>
      <SiteFooter />
    </>
  );
}
