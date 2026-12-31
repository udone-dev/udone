package npm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"
)

// A resolution chooses one version for each name: the browser's import map
// has one URL for a name, and Fetch unpacks one. It walks what the
// requirements reach, with every range that is asked of a name, and walks
// again until the versions chosen ask for nothing else (#301).

// document is what the registry says of a package, of it what resolving
// reads.
type document struct {
	Tags     map[string]string     `json:"dist-tags"`
	Versions map[string]*published `json:"versions"`
	Time     loose[string]         `json:"time"`
	// unknown is the error of asking for a package the registry does not
	// have, which an optional dependency may be.
	unknown error
}

// published is one version in a document. Old ones hold fields of another
// shape than npm writes today, which loose and texts read as empty.
type published struct {
	Dist struct {
		Tarball   string `json:"tarball"`
		Integrity string `json:"integrity"`
	} `json:"dist"`
	Dependencies         loose[string] `json:"dependencies"`
	OptionalDependencies loose[string] `json:"optionalDependencies"`
	PeerDependencies     loose[string] `json:"peerDependencies"`
	PeerMeta             loose[struct {
		Optional bool `json:"optional"`
	}] `json:"peerDependenciesMeta"`
	Bundled          texts           `json:"bundleDependencies"`
	BundledToo       texts           `json:"bundledDependencies"` // npm takes both spellings
	OS               texts           `json:"os"`
	CPU              texts           `json:"cpu"`
	Scripts          loose[string]   `json:"scripts"`
	HasInstallScript bool            `json:"hasInstallScript"` // in place of Scripts in the short document
	Bin              json.RawMessage `json:"bin"`
	Deprecated       json.RawMessage `json:"deprecated"` // a message, or false
}

// loose is a map whose entries of another type are left out.
type loose[T any] map[string]T

func (l *loose[T]) UnmarshalJSON(data []byte) error {
	*l = nil
	var entries map[string]json.RawMessage
	if json.Unmarshal(data, &entries) != nil {
		return nil // no map, as "" or [] of some old packages: it says nothing
	}
	*l = loose[T]{}
	for key, raw := range entries {
		var value T
		if json.Unmarshal(raw, &value) == nil {
			(*l)[key] = value
		}
	}
	return nil
}

// texts is a list of strings, or one string for a list of it.
type texts []string

func (t *texts) UnmarshalJSON(data []byte) error {
	*t = nil
	var one string
	if json.Unmarshal(data, &one) == nil {
		if one != "" {
			*t = texts{one}
		}
		return nil
	}
	var many []string
	if json.Unmarshal(data, &many) == nil {
		*t = many
	}
	return nil // true, as bundleDependencies may be, names none
}

// wanted is a range asked of a package.
type wanted struct {
	name  string // the package's name in the registry
	text  string // the range as written
	by    string // byManifest, or the name@version that asks
	kind  askKind
	takes versionRange // nil for a tag
}

// byManifest is who asks for what the app's package.json does.
const byManifest = "package.json"

type askKind int

const (
	asDependency   askKind = iota
	asOptional             // of optionalDependencies
	asPeer                 // of peerDependencies: resolved like a dependency
	asOptionalPeer         // only of a package that something else asks for
	// asSheets is package.json's for a package that only style sheets
	// @import: its dependencies are left out, unless another package depends
	// on it too.
	asSheets
)

func (a wanted) peer() bool { return a.kind == asPeer || a.kind == asOptionalPeer }

// spared reports whether the app may do without what a asks for, when no
// version satisfies it: a peer, as npm's --legacy-peer-deps lets it, or an
// optional dependency, which npm leaves out.
func (a wanted) spared() bool { return a.peer() || a.kind == asOptional }

// soft reports whether another version than a asks for is let pass: for a
// peer, which warnings tells of, and for a package of types, which no
// browser loads.
func (a wanted) soft() bool { return a.peer() || strings.HasPrefix(a.by, "@types/") }

// newAsk reads a range as a dependency's value has it.
func newAsk(name, text, by string, kind askKind) wanted {
	text = strings.TrimSpace(text)
	a := wanted{name: name, text: text, by: by, kind: kind}
	if takes, ok := readRange(text); ok {
		a.takes = takes
	}
	return a
}

