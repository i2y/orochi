"""Writes the README's benchmark charts as SVG, in light and dark variants.

usage: python3 -I scripts/benchcharts/charts.py [--parallel SCALE PROCS] OUTDIR [PYPERF_REPORT BENCH_TABLE...] [--compiled TABLE...]

PYPERF_REPORT is the report.md that scripts/pyperfrun writes. Each BENCH_TABLE
is a table that scripts/benchrunner writes with -out (best of -n 9 runs); a
bench/ program's ratio is orochi's mean time over the tables divided by
CPython's. The charts go to OUTDIR as bench-{light,dark}.svg and
pyperformance-{light,dark}.svg.

--parallel names the two tables that scripts/interpscale writes, the first for
interpreters in one process and the second (with -procs) for separate
processes; it adds parallel-{light,dark}.svg.

--compiled, last, names the tables that scripts/compilebench -short prints for
bench/compiled; it adds compiled-{light,dark}.svg. Each time is the median over
the tables, as on the benchmarks page. With --parallel or --compiled, OUTDIR
alone draws only those.
"""

import math
import re
import statistics
import sys


THEMES = {
    "light": dict(surface="#ffffff", ring="rgba(11,11,11,0.10)", ink="#191919", ink2="#666666",
                  grid="#e7e7e7", base="#c2c2c2", faster="#257de0", slower="#ec4647", muted="#8f8f8f"),
    "dark": dict(surface="#191919", ring="rgba(255,255,255,0.10)", ink="#efefef", ink2="#9c9c9c",
                 grid="#303030", base="#474747", faster="#338ced", slower="#eb6263", muted="#7a7a7a"),
}
NUMBERS = {2: "two", 3: "three", 4: "four", 5: "five"}
FONT = "system-ui, -apple-system, 'Segoe UI', Helvetica, Arial, sans-serif"


def esc(s):
    return s.replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;")


def text(x, y, s, size, fill, anchor="start", weight=400, extra="", halo=None):
    if halo:
        extra += (f' stroke="{halo}" stroke-width="4" stroke-linejoin="round" '
                  f'paint-order="stroke"')
    return (f'<text x="{x:.1f}" y="{y:.1f}" font-size="{size}" fill="{fill}" '
            f'text-anchor="{anchor}" font-weight="{weight}"{extra}>{esc(s)}</text>')


def bar_path(x0, x1, yc, h, r=4):
    """A bar from the baseline x0 to the data end x1: square at x0, rounded at x1."""
    top, bot = yc - h / 2, yc + h / 2
    if x1 >= x0:
        r = min(r, (x1 - x0) / 2)
        return (f"M{x0:.1f},{top:.1f} H{x1 - r:.1f} Q{x1:.1f},{top:.1f} {x1:.1f},{top + r:.1f} "
                f"V{bot - r:.1f} Q{x1:.1f},{bot:.1f} {x1 - r:.1f},{bot:.1f} H{x0:.1f} Z")
    r = min(r, (x0 - x1) / 2)
    return (f"M{x0:.1f},{top:.1f} H{x1 + r:.1f} Q{x1:.1f},{top:.1f} {x1:.1f},{top + r:.1f} "
            f"V{bot - r:.1f} Q{x1:.1f},{bot:.1f} {x1 + r:.1f},{bot:.1f} H{x0:.1f} Z")


def fmt_tick(v):
    return f"{v:g}"


def load_bench(tables):
    runs = []
    for f in tables:
        rows = {}
        for line in open(f):
            m = re.match(r"\| (\d\d_\w+) \| ([\d.]+) \| ([\d.]+) \|", line)
            if m:
                rows[m.group(1)] = (float(m.group(2)), float(m.group(3)))
        runs.append(rows)
    out = {}
    for n in runs[0]:
        o = sum(r[n][0] for r in runs) / len(runs)
        c = sum(r[n][1] for r in runs) / len(runs)
        out[n] = o / c
    return out


GROUPS = [
    ("A", "Small Python programs"),
    ("B", "asyncio"),
    ("C", "Python applications and libraries"),
    ("D", "Work in C modules (Go translations)"),
    ("F", "Start-up"),
    ("E", "Different code on the two sides"),
]


