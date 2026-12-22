// Package npm resolves npm packages against js.lock and the registry, and
// fetches their verified archives, without Node or node_modules.
package npm

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
}

// resolver answers one JSON request; quick says that it holds no
// packuments, so that little of the resolver runs.
type resolver interface {
	Resolve(ctx context.Context, request []byte, quick bool) ([]byte, error)
}

// named is a resolver whose answers depend only on the request and on what ID
// returns.
type named interface {
	ID() string
}

// Client talks to the registries.
type Client struct {
	registries Registries
	resolver   resolver
	minAge     time.Duration // versions published more recently are ignored
	kept       string        // where Resolve keeps what a frozen lock resolves to; "" keeps nothing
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
}

// NewClient returns a client for registries that resolves with r and ignores
// versions younger than minAge; 0 allows any. If r has an ID method and kept
// is not empty, what a frozen lock resolves to is kept there, so that the next
// command with the same lock need not run r.
func NewClient(registries Registries, r resolver, minAge time.Duration, kept string, log *slog.Logger) *Client {
	return &Client{
		registries: registries, resolver: r, minAge: minAge, kept: kept,
		http: &http.Client{Timeout: 2 * time.Minute}, log: log,
	}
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
	if frozen && lock != nil {
		if packages, written, ok := lockAnswer(reqs, lock, c.registries.JSR); ok {
			c.log.Info("resolved", "packages", len(packages), "rounds", 0, "documents", 0)
			return packages, written, nil
		}
	}
	if reqs == nil {
		reqs = []string{} // no dependencies: the resolver expects a list, not null
	}
	input := map[string]any{
		"reqs": reqs, "frozen": frozen,
		// js.lock records the tarball of each package of JSR's registry.
		"registries": map[string]string{strings.TrimSuffix(jsrScope, "/"): c.registries.JSR},
	}
	if lock != nil {
		input["lock"] = string(lock)
	}
	accept := "application/vnd.npm.install-v1+json"
	if c.minAge > 0 {
		input["publishedBefore"] = time.Now().Add(-c.minAge).UTC().Format(time.RFC3339)
		accept = "application/json" // only the full document has publish times
	}
	kept := c.keptPath(reqs, lock, frozen)
	if kept != "" {
		if response, err := os.ReadFile(kept); err == nil {
			var result resolution
			if err := json.Unmarshal(response, &result); err == nil && len(result.Missing) == 0 {
				c.log.Info("resolved", "packages", len(result.Packages), "rounds", 0, "documents", 0)
				return result.Packages, []byte(result.Lock), nil
			}
		}
	}
	packuments := map[string]json.RawMessage{}
	for round := 1; ; round++ {
		input["packuments"] = packuments
		request, err := json.Marshal(input)
		if err != nil {
			return nil, nil, err
		}
		response, err := c.resolver.Resolve(ctx, request, len(packuments) == 0)
		if err != nil {
			return nil, nil, err
		}
		var result resolution
		if err := json.Unmarshal(response, &result); err != nil {
			return nil, nil, err
		}
		if len(result.Missing) == 0 {
			c.log.Info("resolved", "packages", len(result.Packages), "rounds", round, "documents", len(packuments))
			if kept != "" {
				keep(kept, response)
			}
			return result.Packages, []byte(result.Lock), nil
		}
		for _, name := range result.Missing {
			if _, ok := packuments[name]; ok {
				return nil, nil, fmt.Errorf("resolver asked for %s twice", name)
			}
			body, err := c.get(ctx, c.registries.of(name)+url.PathEscape(name), accept)
			if err != nil {
				return nil, nil, notOnNPM(name, err)
			}
			packuments[name] = body
		}
	}
}

// notOnNPM says, of a scoped package that the npm registry does not have, how
// to declare it if it is a package of JSR.
func notOnNPM(name string, err error) error {
	var status statusError
	if !errors.As(err, &status) || status != http.StatusNotFound || !strings.HasPrefix(name, "@") || strings.HasPrefix(name, jsrScope) {
		return err
	}
	return fmt.Errorf(`%w (if %s is a package of JSR, declare it in package.json as "%s": "jsr:<range>")`, err, name, name)
}

// statusError is a response's status that asking again does not change.
type statusError int

func (s statusError) Error() string {
	return fmt.Sprintf("%d %s", int(s), http.StatusText(int(s)))
}

// resolution is the resolver's answer.
type resolution struct {
	Missing  []string  `json:"missing"`
	Packages []Package `json:"packages"`
	Lock     string    `json:"lock"`
}

// keptPath is where Resolve keeps what resolving reqs with lock gives, or ""
// if it keeps nothing. Only a frozen lock is kept: the resolver then answers
// from the lock alone, so the answer depends on nothing else, not even the
// time, which bounds a resolution that asks the registry.
func (c *Client) keptPath(reqs []string, lock []byte, frozen bool) string {
	r, ok := c.resolver.(named)
	if !ok || !frozen || lock == nil || c.kept == "" {
		return ""
	}
	key := sha256.New()
	key.Write([]byte(r.ID() + "\x00" + strings.Join(reqs, "\x00") + "\x00\x00"))
	key.Write(lock)
	return filepath.Join(c.kept, hex.EncodeToString(key.Sum(nil))+".json")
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
			last = fmt.Errorf("GET %s: %w", url, err)
			continue
		}
		last = fmt.Errorf("GET %s: %w", url, statusError(status))
		if status >= 400 && status < 500 && status != http.StatusTooManyRequests {
			return nil, last // asking again gives the same answer
		}
	}
	return nil, last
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
