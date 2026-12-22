package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"text/tabwriter"
)

// tool is one of udone's tools: a program apart from udone's own commands,
// run as udone tool NAME, as go tool runs vet. Each is udone-dev's and goes
// with this release; udone runs no other.
type tool struct {
	name, summary string
	// udonels is the udonels command that is the tool, for a tool in udonels.
	udonels string
}

// tools are udone's tools.
var tools = []tool{
	{name: "fmt", summary: "format the app's TypeScript and JavaScript, as gofmt formats Go (-check: list what differs, and fail)", udonels: "fmt"},
}

// runTool runs udone tool: with no name, it lists the tools; with one, it
// runs that tool with the arguments after it.
func runTool(ctx context.Context, cfg config, stdout, stderr io.Writer) error {
	if len(cfg.toolArgs) == 0 {
		return listTools(stdout)
	}
	name, args := cfg.toolArgs[0], cfg.toolArgs[1:]
	var found *tool
	for i := range tools {
		if tools[i].name == name {
			found = &tools[i]
		}
	}
	if found == nil {
		var b strings.Builder
		_ = listTools(&b) // a strings.Builder does not fail
		return fmt.Errorf("no tool %q; udone's tools are:\n%s", name, strings.TrimRight(b.String(), "\n"))
	}
	ls, err := udonels(ctx, cfg.cache)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, ls, append([]string{found.udonels}, args...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, stdout, stderr
	err = cmd.Run()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() > 0 {
		return errUdonelsFailed // the tool has said what it found, or why it failed
	}
	return err
}

func listTools(w io.Writer) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, t := range tools {
		if _, err := fmt.Fprintf(tw, "  %s\t%s\n", t.name, t.summary); err != nil {
			return err
		}
	}
	return tw.Flush()
}
