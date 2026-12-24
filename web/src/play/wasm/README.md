udone.wasm, solid.wasm and wasm_exec.js are made here before
`udone dev web` for the playground, or `udone build web`:

```sh
GOOS=js GOARCH=wasm go build -ldflags="-s -w" -o web/src/play/wasm/udone.wasm ./cmd/udone-wasm
go run ./internal/wasm/forbrowser web/src/play/wasm/solid.wasm
cp "$(go env GOROOT)/lib/wasm/wasm_exec.js" web/src/play/wasm/
```
