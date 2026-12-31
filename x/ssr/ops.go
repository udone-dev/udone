package main

import (
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

// Op is what the app does to a value before it shows it.
type Op struct {
	Op   string `json:"op"` // upper, lower, trim, slice, fixed, number, iso, date
	Args []int  `json:"args,omitempty"`
	// number
	Min     int    `json:"min,omitempty"`
	Max     int    `json:"max,omitempty"`
	Percent bool   `json:"percent,omitempty"`
	Before  string `json:"before,omitempty"`
	After   string `json:"after,omitempty"`
	Minus   string `json:"minus,omitempty"`
	Group   string `json:"group,omitempty"`
	Sizes   []int  `json:"sizes,omitempty"`
	From    int    `json:"from,omitempty"`
	Decimal string `json:"decimal,omitempty"`
	// date
	Zone  string     `json:"zone,omitempty"`
	Parts []DatePart `json:"parts,omitempty"`
}

type DatePart struct {
	Lit   string   `json:"lit,omitempty"`
	Field string   `json:"field,omitempty"`
	Width int      `json:"width,omitempty"`
	Cycle string   `json:"cycle,omitempty"`
	Names []string `json:"names,omitempty"`
}

// apply gives v as the ops write it, or false if v is not what they take: the
// page is then the app's to render.
func apply(v any, ops []Op) (string, bool) {
	for _, o := range ops {
		switch o.Op {
		case "upper", "lower", "trim", "slice":
			s, ok := v.(string)
			if !ok {
				return "", false
			}
			switch o.Op {
			case "upper":
				v = cases.Upper(language.Und).String(s)
			case "lower":
				v = cases.Lower(language.Und).String(s)
			case "trim":
				v = strings.TrimFunc(s, func(r rune) bool {
					return strings.ContainsRune(" \t\n\v\f\r\u00a0\ufeff\u2028\u2029\u3000\u1680\u202f\u205f", r) || r >= 0x2000 && r <= 0x200a
				})
			case "slice":
				u := utf16.Encode([]rune(s))
				lo, hi := 0, len(u)
				if len(o.Args) > 0 {
					lo = min(o.Args[0], len(u))
				}
				if len(o.Args) > 1 {
					hi = max(lo, min(o.Args[1], len(u)))
				}
				v = string(utf16.Decode(u[lo:hi]))
			}
		case "fixed", "number":
			n, ok := v.(json.Number)
			if !ok || math.Abs(float(n)) >= 1e21 {
				return "", false
			}
			v = o.number(float(n))
		case "iso", "date":
			t, ok := parseTime(v)
			if !ok {
				return "", false
			}
			if o.Op == "iso" {
				v = t.UTC().Format("2006-01-02T15:04:05.000Z")
				continue
			}
			s, ok := o.date(t)
			if !ok {
				return "", false
			}
			v = s
		default:
			return "", false
		}
	}
	return text(v), true
}

func (o Op) number(f float64) string {
	lo, hi := o.Min, o.Max
	if o.Op == "fixed" {
		lo, hi = o.Args[0], o.Args[0]
	}
	r := new(big.Rat).SetFloat64(math.Abs(f))
	if o.Percent {
		r.Mul(r, big.NewRat(100, 1))
	}
	s := r.FloatString(hi) // half away from zero, exactly
	whole, frac, _ := strings.Cut(s, ".")
	for len(frac) > lo && strings.HasSuffix(frac, "0") {
		frac = frac[:len(frac)-1]
	}
	if o.Op == "number" && o.Group != "" && len(whole) >= o.From {
		var groups []string
		size := o.Sizes[0]
		for len(whole) > size {
			groups = append(groups, whole[len(whole)-size:])
			whole = whole[:len(whole)-size]
			size = o.Sizes[1]
		}
		slices.Reverse(groups)
		whole = strings.Join(append([]string{whole}, groups...), o.Group)
	}
	out := whole
	if frac != "" {
		if o.Op == "fixed" {
			out += "." + frac
		} else {
			out += o.Decimal + frac
		}
	}
	out = o.Before + out + o.After
	if f < 0 {
		if o.Op == "fixed" {
			return "-" + out
		}
		return o.Minus + out
	}
	return out
}

// parseTime reads the times an API gives: RFC 3339, a date alone, or
// milliseconds. JavaScript takes more, much of it as it likes.
func parseTime(v any) (time.Time, bool) {
	switch v := v.(type) {
	case json.Number:
		f := float(v)
		if math.Abs(f) > 8.64e15 {
			return time.Time{}, false
		}
		return time.UnixMilli(int64(f)), true
	case string:
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02"} {
			if t, err := time.Parse(layout, v); err == nil {
				return t.Truncate(time.Millisecond), true
			}
		}
	}
	return time.Time{}, false
}

func (o Op) date(t time.Time) (string, bool) {
	zone, err := time.LoadLocation(o.Zone)
	if err != nil {
		return "", false
	}
	t = t.In(zone)
	var b strings.Builder
	for _, p := range o.Parts {
		var n int
		switch p.Field {
		case "":
			b.WriteString(p.Lit)
			continue
		case "year":
			if n = t.Year(); p.Width == 2 {
				n %= 100
			}
		case "month":
			if n = int(t.Month()); p.Names != nil {
				b.WriteString(p.Names[n-1])
				continue
			}
		case "weekday":
			b.WriteString(p.Names[t.Weekday()])
			continue
		case "ampm":
			b.WriteString(p.Names[t.Hour()/12])
			continue
		case "day":
			n = t.Day()
		case "hour":
			switch n = t.Hour(); p.Cycle {
			case "h12":
				n = (n+11)%12 + 1
			case "h11":
				n %= 12
			}
		case "minute":
			n = t.Minute()
		case "second":
			n = t.Second()
		}
		fmt.Fprintf(&b, "%0*d", min(p.Width, 2), n)
	}
	return b.String(), true
}
