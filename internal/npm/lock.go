package npm

import (
	"bytes"
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// A frozen resolve, as dev and build make, only reads js.lock: the resolver
// checks that the lock's specifiers are package.json's requirements, and
// returns the packages they reach and the lock as it writes it. lockAnswer
// gives that answer in Go, which spares a command loading the resolver, for
// the locks udone writes: those the resolver would write again as they are.
// For anything else it gives up and the resolver answers, as before.
//
// The rules are the resolver's crates': deno_semver (how a requirement is
// written in the lock), deno_lockfile (how the lock is read and printed) and
// deno_npm (the default tarball URL). TestLockAnswer_AsResolver holds the
// two to the same answers.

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
}

// lockAnswer is what the resolver answers to a frozen resolve of reqs
// ("name@range") with lock, or ok false if it cannot tell: the lock is not
// as the resolver writes it, does not match reqs, or a range is not one it
// knows how the resolver writes. jsrRegistry is JSR's registry, as the
// resolver is told it. Unless frozen, the lock may have more than reqs, as
// when a dependency was removed: the answer is then without it.
func lockAnswer(reqs []string, lock []byte, jsrRegistry string, frozen bool) (packages []Package, written []byte, ok bool) {
	text := strings.ReplaceAll(string(lock), "\r\n", "\n")
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.DisallowUnknownFields()
	var file lockFile
	if decoder.Decode(&file) != nil || decoder.More() || file.Version != "5" {
		return nil, nil, false
	}
	// The specifiers must be the requirements, written as the resolver
	// writes them.
	seenSpecs := map[string]bool{}
	var roots []string
	for _, req := range reqs {
		name, version, ok := splitNameAt(req)
		if !ok {
			return nil, nil, false
		}
		specKey := "npm:" + name + "@" + specifierRange(version)
		locked, ok := file.Specifiers[specKey]
		if !ok {
			return nil, nil, false
		}
		seenSpecs[specKey] = true
		roots = append(roots, name+"@"+locked)
	}
	removed := len(seenSpecs) != len(file.Specifiers)
	if removed && frozen {
		return nil, nil, false
	}
	maps.DeleteFunc(file.Specifiers, func(key, _ string) bool { return !seenSpecs[key] })
	// How deno_lockfile reads a dependency written as a name alone: the
	// version of the package of that name, the last one by id.
	ids := slices.Sorted(maps.Keys(file.NPM))
	versionByName := map[string]string{}
	for _, id := range ids {
		name, version, ok := splitNameAt(id)
		if !ok {
			return nil, nil, false
		}
		versionByName[name] = version
	}
	// What the resolver walks: dependencies and optional ones. An optional
	// peer it writes is among the dependencies too; one that is not, it drops
	// or fails on.
	deps := map[string][]string{} // by id
	for _, id := range ids {
		p := file.NPM[id]
		for _, peer := range p.OptionalPeers {
			if !slices.Contains(p.Dependencies, peer) {
				return nil, nil, false
			}
		}
		for _, dep := range slices.Concat(p.Dependencies, p.OptionalDependencies) {
			_, target, ok := readDep(dep, versionByName)
			if !ok {
				return nil, nil, false
			}
			deps[id] = append(deps[id], target)
		}
	}
	reached := map[string]bool{}
	queue := slices.Clone(roots)
	for len(queue) > 0 {
		id := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		if reached[id] {
			continue
		}
		if _, ok := file.NPM[id]; !ok {
			return nil, nil, false
		}
		reached[id] = true
		queue = append(queue, deps[id]...)
	}
	// The resolver writes only what the requirements reach, so a lock with
	// more is not one it wrote, nor one printed differently.
	printed, ok := printLock(file, reached)
	if !ok || printed != text && !removed {
		return nil, nil, false
	}
	seen := map[string]bool{} // name@version
	for _, id := range slices.Sorted(maps.Keys(reached)) {
		p := file.NPM[id]
		name, version, _ := splitNameAt(id)
		version, peers, hasPeers := strings.Cut(version, "_")
		if !lockVersion.MatchString(version) || hasPeers && !lockPeers(peers) {
			return nil, nil, false
		}
		// The resolver merges variants of one version that differ only in how
		// deep a peer cycle was written, which udone's locks never hold. Rather
		// than tell those apart, any variants go to the resolver.
		if seen[name+"@"+version] {
			return nil, nil, false
		}
		seen[name+"@"+version] = true
		// The resolver writes a tarball only for a package of JSR's registry,
		// and takes back only one on that registry; any other lock it
		// rewrites, or refuses with what to do.
		if strings.HasPrefix(name, jsrScope) {
			if p.Tarball == nil || !strings.HasPrefix(*p.Tarball, jsrRegistry) {
				return nil, nil, false
			}
		} else if p.Tarball != nil {
			return nil, nil, false
		}
		var pkg Package
		pkg.ID, pkg.Name, pkg.Version = id, name, version
		pkg.Dist.Tarball = defaultTarball(name, version)
		if p.Tarball != nil {
			pkg.Dist.Tarball = *p.Tarball
		}
		if p.Integrity != nil {
			pkg.Dist.Integrity = *p.Integrity
		}
		packages = append(packages, pkg)
	}
	return packages, []byte(printed), true
}

