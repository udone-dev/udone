import { createEffect, createMemo, createSignal, For, Show } from "solid-js";
import { Dynamic } from "@solidjs/web";
import { docsPages } from "./pages.tsx";
import type { DocsPage } from "./pages.tsx";
import { latest, released } from "./release.ts";

interface Section {
  readonly title: string;
  readonly pages: DocsPage[];
}

interface TocItem {
  readonly id: string;
  readonly text: string;
}

interface TocSection extends TocItem {
  readonly children: TocItem[];
}

function headingId(text: string): string {
  return (
    text
      .toLowerCase()
      .replace(/[^a-z0-9]+/g, "-")
      .replace(/^-+|-+$/g, "") || "section"
  );
}

function TocList(props: { sections: readonly TocSection[] }) {
  return (
    <ul>
      <For each={props.sections}>
        {(section) => (
          <li>
            <a href={`#${section.id}`}>{section.text}</a>
            <Show when={section.children.length > 0}>
              <ul>
                <For each={section.children}>
                  {(child) => (
                    <li>
                      <a href={`#${child.id}`}>{child.text}</a>
                    </li>
                  )}
                </For>
              </ul>
            </Show>
          </li>
        )}
      </For>
    </ul>
  );
}

export default function DocsLayout(props: { page: DocsPage }) {
  const [toc, setToc] = createSignal<TocSection[]>([]);
  const listed = createMemo(() => docsPages.filter((page) => released(page.since, latest())));
  const sections = createMemo(() => {
    const grouped: Section[] = [];
    for (const page of listed()) {
      let section = grouped.find((item) => item.title === page.section);
      if (!section) {
        section = { title: page.section, pages: [] };
        grouped.push(section);
      }
      section.pages.push(page);
    }
    return grouped;
  });
  const next = createMemo(() => {
    if (props.page.next) {
      const target = docsPages.find((page) => page.slug === props.page.next);
      if (target && listed().includes(target)) return target;
    }
    return docsPages.slice(docsPages.indexOf(props.page) + 1).find((page) => listed().includes(page));
  });
  const showToc = createMemo(
    () =>
      !props.page.wide &&
      toc().reduce((count, section) => count + 1 + section.children.length, 0) >= 4,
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
  createEffect(
    () => ({ page: props.page, version: latest() }),
    ({ page }) => {
      queueMicrotask(() => {
        if (props.page !== page) return;
        const headings: TocSection[] = [];
        const used = new Map<string, number>();
        for (const element of article?.querySelectorAll<HTMLElement>("h2, h3") ?? []) {
          if (element.offsetParent === null) continue;
          const text = element.textContent?.trim() ?? "";
          if (!text) continue;
          let id = element.id || headingId(text);
          const count = used.get(id) ?? 0;
          used.set(id, count + 1);
          if (count > 0) id = `${id}-${count + 1}`;
          if (!element.id) element.id = id;
          if (element.tagName === "H2" || headings.length === 0) {
            headings.push({ id, text, children: [] });
          } else {
            headings[headings.length - 1].children.push({ id, text });
          }
        }
        setToc(headings);
        // A heading of a version not known to be out yet was hidden when the
        // browser looked for the URL's fragment.
        if (location.hash !== "" && scrollY === 0) document.getElementById(location.hash.slice(1))?.scrollIntoView();
      });
    },
  );

  return (
    <div class={["docs", { "has-toc": showToc() }]}>
      <nav class="docs-nav" aria-label="Docs">
        <For each={sections()}>
          {(section) => (
            <div class="docs-nav-group">
              <p class="docs-nav-label">{section.title}</p>
              <ul>
                <For each={section.pages}>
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
              </ul>
            </div>
          )}
        </For>
        <div class="docs-nav-extra">
          <a href="https://github.com/udone-dev/udone/discussions">Design notes</a>
        </div>
      </nav>
      <Show when={showToc()}>
        <nav class="docs-toc docs-toc-desktop" aria-label="On this page">
          <p class="docs-toc-label">On this page</p>
          <TocList sections={toc()} />
        </nav>
      </Show>
      <article class={["docs-article", { "is-wide": Boolean(props.page.wide) }]} ref={(element) => (article = element)}>
        <h1>{props.page.title}</h1>
        <Show when={showToc()}>
          <details class="docs-toc docs-toc-mobile">
            <summary>On this page</summary>
            <TocList sections={toc()} />
          </details>
        </Show>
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
