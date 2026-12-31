"""PROTOTYPE: fills the same templates in Python, and compares with Go's output.

python fill.py RESULTS.json...
"""
import json
import sys
from datetime import datetime, timedelta, timezone
from decimal import ROUND_HALF_UP, Decimal, getcontext
from zoneinfo import ZoneInfo

getcontext().prec = 400


class LeaveToApp(Exception):
    pass


def number(o, v):
    if not is_number(v):
        raise LeaveToApp
    fixed = o["op"] == "fixed"
    lo, hi = (o["args"][0],) * 2 if fixed else (o.get("min", 0), o.get("max", 0))
    d = abs(Decimal(v)) * (100 if o.get("percent") else 1)
    whole, _, frac = format(d.quantize(Decimal(1).scaleb(-hi), ROUND_HALF_UP), "f").partition(".")
    while len(frac) > lo and frac.endswith("0"):
        frac = frac[:-1]
    if o.get("group") and len(whole) >= o["from"]:
        groups, size = [], o["sizes"][0]
        while len(whole) > size:
            groups.insert(0, whole[-size:])
            whole, size = whole[:-size], o["sizes"][1]
        whole = o["group"].join([whole, *groups])
    out = o.get("before", "") + whole + ((o.get("decimal", ".") + frac) if frac else "") + o.get("after", "")
    return (("-" if fixed else o["minus"]) if v < 0 else "") + out


def date(o, v):
    try:
        if is_number(v):
            t = datetime(1970, 1, 1, tzinfo=timezone.utc) + timedelta(milliseconds=v)
        else:
            t = datetime.fromisoformat(v)
            t = t if t.tzinfo else t.replace(tzinfo=timezone.utc)
    except (TypeError, ValueError):
        raise LeaveToApp
    if o["op"] == "iso":
        return t.astimezone(timezone.utc).strftime("%Y-%m-%dT%H:%M:%S.") + f"{t.microsecond // 1000:03d}Z"
    t = t.astimezone(ZoneInfo(o["zone"]))
    out = ""
    for p in o["parts"]:
        f = p.get("field")
        if not f:
            out += p.get("lit", "")
        elif f == "weekday":
            out += p["names"][t.isoweekday() % 7]
        elif f == "ampm":
            out += p["names"][t.hour // 12]
        elif "names" in p:
            out += p["names"][t.month - 1]
        else:
            n = getattr(t, f)
            if f == "year" and p["width"] == 2:
                n %= 100
            if p.get("cycle") == "h12":
                n = (n + 11) % 12 + 1
            elif p.get("cycle") == "h11":
                n %= 12
            out += str(n).zfill(min(p["width"], 2))
    return out


def written(v, ops):
    for o in ops:
        op = o["op"]
        if op in ("fixed", "number"):
            v = number(o, v)
        elif op in ("iso", "date"):
            v = date(o, v)
        elif not isinstance(v, str):
            raise LeaveToApp
        elif op == "slice":
            u = v.encode("utf-16-le")  # JavaScript counts these units
            a = [2 * n for n in o.get("args", [])]
            v = u[slice(*(a if len(a) > 1 else [a[0] if a else 0, None]))].decode("utf-16-le", "replace")
        else:
            v = {"upper": str.upper, "lower": str.lower, "trim": str.strip}[op](v)
    return text(v)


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
            out.append(escape(written(lookup(n["v"], vars), n.get("ops", []))))
        elif "on" in n:
            v = lookup(n["on"], vars)
            out.append(fill(next((c["then"] for c in n["cases"] if holds(c, v)), n.get("else")), vars))
        elif "each" in n:
            out.extend(fill(n["do"], vars + [item]) for item in lookup(n["each"], vars) or [])
        else:
            out.append(n.get("t", ""))
    return "".join(out)


def filled(nodes, d):
    try:
        return fill(nodes, [d])
    except LeaveToApp:
        return ""


for name in sys.argv[1:]:
    with open(name, encoding="utf-8") as f:
        for r in json.load(f):
            for part in ("Head", "Body"):
                if r[part] is None:
                    continue
                same = sum(filled(r[part], c["D"]) == c[part] for c in r["Cases"])
                print(f"{r['Name']}, {part.lower()}: {same} of {len(r['Cases'])} as Go fills it")