// lockVersion is a version as the resolver prints it, which the id holds
// as it is: no leading zeros, no build metadata.
var lockVersion = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z.-]+)?$`)

// lockPeers reports whether peers, the part of an id after its version, is
// name@version ones joined by "_", as the resolver prints them. The resolver
// rejects an empty one. A name with "_" in it, which this cannot split, is
// left to the resolver too.
func lockPeers(peers string) bool {
	for _, peer := range strings.Split(peers, "_") {
		_, version, ok := splitNameAt(peer)
		if !ok || !lockVersion.MatchString(version) {
			return false
		}
	}
	return true
}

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

// printLock prints the lock as deno_lockfile does, with only the packages
// reached, or ok false if it holds what this does not print.
func printLock(file lockFile, reached map[string]bool) (string, bool) {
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
			if !printPackage(&b, file.NPM[id], multiple) {
				return "", false
			}
		}
		b.WriteString("\n  }")
	}
	b.WriteString("\n}\n")
	return b.String(), true
}

var sha512Integrity = regexp.MustCompile(`^sha512-[A-Za-z0-9+/]{86}==$`)

// printPackage prints one package of the npm section, at its indent.
func printPackage(b *bytes.Buffer, p lockPackage, multiple map[string]bool) bool {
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
	list := func(name string, deps []string) bool {
		if len(deps) == 0 {
			return true
		}
		// As deno_lockfile prints them: by key, a name alone if only one
		// package has it.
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
				return false // a name alone, though more than one version is reached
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
		return true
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
	// The resolver prints an integrity only if it reads one, as "0" or ""
	// it does not. Rather than learn its rules, any but a sha512 one, as
	// the registry gives today, goes to the resolver.
	if p.Integrity != nil && !sha512Integrity.MatchString(*p.Integrity) {
		return false
	}
	b.WriteByte('{')
	if p.Integrity != nil {
		field("integrity")
		writeString(b, *p.Integrity)
	}
	if !list("dependencies", p.Dependencies) || !list("optionalDependencies", p.OptionalDependencies) || !list("optionalPeers", p.OptionalPeers) {
		return false
	}
	inline("os", p.OS)
	inline("cpu", p.CPU)
	flag("deprecated", p.Deprecated)
	flag("scripts", p.Scripts)
	flag("bin", p.Bin)
	if p.Tarball != nil {
		field("tarball")
		writeString(b, *p.Tarball)
	}
	if fields > 0 {
		b.WriteString("\n    ")
	}
	b.WriteByte('}')
	return true
}

// writeString writes s as serde_json does: only '"', '\\' and control
// characters escaped. A string Go would write otherwise, with U+2028 for
// one, then differs from the lock, which gives the resolver the answer.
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

// normalizeRange writes an npm range as deno_semver writes it in the lock,
// "^1.0.0" as "1", for the forms rangeForm takes, or ok false for another.
func normalizeRange(text string) (string, bool) {
	start, end, ok := rangeBounds(text)
	switch {
	case !ok:
		return "", false
	case end == anyVersion:
		return "*", true
	case end == version{}:
		return start.String(), true // exactly this version
	}
	return printRange(start, end), true
}

// anyVersion is the end of the range "*", which every version is below.
var anyVersion = version{^uint64(0), ^uint64(0), ^uint64(0)}

// rangeBounds is the range text takes, for the forms rangeForm takes: the
// versions from start up to end, not included; end is anyVersion for "*",
// and zero for exactly start. ok is false for another form.
func rangeBounds(text string) (start, end version, ok bool) {
	if text == "" || text == "*" || text == "x" || text == "X" {
		return version{}, anyVersion, true
	}
	m := rangeForm.FindStringSubmatch(text)
	if m == nil {
		return version{}, version{}, false
	}
	op := m[1]
	var parts []uint64
	for _, p := range m[2:] {
		if p == "" || p == "x" || p == "X" || p == "*" {
			break
		}
		n, err := strconv.ParseUint(p, 10, 64)
		if err != nil {
			return version{}, version{}, false
		}
		parts = append(parts, n)
	}
	// "1.x.3": the parts after an x are ignored by npm, but stay rare enough
	// to leave to the resolver.
	for _, p := range m[2+len(parts):] {
		if p != "" && p != "x" && p != "X" && p != "*" {
			return version{}, version{}, false
		}
	}
	switch len(parts) {
	case 1:
		start, end = version{parts[0], 0, 0}, version{parts[0] + 1, 0, 0}
	case 2:
		start = version{parts[0], parts[1], 0}
		if op == "^" && parts[0] > 0 {
			end = version{parts[0] + 1, 0, 0}
		} else {
			end = version{parts[0], parts[1] + 1, 0}
		}
	case 3:
		start = version{parts[0], parts[1], parts[2]}
		switch {
		case op == "":
			// exactly this version
		case op == "~":
			end = version{parts[0], parts[1] + 1, 0}
		case parts[0] > 0:
			end = version{parts[0] + 1, 0, 0}
		case parts[1] > 0:
			end = version{0, parts[1] + 1, 0}
		default:
			end = version{0, 0, parts[2] + 1}
		}
	}
	return start, end, true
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

// printRange writes the range from start up to end, not included, as
// deno_semver's range.rs does when neither has a prerelease.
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