def load_pyperf(report):
    rows = {}
    for line in open(report):
        m = re.match(r"\| `([\w-]+)` \| [\d.e+-]+ \| [\d.e+-]+ \| ([\d.]+) \|", line)
        if m:
            rows[m.group(1)] = float(m.group(2))
    small = ("richards richards_super nbody spectral_norm pidigits unpack_sequence chaos go hexiom raytrace "
             "float deltablue fannkuch nqueens meteor_contest pyflate scimark mdp generators coroutines "
             "comprehensions bpe_tokeniser pickle_pure_python unpickle_pure_python").split()
    asyncio_ = [r for r in rows if r.startswith("async_tree")] + ["async_generators", "asyncio_tcp", "asyncio_websockets"]
    cmods = ("pickle pickle_dict pickle_list unpickle unpickle_list regex_v8 regex_effbot regex_dna json_loads "
             "json_dumps telco sqlite_synth base64 gc_traversal xml_etree").split()
    # tornado's extension module is built for the stable ABI, so CPython loads
    # it; asyncio_tcp_ssl runs OpenSSL in CPython and crypto/tls in orochi.
    different = "tornado_http asyncio_tcp_ssl".split()
    startup = "python_startup python_startup_no_site".split()

    def group(r):
        if r in different:
            return "E"
        if r in startup:
            return "F"
        if r in cmods:
            return "D"
        if r in small:
            return "A"
        if r in asyncio_:
            return "B"
        return "C"
    return {r: (v, group(r)) for r, v in rows.items()}


def svg_open(w, h, title, desc, t):
    return [
        f'<svg xmlns="http://www.w3.org/2000/svg" width="{w}" height="{h}" viewBox="0 0 {w} {h}" '
        f'font-family="{FONT}" role="img" aria-labelledby="t d">',
        f'<title id="t">{esc(title)}</title>',
        f'<desc id="d">{esc(desc)}</desc>',
        f'<rect x="0.5" y="0.5" width="{w - 1}" height="{h - 1}" rx="8" fill="{t["surface"]}" '
        f'stroke="{t["ring"]}"/>',
    ]


def legend(parts, x, y, t):
    out = []
    for kind, color, label in parts:
        if kind == "bar":
            out.append(f'<rect x="{x:.1f}" y="{y - 9:.1f}" width="12" height="10" rx="2" fill="{color}"/>')
            x += 18
        elif kind == "dot":
            out.append(f'<circle cx="{x + 5:.1f}" cy="{y - 4:.1f}" r="4.5" fill="{color}"/>')
            x += 16
        elif kind == "tick":
            out.append(f'<line x1="{x + 5:.1f}" y1="{y - 12:.1f}" x2="{x + 5:.1f}" y2="{y + 3:.1f}" '
                       f'stroke="{color}" stroke-width="2.5" stroke-linecap="round"/>')
            x += 16
        elif kind == "line":
            out.append(f'<line x1="{x:.1f}" y1="{y - 4:.1f}" x2="{x + 16:.1f}" y2="{y - 4:.1f}" '
                       f'stroke="{color}" stroke-width="2" stroke-linecap="round"/>')
            x += 22
        elif kind == "dash":
            out.append(f'<line x1="{x:.1f}" y1="{y - 4:.1f}" x2="{x + 16:.1f}" y2="{y - 4:.1f}" '
                       f'stroke="{color}" stroke-width="1.5" stroke-dasharray="6 4"/>')
            x += 22
        out.append(text(x, y, label, 12, t["ink2"]))
        x += len(label) * 6.6 + 22
    return out


