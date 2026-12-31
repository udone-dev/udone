package npm

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// js.lock is written and read here. Its layout, and how it writes a range, are
// those of Deno's lock, version 5, whose crates resolved for udone before
// 0.8.0: the locks they wrote are read as they are. testdata/lock_ranges.json
// holds how they wrote ranges.

// lockFile is js.lock: version 5, npm packages only.
type lockFile struct {
	Version    string                 `json:"version"`
	Specifiers map[string]string      `json:"specifiers"`
	NPM        map[string]lockPackage `json:"npm"`
}

type lockPackage struct {
	Integrity            *string  `json:"integrity"`
	Dependencies         []string `json:"dependencies"`
	OptionalDependencies []string `json:"optionalDependencies"`
	OptionalPeers        []string `json:"optionalPeers"`
	OS                   []string `json:"os"`
	CPU                  []string `json:"cpu"`
	Deprecated           bool     `json:"deprecated"`
	Scripts              bool     `json:"scripts"`
	Bin                  bool     `json:"bin"`
	Tarball              *string  `json:"tarball"`
	// SheetsOnly is that the package was locked for its style sheets, which
	// are all the app loads of it, and its dependencies were not: see
	// Manifest.ForSheets. Only a package that has some is so marked.
	SheetsOnly bool `json:"sheetsOnly"`
}

// readLock gives the packages that reqs ("name@range") reach in lock, and the
// lock as udone writes it, or an error that says why it does not have them.
// Unless frozen, the lock may have more than reqs, as when a dependency was
// removed: the answer is then without it. jsrRegistry is JSR's registry, the
// only one a lock names tarballs of.
func readLock(reqs []string, lock []byte, jsrRegistry string, frozen bool) (packages []Package, written []byte, err error) {
	var file lockFile
	if err := json.Unmarshal(lock, &file); err != nil {
		if bytes.Contains(lock, []byte("<<<<<<<")) {
			return nil, nil, errors.New("js.lock has the conflict of a merge in it: take the file of either side, then run udone tidy")
		}
		return nil, nil, fmt.Errorf("js.lock: %w; restore it from version control, or run udone tidy -u, which makes it again with the newest versions", err)
	}
	if file.Version != "5" {
		return nil, nil, fmt.Errorf("js.lock: unsupported version %q; run udone tidy -u, which makes it again with the newest versions", file.Version)
	}
	roots, sheets, err := file.declare(reqs, frozen)
	if err != nil {
		return nil, nil, err
	}
	reached, err := file.reach(roots, sheets)
	if err != nil {
		return nil, nil, err
	}
	seen := map[string]bool{} // name@version
	for _, id := range slices.Sorted(maps.Keys(reached)) {
		p := file.NPM[id]
		name, version, _ := splitNameAt(id)
		version, _, _ = strings.Cut(version, "_") // older locks name the versions of its peers after it
		if !lockVersion.MatchString(version) {
			return nil, nil, fmt.Errorf("js.lock: %q is not name@version", id)
		}
		var pkg Package
		pkg.ID, pkg.Name, pkg.Version, pkg.Scripts = id, name, version, p.Scripts
		pkg.Dist.Tarball = defaultTarball(name, version)
		// A lock may not send a package elsewhere than to its registry.
		if strings.HasPrefix(name, jsrScope) {
			if p.Tarball == nil || !strings.HasPrefix(*p.Tarball, jsrRegistry) {
				return nil, nil, fmt.Errorf("js.lock: %s@%s is a package of %s, but its tarball is not there; run udone tidy -u", name, version, jsrRegistry)
			}
			pkg.Dist.Tarball = *p.Tarball
		} else if p.Tarball != nil {
			if *p.Tarball != pkg.Dist.Tarball {
				return nil, nil, fmt.Errorf("js.lock: %s@%s has the tarball %s, which is not the npm registry's; run udone tidy -u", name, version, *p.Tarball)
			}
			p.Tarball = nil // follows from the name and version
			file.NPM[id] = p
		}
		if p.Integrity != nil {
			pkg.Dist.Integrity = *p.Integrity
		}
		if !seen[name+"@"+version] { // variants by their peers are one package
			seen[name+"@"+version] = true
			packages = append(packages, pkg)
		}
	}
	printed, err := printLock(file, reached)
	if err != nil {
		return nil, nil, err
	}
	return packages, []byte(printed), nil
}

