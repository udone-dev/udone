// Package browser is the headless browser udone drives: chrome-headless-shell,
// which it fetches into its cache and starts, or the Chromium that
// UDONE_BROWSER names, by its path or its DevTools endpoint, or, for udone
// test -inspect, a Chrome or Edge installed on the machine, in a window. build
// prerenders the pages in it.
package browser

import (
	"context"
	"fmt"
	"net/url"
	"runtime"

	"github.com/foalk-inc/udone/internal/libc"
)

// Options say which browser Launch gives.
type Options struct {
	// Endpoint is the DevTools endpoint of a running browser, as
	// ParseEndpoint reads UDONE_BROWSER. nil: chrome-headless-shell, which
	// is kept in CacheDir.
	Endpoint *url.URL
	// Program, without Endpoint, is the path of the Chromium to start, in
	// place of chrome-headless-shell or, with DevTools, of the one found.
	Program  string
	CacheDir string
	// DevTools, without Endpoint, starts the Chrome or Edge installed on
	// the machine in place of chrome-headless-shell, which has no window,
	// with DevTools open for each page.
	DevTools bool
	// Notef, unless nil, is told what the user should know: that the
	// browser is being downloaded, or runs without its sandbox.
	Notef func(format string, args ...any)
}

// Launch connects to the browser at o.Endpoint, or, if it is nil, starts
// o.Program, or chrome-headless-shell, fetching it first if the cache lacks
// it, or, with o.DevTools, the installed Chrome. Stop ends what it gives.
func Launch(ctx context.Context, o Options) (*Browser, error) {
	if o.Endpoint != nil {
		return connectBrowser(ctx, o.Endpoint)
	}
	if o.DevTools {
		return startDevTools(ctx, o)
	}
	exe := o.Program
	if exe == "" {
		var err error
		if exe, err = fetchShell(ctx, o); err != nil {
			return nil, err
		}
		return startShell(ctx, exe, append([]string{"--headless"}, o.sandboxArgs()...))
	}
	return o.start(ctx, exe, "--headless")
}

// start starts the browser at exe with the arguments args and the sandbox's.
func (o Options) start(ctx context.Context, exe string, args ...string) (*Browser, error) {
	b, err := startBrowser(ctx, exe, append(args, o.sandboxArgs()...))
	if err != nil && o.Program != "" {
		return nil, namedError(o.Program, err)
	}
	return b, err
}

// fixNamed is what to do about a UDONE_BROWSER that is of no use.
const fixNamed = "\nSet UDONE_BROWSER to the full path of a Chromium that starts on this machine, or to the DevTools endpoint of one that runs, or unset it for udone's default browser"

// namedError is the error err of the browser that UDONE_BROWSER, value, names.
func namedError(value string, err error) error {
	return fmt.Errorf("UDONE_BROWSER=%s: %w%s", value, err, fixNamed)
}

// fetchShell is the chrome-headless-shell in o.CacheDir, fetched if it is not
// there.
func fetchShell(ctx context.Context, o Options) (string, error) {
	platform, err := shellPlatform(runtime.GOOS, runtime.GOARCH, libc.Musl(), exists)
	if err != nil {
		return "", err
	}
	s := shell{base: shellBase, version: shellVersion, platform: platform, sha256: shellSHA256[platform]}
	return s.fetch(ctx, o.CacheDir, func() {
		o.notef("downloading chrome-headless-shell %s for %s (about 130 MB, once)", s.version, s.platform)
	})
}

// sandboxArgs are sandboxArgs on this machine, telling why the browser runs
// without its sandbox if it does.
func (o Options) sandboxArgs() []string {
	extra, why := sandboxArgs(runtime.GOOS)
	if why != "" {
		o.notef("the browser runs without its sandbox: %s", why)
	}
	return extra
}

func (o Options) notef(format string, args ...any) {
	if o.Notef != nil {
		o.Notef(format, args...)
	}
}