def bench_chart(t, data, runs):
    names = sorted(data, key=lambda n: data[n])
    W, left, right = 760, 172, 40
    top, row_h, bar_h = 92, 22, 14
    plot_w = W - left - right
    lo, hi = 0.2, 2.0
    H = top + row_h * len(names) + 62

    def x(v):
        return left + (math.log(v) - math.log(lo)) / (math.log(hi) - math.log(lo)) * plot_w
    gm = math.exp(sum(math.log(v) for v in data.values()) / len(data))
    out = svg_open(W, H, "bench/: orochi time relative to CPython 3.15.3",
                   "Horizontal bars, one per bench/ program, from 1.0 (as fast as CPython) on a log scale. "
                   f"{sum(v < 1 for v in data.values())} of {len(data)} programs are faster than CPython; geometric mean {gm:.2f}. "
                   "The table in the README lists every value.", t)
    out.append(text(24, 32, "bench/: orochi's time ÷ CPython 3.15.3's time", 15, t["ink"], weight=600))
    out.append(text(24, 52, f"{len(data)} small programs, best of 9 runs each, "
                    + ("one run" if runs == 1 else f"mean of {NUMBERS.get(runs, runs)} runs") + "; log scale, "
                    "left of 1 means orochi is faster", 12, t["ink2"]))
    out += legend([("bar", t["faster"], "orochi faster"), ("bar", t["slower"], "orochi slower")], 24, 76, t)
    y0, y1 = top - 6, top + row_h * len(names) + 2
    for v in (0.25, 0.5, 1, 2):
        xv = x(v)
        color = t["base"] if v == 1 else t["grid"]
        out.append(f'<line x1="{xv:.1f}" y1="{y0}" x2="{xv:.1f}" y2="{y1}" stroke="{color}" stroke-width="1"/>')
        out.append(text(xv, y1 + 16, fmt_tick(v), 12, t["ink2"], "middle",
                        extra=' style="font-variant-numeric: tabular-nums"'))
    out.append(text(x(1) + 8, y1 + 36, "1 = CPython's time", 12, t["ink2"], "start"))
    labels, xg = [], x(gm)
    for i, n in enumerate(names):
        v = data[n]
        yc = top + row_h * i + row_h / 2
        color = t["faster"] if v < 1 else t["slower"]
        if v < 1 and x(v) - 36 < xg < x(v) - 2:  # the line of the mean has a gap where a value stands
            labels.append(f'<rect x="{x(v) - 34:.1f}" y="{yc - row_h / 2:.1f}" width="31" height="{row_h}" '
                          f'fill="{t["surface"]}"/>')
        out.append(text(left - 12, yc + 4, n, 12, t["ink"], "end"))
        out.append(f'<path d="{bar_path(x(1), x(v), yc, bar_h)}" fill="{color}"/>')
        if v < 1:
            labels.append(text(x(v) - 6, yc + 4, f"{v:.2f}", 11.5, t["ink2"], "end", extra=' style="font-variant-numeric: tabular-nums"',
                               halo=t["surface"]))
        else:
            labels.append(text(x(v) + 6, yc + 4, f"{v:.2f}", 11.5, t["ink2"], "start", extra=' style="font-variant-numeric: tabular-nums"',
                               halo=t["surface"]))
    out.append(f'<line x1="{xg:.1f}" y1="{y0}" x2="{xg:.1f}" y2="{y1 + 24}" stroke="{t["ink2"]}" '
               f'stroke-width="1.5" stroke-dasharray="6 4"/>')
    out.append(text(xg, y1 + 36, f"geometric mean {gm:.2f}", 12, t["ink2"], "middle"))
    out += labels
    out.append("</svg>")
    return "\n".join(out) + "\n"


