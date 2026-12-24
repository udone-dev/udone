# Developing udone

## Requirements

- Go 1.27.5 or later

## Run from source

```sh
go run ./cmd/udone dev examples/react
```

Open `http://127.0.0.1:5199/`; edits under `examples/react/src` apply as you save. `examples/preact` works the same way.

`examples/solid` does too: udone fetches the compiler that Solid publishes the first time, as the release does.

`udone check`, and the type check `udone dev` runs, need `udonels`, which a build from source does not download: build it and name it in `UDONELS`, or build both into one directory (`go build ./cmd/udone && go build ./cmd/udonels`), where udone looks beside itself. Without it, `dev` warns once and serves the app unchecked.

## Test

```sh
go test ./...
golangci-lint run   # CI uses v2.16.0
```

The first run downloads the Solid compiler and a headless browser. Tests that need one are skipped where there is no network.

## Where things are

| Path | Contents |
|---|---|
| `internal/wasm/` | Runs the compiler that Solid publishes, in wazero |
| `internal/solid/` | The Solid compiler as the playground still builds it, from Rust. It is to go (ADR 0019) |
| `cmd/udone/` | The command (Go) |
| `cmd/udone-wasm/` | Browser WASM entrypoint for the playground |
| `internal/` | The steps the commands run: resolving and fetching packages, the import map, `tidy`, `build`, the dev server and HMR, and more |
| `install/` | The installers udone.dev serves |
| `examples/` | Small apps to try it with: `solid`, `react`, `preact` |
| `bench/` | Benchmarks |
| `web/` | udone.dev (`index.html`), docs.udone.dev (`docs.index.html`) and play.udone.dev (`play.index.html`), one app built with udone. `web/cloudflare/` says how each is served |
| `demos/` | The same task app in React, Solid and Preact, shown on udone.dev under `/demo/` |

For docs about unreleased features and publishing the sites, see [AGENTS.md](AGENTS.md).