// any reports whether a takes whatever version is the latest.
func (a wanted) any() bool { return a.text == "" || a.text == "*" }

// edge is a dependency of a version: the name it is imported by, and what is
// asked.
type edge struct {
	key string
	ask wanted
}

// edges are the dependencies of name@version, by key.
func (p *published) edges(name, version string) ([]edge, error) {
	by := name + "@" + version
	var all []edge
	add := func(key, value string, kind askKind) error {
		target, text := key, value
		if alias, ok := strings.CutPrefix(value, "npm:"); ok {
			target, text = alias, "*"
			if n, r, ok := splitNameAt(alias); ok {
				target, text = n, r
			}
		}
		switch {
		case strings.HasPrefix(text, "file:"), strings.HasPrefix(text, "link:"):
			return nil // of the author's machine
		case strings.Contains(text, "://"), strings.HasPrefix(text, "git"), strings.Contains(text, "/"):
			return fmt.Errorf("%s depends on %s at %q, which is not in the npm registry", by, key, text)
		}
		all = append(all, edge{key: key, ask: newAsk(target, text, by, kind)})
		return nil
	}
	seen := map[string]bool{}
	for _, bundled := range slices.Concat(p.Bundled, p.BundledToo) {
		seen[bundled] = true // in the package's own archive
	}
	// A name in more than one list is taken from the first: a peer that is a
	// dependency too is a peer, as deno takes it, and npm lists an optional
	// dependency among the others too.
	for _, list := range []struct {
		deps loose[string]
		kind askKind
	}{{p.PeerDependencies, asPeer}, {p.OptionalDependencies, asOptional}, {p.Dependencies, asDependency}} {
		for _, key := range slices.Sorted(maps.Keys(list.deps)) {
			if seen[key] {
				continue
			}
			seen[key] = true
			kind := list.kind
			if kind == asPeer && p.PeerMeta[key].Optional {
				kind = asOptionalPeer
			}
			if err := add(key, list.deps[key], kind); err != nil {
				return nil, err
			}
		}
	}
	slices.SortFunc(all, func(a, b edge) int { return strings.Compare(a.key, b.key) })
	return all, nil
}

// resolving is one run of a resolution.
type resolving struct {
	fetch     func(ctx context.Context, name string) (*document, error)
	documents map[string]*document
	pinned    map[string]pin // the locked versions, by name
	before    time.Time      // versions published later are ignored, unless pinned; zero for none
	// peersLast leaves peers out of the choice of a version that others ask
	// for: they are only warned of.
	peersLast bool
	// held is the newest version to take of a name, of those stepBack moved to
	// an older one.
	held map[string]release
	// moved are the names whose locked versions leave no version of another, so
	// that they are chosen as if not locked.
	moved   map[string]bool
	missing []wanted // the spared asks of the last walk that no version satisfies
}

// pin is a version that js.lock has, the hash of its archive there, and the
// ranges of package.json that it was locked for.
type pin struct {
	version, integrity string
	ranges             []string
}

// choice is the version chosen for a name.
type choice struct {
	version string
	info    *published
	edges   []edge
	// refused are asks the version does not satisfy.
	refused []wanted
	// sheetsOnly is that only asSheets asks for it: its edges are not
	// followed.
	sheetsOnly bool
}

// maxWalks bounds the walks. Each takes the versions the last one's ranges
// lead to, so a few settle all but packages whose versions exclude each other
// in a circle.
const maxWalks = 50

// maxStepsBack bounds the other versions tried. Each settles one conflict.
const maxStepsBack = 50

// run resolves roots. When the versions chosen ask for what no single version
// satisfies, others may not: the newest of those that are locked, or else an
// older one.
func (r *resolving) run(ctx context.Context, roots []wanted) (map[string]*choice, error) {
	for steps := 0; ; steps++ {
		chosen, asked, err := r.settle(ctx, roots)
		if err != nil {
			return nil, err
		}
		names := conflicting(chosen)
		if len(names) == 0 {
			return chosen, nil
		}
		if r.move(names, asked) {
			continue
		}
		if steps == maxStepsBack || !slices.ContainsFunc(names, func(name string) bool { return r.stepBack(name, asked) }) {
			return nil, conflicts(names, asked)
		}
	}
}

