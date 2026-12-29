package build

import (
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/foalk-inc/udone/internal/importmap"
)

// linkMark starts, in a chunk as esbuild first writes it, the external path
// of a linked stub, by its index: see splitPlan.linked.
const linkMark = "udone-link:"

// linkImport matches an import statement of a linked stub as esbuild writes
// it minified: import"m", import{a,b as c}from"m", import d from"m",
// import*as e from"m" and import d,{a}from"m". Its groups are the clause, as
// importmap.ClauseBindings reads it, and the stub's index.
var linkImport = regexp.MustCompile(`import\s*([\pL\pN_$\s,*]*?(?:\{[^{}"'*]*\})?)\s*(?:from\s*)?"` + regexp.QuoteMeta(linkMark) + `(\d+)"`)

// linkMention matches every mention of a linked stub.
var linkMention = regexp.MustCompile(`"` + regexp.QuoteMeta(linkMark) + `(\d+)"`)

// linkedName is the name by which the page's file exports the i-th name the
// chunks import from the k-th stub: N<k>_<i>, or N<k> for its namespace.
func linkedName(k int, names []string, name string) string {
	if name == importmap.WholeModule {
		return "N" + strconv.Itoa(k)
	}
	i, _ := slices.BinarySearch(names, name)
	return "N" + strconv.Itoa(k) + "_" + strconv.Itoa(i)
}

// linkedImports reads, from the chunks' codes, the names they import from
// each linked stub, by its index, sorted, with importmap.WholeModule for a
// namespace import. unlinked are the stubs, sorted, that a chunk imports in a
// way linkImport does not read, as by a name that is not an identifier.
func linkedImports(codes []string) (names map[int][]string, unlinked []int) {
	imported := map[int]map[string]bool{}
	mentions, read := map[int]int{}, map[int]int{}
	bad := map[int]bool{}
	for _, code := range codes {
		for _, m := range linkMention.FindAllStringSubmatch(code, -1) {
			k, _ := strconv.Atoi(m[1]) // \d+
			mentions[k]++
		}
		for _, m := range linkImport.FindAllStringSubmatch(code, -1) {
			k, _ := strconv.Atoi(m[2]) // \d+
			read[k]++
			if imported[k] == nil {
				imported[k] = map[string]bool{}
			}
			for local, name := range importmap.ClauseBindings(m[1]) {
				if !identifier.MatchString(local) || name != importmap.WholeModule && !identifier.MatchString(name) {
					bad[k] = true
				}
				imported[k][name] = true
			}
		}
	}
	names = map[int][]string{}
	for k := range mentions {
		if bad[k] || read[k] < mentions[k] {
			unlinked = append(unlinked, k)
			continue
		}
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
	return linkImport.ReplaceAllStringFunc(code, func(found string) string {
		m := linkImport.FindStringSubmatch(found)
		k, _ := strconv.Atoi(m[2]) // \d+
		bindings := importmap.ClauseBindings(m[1])
		if len(bindings) == 0 {
			return ""
		}
		var parts []string
		for _, local := range slices.Sorted(maps.Keys(bindings)) {
			parts = append(parts, linkedName(k, p.linkedNames[k], bindings[local])+" as "+local)
		}
		return "import{" + strings.Join(parts, ",") + "}from" + from
	})
}