// declare gives the ids that reqs have in the lock, of which sheets are those
// of packages that only style sheets @import, and leaves the lock's
// specifiers with theirs only.
func (f *lockFile) declare(reqs []string, frozen bool) (roots []string, sheets map[string]bool, err error) {
	locked := map[string]string{} // the lock's keys, by what they mean
	for key := range f.Specifiers {
		name, text, ok := splitNameAt(strings.TrimPrefix(key, "npm:"))
		if ok {
			locked[name+"@"+meaning(text)] = key
		}
	}
	wanted, sheets := map[string]bool{}, map[string]bool{}
	var missing, extra []string
	for _, req := range reqs {
		req, forSheets := strings.CutPrefix(req, sheetsPrefix)
		name, text, ok := splitNameAt(req)
		if !ok {
			return nil, nil, fmt.Errorf("%s: expected name@range", req)
		}
		key, ok := locked[name+"@"+meaning(text)]
		if !ok {
			missing = append(missing, "npm:"+name+"@"+specifierRange(text))
			continue
		}
		wanted[key] = true
		roots = append(roots, name+"@"+f.Specifiers[key])
		if forSheets {
			sheets[name+"@"+f.Specifiers[key]] = true
		}
	}
	for _, key := range slices.Sorted(maps.Keys(f.Specifiers)) {
		if !wanted[key] {
			extra = append(extra, key)
		}
	}
	if len(missing) > 0 || frozen && len(extra) > 0 {
		return nil, nil, fmt.Errorf("js.lock does not match package.json (not locked: %q, no longer declared: %q); run udone tidy", missing, extra)
	}
	for _, key := range extra {
		delete(f.Specifiers, key)
	}
	return roots, sheets, nil
}

// reach gives the ids that roots reach. A package locked without its
// dependencies, as SheetsOnly says, has to be one of sheets, the roots that
// only style sheets @import, and no package's dependency: else the app
// loads its modules now, and the lock lacks what they import.
func (f *lockFile) reach(roots []string, sheets map[string]bool) (map[string]bool, error) {
	// A dependency written as a name alone is the package of that name.
	versionByName := map[string]string{}
	for _, id := range slices.Sorted(maps.Keys(f.NPM)) {
		name, version, ok := splitNameAt(id)
		if !ok {
			return nil, fmt.Errorf("js.lock: %q is not name@version", id)
		}
		versionByName[name] = version
	}
	reached, depended := map[string]bool{}, map[string]bool{}
	for queue := slices.Clone(roots); len(queue) > 0; {
		id := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		if reached[id] {
			continue
		}
		p, ok := f.NPM[id]
		if !ok {
			return nil, fmt.Errorf("js.lock: %s is asked for, but not there; run udone tidy -u", id)
		}
		reached[id] = true
		// An optional peer is among the dependencies when it is there.
		p.OptionalPeers = slices.DeleteFunc(slices.Clone(p.OptionalPeers), func(peer string) bool { return !slices.Contains(p.Dependencies, peer) })
		f.NPM[id] = p
		for _, dep := range slices.Concat(p.Dependencies, p.OptionalDependencies) {
			_, target, ok := readDep(dep, versionByName)
			if !ok {
				return nil, fmt.Errorf("js.lock: %s depends on %s, which is not there; run udone tidy -u", id, dep)
			}
			queue = append(queue, target)
			depended[target] = true
		}
	}
	for _, id := range slices.Sorted(maps.Keys(reached)) {
		if f.NPM[id].SheetsOnly && (!sheets[id] || depended[id]) {
			return nil, fmt.Errorf("js.lock has %s for its style sheets only, without its dependencies, but the app now loads its modules; run udone tidy", id)
		}
	}
	return reached, nil
}