// move lets names, and the packages that ask for them, leave their locked
// versions, and reports whether any of them had one to leave.
func (r *resolving) move(names []string, asked map[string][]wanted) bool {
	had := false
	leave := func(name string) {
		if r.pinned[name].version == "" || r.moved[name] {
			return
		}
		if r.moved == nil {
			r.moved = map[string]bool{}
		}
		r.moved[name], had = true, true
	}
	for _, name := range names {
		leave(name)
		for _, a := range asked[name] {
			if by, _, ok := splitNameAt(a.by); ok && !a.soft() {
				leave(by)
			}
		}
	}
	return had
}

// stepBack holds one of the packages that ask for name to its newest version
// that leaves a version of name for all, and reports whether there is one: a
// package that only packages ask for, or else one that package.json does.
func (r *resolving) stepBack(name string, asked map[string][]wanted) bool {
	needed := slices.DeleteFunc(slices.Clone(asked[name]), wanted.soft)
	inManifest := func(a wanted) bool { return a.by == byManifest }
	for _, direct := range []bool{false, true} {
		for i, a := range needed {
			by, at, _ := splitNameAt(a.by)
			asks := slices.DeleteFunc(slices.Clone(asked[by]), wanted.soft)
			current, ok := parseRelease(at)
			if inManifest(a) || !ok || slices.ContainsFunc(asks, inManifest) != direct {
				continue
			}
			others := slices.Delete(slices.Clone(needed), i, i+1)
			d := r.documents[by]
			older, ok := r.newest(d, func(version string) bool {
				v, ok := parseRelease(version)
				if !ok || v.compare(current) >= 0 || slices.ContainsFunc(asks, func(a wanted) bool { return !r.takes(d, a, version) }) {
					return false
				}
				edges, err := d.Versions[version].edges(by, version)
				if err != nil {
					return false
				}
				all := slices.Clone(others)
				for _, e := range edges {
					if e.ask.name == name && !e.ask.soft() {
						all = append(all, e.ask)
					}
				}
				_, ok = r.best(name, r.documents[name], all)
				return ok || len(all) == 0
			})
			if !ok {
				continue
			}
			if r.held == nil {
				r.held = map[string]release{}
			}
			r.held[by], _ = parseRelease(older)
			return true
		}
	}
	return false
}

// settle walks roots until the versions chosen ask for nothing else. A peer
// may rule out the version that brought it, so that it goes, and the version
// comes back: walks that do not settle are taken again with the peers last.
func (r *resolving) settle(ctx context.Context, roots []wanted) (map[string]*choice, map[string][]wanted, error) {
	for _, r.peersLast = range []bool{false, true} {
		asked := map[string][]wanted{}
		for range maxWalks {
			chosen, next, err := r.walk(ctx, roots, asked)
			if err != nil {
				return nil, nil, err
			}
			if maps.EqualFunc(asked, next, func(a, b []wanted) bool { return slices.EqualFunc(a, b, sameAsk) }) {
				return chosen, asked, nil
			}
			asked = next
		}
	}
	return nil, nil, errors.New("no set of versions settles: each choice asks for another; pin one of the packages in package.json")
}

func sameAsk(a, b wanted) bool {
	return a.name == b.name && a.text == b.text && a.by == b.by && a.kind == b.kind
}

// walk visits what roots reach, choosing each name's version by the ranges
// asked of it, in the last walk or before it is reached in this one, and
// gives the choices and what they ask, by name.
func (r *resolving) walk(ctx context.Context, roots []wanted, asked map[string][]wanted) (map[string]*choice, map[string][]wanted, error) {
	chosen, next := map[string]*choice{}, map[string][]wanted{}
	var optionalPeers []wanted
	r.missing = nil
	for level := roots; len(level) > 0; {
		var names []string
		for _, a := range level {
			next[a.name] = append(next[a.name], a)
			if chosen[a.name] == nil && !slices.Contains(names, a.name) {
				names = append(names, a.name)
			}
		}
		if err := r.load(ctx, names); err != nil {
			return nil, nil, err
		}
		level = nil
		for _, name := range names {
			asks := asked[name]
			if len(asks) == 0 {
				asks = next[name]
			}
			c, err := r.choose(name, asks)
			if err != nil {
				return nil, nil, err
			}
			if c == nil {
				r.missing = append(r.missing, asks...)
				continue
			}
			chosen[name] = c
			if c.sheetsOnly {
				continue
			}
			for _, e := range c.edges {
				if e.ask.kind == asOptionalPeer {
					optionalPeers = append(optionalPeers, e.ask)
				} else {
					level = append(level, e.ask)
				}
			}
		}
	}
	for _, a := range optionalPeers {
		if chosen[a.name] != nil {
			next[a.name] = append(next[a.name], a)
		}
	}
	return chosen, next, nil
}

