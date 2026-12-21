import { createEffect, createMemo, For, Show } from "solid-js";
import { Dynamic } from "@solidjs/web";
import { docsPages } from "./pages.tsx";
import type { DocsPage } from "./pages.tsx";
import { latest, released } from "./release.ts";

export default function DocsLayout(props: { page: DocsPage }) {
  const listed = createMemo(() => docsPages.filter((page) => released(page.since, latest())));
  const next = createMemo(() =>
    docsPages.slice(docsPages.indexOf(props.page) + 1).find((page) => listed().includes(page)),
  );
  let article: HTMLElement | undefined;
  createEffect(
    () => ({ page: props.page, version: latest() }),
    ({ version }) => {
      for (const element of article?.querySelectorAll<HTMLElement>("[data-since]") ?? []) {
        element.toggleAttribute("data-released", released(element.dataset.since, version));
      }
    },
  );

  return (
    <div class="docs">
      <nav class="docs-nav" aria-label="Docs">
        <ul>
          <For each={listed()}>
            {(page) => (
              <li>
                <a
                  href={`/${page.slug}`}
                  aria-current={page === props.page ? "page" : undefined}
                >
                  {page.title}
                </a>
              </li>
            )}
          </For>
          <li>
            <a href="https://github.com/udone-dev/udone/discussions">Design notes</a>
          </li>
        </ul>
      </nav>
      <article class={["docs-article", { "is-wide": Boolean(props.page.wide) }]} ref={(element) => (article = element)}>
        <h1>{props.page.title}</h1>
        <Dynamic component={props.page.view} />
        <Show when={next()}>
          {(page) => (
            <p class="docs-next">
              Next: <a href={`/${page().slug}`}>{page().title}</a>
            </p>
          )}
        </Show>
      </article>
    </div>
  );
}
