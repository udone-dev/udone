// Package srcmap says where in a source file a place in the code compiled
// from it comes from. Code carries its source map as browsers read it, in a
// comment on its last line, so that each step that rewrites the code can hand
// the map on.
package srcmap

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode/utf16"
)

// comment starts the last line of code that carries its map.
const comment = "\n//# sourceMappingURL=data:application/json;base64,"

// Map is a source map: for each line of the code, where its parts come from.
type Map struct {
	sources []string
	lines   [][]segment
}

// segment says where the code from column on comes from, with every number
// counted from 0, columns in UTF-16 units, as source maps have them.
type segment struct {
	column               int
	source               int // the index of the source; -1: from none
	fromLine, fromColumn int
}

// Attach is code with the JSON of its source map in a comment at its end.
func Attach(code string, m []byte) string {
	return code + comment + base64.StdEncoding.EncodeToString(m)
}

// Attached reports whether code carries a map.
func Attached(code string) bool { return strings.Contains(code, comment) }

// Detach is code without the map it carries, and the map. It fails if code
// carries none that it can read.
func Detach(code string) (string, Map, error) {
	at := strings.LastIndex(code, comment)
	if at < 0 {
		return code, Map{}, errors.New("the code has no source map")
	}
	content, err := base64.StdEncoding.DecodeString(code[at+len(comment):])
	if err != nil {
		return code, Map{}, fmt.Errorf("source map: %w", err)
	}
	m, err := Parse(content)
	return code[:at], m, err
}

// Parse reads the JSON of a source map.
func Parse(content []byte) (Map, error) {
	var raw struct {
		Sources  []string `json:"sources"`
		Mappings string   `json:"mappings"`
	}
	if err := json.Unmarshal(content, &raw); err != nil {
		return Map{}, fmt.Errorf("source map: %w", err)
	}
	m := Map{sources: raw.Sources}
	var source, line, column int
	for group := range strings.SplitSeq(raw.Mappings, ";") {
		var segments []segment
		at := 0
		for field := range strings.SplitSeq(group, ",") {
			if field == "" {
				continue
			}
			n, err := decode(field)
			if err != nil {
				return Map{}, err
			}
			at += n[0]
			s := segment{column: at, source: -1}
			if len(n) >= 4 {
				source, line, column = source+n[1], line+n[2], column+n[3]
				if source < 0 || source >= len(raw.Sources) {
					return Map{}, fmt.Errorf("source map: no source %d", source)
				}
				s.source, s.fromLine, s.fromColumn = source, line, column
			}
			segments = append(segments, s)
		}
		m.lines = append(m.lines, segments)
	}
	return m, nil
}

// Source is where the code at line and column, counted from 1 as stacks
// have them, comes from, counted so too, and the name of that source. It
// reports false if the map does not say.
func (m Map) Source(line, column int) (source string, fromLine, fromColumn int, ok bool) {
	s, ok := m.at(line-1, column-1)
	if !ok {
		return "", 0, 0, false
	}
	return m.sources[s.source], s.fromLine + 1, s.fromColumn + 1, true
}

// at is the segment that holds line and column, counted from 0.
func (m Map) at(line, column int) (segment, bool) {
	if line < 0 || line >= len(m.lines) {
		return segment{}, false
	}
	segments := m.lines[line]
	i := sort.Search(len(segments), func(i int) bool { return segments[i].column > column }) - 1
	if i < 0 || segments[i].source < 0 {
		return segment{}, false
	}
	return segments[i], true
}

// Through is m, the map of code made from what inner is the map of, as a map
// to inner's sources.
func (m Map) Through(inner Map) Map {
	out := Map{sources: inner.sources, lines: make([][]segment, len(m.lines))}
	for i, segments := range m.lines {
		for _, s := range segments {
			from := segment{source: -1}
			if s.source >= 0 {
				if found, ok := inner.at(s.fromLine, s.fromColumn); ok {
					from = found
				}
			}
			from.column = s.column
			out.lines[i] = append(out.lines[i], from)
		}
	}
	return out
}

// Same is the map of code that is the source named name itself, for a step
// that rewrites code no compiler made.
func Same(name, code string) Map {
	m := Map{sources: []string{name}}
	line := 0
	for text := range strings.SplitSeq(code, "\n") {
		segments := make([]segment, len(utf16.Encode([]rune(text))))
		for i := range segments {
			segments[i] = segment{column: i, fromLine: line, fromColumn: i}
		}
		m.lines = append(m.lines, segments)
		line++
	}
	return m
}

// JSON is m as Parse reads it.
func (m Map) JSON() []byte {
	var mappings []byte
	var source, line, column int
	for i, segments := range m.lines {
		if i > 0 {
			mappings = append(mappings, ';')
		}
		at := 0
		for j, s := range segments {
			if j > 0 {
				mappings = append(mappings, ',')
			}
			mappings = encode(mappings, s.column-at)
			at = s.column
			if s.source < 0 {
				continue
			}
			mappings = encode(mappings, s.source-source)
			mappings = encode(mappings, s.fromLine-line)
			mappings = encode(mappings, s.fromColumn-column)
			source, line, column = s.source, s.fromLine, s.fromColumn
		}
	}
	content, _ := json.Marshal(map[string]any{ // not actionable: strings always marshal
		"version": 3, "sources": m.sources, "names": []string{}, "mappings": string(mappings),
	})
	return content
}

// digits are those of base64 VLQ, which source maps write numbers in.
const digits = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"

// decode reads the numbers of field, one segment: 1, 4 or 5.
func decode(field string) ([]int, error) {
	var numbers []int
	value, shift := 0, 0
	for _, c := range []byte(field) {
		digit := strings.IndexByte(digits, c)
		if digit < 0 || shift > 30 {
			return nil, fmt.Errorf("source map: %q is no segment", field)
		}
		value |= digit & 31 << shift
		if digit&32 != 0 {
			shift += 5
			continue
		}
		if value&1 != 0 {
			value = -(value >> 1)
		} else {
			value >>= 1
		}
		numbers = append(numbers, value)
		value, shift = 0, 0
	}
	if shift != 0 || !slices.Contains([]int{1, 4, 5}, len(numbers)) {
		return nil, fmt.Errorf("source map: %q is no segment", field)
	}
	return numbers, nil
}

// encode appends n to mappings.
func encode(mappings []byte, n int) []byte {
	value := n << 1
	if n < 0 {
		value = -n<<1 | 1
	}
	for {
		digit := value & 31
		value >>= 5
		if value > 0 {
			digit |= 32
		}
		mappings = append(mappings, digits[digit])
		if value == 0 {
			return mappings
		}
	}
}
