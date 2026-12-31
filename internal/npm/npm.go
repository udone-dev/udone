// Package npm resolves npm packages against js.lock and the registry, and
// fetches their verified archives, without Node or node_modules.
package npm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/foalk-inc/udone/internal/files"
	"github.com/foalk-inc/udone/internal/ghpkg"
	"github.com/foalk-inc/udone/internal/offline"
)

// Registries are where packages are resolved and fetched from, each URL
// ending in "/".
type Registries struct {
	NPM string // every package but JSR's
	// JSR is JSR's npm-compatible registry, of the packages named jsrScope.
	JSR string
}

// Public are the public registries.
var Public = Registries{NPM: "https://registry.npmjs.org/", JSR: "https://npm.jsr.io/"}

// jsrScope is the scope JSR's registry publishes its packages under.
const jsrScope = "@jsr/"

// of is the registry of the package name.
func (r Registries) of(name string) string {
	if strings.HasPrefix(name, jsrScope) {
		return r.JSR
	}
	return r.NPM
}

// OfJSR reports whether p is a package of JSR's registry, which CDNs such as
// jsDelivr do not serve.
func OfJSR(p Package) bool {
	return strings.HasPrefix(p.Name, jsrScope)
}

// VersionedFile is file, a path of a tree of packages, as js.importmap.json
// names it: name@version/path, of the package of the longest name that
// holds it. It is false when none of packages does.
func VersionedFile(packages []Package, file string) (string, bool) {
	var best Package
	var bestRest string
	for _, p := range packages {
		if rest, ok := strings.CutPrefix(file, p.Name+"/"); ok && len(p.Name) > len(best.Name) {
			best, bestRest = p, rest
		}
	}
	if best.Name == "" {
		return "", false
	}
	return best.Name + "@" + best.Version + "/" + bestRest, true
}

// GitDist locates a package fetched from a git repository.
type GitDist struct {
	Repo   string `json:"repo"`
	Subdir string `json:"subdir,omitempty"`
	Commit string `json:"commit"`
	Ref    string `json:"ref,omitempty"`
}

// Package is one resolved package version.
type Package struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Dist    struct {
		Tarball   string `json:"tarball"`
		Integrity string `json:"integrity"`
	} `json:"dist"`
	Git *GitDist `json:"git,omitempty"`
	// Scripts is that the package has an install script, which udone does
	// not run, as js.lock marks it.
	Scripts bool `json:"scripts,omitempty"`
}

// Client talks to the registries.
type Client struct {
	registries Registries
	minAge     time.Duration // versions published more recently are ignored
	http       *http.Client
	log        *slog.Logger
	// unpacking is held by Fetch and FetchTypes: dev may call them from two
	// goroutines at once, which would unpack into one directory.
	unpacking sync.Mutex
	// solid compiles the TSX of Solid packages from git; nil until
	// UseSolidCompiler.
	solid ghpkg.Compiler
	// git resolves dependencies on git hosts; nil until EnableGit.
	git *ghpkg.Source
	// archives are those of git hosts fetched by Resolve, by hash, for Fetch.
	archives   map[string][]byte
	archivesMu sync.Mutex
	warned     map[string]bool // what Resolve has warned of
}

// NewClient returns a client for registries that ignores versions younger than
// minAge; 0 allows any.
func NewClient(registries Registries, minAge time.Duration, log *slog.Logger) *Client {
	return &Client{registries: registries, minAge: minAge, http: &http.Client{Timeout: 2 * time.Minute}, log: log, warned: map[string]bool{}}
}

