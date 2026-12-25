package npm

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/foalk-inc/udone/internal/ghpkg"
)

// Dependencies on git repositories ("github.com/owner/repo": "git:^1.2.0")
// are an experiment: the client resolves them only once EnableGit gave it a
// source. They are kept in js.lock beside the npm packages, in a "git" section
// that readLock does not read: it is cut off before and put back after.

// gitEntry is one dependency in js.lock's "git" section, keyed by the
// requirement as package.json has it ("github.com/owner/repo@git:^1.2.0").
// Nothing in it is GitHub's: another host's entry has the same fields.
type gitEntry struct {
	Version string `json:"version"`
	Repo    string `json:"repo"` // the git URL the tags were listed and packfiles fetched from
	Subdir  string `json:"subdir,omitempty"`
	Tag     string `json:"tag"`
	Commit  string `json:"commit"`
	// Ref is the advertised ref SHA when it differs from Commit (an annotated
	// tag object), so strict git hosts accept want <ref> in git-upload-pack.
	Ref string `json:"ref,omitempty"`
	// Hash is the h1 hash of the extracted files, checked at every fetch.
	Hash string `json:"hash"`
	// Dependencies are the package's own, from its package.json, resolved
	// with the app's npm packages.
	Dependencies map[string]string `json:"dependencies,omitempty"`
}

// EnableGit lets the client resolve dependencies on git hosts through s.
func (c *Client) EnableGit(s *ghpkg.Source) { c.git = s }

// UseSolidCompiler has the client compile the TSX of Solid packages from git
// with solid when it unpacks them.
func (c *Client) UseSolidCompiler(solid ghpkg.Compiler) { c.solid = solid }

// gitMarker starts the git section, which udone writes last.
const gitMarker = ",\n  \"git\": "

// emptyLock is the lock of no requirements.
const emptyLock = "{\n  \"version\": \"5\"\n}\n"

// splitGitReqs separates the requirements on git hosts from npm's.
func splitGitReqs(reqs []string) (git, rest []string) {
	for _, req := range reqs {
		if _, spec, ok := splitNameAt(req); ok && ghpkg.IsSpec(spec) {
			git = append(git, req)
		} else {
			rest = append(rest, req)
		}
	}
	return git, rest
}

// splitLock separates js.lock's git section from the rest, which is
// npm's.
func splitLock(lock []byte) (npmLock []byte, git map[string]gitEntry, err error) {
	if lock == nil {
		return nil, nil, nil
	}
	text := strings.ReplaceAll(string(lock), "\r\n", "\n")
	if !strings.Contains(text, `"git"`) {
		return lock, nil, nil
	}
	var sections map[string]json.RawMessage
	if err := json.Unmarshal([]byte(text), &sections); err != nil {
		return nil, nil, fmt.Errorf("js.lock: %w", err)
	}
	section, ok := sections["git"]
	if !ok {
		return lock, nil, nil
	}
	if err := json.Unmarshal(section, &git); err != nil {
		return nil, nil, fmt.Errorf("js.lock: %w", err)
	}
	if i := strings.Index(text, gitMarker); i >= 0 {
		return []byte(text[:i] + "\n}\n"), git, nil
	}
	delete(sections, "git") // an editor reformatted it
	npmLock, err = json.Marshal(sections)
	return npmLock, git, err
}

// joinLock puts the git section back, last.
func joinLock(npmLock []byte, git map[string]gitEntry) ([]byte, error) {
	if len(git) == 0 {
		return npmLock, nil
	}
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false) // ">=" in a range stays readable
	e.SetIndent("  ", "  ")
	if err := e.Encode(git); err != nil {
		return nil, err
	}
	text := strings.TrimSuffix(string(npmLock), "\n}\n")
	return []byte(text + gitMarker + strings.TrimSuffix(b.String(), "\n") + "\n}\n"), nil
}

