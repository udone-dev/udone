"""PROTOTYPE: fills the same templates in Python, and compares with Go's output.

python fill.py RESULTS.json...
"""
import json
import sys


def lookup(path, vars):
    first, *keys = path.split(".")
    v = vars[int(first)]
    for k in keys:
        v = v.get(k) if isinstance(v, dict) else None
    return v


def is_number(v):
    return isinstance(v, (int, float)) and not isinstance(v, bool)


def text(v):  # as JavaScript writes it
    if is_number(v):
        return str(int(v)) if v == int(v) else repr(v)
    return v if isinstance(v, str) else ""


def escape(s):
    return s.replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;").replace('"', "&quot;")


def holds(case, v):
    op, val = case["op"], case["val"]
    if op == "empty":
        return v == [] and isinstance(v, list)
    if op == "lt":
        return is_number(v) and v < val
    if is_number(v) or is_number(val):
        return is_number(v) and is_number(val) and v == val
    return type(v) is type(val) and v == val


def fill(nodes, vars):
    out = []
    for n in nodes or []:
        if "v" in n:
            out.append(escape(text(lookup(n["v"], vars))))
        elif "on" in n:
            v = lookup(n["on"], vars)
            out.append(fill(next((c["then"] for c in n["cases"] if holds(c, v)), n.get("else")), vars))
        elif "each" in n:
            out.extend(fill(n["do"], vars + [item]) for item in lookup(n["each"], vars) or [])
        else:
            out.append(n.get("t", ""))
    return "".join(out)


for name in sys.argv[1:]:
    with open(name, encoding="utf-8") as f:
        for r in json.load(f):
            for part in ("Head", "Body"):
                if r[part] is None:
                    continue
                same = sum(fill(r[part], [c["D"]]) == c[part] for c in r["Cases"])
                print(f"{r['Name']}, {part.lower()}: {same} of {len(r['Cases'])} as Go fills it")
