package main

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Node is a piece of a template, in a form any language can fill: text, a
// value, a choice or a loop. A path is "0.a0.title": the variable, 0 being
// the data and each loop adding one, then keys.
type Node struct {
	T     string `json:"t,omitempty"`     // HTML as it is
	V     string `json:"v,omitempty"`     // a value, escaped
	Ops   []Op   `json:"ops,omitempty"`   // how it is written
	On    string `json:"on,omitempty"`    // a choice by this value
	Cases []Case `json:"cases,omitempty"` // the first that holds
	Else  []Node `json:"else,omitempty"`
	Each  string `json:"each,omitempty"` // a loop over this list
	Do    []Node `json:"do,omitempty"`
}

type Case struct {
	Op   string `json:"op"` // eq, lt, empty
	Val  any    `json:"val"`
	Then []Node `json:"then"`
}

// fillTree fails on a value its ops do not take, as a date they cannot read.
func fillTree(nodes []Node, data any) (string, bool) {
	var b strings.Builder
	ok := fillNodes(&b, nodes, []any{data})
	return b.String(), ok
}

func fillNodes(b *strings.Builder, nodes []Node, vars []any) bool {
	for _, n := range nodes {
		switch {
		case n.V != "":
			s, ok := apply(lookup(n.V, vars), n.Ops)
			if !ok {
				return false
			}
			b.WriteString(escape(s))
		case n.On != "":
			v, then := lookup(n.On, vars), n.Else
			for _, c := range n.Cases {
				if c.holds(v) {
					then = c.Then
					break
				}
			}
			if !fillNodes(b, then, vars) {
				return false
			}
		case n.Each != "":
			list, _ := lookup(n.Each, vars).([]any)
			for _, item := range list {
				if !fillNodes(b, n.Do, append(vars[:len(vars):len(vars)], item)) {
					return false
				}
			}
		default:
			b.WriteString(n.T)
		}
	}
	return true
}

func lookup(path string, vars []any) any {
	keys := strings.Split(path, ".")
	i, _ := strconv.Atoi(keys[0])
	v := vars[i]
	for _, k := range keys[1:] {
		m, _ := v.(map[string]any)
		v = m[k]
	}
	return v
}

func (c Case) holds(v any) bool {
	switch c.Op {
	case "empty":
		l, ok := v.([]any)
		return ok && len(l) == 0
	case "lt":
		n, ok := v.(json.Number)
		return ok && float(n) < float(c.Val.(json.Number))
	}
	if n, ok := v.(json.Number); ok {
		m, ok := c.Val.(json.Number)
		return ok && float(n) == float(m)
	}
	if _, ok := v.([]any); ok {
		return false
	}
	if _, ok := v.(map[string]any); ok {
		return false
	}
	return v == c.Val
}

func float(n json.Number) float64 { f, _ := n.Float64(); return f }

// text is v as JavaScript writes it.
func text(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case json.Number:
		f := float(v)
		if f == 0 || math.Abs(f) >= 1e21 || math.Abs(f) < 1e-6 {
			if f == 0 {
				return "0"
			}
			return strconv.FormatFloat(f, 'g', -1, 64)
		}
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return ""
}

var escaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")

func escape(s string) string { return escaper.Replace(s) }

func show(nodes []Node) string {
	var b strings.Builder
	for _, n := range nodes {
		switch {
		case n.V != "":
			b.WriteString("{" + n.V)
			for _, o := range n.Ops {
				b.WriteString(" | " + o.Op)
			}
			b.WriteString("}")
		case n.On != "":
			for i, c := range n.Cases {
				fmt.Fprintf(&b, "{%s %s %s %v}%s", []string{"if", "elif"}[min(i, 1)], n.On, c.Op, c.Val, show(c.Then))
			}
			fmt.Fprintf(&b, "{else}%s{end}", show(n.Else))
		case n.Each != "":
			fmt.Fprintf(&b, "{each %s}%s{end}", n.Each, show(n.Do))
		default:
			b.WriteString(n.T)
		}
	}
	return b.String()
}
