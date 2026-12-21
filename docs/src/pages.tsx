import type { Component } from "solid-js";
import GettingStarted from "./GettingStarted.tsx";
import Commands from "./Commands.tsx";
import Deploying from "./Deploying.tsx";
import PackageManagement from "./PackageManagement.tsx";
import SupplyChain from "./SupplyChain.tsx";
import DevServer from "./DevServer.tsx";
import Testing from "./Testing.tsx";
import Experiments from "./Experiments.tsx";
import Benchmarks from "./Benchmarks.tsx";
import Plugins from "./Plugins.tsx";
import FromVite from "./FromVite.tsx";
import Scope from "./Scope.tsx";
import Changelog from "./Changelog.tsx";

export interface DocsPage {
  readonly slug: string;
  readonly title: string;
  readonly view: Component;
  // The version a new page's subject came in. Until it is released, the page is
  // left out of the table of contents.
  readonly since?: string;
  // Wide lets a page with side-by-side charts use the whole article column.
  readonly wide?: boolean;
}

// docsPages is the table of contents, in reading order.
export const docsPages: readonly DocsPage[] = [
  { slug: "getting-started", title: "Getting started", view: GettingStarted },
  { slug: "commands", title: "Commands", view: Commands },
  { slug: "deploying", title: "Deploying", view: Deploying },
  { slug: "packages", title: "Package management", view: PackageManagement },
  { slug: "supply-chain", title: "Supply chain", view: SupplyChain },
  { slug: "dev-server", title: "Dev server and HMR", view: DevServer },
  { slug: "testing", title: "Testing", view: Testing, since: "0.6.0" },
  { slug: "experiments", title: "Experiments", view: Experiments, since: "0.5.0" },
  { slug: "benchmarks", title: "Benchmarks", view: Benchmarks, wide: true },
  { slug: "plugins", title: "Plugins", view: Plugins },
  { slug: "from-vite", title: "Moving from Vite", view: FromVite, since: "0.5.0" },
  { slug: "scope", title: "What udone does", view: Scope },
  { slug: "changelog", title: "Changelog", view: Changelog },
];

// docsPage finds the page for a route; "/" opens the first one.
export function docsPage(path: string): DocsPage | undefined {
  if (path === "/") return docsPages[0];
  return docsPages.find((page) => path === `/${page.slug}`);
}
