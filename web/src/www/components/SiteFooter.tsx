import { For, Show } from "solid-js";
import BrandIcon from "./BrandIcon.tsx";
import Logo from "./Logo.tsx";

const columns = [
  {
    title: "udone",
    links: [
      { label: "Getting started", href: "https://docs.udone.dev/" },
      { label: "Commands", href: "https://docs.udone.dev/commands" },
      { label: "Plugins", href: "https://docs.udone.dev/plugins" },
    ],
  },
  {
    title: "Resources",
    links: [
      { label: "Roadmap", href: "/milestones" },
      { label: "Playground", href: "https://play.udone.dev/" },
      { label: "Demos", href: "/#demo" },
    ],
  },
  {
    title: "Community",
    links: [
      { label: "GitHub", href: "https://github.com/udone-dev/udone" },
      { label: "Discussions", href: "https://github.com/udone-dev/udone/discussions" },
      { label: "Issues", href: "https://github.com/udone-dev/udone/issues" },
      { label: "Discord", href: "https://discord.gg/Wzc9tfnwZ6", brand: "Discord" },
    ],
  },
] as const;

export default function SiteFooter() {
  return (
    <footer class="site-footer">
      <div class="footer-brand">
        <span class="logo">
          <Logo />
        </span>
        <p>MIT licensed. This site is built with udone.</p>
      </div>
      <For each={columns}>
        {(column) => (
          <nav class="footer-column" aria-label={column.title}>
            <p class="footer-title">{column.title}</p>
            <ul>
              <For each={column.links}>
                {(link) => (
                  <li>
                    <a href={link.href}>
                      <Show when={"brand" in link ? link.brand : undefined}>
                        {(brand) => <BrandIcon name={brand()} />}
                      </Show>
                      {link.label}
                    </a>
                  </li>
                )}
              </For>
            </ul>
          </nav>
        )}
      </For>
    </footer>
  );
}