// resolveGit resolves the requirements on git hosts, from locked where it has
// them; frozen forbids anything else. It returns their packages, the lock's
// git section and the npm requirements of their own.
func (c *Client) resolveGit(ctx context.Context, reqs []string, locked map[string]gitEntry, frozen bool) ([]Package, map[string]gitEntry, []string, error) {
	if frozen {
		for _, key := range slices.Sorted(maps.Keys(locked)) {
			if !slices.Contains(reqs, key) {
				return nil, nil, nil, fmt.Errorf("js.lock has %s, which package.json does not: run udone tidy", key)
			}
		}
	}
	section := map[string]gitEntry{}
	tags := map[string]map[string]ghpkg.TagRef{} // by repository, listed once
	var packages []Package
	var npmReqs []string
	for _, req := range reqs {
		name, text, _ := splitNameAt(req)
		entry, ok := locked[req]
		if !ok && frozen {
			return nil, nil, nil, fmt.Errorf("js.lock has no %s: run udone tidy", req)
		}
		if !ok {
			if c.git == nil {
				return nil, nil, nil, fmt.Errorf("%s: this client resolves no dependencies on git hosts: EnableGit gives it a source", req)
			}
			var err error
			entry, err = c.lockGit(ctx, name, text, tags)
			if err != nil {
				return nil, nil, nil, err
			}
			c.log.Info("resolved", "package", req, "tag", entry.Tag, "commit", entry.Commit)
		}
		section[req] = entry
		var p Package
		p.ID, p.Name, p.Version = name+"@"+entry.Version, name, entry.Version
		p.Dist.Integrity = entry.Hash
		p.Git = &GitDist{Repo: entry.Repo, Subdir: entry.Subdir, Commit: entry.Commit, Ref: entry.Ref}
		packages = append(packages, p)
		for _, dep := range slices.Sorted(maps.Keys(entry.Dependencies)) {
			if ghpkg.IsSpec(entry.Dependencies[dep]) {
				return nil, nil, nil, fmt.Errorf("%s depends on %s from a git host, which this experiment does not follow", req, dep)
			}
			npmReqs = append(npmReqs, dep+"@"+entry.Dependencies[dep])
		}
	}
	return packages, section, npmReqs, nil
}

// lockGit finds the tag text asks for, fetches the files at its commit and
// makes their entry.
func (c *Client) lockGit(ctx context.Context, name, text string, tags map[string]map[string]ghpkg.TagRef) (gitEntry, error) {
	spec, err := ghpkg.ParseSpec(name, text)
	if err != nil {
		return gitEntry{}, err
	}
	repo, subdir, repoTags, err := c.git.Discover(ctx, spec, tags)
	if err != nil {
		return gitEntry{}, err
	}
	picked, err := c.pickReleased(ctx, spec, repo, subdir, repoTags)
	if err != nil {
		return gitEntry{}, err
	}
	tag, ref, version, sum := picked.tag, picked.ref, picked.version, picked.sum
	var m struct {
		Name         string            `json:"name"`
		Version      string            `json:"version"`
		Dependencies map[string]string `json:"dependencies"`
	}
	if err := json.Unmarshal(picked.manifest, &m); err != nil {
		return gitEntry{}, fmt.Errorf("%s: package.json: %w", spec.CanonicalName(), err)
	}
	if m.Name != name {
		return gitEntry{}, fmt.Errorf("%s: package.json declares \"name\": %q, want %q", name, m.Name, name)
	}
	if m.Version != "" && m.Version != version {
		c.log.Warn("package.json's version is not the tag's; the tag is the version", "package", spec.CanonicalName(), "version", m.Version, "tag", tag)
	}
	c.keepArchive(sum, picked.pack)
	entryRef := ""
	if ref.RefSHA != ref.CommitSHA {
		entryRef = ref.RefSHA
	}
	return gitEntry{
		Version: version, Repo: repo, Subdir: subdir, Tag: tag, Commit: ref.CommitSHA, Ref: entryRef, Hash: sum,
		Dependencies: m.Dependencies,
	}, nil
}

// maxYoungTags is how many tags too new for minAge pickReleased fetches and
// passes over before it gives up.
const maxYoungTags = 4

// pickedTag is the tag pickReleased picked, with its pack and what Hash
// read of it.
type pickedTag struct {
	tag, version string
	ref          ghpkg.TagRef
	pack         []byte
	sum          string
	manifest     []byte
}