// lockVersion is a version as an id has it: no leading zeros.
var lockVersion = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$`)

// splitNameAt splits "name@rest" at the "@" after the name, which may start
// with one, as "@scope/name" does.
func splitNameAt(s string) (name, rest string, ok bool) {
	if s == "" {
		return "", "", false
	}
	i := strings.IndexByte(s[1:], '@')
	if i < 0 {
		return "", "", false
	}
	return s[:i+1], s[i+2:], true
}

// readDep reads a dependency of a package in the lock, as deno_lockfile
// does: "name", "name@version" or "key@npm:name@version", into its key and
// the id it names.
func readDep(dep string, versionByName map[string]string) (key, id string, ok bool) {
	left, right, found := splitNameAt(dep)
	if !found {
		version, known := versionByName[dep]
		if !known {
			return "", "", false
		}
		left, right = dep, version
	}
	if aliased, isAlias := strings.CutPrefix(right, "npm:"); isAlias {
		name, version, ok := splitNameAt(aliased)
		if !ok {
			return "", "", false
		}
		return left, name + "@" + version, true
	}
	return left, left + "@" + right, true
}

// defaultTarball is the registry's URL of a package's tarball.
func defaultTarball(name, version string) string {
	base := name
	if strings.HasPrefix(name, "@") {
		_, base, _ = strings.Cut(name, "/")
	}
	return Public.NPM + name + "/-/" + base + "-" + version + ".tgz"
}

// printLock prints the lock with only the packages reached.
func printLock(file lockFile, reached map[string]bool) (string, error) {
	ids := map[string]int{} // by name
	for id := range reached {
		name, _, _ := splitNameAt(id)
		ids[name]++
	}
	multiple := map[string]bool{} // names with more than one id
	for name, n := range ids {
		multiple[name] = n > 1
	}
	var b bytes.Buffer
	b.WriteString("{\n  \"version\": \"5\"")
	if len(file.Specifiers) > 0 {
		b.WriteString(",\n  \"specifiers\": {")
		for i, key := range slices.Sorted(maps.Keys(file.Specifiers)) {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString("\n    ")
			writeString(&b, key)
			b.WriteString(": ")
			writeString(&b, file.Specifiers[key])
		}
		b.WriteString("\n  }")
	}
	if len(reached) > 0 {
		b.WriteString(",\n  \"npm\": {")
		for i, id := range slices.Sorted(maps.Keys(reached)) {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString("\n    ")
			writeString(&b, id)
			b.WriteString(": ")
			if err := printPackage(&b, file.NPM[id], multiple); err != nil {
				return "", fmt.Errorf("%s: %w", id, err)
			}
		}
		b.WriteString("\n  }")
	}
	b.WriteString("\n}\n")
	return b.String(), nil
}

var sha512Integrity = regexp.MustCompile(`^sha512-[A-Za-z0-9+/]{86}==$`)

// printPackage prints one package of the npm section, at its indent.
func printPackage(b *bytes.Buffer, p lockPackage, multiple map[string]bool) error {
	fields := 0
	field := func(name string) {
		if fields > 0 {
			b.WriteByte(',')
		}
		fields++
		b.WriteString("\n      ")
		writeString(b, name)
		b.WriteString(": ")
	}
	list := func(name string, deps []string) error {
		if len(deps) == 0 {
			return nil
		}
		// By key, a name alone if only one package has it.
		byKey := map[string]string{} // "" for a name alone
		for _, dep := range deps {
			key, id, ok := readDep(dep, nil)
			if !ok {
				key, id = dep, ""
			}
			byKey[key] = id
		}
		field(name)
		b.WriteByte('[')
		for i, key := range slices.Sorted(maps.Keys(byKey)) {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString("\n        ")
			id := byKey[key]
			name, version, _ := splitNameAt(id)
			switch {
			case id == "" && multiple[key]:
				return fmt.Errorf("%s is one of several versions, and which is not said", key)
			case id == "":
				writeString(b, key)
			case name != key:
				writeString(b, key+"@npm:"+name+"@"+version)
			case multiple[name]:
				writeString(b, id)
			default:
				writeString(b, name)
			}
		}
		b.WriteString("\n      ]")
		return nil
	}
	inline := func(name string, values []string) {
		if len(values) == 0 {
			return
		}
		field(name)
		b.WriteByte('[')
		for i, v := range values {
			if i > 0 {
				b.WriteString(", ")
			}
			writeString(b, v)
		}
		b.WriteByte(']')
	}
	flag := func(name string, on bool) {
		if on {
			field(name)
			b.WriteString("true")
		}
	}
	if p.Integrity != nil && !sha512Integrity.MatchString(*p.Integrity) {
		return fmt.Errorf("unsupported integrity %q", *p.Integrity)
	}
	b.WriteByte('{')
	if p.Integrity != nil {
		field("integrity")
		writeString(b, *p.Integrity)
	}
	if err := errors.Join(list("dependencies", p.Dependencies), list("optionalDependencies", p.OptionalDependencies), list("optionalPeers", p.OptionalPeers)); err != nil {
		return err
	}
	inline("os", p.OS)
	inline("cpu", p.CPU)
	flag("deprecated", p.Deprecated)
	flag("scripts", p.Scripts)
	flag("bin", p.Bin)
	flag("sheetsOnly", p.SheetsOnly)
	if p.Tarball != nil {
		field("tarball")
		writeString(b, *p.Tarball)
	}
	if fields > 0 {
		b.WriteString("\n    ")
	}
	b.WriteByte('}')
	return nil
}

// writeString writes s with only '"', '\\' and control characters escaped.
func writeString(b *bytes.Buffer, s string) {
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\r':
			b.WriteString(`\r`)
		case r < 0x20:
			b.WriteString(`\u00` + strconv.FormatInt(int64(r)>>4, 16) + strconv.FormatInt(int64(r)&15, 16))
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
}

// version is major.minor.patch.
type version struct{ major, minor, patch uint64 }

func (v version) String() string {
	return strconv.FormatUint(v.major, 10) + "." + strconv.FormatUint(v.minor, 10) + "." + strconv.FormatUint(v.patch, 10)
}

// rangeForm is a range as package.json commonly writes one: an optional ^ or
// ~, and one to three numbers, the last ones possibly x or *.
var rangeForm = regexp.MustCompile(`^([\^~]?)(0|[1-9][0-9]{0,8})(?:\.(0|[1-9][0-9]{0,8}|[xX*]))?(?:\.(0|[1-9][0-9]{0,8}|[xX*]))?$`)

// normalizeRange writes an npm range as the lock has it, "^1.0.0" as "1", for
// the forms rangeForm takes, or ok false for another.
func normalizeRange(text string) (string, bool) {
	if text == "" || text == "*" || text == "x" || text == "X" {
		return "*", true
	}
	// "1.x.3", which npm takes after a ^ or ~ only: see parseRange.
	if !rangeForm.MatchString(text) || numberAfterX.MatchString(text) {
		return "", false
	}
	bounds, ok := parseComparator(text)
	if !ok {
		return "", false
	}
	if len(bounds) == 1 {
		return bounds[0].at.String(), true // exactly this version
	}
	return printRange(bounds[0].at.version, bounds[1].at.version), true
}

// less reports whether v comes before w.
func (v version) less(w version) bool {
	if v.major != w.major {
		return v.major < w.major
	}
	if v.minor != w.minor {
		return v.minor < w.minor
	}
	return v.patch < w.patch
}

// printRange writes the range from start up to end, not included, in the
// shortest of the lock's forms.
func printRange(start, end version) string {
	if start.patch == 0 && end.patch == 0 {
		if start.minor == 0 && end.minor == 0 && end.major == start.major+1 {
			return strconv.FormatUint(start.major, 10)
		}
		if start.major == end.major && end.minor == start.minor+1 {
			return strconv.FormatUint(start.major, 10) + "." + strconv.FormatUint(start.minor, 10)
		}
	}
	tilde := start.major == end.major && start.minor != end.minor && end.minor == start.minor+1 && end.patch == 0
	var caret bool
	if start.major == 0 {
		caret = start.minor == 0 && end.minor == 0 && end.patch == start.patch+1
	} else {
		caret = end.major == start.major+1 && end.minor == 0 && end.patch == 0
	}
	switch {
	case tilde:
		return "~" + start.String()
	case caret:
		return "^" + start.String()
	case start == version{}:
		return "<" + end.String()
	}
	return ">=" + start.String() + " <" + end.String()
}