def pyperf_chart(t, data):
    W, left, right = 760, 252, 36
    top, lane_h = 100, 46
    plot_w = W - left - right
    lo, hi = 0.25, 4.0 if max(v for v, _ in data.values()) < 3.6 else 8.0
    H = top + lane_h * len(GROUPS) + 60

    def x(v):
        return left + (math.log(v) - math.log(lo)) / (math.log(hi) - math.log(lo)) * plot_w
    out = svg_open(W, H, "pyperformance: orochi time relative to CPython 3.15.3, by kind of program",
                   f"One dot per pyperformance benchmark, in six groups, on a log scale from 0.25 to {hi:.0f}, "
                   "with each group's geometric mean marked. The README lists every value.", t)
    out.append(text(24, 32, "pyperformance 1.14.0: orochi's time ÷ CPython 3.15.3's time", 15, t["ink"],
                    weight=600))
    out.append(text(24, 52, f"{len(data)} benchmarks, grouped by where they spend their time; log scale, "
                    "left of 1 means orochi is faster", 12, t["ink2"]))
    out += legend([("dot", t["faster"], "faster than CPython"), ("dot", t["slower"], "slower"),
                   ("dot", t["muted"], "different code on the two sides"),
                   ("tick", t["ink"], "group's geometric mean")], 24, 78, t)
    y0, y1 = top - 4, top + lane_h * len(GROUPS)
    for v in (0.25, 0.5, 1, 2, 4, 8)[:5 if hi == 4 else 6]:
        xv = x(v)
        color = t["base"] if v == 1 else t["grid"]
        out.append(f'<line x1="{xv:.1f}" y1="{y0}" x2="{xv:.1f}" y2="{y1}" stroke="{color}" stroke-width="1"/>')
        out.append(text(xv, y1 + 16, fmt_tick(v), 12, t["ink2"], "middle",
                        extra=' style="font-variant-numeric: tabular-nums"'))
    out.append(text(x(1), y1 + 34, "1 = CPython's time", 12, t["ink2"], "middle"))
    offsets = [0, -9, 9, -4.5, 4.5, -13, 13]
    for gi, (g, name) in enumerate(GROUPS):
        rows = sorted((r for r in data if data[r][1] == g), key=lambda r: data[r][0])
        yc = top + lane_h * gi + lane_h / 2
        if gi:
            out.append(f'<line x1="24" y1="{top + lane_h * gi:.1f}" x2="{W - 24}" '
                       f'y2="{top + lane_h * gi:.1f}" stroke="{t["grid"]}" stroke-width="1"/>')
        gm = math.exp(sum(math.log(data[r][0]) for r in rows) / len(rows))
        out.append(text(left - 14, yc - 2, name, 12, t["ink"], "end"))
        out.append(text(left - 14, yc + 13, f"{len(rows)} benchmarks · mean {gm:.2f}", 11.5, t["ink2"], "end"))
        xg = x(gm)
        out.append(f'<line x1="{xg:.1f}" y1="{yc - 17:.1f}" x2="{xg:.1f}" y2="{yc + 17:.1f}" '
                   f'stroke="{t["ink"]}" stroke-width="2.5" stroke-linecap="round"/>')
        for i, r in enumerate(rows):
            v = data[r][0]
            color = t["muted"] if g == "E" else t["faster"] if v < 1 else t["slower"]
            out.append(f'<circle cx="{x(v):.1f}" cy="{yc + offsets[i % len(offsets)]:.1f}" r="4" '
                       f'fill="{color}" stroke="{t["surface"]}" stroke-width="2"/>')
    # The two extremes, named: the least below its dot, the greatest beside it when there is room.
    lo_r = min(data, key=lambda r: data[r][0])
    hi_r = max(data, key=lambda r: data[r][0])
    v, g = data[hi_r]
    beside = offsets[(sum(d[1] == g for d in data.values()) - 1) % len(offsets)] + 4
    room = x(v) + 9 + 6.5 * len(f"{hi_r} {v:.2f}") < W - 8
    for r, anchor, dx, dy in ((lo_r, "end", 14, 17), (hi_r, "start", 9, beside) if room else (hi_r, "end", -9, -9)):
        v, g = data[r]
        gi = [k for k, _ in GROUPS].index(g)
        yc = top + lane_h * gi + lane_h / 2
        out.append(text(x(v) + dx, yc + dy, f"{r} {v:.2f}", 11.5, t["ink2"], anchor, halo=t["surface"]))
    out.append("</svg>")
    return "\n".join(out) + "\n"


def load_compiled(tables):
    """Returns, for each program, the interpreter's and the compiled binary's
    time divided by CPython's, from the medians of the times over the tables."""
    runs = []
    for f in tables:
        rows = {}
        for line in open(f):
            m = re.match(r"\| ([\w ]+) \| [^|]+ \| ([\d.]+) ms \| ([\d.]+) ms \| ([\d.]+) ms \|", line)
            if m:
                rows[m.group(1)] = tuple(float(v) for v in m.groups()[1:])
        runs.append(rows)
    out = {}
    for n in runs[0]:
        o, c, p = (statistics.median(r[n][j] for r in runs) for j in range(3))
        out[n] = (o / p, c / p)
    return out


