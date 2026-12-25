package npm

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Versions and ranges as npm reads them, by the rules of its node-semver
// (https://github.com/npm/node-semver#ranges), whose test data semver_test.go
// runs. Its loose forms, such as "1.2.3beta" for "1.2.3-beta", readRange takes.

// release is a version of a package: major.minor.patch, and the identifiers
// of its prerelease, if it is one, as "beta" and "1" of 1.2.3-beta.1.
type release struct {
	version
	prerelease []string
}

const (
	numeric    = `(?:0|[1-9][0-9]{0,15})`
	identifier = `(?:0|[1-9][0-9]*|[0-9]*[a-zA-Z-][0-9a-zA-Z-]*)`
	suffix     = `(?:-(` + identifier + `(?:\.` + identifier + `)*))?(?:\+[0-9a-zA-Z-]+(?:\.[0-9a-zA-Z-]+)*)?`
	part       = `(` + numeric + `|[xX*])`
	partial    = `[v=\s]*` + part + `(?:\.` + part + `(?:\.` + part + suffix + `)?)?`
)

var (
	releaseForm    = regexp.MustCompile(`^[v=\s]*(` + numeric + `)\.(` + numeric + `)\.(` + numeric + `)` + suffix + `$`)
	comparatorForm = regexp.MustCompile(`^(<=|>=|<|>|=|\^|~>|~)?` + partial + `$`)
	hyphenForm     = regexp.MustCompile(`^(` + partial + `)\s+-\s+(` + partial + `)$`)
	// numberAfterX matches 1.x.3, which npm refuses, but for ^1.x.3, ~1.x.3
	// and the two of a hyphen range.
	numberAfterX  = regexp.MustCompile(`^[<>=v]*(?:[0-9]+\.)?[xX*]\.(?:[xX*]\.)?[0-9]`)
	operatorSpace = regexp.MustCompile(`(<=|>=|<|>|=|\^|~>|~)\s+`)
	// looseForm is a comparator as old packages may write it: numbers with
	// leading zeros, and a prerelease with no "-" before it.
	looseForm    = regexp.MustCompile(`^([<>=^~v]*[0-9xX*.]+)(?:-?([a-zA-Z][0-9a-zA-Z.-]*))?(?:\+.*)?$`)
	leadingZeros = regexp.MustCompile(`(^|[^0-9])0+([0-9])`)
)

// maxNumber is the largest number of a version: JavaScript's largest integer.
const maxNumber = 1<<53 - 1

// parseRelease reads a version. A build, as +sha of 1.0.0+sha, is dropped:
// it takes no part in comparing.
func parseRelease(text string) (release, bool) {
	m := releaseForm.FindStringSubmatch(strings.TrimSpace(text))
	if m == nil {
		return release{}, false
	}
	var r release
	for i, field := range []*uint64{&r.major, &r.minor, &r.patch} {
		n, err := strconv.ParseUint(m[i+1], 10, 64)
		if err != nil || n > maxNumber {
			return release{}, false
		}
		*field = n
	}
	if m[4] != "" {
		r.prerelease = strings.Split(m[4], ".")
	}
	return r, true
}

// compare orders versions: a prerelease comes before its release, and the
// identifiers of two are compared in turn, numbers as numbers and before text.
func (r release) compare(s release) int {
	switch {
	case r.less(s.version):
		return -1
	case s.less(r.version):
		return 1
	case len(r.prerelease) == 0 || len(s.prerelease) == 0:
		return cmp.Compare(len(s.prerelease), len(r.prerelease)) // the one with none is later
	}
	return slices.CompareFunc(r.prerelease, s.prerelease, func(a, b string) int {
		aNumber, bNumber := allDigits(a), allDigits(b)
		switch {
		case aNumber && bNumber:
			return cmp.Or(cmp.Compare(len(a), len(b)), strings.Compare(a, b)) // no leading zeros
		case aNumber:
			return -1
		case bNumber:
			return 1
		}
		return strings.Compare(a, b)
	})
}

func allDigits(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return r < '0' || r > '9' })
}

// comparator is one bound of a range, as ">=1.2.0".
type comparator struct {
	op string // "<", "<=", ">", ">=" or "="
	at release
}

func (c comparator) allows(r release) bool {
	order := r.compare(c.at)
	switch c.op {
	case "<":
		return order < 0
	case "<=":
		return order <= 0
	case ">":
		return order > 0
	case ">=":
		return order >= 0
	}
	return order == 0
}

// versionRange is a range: a version is in it that every comparator of one of
// its alternatives, which || separates, allows. An alternative with none
// allows every release.
type versionRange [][]comparator

// parseRange reads a range as package.json has it. ok is false for what is no
// range, as a tag ("next") or a URL.
func parseRange(text string) (r versionRange, ok bool) {
	for alternative := range strings.SplitSeq(text, "||") {
		comparators, ok := parseAlternative(strings.TrimSpace(alternative))
		if !ok {
			return nil, false
		}
		r = append(r, comparators)
	}
	return r, true
}

// readRange is parseRange of what a published package may ask for: where that
// reads nothing, it takes npm's loose forms too, as ^1.0.0beta, and leaves
// out what is no comparator, as the && of ">=1 && <2".
func readRange(text string) (r versionRange, ok bool) {
	if r, ok := parseRange(text); ok {
		return r, true
	}
	for alternative := range strings.SplitSeq(text, "||") {
		if comparators, ok := parseAlternative(strings.TrimSpace(alternative)); ok {
			r = append(r, comparators)
			continue
		}
		var all []comparator
		read := false
		for field := range strings.FieldsSeq(operatorSpace.ReplaceAllString(alternative, "$1")) {
			if comparators, ok := parseComparator(field); ok {
				all, read = append(all, comparators...), true
				continue
			}
			m := looseForm.FindStringSubmatch(field)
			if m == nil {
				continue
			}
			strict := leadingZeros.ReplaceAllString(m[1], "$1$2")
			if m[2] != "" {
				strict += "-" + m[2]
			}
			if comparators, ok := parseComparator(strict); ok {
				all, read = append(all, comparators...), true
			}
		}
		if read {
			r = append(r, all)
		}
	}
	return r, len(r) > 0
}

