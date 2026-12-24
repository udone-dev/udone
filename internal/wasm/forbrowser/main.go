// Command forbrowser downloads the compiler that Solid publishes, of the
// version udone uses, to a file the playground can run.
//
//	go run ./internal/wasm/forbrowser web/src/play/wasm/solid.wasm
package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/foalk-inc/udone/internal/wasm"
)

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "forbrowser:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: forbrowser <file>")
	}
	module, err := wasm.DownloadForBrowser(ctx)
	if err != nil {
		return err
	}
	return os.WriteFile(args[0], module, 0o644)
}
