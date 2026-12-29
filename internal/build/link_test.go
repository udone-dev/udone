package build

import (
	"testing"

	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/stretchr/testify/assert"
)

func TestLinkedImports(t *testing.T) {
	tests := map[string]struct {
		codes        []string
		wantNames    map[int][]string
		wantUnlinked []int
	}{
		"names": {
			codes:     []string{`import{b as x,a}from"udone-link:0";x(a);`, `import{c}from"udone-link:0";`},
			wantNames: map[int][]string{0: {"a", "b", "c"}},
		},
		"default and names": {
			codes:     []string{`import d,{a}from"udone-link:1";import e from"udone-link:2";`},
			wantNames: map[int][]string{1: {"a", "default"}, 2: {"default"}},
		},
		"namespace": {
			codes:     []string{`import*as n from"udone-link:0";import d,*as m from"udone-link:1";import{a}from"udone-link:1";`},
			wantNames: map[int][]string{0: {importmap.WholeModule}, 1: {importmap.WholeModule, "a", "default"}},
		},
		"only run": {
			codes:     []string{`import"udone-link:3";`},
			wantNames: map[int][]string{3: nil},
		},
		"a name that is not an identifier": {
			codes:        []string{`import{"a-b"as x}from"udone-link:0";import{a}from"udone-link:1";`},
			wantNames:    map[int][]string{1: {"a"}},
			wantUnlinked: []int{0},
		},
		"a mention no import statement reads": {
			codes:        []string{`import{a}from"udone-link:0";export{b}from"udone-link:0";`},
			wantNames:    map[int][]string{},
			wantUnlinked: []int{0},
		},
		"none": {
			codes:     []string{`import{a}from"@udone/chunk/src/main.js";`},
			wantNames: map[int][]string{},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			names, unlinked := linkedImports(tt.codes)
			assert.Equal(t, tt.wantNames, names)
			assert.Equal(t, tt.wantUnlinked, unlinked)
		})
	}
}

func TestSplitPlan_Link(t *testing.T) {
	plan := &splitPlan{page: "src/main.js", linkedNames: map[int][]string{
		0: {"a", "b", "default"},
		1: {importmap.WholeModule, "default"},
		2: {},
	}}

	got := plan.link(`import{b as x,a}from"udone-link:0";import d from"udone-link:0";import e,*as n from"udone-link:1";import"udone-link:2";x(a,d,e,n);`)

	assert.Equal(t, `import{N0_0 as a,N0_1 as x}from"@udone/chunk/src/main.js";`+
		`import{N0_2 as d}from"@udone/chunk/src/main.js";`+
		`import{N1_1 as e,N1 as n}from"@udone/chunk/src/main.js";`+
		`;x(a,d,e,n);`, got)
}

func TestSplitPlan_EntryCode_Linked(t *testing.T) {
	plan := &splitPlan{
		entry: "src/main.ts", page: "src/main.js",
		home:        map[string]int{"src/main.ts": 0, "src/a.ts": 0, "src/b.ts": 0},
		stubs:       []string{"src/a.ts", "src/b.ts"},
		linked:      map[string]bool{"src/a.ts": true},
		linkedNames: map[int][]string{0: {importmap.WholeModule, "x"}},
	}

	assert.Equal(t, `import"udone-file:src/main.ts";`+"\n"+
		`export*as N0 from"udone-file:src/a.ts";`+"\n"+
		`export{x as N0_1}from"udone-file:src/a.ts";`+"\n"+
		`export const S1=()=>require("udone-file:src/b.ts");`+"\n", plan.entryCode(0))
	assert.Empty(t, plan.entryCode(1), "a chunk exports nothing of the page's linked modules")
}
