import CodeBlock from "./components/CodeBlock.tsx";
import FileViewer from "./components/FileViewer.tsx";
import type { ViewerFile } from "./components/FileViewer.tsx";
import KnownLimits from "./components/KnownLimits.tsx";

const packageJson = `{
  "private": true,
  "udone": {
    "plugins": ["solid"]
  },
  "dependencies": {
    "@solidjs/web": "^2.0.5",
    "solid-js": "^2.0.5"
  }
}`;

const lockFile = `{
  "version": "5",
  "specifiers": {
    "npm:@solidjs/web@^2.0.5": "2.0.5_solid-js@2.0.5",
    "npm:solid-js@^2.0.5": "2.0.5"
  },
  "npm": {
    "solid-js@2.0.5": {
      "integrity": "sha512-NCckQA6a…",
      "dependencies": ["@solidjs/signals"]
    }
  }
}`;

const importMap = `{
  "lock": "f8feabc842fcff22",
  "plugins": ["solid"],
  "imports": {
    "@solidjs/web": "@solidjs/web@2.0.5/dist/web.dev.js",
    "solid-js": "solid-js@2.0.5/dist/solid.dev.js"
  },
  "integrity": {
    "@solidjs/web@2.0.5/dist/web.dev.js": "sha384-LgWSAqGw…",
    "solid-js@2.0.5/dist/solid.dev.js": "sha384-i0FLOyi7…"
  }
}`;

const packageFiles: readonly ViewerFile[] = [
  {
    name: "package.json",
    body: (
      <>
        Your dependencies and the <code>"udone"</code> field: plugins and other settings. You edit
        this file, or <code>tidy</code> does.
      </>
    ),
    code: packageJson,
  },
  {
    name: "js.lock",
    body: (
      <>
        The exact version or commit, content hash and dependencies of every package{" "}
        <code>tidy</code> resolved. <code>dev</code> and <code>build</code> fail when it is out of
        date.
      </>
    ),
    code: lockFile,
  },
  {
    name: "js.importmap.json",
    body: (
      <>
        Where each import points, and a hash for every package file the app loads. Written by{" "}
        <code>tidy</code>; the browser checks each hash.
      </>
    ),
    code: importMap,
  },
];

const gitPackageJson = `{
  "dependencies": {
    "github.com/acme/greet": "git:^1.0.0"
  }
}`;

const gitImport = `import { greet } from "github.com/acme/greet";`;

const gitMonorepo = `// app's package.json
"github.com/acme/mono/packages/ui": "git:^1.0.0"

// src/App.tsx
import { Button } from "github.com/acme/mono/packages/ui";

// tag in the monorepo
packages/ui/v1.1.0`;

const gitManifest = `{
  "name": "github.com/acme/greet",
  "exports": "./src/index.ts",
  "sideEffects": false
}`;

const gitLock = `{
  "git": {
    "github.com/acme/greet@git:^1.0.0": {
      "version": "1.1.0",
      "repo": "https://github.com/acme/greet.git",
      "tag": "v1.1.0",
      "commit": "c115…",
      "hash": "h1:caOGQl…"
    }
  }
}`;

const jsrExample = `// package.json
"@qumo/moq": "jsr:^0.31.0"

// src/main.ts
import { connect } from "@qumo/moq";

// js.importmap.json
"@qumo/moq": "@jsr/qumo__moq@0.31.0/src/mod.js"`;

const tidyExample = `// src/main.tsx gains two imports
import { serialize } from "seroval"; // already in js.lock, through Solid
import { nanoid } from "nanoid";     // not in js.lock

// tidy writes to package.json
"seroval": "^1.8.6"  // the locked version, unchanged
"nanoid": "^6.0.2"   // the newest version old enough`;

const localExample = `// frontend/package.json, beside packages/client
"dependencies": {
  "@acme/client": "file:../packages/client"
}

// frontend/src/App.tsx
import { session } from "@acme/client";`;