// pickReleased picks the tag spec asks for among tags, as Spec.Pick does,
// but for tags made less than minAge ago, and fetches and hashes its pack.
// A tag's age is only known from its pack, so each one too new costs a
// fetch.
func (c *Client) pickReleased(ctx context.Context, spec ghpkg.Spec, repo, subdir string, tags map[string]ghpkg.TagRef) (pickedTag, error) {
	var young []string
	for {
		tag, ref, version, err := spec.Pick(tags, subdir)
		if err != nil {
			if len(young) > 0 {
				return pickedTag{}, fmt.Errorf("%w, but for %s, made less than -min-age %s ago; run with -min-age 0 to take them", err, strings.Join(young, ", "), c.minAge)
			}
			return pickedTag{}, err
		}
		pack, err := c.git.FetchPack(ctx, repo, ref.RefSHA)
		if err != nil {
			return pickedTag{}, err
		}
		sum, manifest, made, err := ghpkg.Hash(pack, ref.RefSHA, ref.CommitSHA, subdir)
		if err != nil {
			return pickedTag{}, fmt.Errorf("%s: %w", spec.CanonicalName(), err)
		}
		if c.minAge <= 0 || time.Since(made) >= c.minAge {
			return pickedTag{tag: tag, version: version, ref: ref, pack: pack, sum: sum, manifest: manifest}, nil
		}
		young = append(young, tag)
		if spec.Tag != "" || len(young) == maxYoungTags {
			return pickedTag{}, fmt.Errorf("%s: %s made less than -min-age %s ago; run with -min-age 0 to take them", spec.CanonicalName(), strings.Join(young, ", "), c.minAge)
		}
		if len(young) == 1 {
			tags = maps.Clone(tags) // the caller's map lists the repository's tags for others too
		}
		delete(tags, tag)
	}
}

// keepArchive holds an archive tidy fetched, so that Fetch, in the same
// command, need not fetch it again.
func (c *Client) keepArchive(sum string, archive []byte) {
	c.archivesMu.Lock()
	defer c.archivesMu.Unlock()
	if c.archives == nil {
		c.archives = map[string][]byte{}
	}
	c.archives[sum] = archive
}

// fetchGit writes p's files into dir, checked against its hash, ready to be
// served as an npm package's: see ghpkg.Prepare. The packfile is kept in
// cacheDir/git once it passed.
func (c *Client) fetchGit(ctx context.Context, cacheDir, dir string, p Package) error {
	if p.Git == nil {
		return fmt.Errorf("%s: missing git location in js.lock", p.ID)
	}
	wantSHA := p.Git.Commit
	if p.Git.Ref != "" {
		wantSHA = p.Git.Ref
	}
	key := sha256.Sum256([]byte(p.Dist.Integrity))
	file := filepath.Join(cacheDir, "git", hex.EncodeToString(key[:])+".pack")
	c.archivesMu.Lock()
	pack, ok := c.archives[p.Dist.Integrity]
	c.archivesMu.Unlock()
	cached := false
	if !ok {
		var err error
		if pack, err = os.ReadFile(file); err == nil {
			cached = true
		} else {
			if c.git == nil {
				return fmt.Errorf("%s: this client fetches nothing from git hosts: EnableGit gives it a source", p.ID)
			}
			if pack, err = c.git.FetchPack(ctx, p.Git.Repo, wantSHA); err != nil {
				return err
			}
		}
	}
	sum, err := ghpkg.Unpack(pack, wantSHA, p.Git.Commit, p.Git.Subdir, dir)
	if err != nil {
		return fmt.Errorf("%s: %w", p.ID, err)
	}
	if sum != p.Dist.Integrity {
		return fmt.Errorf("%s: the files at %s are not those js.lock recorded: got %s, want %s", p.ID, p.Git.Repo, sum, p.Dist.Integrity)
	}
	if !cached && os.MkdirAll(filepath.Dir(file), 0o755) == nil {
		keep(file, pack)
	}
	problems, _, err := ghpkg.Check(dir) // the advice is for the package's author
	if err != nil {
		return fmt.Errorf("%s: %w", p.ID, err)
	}
	if len(problems) > 0 {
		return fmt.Errorf("%s is not a package udone can use from its source:\n  %s", p.ID, strings.Join(problems, "\n  "))
	}
	if err := ghpkg.Prepare(ctx, dir, c.solid); err != nil {
		return fmt.Errorf("%s: %w", p.ID, err)
	}
	return nil
}

// IsGit reports whether p comes from a git host, as source: dev must then
// serve it from the cache, as no CDN has it compiled.
func IsGit(p Package) bool {
	return p.Git != nil || strings.HasPrefix(p.Dist.Integrity, "h1:")
}
