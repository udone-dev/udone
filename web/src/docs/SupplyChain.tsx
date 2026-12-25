import { For } from "solid-js";
import KnownLimits from "./components/KnownLimits.tsx";

interface Check {
  readonly what: string;
  readonly how: string;
}

const checks: readonly Check[] = [
  {
    what: "Every package",
    how: "udone compares it with the hash in js.lock, each time it downloads or reads it.",
  },
  {
    what: "Every package file in the page",
    how: "The browser compares it with the hash in the page, each time it loads it.",
  },
  {
    what: "Tailwind, and the data on browser support",
    how: "udone compares them with a hash when it downloads them.",
  },
  {
    what: "udone itself",
    how: "The installer and udone upgrade compare it with the checksums of its release.",
  },
];

export default function SupplyChain() {
  return (
    <>
      <p class="lead">
        Adding a package to your app does not let its author run code on your computer. udone never
        runs package code there, and checks that what your visitors load is what you locked.
      </p>

      <h2>Nothing runs on your machine</h2>
      <p>
        Many attacks through npm use install scripts, which run as you, with your files and your
        keys. udone runs no install scripts, no build plugins from others, and no other code of a
        package. That code runs only in the browser.
      </p>

      <h2>Nothing changes by itself</h2>
      <p>
        You get a new version only by running <code>udone tidy</code>, and never one less than a day
        old, so a hijacked version has time to be found first. Commit <code>js.lock</code> and{" "}
        <code>js.importmap.json</code>, and every change shows in review.
      </p>

      <h2>What is checked</h2>
      <dl class="def-list">
        <For each={checks}>
          {(check) => (
            <>
              <dt>{check.what}</dt>
              <dd>{check.how}</dd>
            </>
          )}
        </For>
      </dl>
      <p>
        Once built, your site loads its packages from your own host, not from a CDN.
      </p>

      <h2>What is not covered</h2>
      <KnownLimits>
        <ul>
          <li>
            <strong>Whether a package is safe.</strong> A hash shows that a file is the one that was
            published, not that its author means well. Waiting a day and reading what changes are
            your defence.
          </li>
          <li>
            <strong>The first download.</strong> The first time you add a package, udone trusts the
            registry. It does not check npm's signatures.
          </li>
          <li>
            <strong>The age of a git tag.</strong> Its author sets the date, and can set an old one.
          </li>
          <li>
            <strong>Older browsers.</strong> Those before Chrome 127, Firefox 138 and Safari 18 load
            the files without checking them.
          </li>
          <li>
            <strong>Fonts and images of a package's style sheet.</strong> The build checks them, but
            the browser does not.
          </li>
          <li>
            <strong>A break-in at udone.</strong> The checksums come from the same place as the
            program. The installer prints a <code>gh attestation verify</code> command that shows
            where it was built.
          </li>
        </ul>
      </KnownLimits>
    </>
  );
}
