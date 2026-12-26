package build

import (
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// linkMark starts, in a chunk as esbuild first writes it, the external path
// of a linked stub, by its index: see splitPlan.linked.
const linkMark = "udone-link:"

// linkImport matches an import statement of a linked stub as esbuild writes
// it minified: import"m", import{a,b as c}from"m", import d from"m" and
// import d,{a}from"m". Its groups are the default import, the names in
// braces and the stub's index. A namespace import does not match.
var linkImport = regexp.MustCompile(`import\s*(?:([\pL_$][\pL\pN_$]*)\s*,?\s*)?(?:\{([^{}"'*]*)\}\s*)?(?:from\s*)?"` + regexp.QuoteMeta(linkMark) + `(\d+)"`)

// linkNamespace matches a namespace import of a linked stub as esbuild
// writes it minified: import*as e from"m" and import d,*as e from"m". Its
// groups are the default import, the namespace's name and the stub's index.
var linkNamespace = regexp.MustCompile(`import\s*(?:([\pL_$][\pL\pN_$]*)\s*,\s*)?\*\s*as\s*([\pL_$][\pL\pN_$]*)\s*from\s*"` + regexp.QuoteMeta(linkMark) + `(\d+)"`)

// namespaceName stands, among the names the chunks import from a linked
// stub, for its namespace: no name an import statement reads has it.
const namespaceName = "*"

// linkMention matches every mention of a linked stub.
var linkMention = regexp.MustCompile(`"` + regexp.QuoteMeta(linkMark) + `(\d+)"`)

// linkedName is the name by which the page's file exports the i-th name the
// chunks import from the k-th stub: N<k>_<i>, or N<k> for its namespace.
func linkedName(k int, names []string, name string) string {
	if name == namespaceName {
		return "N" + strconv.Itoa(k)
	}
	i, _ := slices.BinarySearch(names, name)
	return "N" + strconv.Itoa(k) + "_" + strconv.Itoa(i)
}

// linkedImports reads, from the chunks' codes, the names they import from
// each linked stub, by its index, sorted, with namespaceName for a namespace
// import. unlinked are the stubs, sorted, that a chunk imports in a way
// linkImport and linkNamespace do not read, as by a name that is not an
// identifier.
func linkedImports(codes []string) (names map[int][]string, unlinked []int) {
	imported := map[int]map[string]bool{}
	mentions, read := map[int]int{}, map[int]int{}
	bad := map[int]bool{}
	add := func(k int, name string) {
		if imported[k] == nil {
			imported[k] = map[string]bool{}
		}
		imported[k][name] = true
	}
	for _, code := range codes {
		for _, m := range linkMention.FindAllStringSubmatch(code, -1) {
			k, _ := strconv.Atoi(m[1]) // \d+
			mentions[k]++
		}
		for _, m := range linkNamespace.FindAllStringSubmatch(code, -1) {
			k, _ := strconv.Atoi(m[3]) // \d+
			read[k]++
			add(k, namespaceName)
			if m[1] != "" {
				add(k, "default")
			}
		}
		for _, m := range linkImport.FindAllStringSubmatch(code, -1) {
			k, _ := strconv.Atoi(m[3]) // \d+
			read[k]++
			add(k, "")
			if m[1] != "" {
				add(k, "default")
			}
			for _, part := range clauseParts(m[2]) {
				name, local, as := strings.Cut(part, " as ")
				if !identifier.MatchString(name) || as && !identifier.MatchString(local) {
					bad[k] = true
				}
				add(k, name)
			}
		}
	}
	names = map[int][]string{}
	for k := range mentions {
		if bad[k] || read[k] < mentions[k] {
			unlinked = append(unlinked, k)
			continue
		}
		delete(imported[k], "") // only run
		names[k] = slices.Sorted(maps.Keys(imported[k]))
	}
	slices.Sort(unlinked)
	return names, unlinked
}

// link has code, a chunk's, import what it imports of each linked stub from
// the page's file, by the names the page's file exports it by. An import
// that only runs the module is dropped, as the page's file has run it.
func (p *splitPlan) link(code string) string {
	from := jsString(p.specifier(0))
	code = linkNamespace.ReplaceAllStringFunc(code, func(found string) string {
		m := linkNamespace.FindStringSubmatch(found)
		k, _ := strconv.Atoi(m[3]) // \d+
		parts := []string{linkedName(k, p.linkedNames[k], namespaceName) + " as " + m[2]}
		if m[1] != "" {
			parts = append(parts, linkedName(k, p.linkedNames[k], "default")+" as "+m[1])
		}
		return "import{" + strings.Join(parts, ",") + "}from" + from
	})
	return linkImport.ReplaceAllStringFunc(code, func(found string) string {
		m := linkImport.FindStringSubmatch(found)
		k, _ := strconv.Atoi(m[3]) // \d+
		index := func(name string) string { return linkedName(k, p.linkedNames[k], name) }
		var parts []string
		if m[1] != "" {
			parts = append(parts, index("default")+" as "+m[1])
		}
		for _, part := range clauseParts(m[2]) {
			name, local, as := strings.Cut(part, " as ")
			if !as {
				local = name
			}
			parts = append(parts, index(name)+" as "+local)
		}
		if len(parts) == 0 {
			return ""
		}
		return "import{" + strings.Join(parts, ",") + "}from" + from
	})
}

// clauseParts are the names in the braces of an import statement, each as
// "a" or "a as b", without spaces around them.
func clauseParts(clause string) []string {
	var parts []string
	for part := range strings.SplitSeq(clause, ",") {
		if part = strings.TrimSpace(part); part != "" {
			parts = append(parts, strings.Join(strings.Fields(part), " "))
		}
	}
	return parts
}
