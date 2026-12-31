package main

import (
	"cmp"
	"regexp"
	"slices"
	"strings"

	"github.com/foalk-inc/udone/internal/tsgo/ast"
	"github.com/foalk-inc/udone/internal/tsgo/core"
	"github.com/foalk-inc/udone/internal/tsgo/parser"
	"github.com/foalk-inc/udone/internal/tsgo/scanner"
)

// framework is a module whose own comparisons say nothing about the app.
var framework = regexp.MustCompile(`/npm/[^/]+/(react|react-dom|scheduler|react-refresh|preact|solid-js|@?solidjs)/`)

// instrument rewrites a script so that each comparison, sum, look-up and
// length it takes is told to track first, while a page is probed. What it
// gives is never served to anyone.
func instrument(url, src string) string {
	file := parser.ParseSourceFile(ast.SourceFileParseOptions{FileName: "/m.js"}, src, core.ScriptKindJS)
	type change struct {
		pos, end int
		open     bool
		text     string
	}
	var changes []change
	start := func(n *ast.Node) int { return scanner.SkipTrivia(src, n.Pos()) }
	around := func(n *ast.Node, before, after string, visit func()) {
		changes = append(changes, change{start(n), start(n), true, " " + before})
		visit()
		changes = append(changes, change{n.End(), n.End(), false, after})
	}
	var visit func(n *ast.Node) bool
	kids := func(n *ast.Node) func() { return func() { n.ForEachChild(visit) } }
	visit = func(n *ast.Node) bool {
		switch n.Kind {
		case ast.KindBinaryExpression:
			b := n.AsBinaryExpression()
			op := src[start(b.OperatorToken):b.OperatorToken.End()]
			switch op {
			case "===", "==", "!==", "!=", "<", ">", "<=", ">=", "+", "-", "*", "/", "%", "**":
				changes = append(changes, change{start(b.OperatorToken), b.OperatorToken.End(), true, `,"` + op + `",`})
				around(n, "__bin(", ")", kids(n))
				return false
			case "+=", "-=", "*=", "/=":
				if b.Left.Kind == ast.KindIdentifier {
					name := src[start(b.Left):b.Left.End()]
					changes = append(changes, change{start(b.OperatorToken), b.OperatorToken.End(), true, `=__bin(` + name + `,"` + op[:1] + `",`})
					visit(b.Right)
					changes = append(changes, change{n.End(), n.End(), false, ")"})
					return false
				}
			}
		case ast.KindPropertyAccessExpression:
			p := n.AsPropertyAccessExpression()
			if p.Name().Text() == "length" && p.Expression.Kind != ast.KindSuperKeyword {
				around(p.Expression, "__len(", ")", func() { visit(p.Expression) })
				if p.QuestionDotToken == nil && p.Flags&ast.NodeFlagsOptionalChain != 0 {
					// a?.b.length: cut off from the "?.", it needs its own.
					changes = append(changes, change{p.Expression.End(), start(p.Name()), true, "?."})
				}
				return false
			}
		case ast.KindElementAccessExpression:
			e := n.AsElementAccessExpression()
			if k := e.ArgumentExpression.Kind; k != ast.KindStringLiteral && k != ast.KindNumericLiteral {
				visit(e.Expression)
				table := ""
				if plain(e.Expression) {
					table = "," + src[start(e.Expression):e.Expression.End()]
				}
				around(e.ArgumentExpression, "__key((", ")"+table+")", func() { visit(e.ArgumentExpression) })
				return false
			}
		case ast.KindSwitchStatement:
			s := n.AsSwitchStatement()
			around(s.Expression, "__switch(", ")", func() { visit(s.Expression) })
			visit(s.CaseBlock)
			return false
		case ast.KindCaseClause:
			c := n.AsCaseOrDefaultClause()
			around(c.Expression, "__case(", ")", func() { visit(c.Expression) })
			for _, s := range c.Statements.Nodes {
				visit(s)
			}
			return false
		case ast.KindPrefixUnaryExpression:
			u := n.AsPrefixUnaryExpression()
			if (u.Operator == ast.KindMinusToken || u.Operator == ast.KindPlusToken) && u.Operand.Kind != ast.KindNumericLiteral {
				around(u.Operand, "__num(", ")", func() { visit(u.Operand) })
				return false
			}
		}
		n.ForEachChild(visit)
		return false
	}
	file.AsNode().ForEachChild(visit)
	slices.SortStableFunc(changes, func(a, b change) int {
		if a.pos != b.pos || a.open == b.open {
			return cmp.Compare(a.pos, b.pos)
		}
		if a.open {
			return 1
		}
		return -1
	})
	var out strings.Builder
	at := 0
	for _, c := range changes {
		out.WriteString(src[at:c.pos])
		out.WriteString(c.text)
		at = c.end
	}
	out.WriteString(src[at:])
	return out.String()
}

