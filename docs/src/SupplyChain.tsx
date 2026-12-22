import { For } from "solid-js";
import KnownLimits from "./components/KnownLimits.tsx";

interface Check {
  readonly what: string;
  readonly by: string;
  readonly against: string;
  readonly when: string;
  readonly since?: string;
}

// checks are what is verified, by whom, against what, and when: every hash on
// the way from npm to the page.
const checks: readonly Check[] = [
  {
    what: "A package's tarball",
    by: "udone",
    against: "its sha512 in js.lock, from the registry when tidy resolved the version",
    when: "Each download, and each read from the cache",
  },
  {
    what: "Each package file the page loads in dev",
    by: "The browser",
    against: "its sha384 in the import map, computed from the verified tarball",
    when: "Each load, from the cache or the CDN",
  },
  {
    what: "A CommonJS file dev serves from the cache as an ES module",
    by: "udone",
    against: "its sha384 in js.importmap.json, before it makes the module",
    when: "The first time dev serves it",
    since: "0.5.0",
  },
  {
    what: "Each package file build writes",
    by: "udone, then the browser",
    against:
      "js.importmap.json before minifying; then the browser, against a hash of the file written",
    when: "Each build, and each load of the built page",
  },
  {
    what: "Tailwind's standalone executable",
    by: "udone",
    against: "its SHA-256, pinned in js.importmap.json from Tailwind's release",
    when: "When it is downloaded into the cache",
  },
  {
    what: "udone",
    by: "The installers and udone upgrade",
    against: "the SHA256SUMS of udone's own release",
    when: "When it is downloaded",
  },
  {
    what: "udonels, which check runs",
    by: "udone",
    against: "the SHA256SUMS of udone's own release",
    when: "When udone downloads it beside itself",
    since: "0.5.0",
  },
  {
    what: "web-features, the data of check's Baseline",
    by: "udone",
    against: "a version and sha512 that udone pins",
    when: "When it is downloaded into the cache",
    since: "0.5.0",
  },
];

export default function SupplyChain() {
  return (
    <>
      <p class="lead">
        udone runs no package code on your machine, writes no <code>node_modules</code>, and has
        the browser check every package file against a hash from the package's npm tarball. This
        page shows what is verified, and what is not.
      </p>

      <h2>What never runs on your machine</h2>
      <ul>
        <li>
          Install scripts (<code>preinstall</code>, <code>postinstall</code> and the like). udone
          unpacks a tarball and runs nothing in it.
        </li>
        <li>
          Any other package code. esbuild compiles package files without running them, and{" "}
          <code>check</code> only reads types. Package code runs in the browser, and nowhere else.
        </li>
        <li>Third-party build plugins: udone has none.</li>
      </ul>

      <h2>Version changes</h2>
      <p>
        Only <code>tidy</code> chooses versions; <code>dev</code> and <code>build</code> never
        rewrite <code>js.lock</code>. Versions younger than <code>-min-age</code> (24 hours by
        default) are skipped, so a hijacked version that is pulled soon after publishing is not
        chosen.{" "}
        <span data-since="0.6.0">
          A package from a git tag is as old as the tag says: its tagger's date, or its commit's
          for a lightweight tag. Its author sets that date, so a tag can claim to be older than it
          is.
        </span>
      </p>
      <p>
        Commit <code>js.lock</code> and <code>js.importmap.json</code>, so every change of version
        or hash shows in review. See <a href="/packages">Package management (udone tidy)</a> for how
        tidy and upgrades work.
      </p>

      <h2>What is checked</h2>
      <dl class="def-list">
        <For each={checks}>
          {(check) => (
            <>
              <dt data-since={check.since}>{check.what}</dt>
              <dd data-since={check.since}>
                <strong>{check.by}</strong>, against {check.against}. {check.when}.
              </dd>
            </>
          )}
        </For>
      </dl>
      <p>
        A built app loads its packages from its own origin; the CDN serves only <code>dev</code>.
      </p>

      <h2>What is not covered</h2>
      <KnownLimits>
        <ul>
          <li>
            Whether the code is safe. A hash proves a file is the one npm served, so a malicious
            version from the package's own maintainer passes. <code>-min-age</code> and reviewing{" "}
            <code>js.lock</code> are the defence.
          </li>
          <li>
            The first resolution, which trusts the registry over HTTPS. npm provenance and registry
            signatures are not checked.
          </li>
          <li>
            Your own code: <code>dev</code> serves <code>src</code> and <code>index.html</code>{" "}
            without a hash.
          </li>
          <li>
            Older browsers. Import map integrity is checked from Chrome 127, Firefox 138 and Safari
            18; older browsers load the files unchecked.
          </li>
          <li data-since="0.5.0">
            Fonts and images a package's style sheet names: <code>build</code> checks them, but the
            browser does not, and <code>dev</code> serves them unchecked.
          </li>
          <li>Tailwind's executable is not hashed again each time it runs from the cache.</li>
          <li>
            A compromised release. <code>SHA256SUMS</code> comes from the same release as the
            binary; the installer prints the <code>gh attestation verify</code> command that checks
            where udone was built.
          </li>
          <li>
            Availability: a hash cannot make a CDN answer.{" "}
            <span data-since="0.5.0">
              <code>-offline</code> runs on what the cache holds.
            </span>
          </li>
        </ul>
      </KnownLimits>
    </>
  );
}