func parseAlternative(text string) ([]comparator, bool) {
	if m := hyphenForm.FindStringSubmatch(text); m != nil {
		from, fromOK := parseComparator(">=" + m[1])
		to, toOK := parseComparator("<=" + m[6])
		return append(from, to...), fromOK && toOK
	}
	all := []comparator{}
	for field := range strings.FieldsSeq(operatorSpace.ReplaceAllString(text, "$1")) {
		comparators, ok := parseComparator(field)
		if !ok || numberAfterX.MatchString(field) {
			return nil, false
		}
		all = append(all, comparators...)
	}
	return all, true
}

// parseComparator reads an operator and a version whose last numbers may be
// missing or x, as the bounds it stands for.
func parseComparator(text string) ([]comparator, bool) {
	m := comparatorForm.FindStringSubmatch(text)
	if m == nil {
		return nil, false
	}
	var numbers []uint64
	for _, p := range m[2:5] {
		if p == "" || p == "x" || p == "X" || p == "*" {
			break // what follows an x is ignored
		}
		n, err := strconv.ParseUint(p, 10, 64)
		if err != nil || n > maxNumber {
			return nil, false
		}
		numbers = append(numbers, n)
	}
	given := len(numbers)
	numbers = append(numbers, 0, 0, 0)
	low := release{version: version{numbers[0], numbers[1], numbers[2]}}
	if given == 3 && m[5] != "" {
		low.prerelease = strings.Split(m[5], ".")
	}
	nextMajor, nextMinor := version{low.major + 1, 0, 0}, version{low.major, low.minor + 1, 0}
	// next is the first version that differs in the last number given.
	next := nextMinor
	if given == 1 {
		next = nextMajor
	}

	switch op := m[1]; {
	case given == 0:
		if op == "<" || op == ">" {
			return []comparator{below(version{})}, true // nothing
		}
		return nil, true
	case op == "^":
		switch {
		case low.major > 0 || given == 1:
			next = nextMajor
		case low.minor > 0 || given == 2:
			next = nextMinor
		default:
			next = version{0, 0, low.patch + 1}
		}
		return []comparator{{">=", low}, below(next)}, true
	case op == "~" || op == "~>":
		return []comparator{{">=", low}, below(next)}, true
	case given == 3:
		if op == "" {
			op = "="
		}
		return []comparator{{op, low}}, true
	case op == ">":
		return []comparator{{">=", release{version: next}}}, true
	case op == "<=":
		return []comparator{below(next)}, true
	case op == ">=":
		return []comparator{{">=", low}}, true
	case op == "<":
		return []comparator{below(low.version)}, true
	}
	return []comparator{{">=", low}, below(next)}, true
}

// below allows what comes before v and before v's prereleases.
func below(v version) comparator {
	return comparator{"<", release{version: v, prerelease: []string{"0"}}}
}

// allows reports whether v is in the range. A prerelease is only in a range
// that names a prerelease of the same major.minor.patch: who asks for
// ^1.2.3-beta.1 takes the later betas of 1.2.3, not those of 1.3.0.
func (r versionRange) allows(v release) bool {
	return slices.ContainsFunc(r, func(comparators []comparator) bool {
		named := len(v.prerelease) == 0
		for _, c := range comparators {
			if !c.allows(v) {
				return false
			}
			named = named || len(c.at.prerelease) > 0 && c.at.version == v.version
		}
		return named
	})
}

// InRange reports whether the version v is in the range text, as package.json
// writes one. ok is false for what is no range or no version.
func InRange(text, v string) (in, ok bool) {
	r, rangeOK := parseRange(text)
	got, versionOK := parseRelease(v)
	if !rangeOK || !versionOK {
		return false, false
	}
	return r.allows(got), true
}

// meaning writes what a range takes, the same for two that are the same, as
// "^4.0.0" and "4", or ">=4 <5": the first and the last version of each of its
// alternatives. A tag means itself.
func meaning(text string) string {
	text = strings.TrimSpace(text)
	alternatives, ok := readRange(text)
	if !ok {
		return text
	}
	var all []string
	for _, comparators := range alternatives {
		low, high := comparator{op: ">="}, comparator{}
		for _, c := range comparators {
			if c.op != "<" && c.op != "<=" {
				from := comparator{">=", c.at}
				if c.op == ">" {
					from.op = ">"
				}
				if order := from.at.compare(low.at); order > 0 || order == 0 && from.op == ">" {
					low = from
				}
			}
			if c.op != ">" && c.op != ">=" {
				to := comparator{"<=", c.at}
				if c.op == "<" {
					to.op = "<"
					if slices.Equal(to.at.prerelease, []string{"0"}) {
						to.at.prerelease = nil // <2.0.0-0 is how <2 is read
					}
				}
				if order := to.at.compare(high.at); high.op == "" || order < 0 || order == 0 && to.op == "<" {
					high = to
				}
			}
		}
		all = append(all, low.String()+" "+high.String())
	}
	return strings.Join(all, " || ")
}

func (c comparator) String() string {
	if c.op == "" {
		return ""
	}
	at := c.at.String()
	if len(c.at.prerelease) > 0 {
		at += "-" + strings.Join(c.at.prerelease, ".")
	}
	return c.op + at
}
