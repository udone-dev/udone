package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
)

// runFmt runs udone fmt: udonels fmt, which formats the app's TypeScript and
// JavaScript as gofmt formats Go, with udone fmt's arguments. It needs
// nothing of the app but its files, so it fetches no package.
func runFmt(ctx context.Context, cfg config) error {
	ls, err := udonels(ctx, cfg.cache)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, ls, append([]string{"fmt"}, cfg.fmtArgs...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err = cmd.Run()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() > 0 {
		return errUdonelsFailed // it has said what differs, or why it failed
	}
	return err
}
