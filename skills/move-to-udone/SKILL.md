---
name: move-to-udone
description: Move a Vite app (or a Deno + Vite app) to udone, the frontend toolchain without Node.js or node_modules. Use when asked to migrate, port or switch an app from Vite to udone, to try udone on an existing app, or to find out what keeps an app from moving. Reads vite.config.*, package.json, deno.json, tsconfig*.json and index.html, writes what udone needs, and reports what cannot move, with the reason.
---

# Move an app to udone

udone runs a Vite app's `index.html` and `src` as they are. What it needs
besides is a few lines of `package.json` and a marker in `index.html`; `udone
tidy`, `dev` and `build` name each one that is missing. This skill covers what
their errors do not: what `vite.config.*` and `deno.json` say, which udone
reads neither of.

Work on a branch. Keep Vite working until udone's build runs the app as well,
then remove it in its own change.

## 1. Read the app

Read these before changing anything, and list what each says:

- `vite.config.*`: `plugins`, `define`, `server.proxy`, `resolve.alias`,
  `resolve.dedupe`, `base`, `build.*`, `envPrefix`.
- `package.json`: dependencies, scripts.
- `deno.json` / `deno.jsonc`, if the app runs Vite through Deno: `imports`
  (`npm:`, `jsr:`, relative paths) and `tasks`.
- `tsconfig.json` and what it `extends` or `references`: `paths` (aliases such as `@/`).
- `index.html`: module scripts, links to `/…` files.
- `public/`, and files below `src` named `*_test.*`, `*.test.*`, `*.spec.*`.
- Imports in `src` of things Vite makes up: `virtual:…`, `?raw`, `?url`,
  `?worker`, `import.meta.glob`, and bare names that are not packages.

## 2. Map each finding

| In the Vite app | In udone |
|---|---|
| `@vitejs/plugin-react` | plugins `react` and `commonjs`; add `react-refresh` for Fast Refresh |
| `vite-plugin-solid`, `@solidjs/vite-plugin` | plugin `solid`; udone compiles Solid 2 only, so an app on Solid 1 moves to Solid 2 first |
| `@preact/preset-vite` | plugin `preact`; add `preact-compat` if the app imports `react` |
| `@tailwindcss/vite` | plugin `tailwind` |
| `@deno/vite-plugin` | nothing: move `deno.json`'s `imports` into `package.json` (below) |
| `import.meta.env` | built in from udone 0.6.1 (plugin `vite-env` before); only `VITE_` variables, as in Vite |
| `import.meta.glob(…, { eager: true })` | built in from udone 0.6.1 (plugin `vite-glob` before), with `query: "?raw"`, `"?url"` or none; patterns from `./`, `../`, `/` or `@/`. A lazy glob (no `eager: true`) is not supported: make it eager, or stop and report it |
| `define: { __X__: … }` | a `VITE_X` variable read as `import.meta.env.VITE_X`, set in the environment of `build` (CI) and `.env` files; or, for a value that never changes, an export of a module such as `src/config.ts` |
| `server.proxy: { "/api": target }` or `{ target, changeOrigin }` | `"udone": { "proxy": { "/api": "http://127.0.0.1:8080" } }`; Vite's object form (`target`, `changeOrigin`, `ws`) can be pasted as it is. A value `"$NAME"` reads the origin from the environment, and leaves the prefix out while it is unset |
| `server.proxy` with `rewrite`, or a target with a path | not supported: serve the backend at the same paths, or stop and report it |
| `resolve.alias`, tsconfig `paths` | `@/` works as it is: it is always `src/`, with nothing to declare. Rewrite any other alias (`~/`, `#lib/`) as `#/…` with the file's extension, and add `"imports": { "#/*": "./src/*" }` to `package.json`; `tidy` names each import that still uses one. udone reads no `tsconfig.json` |
| `resolve.dedupe` | nothing: udone allows one version of each package |
| `public/` | none. Move each file beside the module that uses it, and import it (`import logo from "./logo.svg"`) or name it with `new URL("./logo.svg", import.meta.url)`. Only files a browser or crawler asks for by a fixed URL (`favicon.ico`, `robots.txt`, `.well-known/`) go beside `index.html`; any other file there, such as `manifest.webmanifest` or a sitemap, must be named by `index.html` (`<link rel="manifest">`) or by `robots.txt` (`Sitemap:`) |
| tests beside modules | stay: udone leaves them out of `dist` and `dev`, and `tidy` does not read their imports. Run them as before; declare the npm packages only tests import in `devDependencies` (`"@testing-library/react": "^16"`), so `udone check` finds their types |
| `base` | `udone build -base /app/` (udone 0.7.0 on), or nothing for `/`; `-base ./` for Vite's relative `base: "./"`. `import.meta.env.BASE_URL` is the base, as in Vite |
| `build.rollupOptions`, `manualChunks`, `build.target` | nothing to move; `udone check -browsers` says which browsers the app needs |
| a Vite plugin of the app's own | see step 3 |

