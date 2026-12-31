package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// special is a value of one place in the data that the app may treat unlike
// others, and what the page is with it.
type special struct {
	path string
	op   string // eq, lt, empty
	val  any
	put  any // the value rendered, unless it is val
	html [2]string
	bad  bool // the app throws on it
}

type inference struct {
	ops      map[string]derived // by the digits of its mark
	unsafe   map[string]string  // what the app does with a path that no template can
	visitor  map[string]bool    // what it asks of the visitor's browser
	lengths  []int              // numbers it may compare a list's length with
	leaves   []string           // strings and numbers, by path: a0.shelves.*.label
	kind     map[string]byte
	order    []string
	words    []string // the strings in the app's code
	numbers  []string // and its numbers, ascending
	specials []*special
	base     [2]string
	twice    map[string][2]string // with two items in a list
}

func (in *inference) walk(v any, path string) {
	add := func(k byte) { in.kind[path] = k; in.order = append(in.order, path) }
	switch v := v.(type) {
	case map[string]any:
		if path != "" && path != "p" {
			add('o')
		}
		for _, k := range sortedKeys(v) {
			if path != "" || k != "now" {
				in.walk(v[k], strings.TrimPrefix(path+"."+k, "."))
			}
		}
	case []any:
		add('a')
		in.walk(v[0], path+".*")
	case bool:
		add('b')
	case json.Number:
		add('n')
		in.leaves = append(in.leaves, path)
	default:
		add('s')
		in.leaves = append(in.leaves, path)
	}
}

const markWord = "zq%03d%02dz"

// now is the time the page is rendered, a value like the API's.
const now = "zq99900z"

// marked gives data of v's shape: marks for strings and numbers, true, one
// item in each list, but at path at put, or n items.
func (in *inference) marked(v any, path string, idx int, at string, put any, n int) any {
	if path == at && n < 0 {
		return put
	}
	if path == "now" {
		return now
	}
	switch v := v.(type) {
	case map[string]any:
		m := map[string]any{}
		for k, c := range v {
			m[k] = in.marked(c, strings.TrimPrefix(path+"."+k, "."), idx, at, put, n)
		}
		return m
	case []any:
		count := 1
		if path == at {
			count = n
		}
		out := []any{}
		for i := range count {
			out = append(out, in.marked(v[0], path+".*", idx*3+i, at, put, n))
		}
		return out
	case bool:
		return true
	case json.Number:
		return json.Number(fmt.Sprintf("8%03d%02d7", slices.Index(in.leaves, path), idx))
	default:
		return fmt.Sprintf(markWord, slices.Index(in.leaves, path), idx)
	}
}

type derived struct {
	path string
	ops  []Op
}

var mark = regexp.MustCompile(`zq(\d{3})(\d\d)z|zo(\d{6})(\d\d)z|8(\d{3})(\d\d)7`)

func canonical(h string) string {
	return mark.ReplaceAllStringFunc(h, func(m string) string {
		if m[0] == 'z' {
			return m[:len(m)-3] + "00z"
		}
		return m[:4] + "007"
	})
}

// source gives what m is the mark of: a path, and how it is written.
func (in *inference) source(m string) derived {
	m = canonical(m)
	if strings.HasPrefix(m, "zo") {
		return in.ops[m[2:8]]
	}
	digits := strings.TrimPrefix(m, "zq")[:3]
	if m[0] == '8' {
		digits = m[1:4]
	}
	if digits == "999" {
		return derived{path: "now"}
	}
	i, _ := strconv.Atoi(digits)
	if i >= len(in.leaves) {
		return derived{}
	}
	return derived{path: in.leaves[i]}
}

func (in *inference) markOf(path string) string {
	i := slices.Index(in.leaves, path)
	if in.kind[path] == 'n' {
		return fmt.Sprintf("8%03d007", i)
	}
	return fmt.Sprintf(markWord, i, 0)
}

var (
	literal = regexp.MustCompile(`"([^"\n<]{1,30})"|'([^'\n<]{1,30})'|\b([A-Za-z_]\w*):`)
	number  = regexp.MustCompile(`\b\d+(\.\d+)?\b`)
	inURL   = regexp.MustCompile(`^[\w-]+$`)
)