def compiled_chart(t, data, runs):
    names = sorted(data, key=lambda n: data[n][1])
    W, left, right = 760, 172, 40
    top, row_h = 92, 30 if len(names) < 20 else 21
    plot_w = W - left - right
    lo, hi = min(c for _, c in data.values()) / 1.6, max(1.3, 1.25 * max(o for o, _ in data.values()))
    H = top + row_h * len(names) + 62

    def x(v):
        return left + (math.log(v) - math.log(lo)) / (math.log(hi) - math.log(lo)) * plot_w
    interp = [data[n][0] for n in names]
    out = svg_open(W, H, "bench/compiled: time relative to CPython 3.15.3, in the interpreter and compiled",
                   f"Two dots for each of the {len(names)} bench/compiled programs, on a log scale: orochi's time "
                   "and the time of the binary that orochi-compile built, each divided by CPython 3.15.3's. "
                   f"Compiled, from {data[names[0]][1]:#.2g} for {names[0]} to {data[names[-1]][1]:#.2g} for "
                   f"{names[-1]}; in the interpreter, from {min(interp):#.2g} to {max(interp):#.2g}. "
                   "The benchmarks page lists every value.", t)
    out.append(text(24, 32, "bench/compiled: time ÷ CPython 3.15.3's time", 15, t["ink"], weight=600))
    out.append(text(24, 52, f"{len(names)} programs without annotations, "
                    + ("median of 7 runs each" if runs == 1 else f"median of {NUMBERS.get(runs, runs)} tables")
                    + "; log scale, left of 1 means faster than CPython", 12, t["ink2"]))
    out += legend([("dot", t["ink2"], "orochi's interpreter"), ("dot", t["faster"], "compiled with orochi-compile")],
                  24, 76, t)
    y0, y1 = top - 6, top + row_h * len(names) + 2
    for v in (0.02, 0.05, 0.1, 0.2, 0.5, 1):
        if v < lo:
            continue
        xv = x(v)
        color = t["base"] if v == 1 else t["grid"]
        out.append(f'<line x1="{xv:.1f}" y1="{y0}" x2="{xv:.1f}" y2="{y1}" stroke="{color}" stroke-width="1"/>')
        out.append(text(xv, y1 + 16, fmt_tick(v), 12, t["ink2"], "middle",
                        extra=' style="font-variant-numeric: tabular-nums"'))
    out.append(text(x(1), y1 + 34, "1 = CPython's time", 12, t["ink2"], "middle"))
    labels = []
    for i, n in enumerate(names):
        vi, vc = data[n]
        yc = top + row_h * i + row_h / 2
        out.append(text(left - 12, yc + 4, n, 12, t["ink"], "end"))
        out.append(f'<line x1="{x(vc):.1f}" y1="{yc:.1f}" x2="{x(vi):.1f}" y2="{yc:.1f}" '
                   f'stroke="{t["base"]}" stroke-width="2"/>')
        for v, color in ((vi, t["ink2"]), (vc, t["faster"])):
            out.append(f'<circle cx="{x(v):.1f}" cy="{yc:.1f}" r="4.5" fill="{color}" '
                       f'stroke="{t["surface"]}" stroke-width="2"/>')
        for v, dx, anchor in ((min(vi, vc), -9, "end"), (max(vi, vc), 9, "start")):
            labels.append(text(x(v) + dx, yc + 4, f"{v:#.2g}", 11.5, t["ink2"], anchor,
                               extra=' style="font-variant-numeric: tabular-nums"', halo=t["surface"]))
    out += labels
    out.append("</svg>")
    return "\n".join(out) + "\n"


def load_scale(f):
    """Returns the CPU line and the (count, throughput) rows of an interpscale table."""
    lines = open(f).read().splitlines()
    rows = []
    for line in lines:
        m = re.match(r"\| (\d+) \| [\d.]+ \| ([\d.]+)x \|", line)
        if m:
            rows.append((int(m.group(1)), float(m.group(2))))
    return lines[0], rows