`deno.json` `imports`, into `package.json`:

| `deno.json` | `package.json` `dependencies` |
|---|---|
| `"x": "npm:x@^1.2"` | `"x": "^1.2"` |
| `"@scope/x": "jsr:@scope/x@^0.3"` | `"@scope/x": "jsr:^0.3"` |
| test-only `npm:` imports | `devDependencies`, as above; keep them in `deno.json` while the tests run under Deno |

A path to code outside the app's directory does not move: report it (step 5).

## 3. Plugins of the app's own

udone runs no plugin code. For each plugin, find what it does and move that
work, in this order of preference:

1. **It works around the toolchain** (dedupes a package, mutes a log line,
   fixes a Deno resolution): delete it, then check that the problem it
   solved does not come back.
2. **It makes files from other files at build time** (pages from Markdown,
   a sitemap, icons): a script that writes them beside the module that imports them, or, for
   files asked for by a fixed URL, beside `index.html` (or into `dist` after
   `udone build`), run by the same task that builds. Keep its
   tests.
3. **It provides a virtual module** (`virtual:…`): a script that writes a real
   module below `src`, committed or written before `dev` and `build`.
4. **It adds dev-server middleware**: move it to the backend, reached through
   `proxy`.
5. **Anything else**: stop and report it, with what the plugin does. Do not
   imitate it inside the app's code.

## 4. Write and run

1. `package.json`: the dependencies from step 2, and
   `"udone": { "plugins": [ … ], "proxy": { … } }`.
2. `index.html`: add `<!-- importmap -->` in `<head>`, before any module
   script.
3. `udone tidy`: it resolves, writes `js.lock` and `js.importmap.json`, and
   names what is missing. Repeat until it passes. It names Vite's own
   packages: leave them while Vite still builds the app. Run it before you
   delete `package-lock.json` or `pnpm-lock.yaml`: from udone 0.9.0 it keeps
   their versions.
4. `udone check`: type errors, as `go vet` reports them.
5. `udone build`, then serve `dist` and load the page in a browser: no errors
   in the console, and the pages look as Vite's build does.
6. `udone dev`: load the page, edit a component, see it update.
7. Point the app's tasks, CI and Dockerfile at `udone build` and `udone dev`.
   udone is one binary: no `npm install`, no `node_modules` in the image.

Compare with Vite's build, on the same commit:

- build time (`udone build` against `vite build`);
- the page's requests and transferred bytes on its first load, over a slow
  network.

Report both, whichever way they go.

## 5. What does not move

Stop and report these, naming the file and the reason; do not work around
them:

- Server-side rendering, React Server Components, Server Functions.
- Two versions of one package.
- A package that must run its install script.
- Node's built-in modules imported by browser code.
- Code the app imports from outside its own directory, such as a relative
  path in `deno.json`'s `imports`.
- `Deno.*` in tests: `udone check` does not know Deno's types, so it reports
  them; the tests still run under `deno test`.

udone's pages on what it does and does not do: https://docs.udone.dev/scope
and https://docs.udone.dev/plugins.