// load fetches the documents of names not fetched yet.
func (r *resolving) load(ctx context.Context, names []string) error {
	fetched := make([]*document, len(names))
	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(8)
	for i, name := range names {
		if r.documents[name] != nil {
			continue
		}
		group.Go(func() error {
			d, err := r.fetch(ctx, name)
			var status statusError
			if errors.As(err, &status) && status == http.StatusNotFound {
				d, err = &document{unknown: err}, nil
			}
			fetched[i] = d
			return err
		})
	}
	if err := group.Wait(); err != nil {
		return err
	}
	for i, d := range fetched {
		if d != nil {
			r.documents[names[i]] = d
		}
	}
	return nil
}

// choose picks the version of name for asks: one that satisfies all, or, when
// there is none, one that satisfies all but the soft ones, or the first ask.
// It is nil for spared asks alone that no version satisfies, unless one that
// is too new does, which waiting mends.
func (r *resolving) choose(name string, asks []wanted) (*choice, error) {
	d := r.documents[name]
	needed := slices.DeleteFunc(slices.Clone(asks), wanted.spared)
	if d.unknown != nil {
		if slices.ContainsFunc(asks, func(a wanted) bool { return a.kind != asOptional }) {
			return nil, d.unknown
		}
		return nil, nil // as npm leaves out an optional dependency it cannot get
	}
	hard := slices.DeleteFunc(slices.Clone(asks), wanted.peer)
	version, ok := "", false
	if !r.peersLast || len(hard) == 0 {
		version, ok = r.best(name, d, asks)
	}
	all, allHard := ok, false
	if !ok {
		version, ok = r.best(name, d, slices.DeleteFunc(slices.Clone(asks), wanted.soft))
		allHard = ok
	}
	for i := 0; !ok && i < len(asks); i++ {
		version, ok = r.best(name, d, asks[i:i+1])
	}
	if !ok && len(needed) == 0 {
		for _, a := range asks {
			if r.tooNew(d, a) {
				return nil, r.unmatched(name, d, a)
			}
		}
		return nil, nil
	}
	if !ok {
		return nil, r.unmatched(name, d, needed[0])
	}
	c := &choice{version: version, info: d.Versions[version]}
	c.sheetsOnly = !slices.ContainsFunc(asks, func(a wanted) bool { return a.kind != asSheets })
	for _, a := range asks {
		// Of the asks best took a version for, it may be one before a tag's that
		// is too new, which is no conflict.
		if !all && (!allHard || a.soft()) && !r.takes(d, a, version) {
			c.refused = append(c.refused, a)
		}
	}
	// A version never changes once published, so another hash than the locked
	// one is of an archive someone put in its place.
	if locked := r.pinned[name]; locked.version == version && locked.integrity != "" && locked.integrity != c.info.Dist.Integrity {
		return nil, fmt.Errorf("%s@%s: the registry gives the integrity %q, but js.lock has %q: its archive is not the one that was locked; if you trust the new one, run udone tidy -u", name, version, c.info.Dist.Integrity, locked.integrity)
	}
	var err error
	c.edges, err = c.info.edges(name, version)
	return c, err
}

// unmatched is the error of an ask that no version of name satisfies.
func (r *resolving) unmatched(name string, d *document, a wanted) error {
	if r.tooNew(d, a) {
		return fmt.Errorf("%s asks for %s@%s, whose versions were all published after %s: wait, or set -min-age lower", a.by, name, a.text, r.before.Format(time.DateOnly))
	}
	if strings.HasPrefix(a.text, "workspace:") {
		return fmt.Errorf(`%s asks for %s@%s, the range of a workspace, which udone does not read: name the package's directory instead, as "%s": "file:../%s"`, a.by, name, a.text, name, path.Base(name))
	}
	return fmt.Errorf("%s asks for %s@%s, which no version satisfies", a.by, name, a.text)
}

