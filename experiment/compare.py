"""Compares the files below two directories; HTML by bytes, then by tokens with sorted attributes."""
import difflib, pathlib, sys
from html.parser import HTMLParser

class Tokens(HTMLParser):
    def __init__(self, text):
        super().__init__(convert_charrefs=True)
        self.out = []
        self.feed(text)
        self.close()
    def handle_starttag(self, tag, attrs):
        self.out.append("<" + tag + "".join(f" {k}={v!r}" for k, v in sorted(attrs, key=lambda a: a[0])) + ">")
    handle_startendtag = handle_starttag
    def handle_endtag(self, tag): self.out.append(f"</{tag}>")
    def handle_data(self, data): self.out.append(repr(data))
    def handle_comment(self, data): self.out.append(f"<!--{data}-->")

a, b = map(pathlib.Path, sys.argv[1:3])
def files(d): return {p.relative_to(d).as_posix(): p.read_bytes() for p in d.rglob("*") if p.is_file()}
fa, fb = files(a), files(b)
same = order = 0
details, differ, only = [], [], []
html = sorted(n for n in fa.keys() | fb.keys() if n.endswith(".html"))
for n in html:
    if n not in fa or n not in fb:
        only.append(("- " if n in fa else "+ ") + n)
    elif fa[n] == fb[n]:
        same += 1
    else:
        ta, tb = Tokens(fa[n].decode()).out, Tokens(fb[n].decode()).out
        if ta == tb:
            order += 1
            continue
        d = [l for l in list(difflib.unified_diff(ta, tb, lineterm="", n=0))[2:] if not l.startswith("@@")]
        differ.append(f"{n} (-{sum(l[0] == '-' for l in d)} +{sum(l[0] == '+' for l in d)})")
        details += [f"  {n}:"] + ["    " + l for l in d]
other = sorted(n for n in fa.keys() | fb.keys() if not n.endswith(".html") and fa.get(n) != fb.get(n))
print(f"## {a.parent.name} {b.name} against {a.name}: {len(html)} HTML files, {same} the same bytes, {order} but for the order of attributes or escapes, {len(differ)} differ, {len(only)} in one only; other files that differ: {other}")
if only: print("  in one only:", only)
if differ: print("  differ:", differ)
print("\n".join(details))
