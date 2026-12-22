// Package browser is the headless browser udone drives: chrome-headless-shell,
// which it fetches into its cache and starts, or the Chromium whose DevTools
// endpoint UDONE_BROWSER names. build renders the pages in it with the
// prerender experiment.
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
	// Notef, unless nil, is told what the user should know: that the
	// browser is being downloaded, or runs without its sandbox.
	Notef func(format string, args ...any)
	// Args are more arguments for chrome-headless-shell. A browser at
	// Endpoint was started by someone else, and takes none.
	Args []string
}

// Launch connects to the browser at o.Endpoint, or, if it is nil, starts
// chrome-headless-shell, fetching it first if the cache lacks it. Stop ends
// what it gives.
func Launch(ctx context.Context, o Options) (*Browser, error) {
	if o.Endpoint != nil {
		return connectBrowser(ctx, o.Endpoint)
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
	extra, why := sandboxArgs(runtime.GOOS)
	if why != "" {
		o.notef("the browser runs without its sandbox: %s", why)
	}
	return startBrowser(ctx, exe, append(extra, o.Args...))
}

func (o Options) notef(format string, args ...any) {
	if o.Notef != nil {
		o.Notef(format, args...)
	}
}