// tooNew reports whether a takes a version published after r.before.
func (r *resolving) tooNew(d *document, a wanted) bool {
	for version, info := range d.Versions {
		if info != nil && !r.old(d, version) && d.takes(a, version) {
			return true
		}
	}
	return false
}

// takes reports whether a takes the version.
func (d *document) takes(a wanted, version string) bool {
	if a.takes == nil {
		return d.Tags[a.text] == version
	}
	if a.any() && d.Tags["latest"] == version {
		return true // even a prerelease, if that is all there is
	}
	v, ok := parseRelease(version)
	return ok && a.takes.allows(v)
}

// takes reports whether a takes the version. The locked one it takes for a
// tag, which may have moved since, or for any, though it be a prerelease: only
// tidy -u moves it. The tag must be one it was locked for: package.json's as
// js.lock has it, or that of a package at its own locked version.
func (r *resolving) takes(d *document, a wanted, version string) bool {
	if locked := r.pinned[a.name]; locked.version == version {
		by, at, _ := splitNameAt(a.by)
		if a.any() || a.takes == nil && (slices.Contains(locked.ranges, a.text) && a.by == byManifest || at != "" && r.pinned[by].version == at) {
			return true
		}
	}
	return d.takes(a, version)
}

// best is the version that satisfies all of asks: the pinned one, or the one
// tagged latest, or the newest.
func (r *resolving) best(name string, d *document, asks []wanted) (string, bool) {
	if len(asks) == 0 {
		return "", false
	}
	held, isHeld := r.held[name]
	all := func(version string) bool {
		if v, ok := parseRelease(version); isHeld && (!ok || v.compare(held) > 0) {
			return false
		}
		return d.Versions[version] != nil && !slices.ContainsFunc(asks, func(a wanted) bool { return !r.takes(d, a, version) })
	}
	if pinned := r.pinned[name].version; pinned != "" && !r.moved[name] && all(pinned) {
		return pinned, true
	}
	if latest := d.Tags["latest"]; all(latest) && r.old(d, latest) {
		return latest, true
	}
	if version, ok := r.newest(d, all); ok {
		return version, true
	}
	// A tag, or * where all are prereleases, whose version is too new: the
	// newest before it, as npm does.
	for _, a := range asks {
		tag := a.text
		if a.any() {
			tag = "latest"
		} else if a.takes != nil {
			continue
		}
		tagged, ok := parseRelease(d.Tags[tag])
		if !ok || r.old(d, d.Tags[tag]) {
			continue
		}
		rest := slices.DeleteFunc(slices.Clone(asks), func(b wanted) bool { return b.text == a.text })
		return r.newest(d, func(version string) bool {
			v, ok := parseRelease(version)
			return ok && v.compare(tagged) <= 0 && (len(v.prerelease) == 0 || v.version == tagged.version) &&
				!slices.ContainsFunc(rest, func(a wanted) bool { return !d.takes(a, version) })
		})
	}
	return "", false
}

// newest is the newest version that fits and is old enough.
func (r *resolving) newest(d *document, fits func(string) bool) (string, bool) {
	var best release
	found := ""
	for version, info := range d.Versions {
		v, ok := parseRelease(version)
		if info == nil || !ok || !fits(version) || !r.old(d, version) {
			continue
		}
		if order := v.compare(best); found == "" || order > 0 || order == 0 && version > found {
			best, found = v, version
		}
	}
	return found, found != ""
}

// old reports whether the version was published before r.before.
func (r *resolving) old(d *document, version string) bool {
	if r.before.IsZero() {
		return true
	}
	published, err := time.Parse(time.RFC3339, d.Time[version])
	return err != nil || !published.After(r.before)
}