// plain reports whether reading e twice is the same as once.
func plain(e *ast.Node) bool {
	for e.Kind == ast.KindPropertyAccessExpression && e.AsPropertyAccessExpression().QuestionDotToken == nil {
		e = e.AsPropertyAccessExpression().Expression
	}
	return e.Kind == ast.KindIdentifier
}

// track hears what the app does with the marks: what it compares them with,
// how it writes them, and what it does that a template cannot.
const track = `<script>(() => {
  const w = window.__track = {compared: [], ops: {}, unsafe: {}, visitor: {}};
  const whole = /^(zq\d{5}z|zo\d{8}z|8\d{5}7)$/, part = /zq\d{5}z|zo\d{8}z|8\d{5}7/;
  const S = String, J = JSON.stringify, isNum = (v) => typeof v === "number";
  const {test} = RegExp.prototype, is = (r, v) => Reflect.apply(test, r, [v]);
  const mark = (v) => (typeof v === "string" || isNum(v)) && is(whole, S(v));
  const has = (v) => (typeof v === "string" || isNum(v)) && is(part, S(v));
  let busy = false; const ours = (at = 4) => { const l = (new Error().stack || "").split("\n")[at] || ""; return !/\/npm\/[^/]+\/(react|react-dom|scheduler|react-refresh|preact|solid-js|@?solidjs)\//.test(l) && /https?:/.test(l); };
  const unsafe = (v, why) => { w.unsafe[S(v)] = why; };
  const visitor = (why) => { w.visitor[why] = true; };
  const seen = (m, op, v) => { if ((typeof v === "string" && v !== "") || isNum(v)) w.compared.push([S(m), op, v]); };
  const each = (m, list) => { const l = [...list]; l.length > 200 ? unsafe(m, "looked up in a large table") : l.forEach((v) => mark(v) ? v !== m && unsafe(m, "compared with other data") : seen(m, "===", v)); };
  const calc = {"===": (a, b) => a === b, "==": (a, b) => a == b, "!==": (a, b) => a !== b, "!=": (a, b) => a != b, "<": (a, b) => a < b, ">": (a, b) => a > b, "<=": (a, b) => a <= b, ">=": (a, b) => a >= b, "+": (a, b) => a + b, "-": (a, b) => a - b, "*": (a, b) => a * b, "/": (a, b) => a / b, "%": (a, b) => a % b, "**": (a, b) => a ** b};
  window.__bin = (a, op, b) => {
    const x = has(a), y = has(b);
    if (x || y) {
      const m = x ? a : b, o = x ? b : a;
      if ("+-*/%**".includes(op)) { if (op !== "+" || (typeof a !== "string" && typeof b !== "string")) unsafe(m, "computed with (" + op + ")"); }
      else if (x && y) { if (a !== b) unsafe(m, "compared with other data"); }
      else if (!mark(m)) { if (typeof o === "string" && o !== "") unsafe(m, "compared after it was changed"); }
      else seen(m, op, o);
    }
    return calc[op](a, b);
  };
  window.__len = (v) => { if (typeof v === "string" && has(v)) unsafe(v, "its length is read"); return v; };
  window.__num = (v) => { if (has(v)) unsafe(v, "computed with"); return v; };
  let on; window.__switch = (v) => (on = v); window.__case = (v) => { if (has(on)) mark(on) && !has(v) ? seen(on, "===", v) : on !== v && unsafe(on, "compared with other data"); return v; };
  window.__key = (k, o) => { if (has(k)) mark(k) && o && typeof o === "object" ? each(k, Object.keys(o)) : unsafe(k, "looked up"); return k; };

  // What a mark is written as is a mark of its own.
  const op = (m, o) => {
    m = S(m); const i = m.startsWith("8") ? m.slice(4, 6) : m.slice(-3, -1);
    const of = m.startsWith("8") ? m.slice(0, 4) + "007" : m.slice(0, -3) + "00z", key = of + J(o);
    let h = 7; for (const c of key) h = (h * 31 + c.codePointAt(0)) % 999983;
    const id = S(h).padStart(6, "0"); w.ops[id] = {of, op: o};
    return "zo" + id + i + "z";
  };
  const hook = (proto, name, f) => { const real = proto[name]; Object.defineProperty(proto, name, {configurable: true, writable: true, value: function (...a) { if (busy) return real.apply(this, a); busy = true; let r; try { r = f.call(this, real, a); } finally { busy = false; } return r === undefined ? real.apply(this, a) : r; }}); };
  const str = String.prototype, slice = str.slice;
  for (const [name, o] of [["toUpperCase", "upper"], ["toLowerCase", "lower"], ["trim", "trim"], ["slice", "slice"], ["substring", "slice"]])
    hook(str, name, function (real, a) { const v = S(this); if (!has(v) || !ours()) return; if (mark(v) && a.every((n) => isNum(n) && n >= 0) && (a.length < 2 || a[0] <= a[1])) return op(v, {op: o, args: a}); unsafe(v, "." + name); });
  for (const name of ["startsWith", "endsWith", "includes", "indexOf", "lastIndexOf", "match", "matchAll", "search", "localeCompare", "charAt", "charCodeAt", "codePointAt", "at", "split", "replace", "replaceAll", "normalize", "padStart", "padEnd", "repeat"])
    hook(str, name, function (real, a) { const v = has(S(this)) ? S(this) : a.find(has); if (v !== undefined && ours()) unsafe(v, "." + name); });
  for (const name of ["test", "exec"]) hook(RegExp.prototype, name, (real, a) => { if (has(a[0]) && ours()) unsafe(a[0], "a regular expression"); });
  for (const name of ["includes", "indexOf", "lastIndexOf"]) hook(Array.prototype, name, function (real, a) { if (has(a[0]) && ours()) each(a[0], this); });
  for (const name of ["get", "has"]) hook(Map.prototype, name, function (real, a) { if (has(a[0]) && ours()) each(a[0], this.keys()); });
  hook(Set.prototype, "has", function (real, a) { if (has(a[0]) && ours()) each(a[0], this); });
  hook(Object, "hasOwn", (real, a) => { if (has(a[1]) && ours()) each(a[1], Object.keys(a[0])); });
  hook(Object.prototype, "hasOwnProperty", function (real, a) { if (has(a[0]) && ours()) each(a[0], Object.keys(this)); });
  for (const name of Object.getOwnPropertyNames(Math)) if (typeof Math[name] === "function") hook(Math, name, (real, a) => { if (name === "random") { if (ours()) visitor("Math.random"); } else { const v = a.find(has); if (v !== undefined && ours()) unsafe(v, "Math." + name); } });
  for (const name of ["parseInt", "parseFloat"]) hook(window, name, (real, a) => { if (has(a[0])) unsafe(a[0], name); });

  // Numbers and dates, by what the locale's own format does.
  const NF = Intl.NumberFormat, DF = Intl.DateTimeFormat, nf = NF.prototype.formatToParts, df = DF.prototype.formatToParts;
  const numberFormat = (f) => {
    const r = f.resolvedOptions(), p = nf.call(f, 1234567890.5), n = nf.call(f, -1), digits = p.filter((x) => x.type === "integer").map((x) => x.value.length);
    const first = p.findIndex((x) => x.type === "integer"), last = p.findLastIndex((x) => ["integer", "fraction"].includes(x.type)), text = (l) => l.map((x) => x.value).join("");
    if (r.notation !== "standard" || r.numberingSystem !== "latn" || r.maximumSignificantDigits || r.roundingIncrement !== 1 || r.signDisplay !== "auto" || n[0].type !== "minusSign") return null;
    return {op: "number", min: r.minimumFractionDigits, max: r.maximumFractionDigits, percent: r.style === "percent", before: text(p.slice(0, first)), after: text(p.slice(last + 1)),
      minus: n[0].value, group: p.find((x) => x.type === "group")?.value ?? "", sizes: [digits.at(-1), digits.at(-2) ?? digits.at(-1)], from: nf.call(new NF(r.locale, {useGrouping: r.useGrouping}), 1234).some((x) => x.type === "group") ? 4 : 5,
      decimal: nf.call(new NF(r.locale, {minimumFractionDigits: 1}), 1.5).find((x) => x.type === "decimal").value};
  };
  const RD = window.__date;
  const dateFormat = (f) => {
    const r = f.resolvedOptions();
    if (r.calendar !== "gregory" || r.numberingSystem !== "latn") return null;
    const at = (y, mo, d, h) => df.call(f, new RD(RD.UTC(y, mo, d, h, 5, 6))), low = at(2001, 1, 3, 4), utc = new DF(r.locale, {...f.__o, timeZone: "UTC"});
    const names = (type, dates) => dates.map((d) => df.call(utc, d).find((x) => x.type === type).value);
    const parts = [];
    df.call(utc, new RD(RD.UTC(2001, 1, 3, 4, 5, 6))).forEach((x) => {
      if (x.type === "literal") parts.push({lit: x.value});
      else if (x.type === "month" && !/^\d+$/.test(x.value)) parts.push({field: "month", names: names("month", Array.from({length: 12}, (_, i) => new RD(RD.UTC(2001, i, 3))))});
      else if (x.type === "weekday") parts.push({field: "weekday", names: names("weekday", Array.from({length: 7}, (_, i) => new RD(RD.UTC(2001, 3, 1 + i))))});
      else if (x.type === "dayPeriod") parts.push({field: "ampm", names: names("dayPeriod", [new RD(RD.UTC(2001, 1, 3, 4)), new RD(RD.UTC(2001, 1, 3, 16))])});
      else if (["year", "month", "day", "hour", "minute", "second"].includes(x.type)) parts.push({field: x.type, width: x.value.length, ...(x.type === "hour" ? {cycle: r.hourCycle} : {})});
      else parts.push(null);
    });
    return parts.includes(null) ? null : {op: "date", zone: r.timeZone, parts};
  };
  const written = (...a) => { const was = busy; busy = true; try { return write(...a); } finally { busy = was; } };
  const write = (m, f, make, loc, o, zone) => {
    if (loc === undefined || (Array.isArray(loc) && !loc.length)) { visitor("a format with no locale named"); return; }
    if (zone && !o?.timeZone) { visitor("a date with no timeZone named"); return; }
    f.__o = o; const d = make(f); if (!d) { unsafe(m, "a format udone does not know"); return; }
    return op(m, d);
  };
  hook(Number.prototype, "toFixed", function (real, a) { if (mark(+this)) return op(+this, {op: "fixed", args: [a[0] ?? 0]}); });
  hook(Number.prototype, "toPrecision", function () { if (mark(+this)) unsafe(+this, ".toPrecision"); });
  hook(Number.prototype, "toLocaleString", function (real, [loc, o]) { if (mark(+this)) return written(+this, new NF(loc, o), numberFormat, loc, o, false); });
  Intl.NumberFormat = new Proxy(NF, {construct: (t, [loc, o]) => { const f = new NF(loc, o); Object.defineProperty(f, "format", {value: (v) => mark(v) ? written(v, f, numberFormat, loc, o, false) ?? "" : Reflect.get(NF.prototype, "format", f)(v)}); return f; }});
  class TD extends RD {
    constructor(...a) {
      if (a.length === 0) { super(window.__now); this.__m = "zq99900z"; }
      else if (a.length === 1 && a[0] instanceof TD && a[0].__m) { super(0); this.__m = a[0].__m; }
      else if (a.length === 1 && mark(a[0])) { super(0); this.__m = a[0]; }
      else super(...a);
    }
    static now() { if (ours(3)) visitor("Date.now"); return window.__now; }
  }
  for (const name of Object.getOwnPropertyNames(RD.prototype)) if (name !== "constructor") hook(TD.prototype, name, function (real, a) {
    const m = this.__m; if (!m || !ours()) return;
    if (name === "toISOString" || name === "toJSON") return op(m, {op: "iso"});
    if (/^toLocale/.test(name)) {
      const kind = {toLocaleDateString: ["year", "month", "day"], toLocaleTimeString: ["hour", "minute", "second"], toLocaleString: ["year", "month", "day", "hour", "minute", "second"]}[name];
      const o = a[1] || {}, set = Object.keys(o).some((k) => ["weekday", "year", "month", "day", "hour", "minute", "second", "dateStyle", "timeStyle"].includes(k)) ? o : {...o, ...Object.fromEntries(kind.map((k) => [k, "numeric"]))};
      if (set === o && !o.dateStyle && !o.timeStyle && !(name === "toLocaleDateString" ? ["year", "month", "day", "weekday"] : ["hour", "minute", "second", ...(name === "toLocaleString" ? ["year", "month", "day", "weekday"] : [])]).some((k) => k in o)) { unsafe(m, "a format udone does not know"); return; }
      return written(m, new DF(a[0], set), dateFormat, a[0], set, true) ?? "";
    }
    if (/^get(?!UTC|Time)|^to(Date|Time)?String$/.test(name)) visitor("a date in the visitor's time zone"); else unsafe(m, "a date's " + name);
  });
  TD.prototype[Symbol.toPrimitive] = function (hint) { if (this.__m) unsafe(this.__m, "a date computed with"); return RD.prototype[Symbol.toPrimitive].call(this, hint); };
  window.Date = TD;
  Intl.DateTimeFormat = new Proxy(DF, {construct: (t, [loc, o]) => { const f = new DF(loc, o); Object.defineProperty(f, "format", {value: (v) => { const m = v === undefined ? "zq99900z" : v?.__m ?? v; return mark(m) ? written(m, f, dateFormat, loc, o || {}, true) ?? "" : Reflect.get(DF.prototype, "format", f)(v); }}); return f; }});

  // What only the visitor's browser knows.
  hook(Storage.prototype, "getItem", (real, a) => { if (ours()) visitor("what the browser has stored"); });
  hook(window, "matchMedia", () => { if (ours()) visitor("matchMedia"); });
  const read = (o, name, why) => { const d = Object.getOwnPropertyDescriptor(o, name); if (d?.get) Object.defineProperty(o, name, {...d, get() { if (!busy && ours(3)) visitor(why); return d.get.call(this); }}); };
  for (const name of ["innerWidth", "innerHeight", "devicePixelRatio", "scrollY", "localStorage", "sessionStorage"]) read(window, name, "window." + name);
  for (const name of ["language", "languages", "userAgent", "onLine"]) read(Navigator.prototype, name, "navigator." + name);
  read(Document.prototype, "cookie", "document.cookie");
  for (const name of ["getBoundingClientRect"]) hook(Element.prototype, name, () => { if (ours()) visitor("the size of an element"); });
  for (const name of ["offsetWidth", "offsetHeight"]) read(HTMLElement.prototype, name, "the size of an element");
  for (const name of ["clientWidth", "clientHeight"]) read(Element.prototype, name, "the size of an element");
})()</script>`
