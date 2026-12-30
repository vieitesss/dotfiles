#!/usr/bin/env python3
"""Turn SVG logos into Blood tables that a film can squash, turn, extrude and light.

  uv run --with fonttools python icon.py a.svg b.svg ... > tables.txt

Prints, on a 24 x 24 grid: SHAPES (one row per outline: icon, first point, points, first triangle, triangles),
EDGE (outline points) and TRIS (three points plus edge flags for tri_inst). Paste them into the film.
Outlines are filled one by one: draw a hole as a shape of its own in the colour behind it.
Reads <path d>; other elements and transforms are reported, so convert those to paths first.
"""
import math, pathlib, re, sys
from fontTools.pens.recordingPen import DecomposingRecordingPen
from fontTools.svgLib.path import parse_path

if len(sys.argv) < 2: sys.exit(__doc__)


def outlines(d, unit):
    pen = DecomposingRecordingPen({}); parse_path(d, pen); found, cur = [], None
    for op, a in pen.value:
        if op == "moveTo": cur = a[0]; found.append([cur])
        elif op == "lineTo": cur = a[0]; found[-1].append(cur)
        elif op in ("curveTo", "qCurveTo"):
            p = [cur, *a]; size = sum(math.dist(u, v) for u, v in zip(p, p[1:])); n = max(2, min(12, round(size / unit / 0.55)))
            for i in range(1, n + 1):
                q, t = p, i / n
                while len(q) > 1: q = [((1 - t) * u[0] + t * v[0], (1 - t) * u[1] + t * v[1]) for u, v in zip(q, q[1:])]
                found[-1].append(q[0])
            cur = a[-1]
    for pts in found:
        keep = []
        for q in pts:
            if not keep or math.dist(q, keep[-1]) > 0.1 * unit: keep.append(q)
        while len(keep) > 1 and math.dist(keep[0], keep[-1]) <= 0.1 * unit: keep.pop()
        if len(keep) > 2: yield keep


def cross(a, b, c): return (b[0] - a[0]) * (c[1] - a[1]) - (b[1] - a[1]) * (c[0] - a[0])
def area(p): return sum(p[i - 1][0] * p[i][1] - p[i][0] * p[i - 1][1] for i in range(len(p))) / 2


def ears(p):
    left, tris = list(range(len(p))), []
    while len(left) > 3:
        best = None
        for k in range(len(left)):
            a, b, c = left[k - 1], left[k], left[(k + 1) % len(left)]; z = cross(p[a], p[b], p[c])
            if z <= 1e-9: continue
            if any(p[j] not in (p[a], p[b], p[c]) and cross(p[a], p[b], p[j]) >= 0 and cross(p[b], p[c], p[j]) >= 0 and cross(p[c], p[a], p[j]) >= 0 for j in left): continue
            q = z / max(math.dist(p[a], p[b]), math.dist(p[b], p[c]), math.dist(p[c], p[a])) ** 2
            if best is None or q > best[0]: best = (q, k, (a, b, c))
        if best is None:  # collinear leftovers
            left.pop(min(range(len(left)), key=lambda k: abs(cross(p[left[k - 1]], p[left[k]], p[left[(k + 1) % len(left)]])))); continue
        tris.append(best[2]); left.pop(best[1])
    return tris + [tuple(left)]


edge, tris, shapes, bad = [], [], [], False
for icon, name in enumerate(sys.argv[1:]):
    svg = pathlib.Path(name).read_text()
    box = re.search(r'viewBox="([^"]+)"', svg)
    if not box: sys.exit(f"{name}: no viewBox")
    x0, y0, w, h = map(float, re.split(r"[\s,]+", box[1].strip())); unit = max(w, h) / 24
    skipped = sorted(set(re.findall(r"<(circle|rect|ellipse|polygon|polyline|line|use|text)\b", svg)) | set(re.findall(r"\b(transform)=", svg)))
    if skipped: print(f"{name}: not read: {', '.join(skipped)}", file=sys.stderr); bad = True
    for d in re.findall(r'<path\b[^>]*?\sd="([^"]+)"', svg, re.S):
        for p in outlines(d, unit):
            p = [((x - x0) / unit, (y - y0) / unit) for x, y in p]
            if area(p) < 0: p.reverse()
            cut, n, o = ears(p), len(p), len(edge)
            got = sum(cross(*(p[i] for i in t)) for t in cut) / 2
            if abs(got - area(p)) > 0.01 * area(p):
                print(f"{name}: outline {len(shapes)} has missing triangles (does it touch itself?): split it by hand", file=sys.stderr); bad = True
            side = lambda u, v: 0 if (v - u) % n in (1, n - 1) else 1
            shapes.append((icon, o, n, len(tris), len(cut)))
            tris += [(a + o, b + o, c + o, 8 * side(a, b) | 16 * side(b, c) | 32 * side(c, a)) for a, b, c in cut]; edge += p


def table(name, kind, rows, form):
    cells = ["[" + ", ".join(form(v) for v in r) + "]" for r in rows]
    print(f"priv const {name}: [[{kind}; {len(rows[0])}]; {len(rows)}] = [\n    " + ",\n    ".join(", ".join(cells[i:i + 8]) for i in range(0, len(cells), 8)) + "\n]")


if not shapes: sys.exit("no outlines found")
table("SHAPES", "u64", shapes, lambda v: f"{v}u64"); table("EDGE", "f32", edge, lambda v: f"{v:.3f}"); table("TRIS", "u32", tris, lambda v: f"{v}u32")
sys.exit(bad)