// conflicting lists, sorted, the names that no single version satisfies all
// asks of. A soft ask is no conflict, nor is a package of types.
func conflicting(chosen map[string]*choice) []string {
	var names []string
	for _, name := range slices.Sorted(maps.Keys(chosen)) {
		hard := slices.ContainsFunc(chosen[name].refused, func(a wanted) bool { return !a.soft() })
		if hard && !types(Package{Name: name}) {
			names = append(names, name)
		}
	}
	return names
}

// conflicts is the error for the names of conflicting, with who asks for what.
func conflicts(names []string, asked map[string][]wanted) error {
	var errs []error
	for _, name := range names {
		var by []string
		for _, a := range asked[name] {
			if !a.soft() {
				by = append(by, fmt.Sprintf("  %s asks for %s", a.by, a.text))
			}
		}
		errs = append(errs, fmt.Errorf("no version of %s satisfies all that ask for it, and udone has one version of each package:\n%s", name, strings.Join(by, "\n")))
	}
	return errors.Join(errs...)
}

// warnings say which spared asks of the last walk are left out, and which
// chosen versions a package's peerDependencies do not take, as npm warns with
// --legacy-peer-deps: many such pairs work.
func (r *resolving) warnings(chosen map[string]*choice) []string {
	var warnings []string
	for _, a := range r.missing {
		what, why := "optional", "which no version satisfies"
		if a.peer() {
			what = "peer"
		}
		if r.documents[a.name].unknown != nil {
			why = "which the registry does not have"
		}
		warnings = append(warnings, fmt.Sprintf("%s has the %s dependency %s@%s, %s, so it is left out", a.by, what, a.name, a.text, why))
	}
	for _, name := range slices.Sorted(maps.Keys(chosen)) {
		for _, a := range chosen[name].refused {
			if a.peer() && !types(Package{Name: name}) {
				warnings = append(warnings, fmt.Sprintf("%s has the peer dependency %s@%s, but the app has %s", a.by, name, a.text, chosen[name].version))
			}
		}
	}
	return warnings
}

// lock is js.lock for the choices, and the packages in it.
func (r *resolving) lock(roots []wanted, chosen map[string]*choice, registries Registries) ([]Package, []byte, error) {
	file := lockFile{Specifiers: map[string]string{}, NPM: map[string]lockPackage{}}
	for _, a := range roots {
		file.Specifiers["npm:"+a.name+"@"+specifierRange(a.text)] = chosen[a.name].version
	}
	reached := map[string]bool{}
	var packages []Package
	for _, name := range slices.Sorted(maps.Keys(chosen)) {
		c := chosen[name]
		id := name + "@" + c.version
		reached[id] = true
		p := lockPackage{
			OS: c.info.OS, CPU: c.info.CPU,
			Deprecated: len(c.info.Deprecated) > 0 && !slices.Contains([]string{"false", "null", `""`}, string(c.info.Deprecated)),
			Bin:        len(c.info.Bin) > 0 && string(c.info.Bin) != "null",
			Scripts:    c.info.HasInstallScript,
			SheetsOnly: c.sheetsOnly && len(c.edges) > 0,
		}
		for _, script := range []string{"preinstall", "install", "postinstall"} {
			p.Scripts = p.Scripts || c.info.Scripts[script] != ""
		}
		if c.info.Dist.Integrity != "" {
			p.Integrity = &c.info.Dist.Integrity
		}
		if registries.of(name) != registries.NPM {
			p.Tarball = &c.info.Dist.Tarball // that of npm's follows from the name and version
		}
		for _, e := range c.edges {
			if c.sheetsOnly {
				break
			}
			target := chosen[e.ask.name]
			if target == nil {
				continue // left out, or an optional peer that nothing brings
			}
			dep := e.key + "@" + target.version
			if e.key != e.ask.name {
				dep = e.key + "@npm:" + e.ask.name + "@" + target.version
			}
			if e.ask.kind == asOptional {
				p.OptionalDependencies = append(p.OptionalDependencies, dep)
			} else {
				p.Dependencies = append(p.Dependencies, dep)
			}
			if e.ask.kind == asOptionalPeer {
				p.OptionalPeers = append(p.OptionalPeers, dep)
			}
		}
		file.NPM[id] = p
		pkg := Package{ID: id, Name: name, Version: c.version, Scripts: p.Scripts}
		pkg.Dist.Tarball, pkg.Dist.Integrity = c.info.Dist.Tarball, c.info.Dist.Integrity
		packages = append(packages, pkg)
	}
	printed, err := printLock(file, reached)
	if err != nil {
		return nil, nil, err
	}
	slices.SortFunc(packages, func(a, b Package) int { return strings.Compare(a.ID, b.ID) })
	return packages, []byte(printed), nil
}

