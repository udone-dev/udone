<p align="center">
  <a href="https://udone.dev"><img src="web/src/brand/logo.svg" alt="udone" width="300"></a>
</p>

<p align="center"><strong>Instant web apps. Just add code.</strong></p>

<p align="center">
  <a href="https://github.com/udone-dev/udone/actions/workflows/ci.yml"><img src="https://github.com/udone-dev/udone/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
  <a href="https://github.com/udone-dev/udone/releases/latest"><img src="https://img.shields.io/github/v/release/udone-dev/udone" alt="Latest release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/udone-dev/udone" alt="MIT license"></a>
</p>

udone is a frontend toolchain without Node.js or `node_modules`, built on what browsers already provide: native ES modules and import maps. It is one binary that builds [React](https://react.dev/), [Preact](https://preactjs.com/) and [Solid](https://www.solidjs.com/) 2.0 apps, with the Solid compiler built in.

> **Versioning.** udone follows semantic versioning: while it is 0.x, a change that breaks commands, flags or file formats raises the minor version.

## Install

```sh
curl -fsSL https://udone.dev/install.sh | sh        # macOS, Linux
irm https://udone.dev/install.ps1 | iex             # Windows (PowerShell)
```

The installer puts the binary from the [latest release](https://github.com/udone-dev/udone/releases/latest) in `~/.udone/bin`, after checking it against the release's `SHA256SUMS`. `udone upgrade` updates it later.

## Quick start

```sh
udone new my-app        # -template react (default), preact, solid, lit or vanilla
cd my-app
udone dev               # http://127.0.0.1:5199/, edits apply as you save
udone build             # static files in dist/
udone check             # type errors; -baseline widely also reports newer web features
```

`udone tidy` makes `package.json` and `js.lock` match what `src` imports.

## Docker

Build your site from `ghcr.io/udone-dev/udone`, with no Node.js image and no `npm ci` in your Dockerfile. For a small React app, the build stage downloads 15 MB, not 95 MB: [the Dockerfile, and how it was measured](https://docs.udone.dev/docker).

## Learn more

- Docs: [docs.udone.dev](https://docs.udone.dev)
- Try it in the browser: [play.udone.dev](https://play.udone.dev)
- Roadmap: [udone.dev/milestones](https://udone.dev/milestones)
- Who uses udone: [ADOPTERS.md](ADOPTERS.md)
- Chat and questions: [Discord](https://discord.gg/Wzc9tfnwZ6). Bugs go in issues, and decisions are made in Discussions.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) to build, run and test udone from source. To report a vulnerability, see [SECURITY.md](SECURITY.md).

## License

[MIT](LICENSE)