const localSheetExample = `/* packages/design/package.json */
"exports": { ".": "./tokens.ts", "./web.css": "./generated/web.css" }

/* frontend/src/index.css */
@import "@acme/design/web.css";`;

const localAssetExample = `// packages/brand/package.json
"exports": { ".": "./mod.ts", "./logo.svg": "./logo.svg" }

// frontend/src/Header.tsx
import logo from "@acme/brand/logo.svg";

// packages/brand/mod.ts
import icon from "./icon.png";
export const font = new URL("./brand.woff2", import.meta.url);`;

export default function PackageManagement() {
  return (
    <>
      <p class="lead">
        Import a package in your code, then run <code>udone tidy</code>. It fetches, verifies and
        locks the package, with no <code>node_modules</code> and no install scripts. A package can
        come from npm, JSR, a git tag or a directory beside the app.
      </p>

      <h2>Add a package</h2>
      <CodeBlock code={tidyExample} label="Example" />
      <p>
        <code>tidy</code> reads every module under <code>src</code> and makes{" "}
        <code>dependencies</code> match what they import, type imports included. It fetches,
        verifies and locks each package, then writes <code>package.json</code>,{" "}
        <code>js.lock</code> and <code>js.importmap.json</code>. Commit all three files.
      </p>
      <p>
        A package already in <code>js.lock</code> as an indirect dependency keeps its locked
        version; only a new one gets the newest version. <code>devDependencies</code> are left
        alone.
      </p>
      <p data-since="0.5.0">
        Tests are not read: declare a package only they import in <code>devDependencies</code> by
        hand.
      </p>
      <p>
        While <code>dev</code> runs, a new import from a declared package works at once:{" "}
        <code>dev</code> fetches and verifies the files, updates <code>js.importmap.json</code> and
        reloads the page. A package that <code>package.json</code> does not declare is an error in
        the page: run <code>tidy</code> and restart <code>dev</code>.
      </p>

      <h2>Files</h2>
      <p>
        An app keeps its packages in three files beside <code>src/</code>. Select one to see what
        it holds:
      </p>
      <FileViewer root="my-app" label="Package files" files={packageFiles} />

      <h2>When versions change</h2>
      <table>
        <thead>
          <tr>
            <th>Command</th>
            <th>What happens</th>
          </tr>
        </thead>
        <tbody>
          <tr>
            <td>
              <code>tidy</code>
            </td>
            <td>
              Keeps locked versions, adds what <code>src</code> imports and drops what it no longer
              does.
            </td>
          </tr>
          <tr>
            <td>
              <code>tidy -u</code>
            </td>
            <td>
              Resolves everything again. It is the only way versions go up.
            </td>
          </tr>
          <tr>
            <td>
              <code>dev</code>, <code>build</code>
            </td>
            <td>
              Never rewrite <code>js.lock</code>; they fail when it is missing or out of date.
            </td>
          </tr>
        </tbody>
      </table>
      <p>
        Versions published less than <code>-min-age</code> ago (24 hours by default) are skipped.
      </p>

      <section data-since="0.6.0">
        <h2 id="git">Packages from git</h2>
        <p>
          A package can come straight from a git repository's tags, with no npm publish and no
          registry account. Name the repository by its host and path, put a semver tag or range
          after <code>git:</code>, and import it by that same name.
        </p>
        <CodeBlock code={gitPackageJson} label="package.json" />
        <CodeBlock code={gitImport} label="src/main.ts" />
        <p>
          <code>tidy</code> lists the repository's tags over git smart HTTP from any HTTPS git
          host, takes the newest tag in the range, and locks its commit and an{" "}
          <code>h1:</code> hash of its files in <code>js.lock</code>. <code>dev</code> and{" "}
          <code>build</code> compile the locked files as they unpack them. The dependency is
          named by its canonical host/path name in <code>package.json</code>, and the
          package's own <code>"name"</code> must be that name. In <code>js.lock</code> the
          entry sits under the requirement, as in <code>"github.com/acme/greet@git:^1.0.0"</code>.
        </p>

        <h3>Versions and tags</h3>
        <ul>
          <li>
            After <code>git:</code>, write a tag or a range: <code>git:v1.2.0</code> pins tag{" "}
            <code>v1.2.0</code>. <code>git:^1.2.0</code>, <code>git:~1.2.0</code>,{" "}
            <code>git:&gt;=1.2.0</code>, <code>git:1.2.0</code> and <code>git:*</code> take the
            newest tag in the range: <code>^1.2.0</code> allows 1.2.0 up to the next major,
            <code>~1.2.0</code> and <code>1.2.0</code> up to the next minor, <code>&gt;=1.2.0</code>{" "}
            has no upper bound and <code>*</code> any release. Prereleases are not picked by a
            range; a pinned prerelease tag, as <code>git:v1.2.0-rc.1</code>, is allowed.
          </li>
          <li>
            A tag is pinned by its exact name, as <code>git:v1.2.0</code>; <code>1.2.0</code> is a
            range that selects a matching tag. <code>tidy</code> keeps the locked commit;{" "}
            <code>tidy -u</code> resolves the range again and moves to the newest tag.
          </li>
          <li>
            A tag made less than <code>-min-age</code> ago (24 hours by default) is passed over for
            the one before it in the range, as npm versions are; a pinned tag that new is an
            error. To take a tag you just pushed, run <code>udone tidy -min-age 0</code>. A tag's
            age is the date its tagger set (an annotated tag), or the commit's date (a
            lightweight tag).
          </li>
        </ul>

        <h3>Monorepos</h3>
        <p>
          Name a package in a monorepo by the repository and its directory. Its tags put the
          directory before the version, as in Go: <code>packages/ui/v1.1.0</code>. The
          dependency name, and the package's own <code>"name"</code>, include the
          directory: <code>github.com/acme/mono/packages/ui</code>.
        </p>
        <CodeBlock code={gitMonorepo} label="A package in a monorepo" />

        <h3>Writing a package for git</h3>
        <p>
          The repository is the package. Its own <code>package.json</code> must have{" "}
          <code>"name"</code> equal to the canonical host/path (with the directory, in a
          monorepo), and <code>"exports"</code> is required; use it to list its entries:
        </p>
        <CodeBlock code={gitManifest} label="package.json (the package)" />
        <ul>
          <li>
            TypeScript sources are fine: as udone unpacks a locked tag, it compiles each{" "}
            <code>.ts</code> and <code>.tsx</code> to JavaScript, rewrites relative imports to the
            compiled files and adds a <code>"types"</code> condition for <code>udone check</code>{" "}
            and the editor. A package's JSX compiles for the runtime plugin its own{" "}
            <code>package.json</code> turns on (<code>solid</code>, <code>react</code>,{" "}
            <code>preact</code> or <code>hono</code>); a Solid package's <code>.tsx</code> goes
            through Solid's compiler. Each <code>.mts</code> compiles to <code>.mjs</code>,
            <code>.d.ts</code> files are not compiled, and test files,{" "}
            <code>node_modules</code> and dot directories are skipped when the package is
            compiled. udone also sets{" "}
            <code>"type": "module"</code> on the compiled package.
          </li>
          <li>
            Every committed file under the package's directory ships. <code>"files"</code> is not
            read, and symbolic links and submodules are left out.
          </li>
          <li>
            Run <code>udone check</code> in the package before tagging. It checks that{" "}
            <code>"exports"</code> targets are files of the package, that relative imports
            resolve once compiled and stay in the package, that imported packages are
            declared, and that modules are ES modules. It reports exports that are not{" "}
            <code>./…</code> targets, contain patterns, are <code>.cjs</code>, use a{" "}
            <code>require</code> condition, or do not have types first and <code>default</code>{" "}
            last; and relative imports that escape the package or find no file once
            compiled. It warns about a missing <code>"sideEffects"</code> (apps cannot shake
            unused code without it), a JavaScript entry point without types, and{" "}
            <code>"files"</code>. With <code>-v</code> it lists the files a tag would ship.
          </li>
          <li>
            Push a semver tag to release, <code>v1.1.0</code> or <code>packages/ui/v1.1.0</code> in
            a monorepo. There is no publish command.
          </li>
        </ul>

        <h3>Private repositories</h3>
        <ul>
          <li>
            Over HTTPS, udone sends the host's <code>machine</code> entry from{" "}
            <code>~/.netrc</code> (<code>_netrc</code> on Windows, or the file{" "}
            <code>NETRC</code> names); a <code>default</code> entry is not used.
          </li>
          <li>
            When the host answers 401, 403 or 404, udone falls back to your <code>git</code> to
            list tags and fetch the commit. SSH keys, <code>insteadOf</code> rules and credential
            helpers such as Git Credential Manager, the macOS Keychain and <code>gh auth</code>{" "}
            work with no setup in udone. That git never prompts.
          </li>
          <li>Either way the files fetched are checked against the lock's hash.</li>
        </ul>

        <h3>What the lock records</h3>
        <p>
          Commit <code>js.lock</code> and <code>js.importmap.json</code> with your source. The
          entry for a git package records the version the tag names, the repository, the
          tag, the commit it resolved to, and an <code>h1:</code> hash of the package's
          files; an annotated tag also records the tag object's sha in{" "}
          <code>"ref"</code>. For a package in a monorepo, the entry also records{" "}
          <code>"subdir"</code>, and the hash covers only the files under that directory.
        </p>
        <CodeBlock code={gitLock} label="js.lock (git entry)" />
        <p>
          A repository that later serves different files fails verification rather than changing
          your app. <a href="/supply-chain">Supply chain</a> says what that covers and what it
          does not.
        </p>
      </section>

      <h2 data-since="0.6.0">Other package sources</h2>

      <h3 data-since="0.6.0">JSR packages</h3>
      <p data-since="0.6.0">
        Declare a <a href="https://jsr.io">JSR</a> package with <code>jsr:</code> before its range,
        as pnpm and Deno do, and import it by its own name. It comes from JSR's npm registry with an
        integrity like any npm package's. <code>npx jsr add</code>'s form,{" "}
        <code>"npm:@jsr/qumo__moq@^0.31.0"</code>, works too; no other <code>npm:</code> alias does.
      </p>
      <div data-since="0.6.0">
        <CodeBlock code={jsrExample} label="A JSR package" />
      </div>
      <p data-since="0.6.0">
        CDNs do not have JSR packages, so when the lock holds one, <code>dev</code> serves every
        package from the cache.
      </p>

      <h3 data-since="0.6.0">Local packages</h3>
      <p data-since="0.6.0">
        A package that lives beside the app, in the same repository, such as code a web app shares
        with a mobile app, is declared by its directory, as npm, pnpm and Deno read it:
      </p>
      <div data-since="0.6.0">
        <CodeBlock code={localExample} label="package.json" />
      </div>
      <p data-since="0.6.0">
        Its own <code>package.json</code> names its entries in <code>exports</code> (or{" "}
        <code>main</code>), and may declare other local packages the same way.
      </p>

      <h4 data-since="0.6.0">Build and reload</h4>
      <ul data-since="0.6.0">
        <li>
          Its files are the app's own: <code>dev</code> compiles and serves them below{" "}
          <code>/@udone/local/&lt;name&gt;/</code> and reloads them as you edit them.
        </li>
        <li>
          <code>build</code> bundles its modules into the app's; <code>check</code> checks their
          types.
        </li>
        <li>
          They are not in <code>js.lock</code> or <code>js.importmap.json</code>, which record what
          comes from npm.
        </li>
      </ul>

      <h4 data-since="0.6.0">Imports and dependencies</h4>
      <ul data-since="0.6.0">
        <li>
          The npm packages a local package imports resolve with the app's, one version of each:{" "}
          <code>tidy</code> adds them to the app's <code>dependencies</code>, within the range the
          local package gives them in <code>dependencies</code> or <code>peerDependencies</code>.
        </li>
        <li>
          So do the JSR packages it imports: when it declares one as <code>jsr:</code>,{" "}
          <code>tidy</code> declares it in the app with <code>jsr:</code> too, and the app's
          declaration is the one that counts.
        </li>
        <li>
          A range of a workspace, such as <code>workspace:^</code> or <code>catalog:</code>, means
          the version the app has. When that version is outside the range a local package gives,
          as after <code>tidy -u</code>, <code>tidy</code> warns.
        </li>
        <li>
          <code>tidy</code> never adds or removes a local package; that is yours to declare, in{" "}
          <code>dependencies</code>, each in a directory of its own, not inside another's.
        </li>
      </ul>

      <h4 data-since="0.6.0">What is not allowed</h4>
      <ul data-since="0.6.0">
        <li>
          The app imports a local package by its name only, never by a path: an import such as{" "}
          <code>../packages/client/mod.ts</code> is an error that names the package (within the
          app, import from <code>src</code> as <code>@/</code>).
        </li>
        <li>
          A local package imports its own files, and other packages by their names: an import of
          any other file is an error, and nothing outside the declared directories is served. A{" "}
          <code>node_modules</code> beside a local package, or above the app, is not read: packages
          come from <code>js.lock</code>.
        </li>
      </ul>

      <h4 data-since="0.6.0">Style sheets</h4>
      <p data-since="0.6.0">
        A local package's style sheet reaches the page through a sheet of the app, which{" "}
        <code>@import</code>s it by the name the package exports it as:
      </p>
      <div data-since="0.6.0">
        <CodeBlock code={localSheetExample} label="CSS" />
      </div>
      <p data-since="0.6.0">
        <code>dev</code> serves the package's sheet from its directory; <code>build</code> joins
        it into the app's sheet, as it joins the app's own. A module's import of a local package's
        sheet, a CSS module of a local package, or a <code>url()</code> in its sheet is an error
        for now: keep those files in the app, below <code>src</code>.
      </p>

      <h4 data-since="0.7.0">Assets</h4>
      <p data-since="0.7.0">
        An image, a font or any other file of a local package is the app's too, as a logo several
        apps of one repository share. The app imports it by the name the package exports it as,
        and the package's own modules by a relative path, or name it with <code>new URL()</code>:
      </p>
      <div data-since="0.7.0">
        <CodeBlock code={localAssetExample} label="TypeScript" />
      </div>
      <p data-since="0.7.0">
        <code>dev</code> serves it below <code>/@udone/local/&lt;name&gt;/</code>, and{" "}
        <code>build</code> writes it there in the output, as it is, when the app refers to it.{" "}
        <code>index.html</code> links one at that URL, as a favicon:{" "}
        <code>&lt;link rel="icon" href="/@udone/local/@acme/brand/favicon.svg"&gt;</code>.
      </p>

      <h2>Verification</h2>
      <p>
        Every package is checked against its sha512 before anything is written, and the browser
        checks each file against its sha384 when it loads it. See{" "}
        <a href="/supply-chain">Supply chain</a> for what this covers.
      </p>

      <KnownLimits>
        <ul>
          <li>
            CommonJS packages need the <code>commonjs</code> plugin (see{" "}
            <a href="/plugins">Plugins</a>).
          </li>
          <li>One version per package name.</li>
          <li>The default npm registry only, without authentication.</li>
          <li data-since="0.6.0">
            A JSR package cannot share its name with an npm package another package depends on.
          </li>
        </ul>
      </KnownLimits>
    </>
  );
}
