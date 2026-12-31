import type { Component } from "solid-js";
import GettingStarted from "./GettingStarted.tsx";
import Commands from "./Commands.tsx";
import Deploying from "./Deploying.tsx";
import Docker from "./Docker.tsx";
import Prerendering from "./Prerendering.tsx";
import PackageManagement from "./PackageManagement.tsx";
import SupplyChain from "./SupplyChain.tsx";
import DevServer from "./DevServer.tsx";
import Testing from "./Testing.tsx";
import Benchmarks from "./Benchmarks.tsx";
import Plugins from "./Plugins.tsx";
import FromVite from "./FromVite.tsx";
import Scope from "./Scope.tsx";
import ReleaseNotes from "./ReleaseNotes.tsx";

export type DocsSection = "Start here" | "Core workflow" | "Reference" | "Why udone";

export interface DocsPage {
  readonly slug: string;
  // The slug the page had before, which still opens it.
  readonly was?: string;
  readonly title: string;
  readonly view: Component;
  readonly section: DocsSection;
  // The version a new page's subject came in. Until it is released, the page is
  // left out of the table of contents.
  readonly since?: string;
  // Wide lets a page with side-by-side charts use the whole article column.
  readonly wide?: boolean;
  // next names the page the Next link leads to, when it differs from the next
  // page in the table of contents, as for an alternative entry page.
  readonly next?: string;
}

// docsPages is the table of contents, in reading order.
export const docsPages: readonly DocsPage[] = [
  {
    slug: "getting-started",
    title: "Getting started",
    view: GettingStarted,
    section: "Start here",
    next: "dev-server",
  },
  {
    slug: "from-vite",
    title: "Moving from Vite",
    view: FromVite,
    section: "Start here",
    since: "0.5.0",
    next: "dev-server",
  },
  { slug: "dev-server", title: "Dev server and HMR (udone dev)", view: DevServer, section: "Core workflow" },
  {
    slug: "packages",
    title: "Package management (udone tidy)",
    view: PackageManagement,
    section: "Core workflow",
  },
  { slug: "plugins", title: "Plugins", view: Plugins, section: "Core workflow" },
  { slug: "testing", title: "Testing (udone test)", view: Testing, section: "Core workflow", since: "0.6.0" },
  { slug: "deploying", title: "Deploying (udone build)", view: Deploying, section: "Core workflow" },
  { slug: "docker", title: "Docker", view: Docker, section: "Core workflow" },
  {
    slug: "prerendering",
    was: "experiments",
    title: "Prerendering",
    view: Prerendering,
    section: "Core workflow",
    since: "0.5.0",
  },
  { slug: "commands", title: "Commands", view: Commands, section: "Reference" },
  { slug: "supply-chain", title: "Supply chain", view: SupplyChain, section: "Reference" },
  { slug: "scope", title: "What udone does", view: Scope, section: "Why udone" },
  { slug: "benchmarks", title: "Benchmarks", view: Benchmarks, section: "Why udone", wide: true },
  {
    slug: "release-notes",
    was: "changelog",
    title: "Release notes",
    view: ReleaseNotes,
    section: "Why udone",
  },
];

// docsPage finds the page for a route; "/" opens the first one.
export function docsPage(path: string): DocsPage | undefined {
  if (path === "/") return docsPages[0];
  const slug = path.slice(1);
  return docsPages.find((page) => page.slug === slug || page.was === slug);
}