def parallel_chart(t, cpus, one, procs):
    W, left, right = 760, 64, 176
    top, plot_h = 96, 220
    plot_w = W - left - right
    H = top + plot_h + 64
    xmax = one[-1][0]
    ymax = float(xmax)  # linear scaling reaches the top

    def x(v):
        return left + v / xmax * plot_w

    def y(v):
        return top + plot_h - v / ymax * plot_h
    out = svg_open(W, H, "Interpreters in parallel: throughput relative to one interpreter",
                   "Line chart of throughput against the number of interpreters, relative to one. "
                   "In one process: " + ", ".join(f"{n} give {v:.2f}" for n, v in one[1:])
                   + ". In separate processes: " + ", ".join(f"{n} give {v:.2f}" for n, v in procs[1:])
                   + ". A dashed line marks linear scaling.", t)
    out.append(text(24, 32, "Interpreters in parallel: throughput relative to one", 15, t["ink"], weight=600))
    out.append(text(24, 52, f"each interpreter runs a CPU-bound loop; {cpus}", 12, t["ink2"]))
    out += legend([("line", t["faster"], "interpreters in one process"),
                   ("line", t["ink2"], "separate processes, one interpreter each"),
                   ("dash", t["base"], "linear")], 24, 78, t)
    step = max(1, xmax // 4)
    for v in range(0, xmax + 1, step):
        yv = y(v)
        out.append(f'<line x1="{left}" y1="{yv:.1f}" x2="{W - right}" y2="{yv:.1f}" '
                   f'stroke="{t["base"] if v == 0 else t["grid"]}" stroke-width="1"/>')
        out.append(text(left - 10, yv + 4, f"{v}x", 12, t["ink2"], "end",
                        extra=' style="font-variant-numeric: tabular-nums"'))
    for n, _ in one:
        out.append(text(x(n), top + plot_h + 18, str(n), 12, t["ink2"], "middle"))
    out.append(text(left + plot_w / 2, top + plot_h + 40, "interpreters (or processes)", 12, t["ink2"],
                    "middle"))
    out.append(f'<line x1="{x(0):.1f}" y1="{y(0):.1f}" x2="{x(xmax):.1f}" y2="{y(xmax):.1f}" '
               f'stroke="{t["base"]}" stroke-width="1.5" stroke-dasharray="6 4"/>')
    for rows, color in ((procs, t["ink2"]), (one, t["faster"])):
        pts = " ".join(f"{x(n):.1f},{y(v):.1f}" for n, v in rows)
        out.append(f'<polyline points="{pts}" fill="none" stroke="{color}" stroke-width="2" '
                   f'stroke-linejoin="round" stroke-linecap="round"/>')
        for n, v in rows:
            out.append(f'<circle cx="{x(n):.1f}" cy="{y(v):.1f}" r="4" fill="{color}" '
                       f'stroke="{t["surface"]}" stroke-width="2"/>')
    # End labels, kept 15 px apart.
    ends = [("linear", float(xmax)), ("separate processes", procs[-1][1]), ("one process", one[-1][1])]
    prev = None
    for name, v in ends:
        yc = y(v) if prev is None else max(y(v), prev + 15)
        prev = yc
        label = f"{name} {v:.2f}x" if name != "linear" else f"linear {v:g}x"
        out.append(text(x(xmax) + 12, yc + 4, label, 12, t["ink"], extra=' style="font-variant-numeric: tabular-nums"'))
    out.append("</svg>")
    return "\n".join(out) + "\n"


def main():
    args = sys.argv[1:]
    compiled = None
    if "--compiled" in args:
        i = args.index("--compiled")
        compiled, args = args[i + 1:], args[:i]
        if not compiled:
            sys.exit(__doc__)
    parallel = None
    if "--parallel" in args:
        i = args.index("--parallel")
        parallel = args[i + 1:i + 3]
        args[i:i + 3] = []
        if len(parallel) < 2:
            sys.exit(__doc__)
    if not (len(args) >= 3 or len(args) == 1 and (parallel or compiled)):
        sys.exit(__doc__)
    outdir, report, tables = args[0], args[1:2], args[2:]
    bench = load_bench(tables) if tables else None
    pyperf = load_pyperf(report[0]) if tables else None
    comp = load_compiled(compiled) if compiled else None
    for mode, t in THEMES.items():
        if tables:
            open(f"{outdir}/bench-{mode}.svg", "w").write(bench_chart(t, bench, len(tables)))
            open(f"{outdir}/pyperformance-{mode}.svg", "w").write(pyperf_chart(t, pyperf))
        if parallel:
            cpus, one = load_scale(parallel[0])
            procs = load_scale(parallel[1])[1]
            open(f"{outdir}/parallel-{mode}.svg", "w").write(parallel_chart(t, cpus, one, procs))
        if comp:
            open(f"{outdir}/compiled-{mode}.svg", "w").write(compiled_chart(t, comp, len(compiled)))


if __name__ == "__main__":
    main()
