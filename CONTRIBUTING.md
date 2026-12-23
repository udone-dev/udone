# Developing udone

## Requirements

- Go 1.27.5 or later
- Rust 1.100 or later with the `wasm32-wasip1` target

On Windows without the MSVC Build Tools, you can build with MinGW `gcc` and the GNU toolchain (`1.100-x86_64-pc-windows-gnu`).

## Run from source

The Solid compiler is Rust, built to WASM. Build it, then run an example app with it:

```sh
rustup toolchain install 1.100 --target wasm32-wasip1
cargo +1.100 build --manifest-path internal/solid/Cargo.toml --release --target wasm32-wasip1
export UDONE_WASM=$PWD/target/wasm32-wasip1/release/udone-solid.wasm

go run ./cmd/udone dev examples/solid
```

Open `http://127.0.0.1:5199/`; edits under `examples/solid/src` apply as you save. `examples/react` and `examples/preact` are the others. A build from source finds the Solid compiler through `UDONE_WASM`; the release has it built in (copy it to `cmd/udone/embed/` to do the same).

`udone check`, and the type check `udone dev` runs, need `udonels`, which a build from source does not download: build it and name it in `UDONELS`, or build both into one directory (`go build ./cmd/udone && go build ./cmd/udonels`), where udone looks beside itself. Without it, `dev` warns once and serves the app unchecked.

## Test

The Go tests load the WASM, so build it first, or download the one CI built:

```sh
gh run download --name udone-solid.wasm --dir target/wasm32-wasip1/release
go test ./...
golangci-lint run   # CI uses v2.16.0
```

The Rust tests run as WASM, with wazero as the runner:

```sh
CARGO_TARGET_WASM32_WASIP1_RUNNER="go run github.com/tetratelabs/wazero/cmd/wazero run" \
  cargo +1.100 test --manifest-path internal/solid/Cargo.toml --target wasm32-wasip1
```

## Where things are

| Path | Contents |
|---|---|
| `internal/solid/` | The Solid compiler (Rust, built to WASM), and npm dependency resolution until it is in Go (#302) |
| `cmd/udone/` | The command (Go). The release builds the WASM into it |
| `cmd/udone-wasm/` | Browser WASM entrypoint for the playground |
| `internal/` | The steps the commands run: resolving and fetching packages, the import map, `tidy`, `build`, the dev server and HMR, and more |
| `install/` | The installers udone.dev serves |
| `examples/` | Small apps to try it with: `solid`, `react`, `preact` |
| `bench/` | Benchmarks |
| `web/` | udone.dev (`index.html`), docs.udone.dev (`docs.index.html`) and play.udone.dev (`play.index.html`), one app built with udone. `web/cloudflare/` says how each is served |
| `demos/` | The same task app in React, Solid and Preact, shown on udone.dev under `/demo/` |

For docs about unreleased features and publishing the sites, see [AGENTS.md](AGENTS.md).
