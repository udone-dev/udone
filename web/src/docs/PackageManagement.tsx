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
        Your packages, and udone's settings. You edit this one, and <code>tidy</code> does too.
      </>
    ),
    code: packageJson,
  },
  {
    name: "js.lock",
    body: (
      <>
        The exact version of every package, and a hash of its contents. <code>tidy</code> writes
        it.
      </>
    ),
    code: lockFile,
  },
  {
    name: "js.importmap.json",
    body: (
      <>
        Which file each import loads, and its hash, which the browser checks. <code>tidy</code>{" "}
        writes it.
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

const versionField = `{
  "udone": {
    "version": "0.9"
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

export default function PackageManagement() {
  return (
    <>
      <p class="lead">
        Write the import, then run <code>udone tidy</code>. That is all there is to adding a
        package. Removing one is the same: delete the import and run <code>tidy</code>.
      </p>

      <h2>Add a package</h2>
      <CodeBlock code={tidyExample} label="Example" />
      <p>
        Commit the three files it writes: <code>package.json</code>, <code>js.lock</code> and{" "}
        <code>js.importmap.json</code>. They give everyone on your team, and your CI, exactly the
        same packages. No one has to install anything, and there is no <code>node_modules</code>.
      </p>
      <FileViewer root="my-app" label="Package files" files={packageFiles} />
      <p>
        Packages that only your tests use are the exception: add those to{" "}
        <code>devDependencies</code> yourself.
      </p>

      <h2 id="when-versions-change">Update packages</h2>
      <p>
        Versions change only when you ask. <code>udone tidy -u</code> moves every package to the
        newest version that <code>package.json</code> allows. Nothing else does, neither{" "}
        <code>dev</code>, <code>build</code> nor <code>tidy</code> on its own.
      </p>
      <p>
        A version less than a day old is passed over, since harmful ones are often found within
        hours. To take one sooner, add <code>-min-age 0</code>.
      </p>

      <section data-since="0.9.0">
        <h2 id="udone-version">Say which udone your app needs</h2>
        <p>
          A new app names the udone it was made with in <code>package.json</code>. You can add it to
          an older app:
        </p>
        <CodeBlock code={versionField} label="package.json" />
        <p>
          It is the oldest udone the app works with. Someone with an older one is told to run{" "}
          <code>udone upgrade</code>, and a newer one works as usual. Raise it when the app starts to
          use something new in udone. Versions before 0.9 ignore it.
        </p>
      </section>

      <h2 id="jsr-packages">Packages from JSR</h2>
      <p>
        Declare a <a href="https://jsr.io">JSR</a> package with <code>jsr:</code>, and import it by
        its name:
      </p>
      <CodeBlock code={jsrExample} label="A JSR package" />

      <h2 id="local-packages">Share code between apps</h2>
      <p>
        Code that two apps in one repository use can be a package in a directory of its own. Point
        to it with <code>file:</code>:
      </p>
      <CodeBlock code={localExample} label="package.json" />
      <p>
        You work on it as on the app: a change shows at once, and <code>udone check</code> covers
        it. The directory needs a <code>package.json</code> whose <code>exports</code> names its
        entries. The npm packages it uses are added to your app, in the same version for both.
      </p>
      <p>
        To use its style sheet, <code>@import</code> it from one of the app's:
      </p>
      <CodeBlock code={localSheetExample} label="CSS" />
      <p>
        Import it by its name, never by a path such as <code>../packages/client</code>. Its images
        and CSS modules cannot be used yet: keep those in the app.
      </p>

      <h2 id="git">Packages from git</h2>
      <p>
        You can use a package straight from its repository, with no npm account and nothing to
        publish. Name the repository, and put a version after <code>git:</code>:
      </p>
      <CodeBlock code={gitPackageJson} label="package.json" />
      <CodeBlock code={gitImport} label="src/main.ts" />
      <p>
        The version is a tag. <code>git:^1.0.0</code> takes the newest that fits, and{" "}
        <code>git:v1.2.0</code> just that one. As with npm, <code>tidy</code> stays on the version it
        locked until you run <code>tidy -u</code>.
      </p>
      <p>
        Private repositories work if <code>git</code> can already fetch them on your machine, by SSH
        key or credential helper. In CI, an entry in <code>~/.netrc</code> is enough.
      </p>

      <h3>Publish your own</h3>
      <p>
        Give the repository a <code>package.json</code> with its address as the name, and push a
        tag such as <code>v1.1.0</code>. That is the release. Apps can take it after a day, or at
        once with <code>udone tidy -u -min-age 0</code>.
      </p>
      <CodeBlock code={gitManifest} label="package.json (the package)" />
      <ul>
        <li>
          Write it in TypeScript, with no build step. udone compiles it for the apps that use it.
        </li>
        <li>
          Add <code>"sideEffects": false</code> if importing a file does nothing by itself. Apps then
          download only the parts they use.
        </li>
        <li>
          Run <code>udone check</code> before you tag. It finds what would break in an app, such as a
          missing file or an undeclared package.
        </li>
        <li>
          Every committed file is part of the package, apart from symbolic links and submodules.
        </li>
      </ul>
      <p>
        One repository can hold several packages. Each is named by its directory, and so are its
        tags:
      </p>
      <CodeBlock code={gitMonorepo} label="A package in a monorepo" />

      <KnownLimits>
        <ul>
          <li>An app has one version of each package.</li>
          <li>Only the public npm registry works, with no sign-in.</li>
          <li>
            Older packages, in CommonJS, need the <code>commonjs</code>{" "}
            <a href="/plugins">plugin</a>.
          </li>
        </ul>
      </KnownLimits>
    </>
  );
}