// Resolve returns the packages that satisfy reqs ("name@range") and the
// js.lock content for them. The registry is only contacted when lock does not
// already satisfy reqs; frozen forbids that. A requirement on a git host,
// "github.com/owner/repo@git:v1.2.0", is resolved from that host's tags.
func (c *Client) Resolve(ctx context.Context, reqs []string, lock []byte, frozen bool) ([]Package, []byte, error) {
	gitReqs, npmReqs := splitGitReqs(reqs)
	npmLock, locked, err := splitLock(lock)
	if err != nil {
		return nil, nil, err
	}
	if len(gitReqs) == 0 && locked == nil {
		return c.resolveNPM(ctx, reqs, lock, frozen)
	}
	gitPackages, section, own, err := c.resolveGit(ctx, gitReqs, locked, frozen)
	if err != nil {
		return nil, nil, err
	}
	npmReqs = slices.Compact(slices.Sorted(slices.Values(append(npmReqs, own...))))
	var packages []Package
	written := []byte(emptyLock)
	if len(npmReqs) > 0 || (frozen && npmLock != nil) {
		if packages, written, err = c.resolveNPM(ctx, npmReqs, npmLock, frozen); err != nil {
			return nil, nil, err
		}
	}
	joined, err := joinLock(written, section)
	if err != nil {
		return nil, nil, err
	}
	return append(packages, gitPackages...), joined, nil
}

func (c *Client) resolveNPM(ctx context.Context, reqs []string, lock []byte, frozen bool) ([]Package, []byte, error) {
	if lock == nil {
		if frozen {
			return nil, nil, errors.New("js.lock is missing; run udone tidy")
		}
		return c.resolveNew(ctx, reqs, nil)
	}
	packages, written, err := readLock(reqs, lock, c.registries.JSR, frozen)
	if err == nil {
		c.log.Info("resolved", "packages", len(packages), "documents", 0)
		return packages, written, nil
	}
	if frozen {
		return nil, nil, err
	}
	return c.resolveNew(ctx, reqs, lock)
}

// UnknownPackageError is that the npm registry has no package by Name.
type UnknownPackageError struct {
	Name string
	err  error
}

// Error says too, of a scoped package, how to declare it if it is one of JSR.
func (e *UnknownPackageError) Error() string {
	message := fmt.Sprintf("npm has no package %s: %v", e.Name, e.err)
	if strings.HasPrefix(e.Name, "@") {
		message += fmt.Sprintf(` (if %s is a package of JSR, declare it in package.json as "%s": "jsr:<range>")`, e.Name, e.Name)
	}
	return message
}

func (e *UnknownPackageError) Unwrap() error { return e.err }

// notOnNPM makes err, of asking for name, an UnknownPackageError if it is that
// the npm registry does not have it.
func notOnNPM(name string, err error) error {
	var status statusError
	if !errors.As(err, &status) || status != http.StatusNotFound || strings.HasPrefix(name, jsrScope) {
		return err
	}
	return &UnknownPackageError{Name: name, err: err}
}

// statusError is a response's status that asking again does not change.
type statusError int

func (s statusError) Error() string {
	return fmt.Sprintf("%d %s", int(s), http.StatusText(int(s)))
}

// keep writes data to name, for a later command. Failing only makes that
// command slower, so it is not reported.
func keep(name string, data []byte) {
	if os.MkdirAll(filepath.Dir(name), 0o755) == nil {
		_, _ = files.Replace(name, data) // not actionable: see above
	}
}

// get retries what may succeed when asked again: network errors, 5xx and 429.
func (c *Client) get(ctx context.Context, url, accept string) ([]byte, error) {
	var last error
	for attempt := range 5 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Duration(attempt) * time.Second):
		}
		body, status, err := c.getOnce(ctx, url, accept)
		if err == nil && status == http.StatusOK {
			return body, nil
		}
		if errors.Is(err, offline.Err) {
			return nil, err // asking again gives the same answer
		}
		if err != nil {
			last = unreached(url, err)
			continue
		}
		last = fmt.Errorf("GET %s: %w", url, statusError(status))
		if status >= 400 && status < 500 && status != http.StatusTooManyRequests {
			return nil, last // asking again gives the same answer
		}
	}
	return nil, last
}

// unreached is err, of a request for address that got no whole answer.
func unreached(address string, err error) error {
	if e, ok := errors.AsType[*url.Error](err); ok {
		err = e.Err // it names the address too
	}
	return fmt.Errorf("cannot get %s; check the network connection, and HTTPS_PROXY if there is a proxy: %w", address, err)
}

func (c *Client) getOnce(ctx context.Context, url, accept string) (body []byte, status int, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", accept)
	res, err := c.http.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer func() {
		if closeErr := res.Body.Close(); err == nil {
			err = closeErr
		}
	}()
	body, err = io.ReadAll(res.Body)
	return body, res.StatusCode, err
}
