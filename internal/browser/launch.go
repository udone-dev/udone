// Package browser is the headless browser udone drives: chrome-headless-shell,
// which it fetches into its cache and starts, or the Chromium whose DevTools
// endpoint UDONE_BROWSER names, or, for udone test -inspect, a Chrome or
// Edge installed on the machine, in a window. build renders the pages in it
// with the prerender experiment.
package browser

import (
	"context"
	"net/url"
	"runtime"
)

// Options say which browser Launch gives.
type Options struct {
	// Endpoint is the DevTools endpoint of a running browser, as
	// ParseEndpoint reads UDONE_BROWSER. nil: chrome-headless-shell, which
	// is kept in CacheDir.
	Endpoint *url.URL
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
// chrome-headless-shell, fetching it first if the cache lacks it, or, with
// o.DevTools, the installed Chrome. Stop ends what it gives.
func Launch(ctx context.Context, o Options) (*Browser, error) {
	if o.Endpoint != nil {
		return connectBrowser(ctx, o.Endpoint)
	}
	if o.DevTools {
		return startDevTools(ctx, o)
	}
	platform, err := shellPlatform(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return nil, err
	}
	s := shell{base: shellBase, version: shellVersion, platform: platform, sha256: shellSHA256[platform]}
	exe, err := s.fetch(ctx, o.CacheDir, func() {
		o.notef("downloading chrome-headless-shell %s for %s (about 130 MB, once)", s.version, s.platform)
	})
	if err != nil {
		return nil, err
	}
	return startBrowser(ctx, exe, append([]string{"--headless"}, o.sandboxArgs()...))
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