// specifierRange is a range as js.lock has it: the common forms as
// normalizeRange writes them, any other as package.json does.
func specifierRange(text string) string {
	if normalized, ok := normalizeRange(text); ok {
		return normalized
	}
	return strings.Join(strings.Fields(text), " ")
}

// lockedVersions are the versions in a lock, by name. Of a name with several,
// as an older udone's lock may have of types, there is none.
func lockedVersions(lock []byte) (map[string]pin, error) {
	if lock == nil {
		return nil, nil
	}
	var file lockFile
	if err := json.Unmarshal(lock, &file); err != nil {
		return nil, fmt.Errorf("js.lock: %w", err)
	}
	if file.Version != "5" {
		return nil, fmt.Errorf("js.lock: unsupported version %q", file.Version)
	}
	versions := map[string]pin{}
	ranges := map[string][]string{}
	for key := range file.Specifiers {
		if name, text, ok := splitNameAt(strings.TrimPrefix(key, "npm:")); ok {
			ranges[name] = append(ranges[name], text)
		}
	}
	for id, p := range file.NPM {
		name, version, ok := splitNameAt(id)
		if !ok {
			return nil, fmt.Errorf("js.lock: %q is not name@version", id)
		}
		version, _, _ = strings.Cut(version, "_") // the versions of its peers, which older ones have
		locked := pin{version: version, ranges: ranges[name]}
		if p.Integrity != nil {
			locked.integrity = *p.Integrity
		}
		if other, ok := versions[name]; ok && (other.version != locked.version || other.integrity != locked.integrity) {
			locked = pin{}
		}
		versions[name] = locked
	}
	return versions, nil
}

// resolveNew resolves reqs from the registries, keeping the versions of lock
// that still fit.
func (c *Client) resolveNew(ctx context.Context, reqs []string, lock []byte) ([]Package, []byte, error) {
	pinned, err := lockedVersions(lock)
	if err != nil {
		return nil, nil, err
	}
	accept := "application/vnd.npm.install-v1+json"
	r := &resolving{documents: map[string]*document{}, pinned: pinned}
	if c.minAge > 0 {
		r.before = time.Now().Add(-c.minAge)
		accept = "application/json" // only the full document has publish times
	}
	r.fetch = func(ctx context.Context, name string) (*document, error) {
		body, err := c.get(ctx, c.registries.of(name)+url.PathEscape(name), accept)
		if err != nil {
			return nil, notOnNPM(name, err)
		}
		var d document
		if err := json.Unmarshal(body, &d); err != nil {
			return nil, fmt.Errorf("%s: the registry's document: %w", name, err)
		}
		return &d, nil
	}
	roots, err := rootsOf(reqs)
	if err != nil {
		return nil, nil, err
	}
	chosen, err := r.run(ctx, roots)
	if err != nil {
		return nil, nil, err
	}
	for _, warning := range r.warnings(chosen) {
		if !c.warned[warning] { // tidy resolves twice when it adds a package
			c.warned[warning] = true
			c.log.Warn(warning)
		}
	}
	c.log.Info("resolved", "packages", len(chosen), "documents", len(r.documents))
	return r.lock(roots, chosen, c.registries)
}

// rootsOf reads the requirements of package.json, "name@range" each, or
// "sheets:name@range" for a package that only style sheets @import.
func rootsOf(reqs []string) ([]wanted, error) {
	var roots []wanted
	for _, req := range reqs {
		kind := asDependency
		if rest, ok := strings.CutPrefix(req, sheetsPrefix); ok {
			req, kind = rest, asSheets
		}
		name, text, ok := splitNameAt(req)
		if !ok {
			return nil, fmt.Errorf("%s: expected name@range", req)
		}
		roots = append(roots, newAsk(name, text, byManifest, kind))
	}
	return roots, nil
}
