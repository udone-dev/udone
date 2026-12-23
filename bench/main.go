// Command bench compares ways of driving solid from Go.
package main

import (
	"bufio"
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

const name = "Counter.tsx"

type client struct {
	w io.Writer
	r *bufio.Reader
}

func (c client) transform(source []byte) (string, error) {
	if _, err := fmt.Fprintf(c.w, "%s\t%d\n%s", name, len(source), source); err != nil {
		return "", err
	}
	header, err := c.r.ReadString('\n')
	if err != nil {
		return "", err
	}
	status, size, _ := strings.Cut(strings.TrimSuffix(header, "\n"), "\t")
	n, err := strconv.Atoi(size)
	if err != nil {
		return "", err
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(c.r, body); err != nil {
		return "", err
	}
	if status != "ok" {
		return "", fmt.Errorf("compile: %s", body)
	}
	return string(body), nil
}

func measure(label string, n int, f func() error) {
	times := make([]time.Duration, n)
	for i := range times {
		start := time.Now()
		if err := f(); err != nil {
			fatal(fmt.Errorf("%s: %w", label, err))
		}
		times[i] = time.Since(start)
	}
	slices.Sort(times)
	fmt.Printf("%-34s median %-12v p95 %v\n", label, times[n/2], times[n*95/100])
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

func main() {
	native := flag.String("native", "", "path to the native solid binary")
	wasm := flag.String("wasm", "", "path to solid.wasm")
	input := flag.String("input", "examples/solid/src/Counter.tsx", "source file")
	n := flag.Int("n", 100, "iterations")
	flag.Parse()

	source, err := os.ReadFile(*input)
	if err != nil {
		fatal(err)
	}
	ctx := context.Background()
	fmt.Printf("input %d bytes, %d iterations\n", len(source), *n)

	var output string
	if *native != "" {
		measure("native: one process per file", *n, func() error {
			cmd := exec.Command(*native, "once", name)
			cmd.Stdin = bytes.NewReader(source)
			cmd.Stderr = os.Stderr
			out, err := cmd.Output()
			output = string(out)
			return err
		})

		cmd := exec.Command(*native, "serve")
		stdin, err := cmd.StdinPipe()
		if err != nil {
			fatal(err)
		}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			fatal(err)
		}
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			fatal(err)
		}
		c := client{stdin, bufio.NewReader(stdout)}
		measure("native: long-lived process", *n, func() error {
			output, err = c.transform(source)
			return err
		})
		if err := stdin.Close(); err != nil {
			fatal(err)
		}
		if err := cmd.Wait(); err != nil {
			fatal(err)
		}
	}

	if *wasm != "" {
		binary, err := os.ReadFile(*wasm)
		if err != nil {
			fatal(err)
		}
		runtime := wazero.NewRuntime(ctx)
		defer func() {
			if err := runtime.Close(ctx); err != nil {
				fatal(err)
			}
		}()
		if _, err := wasi_snapshot_preview1.Instantiate(ctx, runtime); err != nil {
			fatal(err)
		}

		start := time.Now()
		module, err := runtime.CompileModule(ctx, binary)
		if err != nil {
			fatal(err)
		}
		fmt.Printf("%-34s %v (%d bytes)\n", "wazero: load module (once)", time.Since(start), len(binary))

		base := wazero.NewModuleConfig().WithName("")

		stdinR, stdinW := io.Pipe()
		stdoutR, stdoutW := io.Pipe()
		done := make(chan error, 1)
		go func() {
			_, err := runtime.InstantiateModule(ctx, module,
				base.WithArgs("solid", "serve").WithStdin(stdinR).WithStdout(stdoutW).WithStderr(os.Stderr))
			stdoutW.CloseWithError(err)
			done <- err
		}()
		c := client{stdinW, bufio.NewReader(stdoutR)}
		var wasmOutput string
		measure("wazero: long-lived instance", *n, func() error {
			wasmOutput, err = c.transform(source)
			return err
		})
		if err := stdinW.Close(); err != nil {
			fatal(err)
		}
		if err := <-done; err != nil {
			fatal(err)
		}
		if output != "" {
			fmt.Println("native and wasm output identical:", output == wasmOutput)
		}
		output = wasmOutput
	}

	// The next link of the chain: esbuild, as a Go library, strips the types.
	var stripped api.TransformResult
	measure("esbuild: strip types (in Go)", *n, func() error {
		stripped = api.Transform(output, api.TransformOptions{Loader: api.LoaderTS, Format: api.FormatESModule})
		if len(stripped.Errors) > 0 {
			return fmt.Errorf("%s", stripped.Errors[0].Text)
		}
		return nil
	})
	fmt.Printf("\n----- final output -----\n%s", stripped.Code)
}