// readCode takes the words and numbers of the app's code, which are what it
// can compare its data with.
func (in *inference) readCode(dir string) error {
	words, numbers := map[string]bool{}, map[string]bool{"0": true}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !strings.HasSuffix(p, ".tsx") {
			return err
		}
		code, err := os.ReadFile(p)
		for _, m := range literal.FindAllStringSubmatch(string(code), -1) {
			words[m[1]+m[2]+m[3]] = true
		}
		for _, m := range number.FindAllString(string(code), -1) {
			numbers[m] = true
		}
		return err
	})
	for w := range words {
		in.words = append(in.words, w)
	}
	for n := range numbers {
		in.numbers = append(in.numbers, n)
	}
	slices.Sort(in.words)
	slices.SortFunc(in.numbers, func(a, b string) int { return cmp.Compare(float(json.Number(a)), float(json.Number(b))) })
	return err
}

func newInference(ctx context.Context, r *renderer, sample any) (*inference, error) {
	in := &inference{kind: map[string]byte{}, twice: map[string][2]string{}, ops: map[string]derived{}, unsafe: map[string]string{}, visitor: map[string]bool{}}
	in.walk(sample, "")
	if err := in.readCode("x/ssr/apps/" + r.rt.app + "/src"); err != nil {
		return nil, err
	}
	known := map[string]bool{}
	var queue []*special
	add := func(path, op string, val, put any) {
		if key := fmt.Sprintf("%s %s %T %v", path, op, val, val); !known[key] {
			known[key] = true
			queue = append(queue, &special{path: path, op: op, val: val, put: put})
		}
	}
	// What no comparison tells of: whether the app takes a value for false.
	for _, p := range in.order {
		if strings.HasPrefix(p, "p.") {
			continue
		}
		switch in.kind[p] {
		case 'b':
			add(p, "eq", false, false)
			continue
		case 'a':
			add(p, "empty", nil, []any{})
		case 's':
			add(p, "eq", "", "")
		case 'n':
			add(p, "eq", json.Number("0"), json.Number("0"))
		}
		add(p, "eq", nil, nil)
	}
	hear := func(h *heard) error {
		for id := range h.Ops {
			if _, ok := in.ops[id]; !ok {
				in.ops[id] = derived{path: "?"}
			}
		}
		for more := true; more; { // an op on an op's result
			more = false
			for id, o := range h.Ops {
				if of := in.source(o.Of); in.ops[id].path == "?" && of.path != "?" {
					in.ops[id] = derived{of.path, append(slices.Clone(of.ops), o.Op)}
					more = true
				}
			}
		}
		for m, why := range h.Unsafe {
			for _, one := range mark.FindAllString(m, -1) {
				path := in.source(one).path
				// A router takes the URL apart: its values hold no "/".
				if strings.HasPrefix(path, "p.") && (why[0] == '.' || why == "a regular expression") {
					continue
				}
				in.unsafe[path] = why
			}
		}
		for why := range h.Visitor {
			in.visitor[why] = true
		}
		for _, c := range h.Compared {
			m, op, v := c[0].(string), c[1].(string), c[2]
			from := in.source(m)
			num, isNum := v.(float64)
			switch k := in.kind[from.path]; {
			case len(from.ops) > 0 || from.path == "now":
				in.unsafe[from.path] = "compared after it was changed"
			case k == 's' && !isNum && strings.Contains(op, "="):
				if !strings.HasPrefix(from.path, "p.") || inURL.MatchString(v.(string)) {
					add(from.path, "eq", v, v)
				}
				if op == "<=" || op == ">=" {
					in.unsafe[from.path] = "put in order"
				}
			case k == 'n':
				if s, ok := v.(string); ok { // a key of a table
					f, err := strconv.ParseFloat(s, 64)
					if err != nil {
						continue
					}
					num = f
				}
				n := json.Number(strconv.FormatFloat(num, 'f', -1, 64))
				if op[0] == '<' || op[0] == '>' {
					add(from.path, "lt", n, json.Number(strconv.FormatFloat(num-0.37519, 'f', -1, 64)))
				}
				add(from.path, "eq", n, n)
			default:
				in.unsafe[from.path] = "put in order, or compared with another kind of value"
			}
		}
		return nil
	}
	base, h, err := r.render(ctx, in.marked(sample, "", 0, "-", nil, -1), false)
	if err != nil {
		return nil, err
	}
	if err := hear(h); err != nil {
		return nil, err
	}
	in.base = [2]string{canonical(base[0]), canonical(base[1])}
	for _, p := range in.order {
		if in.kind[p] == 'a' {
			two, h, err := r.render(ctx, in.marked(sample, "", 0, p, nil, 2), false)
			if err != nil {
				return nil, err
			}
			if err := hear(h); err != nil {
				return nil, err
			}
			in.twice[p] = [2]string{canonical(two[0]), canonical(two[1])}
		}
	}
	for len(queue) > 0 { // each render may tell of more to try
		now := queue
		queue = nil
		all := make([]*heard, len(now))
		if err := each(len(now), func(i int) error {
			s := now[i]
			h, heard, err := r.render(ctx, in.marked(sample, "", 0, s.path, s.put, -1), false)
			all[i] = heard
			if err == errThrew {
				s.bad = true
				return nil
			}
			s.html = [2]string{canonical(h[0]), canonical(h[1])}
			return err
		}); err != nil {
			return nil, err
		}
		for _, h := range all {
			if err := hear(h); err != nil {
				return nil, err
			}
		}
		in.specials = append(in.specials, now...)
	}
	// A number's cases go up in order.
	slices.SortStableFunc(in.specials, func(a, b *special) int {
		x, ok1 := a.val.(json.Number)
		y, ok2 := b.val.(json.Number)
		if a.path != b.path || !ok1 || !ok2 {
			return cmp.Compare(slices.Index(in.order, a.path)*2+btoi(ok1), slices.Index(in.order, b.path)*2+btoi(ok2))
		}
		return cmp.Or(cmp.Compare(float(x), float(y)), -cmp.Compare(a.op, b.op))
	})
	for _, n := range in.numbers {
		if i, err := strconv.Atoi(n); err == nil && i > 0 && i <= 12 {
			in.lengths = append(in.lengths, i, i+1)
		}
	}
	return in, nil
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ---- from differences to a template

// The browser writes "<" and ">" in attributes as &lt; and &gt;.
var tokenizer = regexp.MustCompile(`(?s)</?[\w-]+|\s[\w:.-]+="|&\w+;|[\pL\pN_]+|.`)

// tokens cuts html fine: tags, attributes, words and what is between them,
// with each mark by itself.
func tokens(html string) (out []string) {
	at := 0
	for _, m := range mark.FindAllStringIndex(html, -1) {
		out = append(append(out, tokenizer.FindAllString(html[at:m[0]], -1)...), html[m[0]:m[1]])
		at = m[1]
	}
	return append(out, tokenizer.FindAllString(html[at:], -1)...)
}

// changes gives where got differs from base with its mark m written as value,
// as hunks of the base's tokens, joined where little is between them.
func changes(base []string, value func(mark string) (string, bool), got []string) []hunk {
	var want []string
	start := make([]int, len(base)+1) // of each token of base, in want
	for i, t := range base {
		start[i] = len(want)
		if v, ok := value(t); ok {
			want = append(want, tokens(v)...)
		} else {
			want = append(want, t)
		}
	}
	start[len(base)] = len(want)
	var out []hunk
	for _, h := range diff(want, got) {
		s, e := 0, 0
		for s < len(base) && start[s+1] <= h.s && !(start[s] == start[s+1] && start[s] == h.s) {
			s++
		}
		for e = s; e < len(base) && (start[e] < h.e || start[e] == start[e+1] && start[e] == h.e && h.s == h.e); e++ {
		}
		x := hunk{s: s, e: e, other: slices.Clone(h.other)}
		if start[s] < h.s {
			x.other = slices.Concat(want[start[s]:h.s], x.other)
		}
		if start[e] > h.e {
			x.other = append(x.other, want[h.e:start[e]]...)
		}
		if n := len(out); n > 0 {
			last := &out[n-1]
			if last.e > x.s {
				// Both change the one value: take all of it as it became.
				return []hunk{spanOf(base, want, start, got)}
			}
			between := base[last.e:x.s]
			if len(between) <= 3 && !slices.ContainsFunc(between, mark.MatchString) {
				last.other = append(append(last.other, between...), x.other...)
				last.e = x.e
				continue
			}
		}
		out = append(out, x)
	}
	return out
}

// spanOf is the one hunk from the first to the last difference.
func spanOf(base, want []string, start []int, got []string) hunk {
	p := 0
	for p < len(base) && start[p+1] <= len(got) && slices.Equal(want[start[p]:start[p+1]], got[start[p]:start[p+1]]) {
		p++
	}
	e, q := len(base), len(got)
	for e > p {
		n := start[e] - start[e-1]
		if q-n < start[p] || !slices.Equal(want[start[e-1]:start[e]], got[q-n:q]) {
			break
		}
		e, q = e-1, q-n
	}
	return hunk{s: p, e: e, other: got[start[p]:q]}
}

type hunk struct {
	s, e  int // of the base's tokens
	other []string
}

// diff gives where b differs from a, both as tokens, by their longest common
// subsequence.
func diff(a, b []string) []hunk {
	p := 0
	for p < len(a) && p < len(b) && a[p] == b[p] {
		p++
	}
	q := 0
	for q < len(a)-p && q < len(b)-p && a[len(a)-1-q] == b[len(b)-1-q] {
		q++
	}
	x, y := a[p:len(a)-q], b[p:len(b)-q]
	l := make([][]int, len(x)+1)
	for i := range l {
		l[i] = make([]int, len(y)+1)
	}
	for i := len(x) - 1; i >= 0; i-- {
		for j := len(y) - 1; j >= 0; j-- {
			if x[i] == y[j] {
				l[i][j] = l[i+1][j+1] + 1
			} else {
				l[i][j] = max(l[i+1][j], l[i][j+1])
			}
		}
	}
	var out []hunk
	for i, j := 0, 0; i < len(x) || j < len(y); {
		if i < len(x) && j < len(y) && x[i] == y[j] {
			i, j = i+1, j+1
			continue
		}
		h := hunk{s: p + i}
		for (i < len(x) || j < len(y)) && (i == len(x) || j == len(y) || x[i] != y[j]) {
			if j < len(y) && (i == len(x) || l[i][j+1] >= l[i+1][j]) {
				h.other = append(h.other, y[j])
				j++
			} else {
				i++
			}
		}
		h.e = p + i
		out = append(out, h)
	}
	return out
}

// loops gives where in the base the item of a list is, for each place it is
// shown.
func loops(base, two []string) ([][2]int, error) {
	var out [][2]int
	for _, h := range diff(base, two) {
		n := len(h.other)
		// The one item is just before the second, or, slid, around there.
		e := h.s
		for ; e >= n && !(slices.Equal(base[e-n:e], rotate(h.other, h.s-e)) && starts(base[e-n]) && whole(base[e-n:e])); e-- {
		}
		if h.e != h.s || e < n {
			return nil, fmt.Errorf("a second item adds other than the first did")
		}
		out = append(out, [2]int{e - n, e})
	}
	return out, nil
}

func rotate(s []string, k int) []string {
	k = k % len(s)
	return slices.Concat(s[len(s)-k:], s[:len(s)-k])
}

// starts reports whether an item can begin with t: a tag, or text.
func starts(t string) bool { return t != ">" && !strings.HasSuffix(t, `="`) && t != `"` }

// whole reports whether tokens open what they close.
func whole(tokens []string) bool {
	depth := 0
	for _, t := range tokens {
		switch {
		case strings.HasPrefix(t, "</"):
			depth--
		case strings.HasPrefix(t, "<") && !void.MatchString(t):
			depth++
		}
		if depth < 0 {
			return false
		}
	}
	return depth == 0
}

var void = regexp.MustCompile(`^<(area|base|br|col|embed|hr|img|input|link|meta|source|track|wbr)\b`)

type edit struct {
	s, e  int
	path  string
	loop  bool
	cases []caseText
}

type caseText struct {
	op   string
	val  any
	then []string
}

func (in *inference) tree(part int) ([]Node, error) {
	base := tokens(in.base[part])
	for why := range in.visitor {
		return nil, fmt.Errorf("it depends on the visitor: %s", why)
	}
	for p, why := range in.unsafe {
		return nil, fmt.Errorf("%s: %s", p, why)
	}
	var edits []edit
	for _, p := range in.order {
		noItems := slices.Clone(base)
		if in.kind[p] == 'a' {
			at, err := loops(base, tokens(in.twice[p][part]))
			if err != nil {
				return nil, fmt.Errorf("%s: %w", p, err)
			}
			for _, l := range slices.Backward(at) {
				edits = append(edits, edit{s: l[0], e: l[1], path: p, loop: true})
				noItems = slices.Delete(noItems, l[0], l[1])
			}
		}
		type found struct {
			*special
			hunks []hunk
		}
		var all []found
		for _, s := range in.specials {
			if s.path != p || s.bad {
				continue
			}
			got := tokens(s.html[part])
			if in.kind[p] == 'a' && slices.Equal(got, noItems) {
				continue
			}
			scalar := in.kind[p] == 's' || in.kind[p] == 'n'
			// The marks of p, shown in the base or not, by what they become.
			written := map[string]string{}
			if scalar {
				written[text(s.put)] = in.markOf(p)
				for id, d := range in.ops {
					if v, ok := apply(s.put, d.ops); ok && v != "" && d.path == p {
						written[v] = "zo" + id + "00z"
					}
				}
			}
			hunks := changes(base, func(t string) (string, bool) {
				if !scalar || !mark.MatchString(t) {
					return "", false
				}
				from := in.source(t)
				if from.path != p {
					return "", false
				}
				v, _ := apply(s.put, from.ops)
				return escape(v), true
			}, got)
			if s.op == "lt" {
				for i := range hunks {
					other := strings.Join(hunks[i].other, "")
					for _, v := range slices.SortedFunc(maps.Keys(written), func(a, b string) int { return cmp.Compare(len(b), len(a)) }) {
						other = strings.ReplaceAll(other, v, written[v])
					}
					hunks[i].other = []string{other}
				}
			}
			all = append(all, found{s, hunks})
		}
		// Those that change the same place are the cases of one choice.
		var spans [][2]int
		for _, f := range all {
			for _, h := range f.hunks {
				spans = append(spans, [2]int{h.s, h.e})
			}
		}
		slices.SortFunc(spans, func(a, b [2]int) int { return cmp.Or(cmp.Compare(a[0], b[0]), cmp.Compare(b[1], a[1])) })
		spans = slices.Compact(spans)
		var joined [][2]int
		for _, sp := range spans {
			// But one within another is a choice within the other's rest, so
			// that what is around it keeps its own; a number's cases, which
			// need their order, stay one.
			if n := len(joined); in.kind[p] != 'n' && (n == 0 || sp[0] >= joined[n-1][1] || sp[1] <= joined[n-1][1]) {
				joined = append(joined, sp)
				continue
			}
			if n := len(joined); n > 0 && (sp[0] < joined[n-1][1] || sp[0] == joined[n-1][0] || sp[0] == joined[n-1][1]) {
				joined[n-1][1] = max(joined[n-1][1], sp[1])
			} else {
				joined = append(joined, sp)
			}
		}
		for _, sp := range joined {
			x := edit{s: sp[0], e: sp[1], path: p}
			for _, f := range all {
				then, changed := []string{}, false
				at := sp[0]
				for _, h := range f.hunks {
					if h.s >= sp[0] && h.e <= sp[1] && (in.kind[p] == 'n' || h.s == sp[0] && h.e == sp[1] || !slices.Contains(joined, [2]int{h.s, h.e})) {
						then = append(append(then, base[at:h.s]...), h.other...)
						at, changed = h.e, true
					}
				}
				then = append(then, base[at:sp[1]]...)
				// A number's cases go up in order: one like the rest still
				// has to keep those below from the next.
				if changed || in.kind[p] == 'n' {
					x.cases = append(x.cases, caseText{f.op, f.val, then})
				}
			}
			for n := len(x.cases); n > 0 && slices.Equal(x.cases[n-1].then, base[sp[0]:sp[1]]); n-- {
				x.cases = x.cases[:n-1]
			}
			edits = append(edits, x)
		}
	}
	slices.SortStableFunc(edits, func(a, b edit) int {
		loopLast := func(e edit) int {
			if e.loop {
				return 1
			}
			return 0
		}
		return cmp.Or(cmp.Compare(a.s, b.s), cmp.Compare(b.e, a.e), cmp.Compare(strings.Count(a.path, "."), strings.Count(b.path, ".")), cmp.Compare(loopLast(a), loopLast(b)))
	})
	return in.build(base, 0, len(base), edits, nil)
}

func (in *inference) expr(path string, scopes []string) string {
	for i, s := range slices.Backward(scopes) {
		if rest, ok := strings.CutPrefix(path, s+".*"); ok {
			return strconv.Itoa(i+1) + rest
		}
	}
	return "0." + path
}

func (in *inference) holes(tokens []string, scopes []string) (out []Node) {
	h, at := strings.Join(tokens, ""), 0
	for _, m := range mark.FindAllStringSubmatchIndex(h, -1) {
		if m[0] > at {
			out = append(out, Node{T: h[at:m[0]]})
		}
		from := in.source(h[m[0]:m[1]])
		out = append(out, Node{V: in.expr(from.path, scopes), Ops: from.ops})
		at = m[1]
	}
	if at < len(h) {
		out = append(out, Node{T: h[at:]})
	}
	return out
}

func (in *inference) build(base []string, lo, hi int, edits []edit, scopes []string) (out []Node, err error) {
	out = []Node{}
	for len(edits) > 0 {
		x := edits[0]
		i := 1
		for ; i < len(edits) && (edits[i].s < x.e || edits[i].e == x.e && (edits[i].s == x.s || strings.HasPrefix(edits[i].path, x.path+"."))); i++ {
			if edits[i].e > x.e {
				return nil, fmt.Errorf("%s and %s change overlapping HTML", x.path, edits[i].path)
			}
		}
		out = append(out, in.holes(base[lo:x.s], scopes)...)
		sub := scopes
		if x.loop {
			sub = append(slices.Clone(scopes), x.path)
		}
		body, err := in.build(base, x.s, x.e, edits[1:i], sub)
		if err != nil {
			return nil, err
		}
		if x.loop {
			out = append(out, Node{Each: in.expr(x.path, scopes), Do: body})
		} else {
			n := Node{On: in.expr(x.path, scopes), Else: body}
			for _, c := range x.cases {
				n.Cases = append(n.Cases, Case{c.op, c.val, in.holes(c.then, scopes)})
			}
			out = append(out, n)
		}
		lo, edits = x.e, edits[i:]
	}
	return append(out, in.holes(base[lo:hi], scopes)...), nil
}

// ---- other data, to check with

var awkward = []string{"Kokoro", "<b>&amp;\"'</b>", "日本語 テキスト", "a b/c?d=1&e#f%20", "{0.a0}", "Straße Ünal", "javascript:alert(1)", " two  spaces "}

func (in *inference) random(v any, path string, r *rand.Rand) any {
	if path != "" && r.IntN(12) == 0 {
		for _, s := range in.specials {
			if s.path == path && s.op == "eq" && s.val == nil && !s.bad {
				return nil
			}
		}
	}
	// A date is a time the API would send.
	date := path == "now"
	for _, d := range in.ops {
		date = date || d.path == path && (d.ops[0].Op == "iso" || d.ops[0].Op == "date")
	}
	if date {
		t := time.UnixMilli(r.Int64N(4e12)).UTC()
		if _, ok := v.(json.Number); ok {
			return json.Number(strconv.FormatInt(t.UnixMilli(), 10))
		}
		return t.Format("2006-01-02T15:04:05.000Z")
	}
	switch v := v.(type) {
	case map[string]any:
		m := map[string]any{}
		for _, k := range sortedKeys(v) {
			m[k] = in.random(v[k], strings.TrimPrefix(path+"."+k, "."), r)
		}
		return m
	case []any:
		out := []any{}
		n := r.IntN(4)
		if len(in.lengths) > 0 && r.IntN(3) == 0 {
			n = in.lengths[r.IntN(len(in.lengths))]
		}
		for range n {
			out = append(out, in.random(v[0], path+".*", r))
		}
		return out
	case bool:
		return r.IntN(2) == 0
	case json.Number:
		if n := in.numbers[r.IntN(len(in.numbers))]; r.IntN(3) > 0 {
			return json.Number(strconv.FormatFloat(float(json.Number(n))+float64(r.IntN(3)-1), 'f', -1, 64))
		}
		return []json.Number{"-5", "42", "3.50", "1e3", "1234567", "0.125", "1.005", "-0.001", "2.5"}[r.IntN(9)]
	default:
		if strings.HasPrefix(path, "p.") {
			return fmt.Sprint("u", r.IntN(1000))
		}
		// What the app was heard to compare it with, or any word of its code.
		var heard []string
		for _, s := range in.specials {
			if w, ok := s.val.(string); ok && s.path == path {
				heard = append(heard, w)
			}
		}
		if len(heard) > 0 && r.IntN(3) == 0 {
			return heard[r.IntN(len(heard))]
		}
		if w := in.words[r.IntN(len(in.words))]; r.IntN(2) == 0 {
			return w
		}
		if r.IntN(8) == 0 {
			return ""
		}
		return awkward[r.IntN(len(awkward))] + strconv.Itoa(r.IntN(100000)) // unlike the others, as React keys have to be
	}
}
