#!/opt/homebrew/bin/python3 -I
"""Run pyperformance 1.14.0's benchmarks on CPython and orochi, interleaved,
and compare them. See README.md.

    /opt/homebrew/bin/python3 -I scripts/pyperfrun/runner.py [options] [NAME ...]

With no names it runs the 99 default rows. It sets up the dependency
environments, builds orochi from this repository, runs every row `--repeat`
times on both implementations (alternating, one process at a time), and writes
per-row JSON, results.json, ratios.json and report.md under
<work>/results/<label>/.
"""
import argparse
import datetime
import json
import math
import os
import platform
import re
import shutil
import signal
import statistics
import subprocess
import sys
import time
import tomllib

HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.dirname(os.path.dirname(HERE))
BENCH_DIR = os.path.join(REPO, "third_party", "pyperformance", "pyperformance-1.14.0",
                         "pyperformance", "data-files", "benchmarks")
HOME = os.environ.get("HOME", os.path.expanduser("~"))
SAFE_PATH = "/usr/bin:/bin:/usr/sbin:/sbin:/opt/homebrew/bin"
DEFAULT_WORK = os.path.join(HOME, "orochi-work", "pyperf")
# bm_ directories that are not in 1.14.0's MANIFEST but belong to the 99 default rows
# of the first measurement (pyperf1): the other three (barnes_hut, decimal_*) run
# with --all only.
DEFAULT_EXTRA = ("yaml", "hg_startup")
# Rows reported separately in the geometric mean: telco runs decimal in pure Python
# on orochi (no _decimal), a ratio of tens that dominates the mean.
OUTLIER = "telco"
IMPLS = ("cpython", "orochi")
NATIVE_SUFFIXES = (".so", ".pyd", ".dylib")
PASS_THROUGH = ("GOCACHE", "GOPATH", "GOFLAGS", "GOROOT", "GOTOOLCHAIN", "GOPROXY",
                "GOMODCACHE", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY",
                "http_proxy", "https_proxy", "no_proxy", "all_proxy")


# --- rows ------------------------------------------------------------------

def load_rows():
    """All rows, in MANIFEST order, then the bm_ directories the MANIFEST lacks.

    A row is {name, dir, meta, extra_opts, runscript, in_manifest, default}. The
    MANIFEST name wins over the name in the toml file, as in pyperformance.
    """
    rows = []
    with open(os.path.join(BENCH_DIR, "MANIFEST"), encoding="utf-8") as f:
        section = None
        for line in f:
            line = line.strip()
            if not line or line.startswith("#"):
                continue
            if line.startswith("["):
                section = line
                continue
            if section != "[benchmarks]" or line.startswith("name\t"):
                continue
            name, meta = line.split()
            m = re.fullmatch(r"<local(?::(\w+))?>", meta)
            if not m:
                raise SystemExit(f"MANIFEST: unsupported metafile {meta!r} for {name}")
            if m.group(1):
                rows.append(_row(name, "bm_" + m.group(1), f"bm_{name}.toml", True))
            else:
                rows.append(_row(name, "bm_" + name, "pyproject.toml", True))
    used = {r["dir"] for r in rows}
    for d in sorted(os.listdir(BENCH_DIR)):
        if d.startswith("bm_") and d not in used:
            rows.append(_row(d[3:], d, "pyproject.toml", False))
    for r in rows:
        r["default"] = r["in_manifest"] or r["name"] in DEFAULT_EXTRA
    return rows


def _row(name, d, meta, in_manifest):
    with open(os.path.join(BENCH_DIR, d, meta), "rb") as f:
        tool = tomllib.load(f).get("tool", {}).get("pyperformance", {})
    return {"name": name, "dir": d, "meta": meta, "in_manifest": in_manifest,
            "extra_opts": list(tool.get("extra_opts", [])),
            "runscript": tool.get("runscript", "run_benchmark.py")}


def select_rows(all_rows, names, everything):
    byname = {r["name"]: r for r in all_rows}
    if names:
        out = []
        for n in names:
            if n.startswith("@"):
                with open(n[1:], encoding="utf-8") as f:
                    wanted = f.read().split()
            else:
                wanted = [n]
            for w in wanted:
                if w not in byname:
                    raise SystemExit(f"unknown row {w!r} (see --list)")
                out.append(byname[w])
        return out
    return [r for r in all_rows if everything or r["default"]]


# --- processes -------------------------------------------------------------

def clean_env(extra=(), passthrough=False, path=SAFE_PATH):
    """The command prefix `env -i PATH=... HOME=... [VAR=value ...]`."""
    env = ["/usr/bin/env", "-i", f"PATH={path}", f"HOME={HOME}"]
    if passthrough:
        env += [f"{k}={os.environ[k]}" for k in PASS_THROUGH if k in os.environ]
    return env + list(extra)


def run_process(cmd, cwd, timeout, tmpdir):
    """Run cmd to completion in its own process group, one at a time.

    Returns (returncode or None on timeout, wall seconds, stdout, stderr).
    """
    os.makedirs(tmpdir, exist_ok=True)
    with open(os.path.join(tmpdir, "stdout"), "w+b") as out, \
            open(os.path.join(tmpdir, "stderr"), "w+b") as err:
        t0 = time.perf_counter()
        proc = subprocess.Popen(cmd, cwd=cwd, stdin=subprocess.DEVNULL, stdout=out,
                                stderr=err, start_new_session=True)
        try:
            rc = proc.wait(timeout=timeout)
        except subprocess.TimeoutExpired:
            os.killpg(proc.pid, signal.SIGKILL)
            proc.wait()
            rc = None
        wall = time.perf_counter() - t0
        out.seek(0)
        err.seek(0)
        return rc, wall, out.read().decode("utf-8", "replace"), err.read().decode("utf-8", "replace")


ERROR_RE = re.compile(r"^[A-Za-z_][\w.]*(Error|Exception|Exit|Interrupt)\b.*")


def first_error(stderr, rc, timeout):
    """The first error line of a failed run: the first `SomeError: message` line,
    else the last non-empty stderr line, else the exit status."""
    if rc is None:
        return f"timeout after {timeout}s"
    lines = [l.rstrip() for l in stderr.splitlines() if l.strip()]
    for l in lines:
        if ERROR_RE.match(l):
            return l[:300]
    if lines:
        return lines[-1][:300]
    return f"exit status {rc}" if rc > 0 else f"killed by signal {-rc}"


# --- orochi and dependency environments ------------------------------------

def git(*args):
    return subprocess.run(["git", "-C", REPO, *args], capture_output=True, text=True,
                          check=True).stdout.strip()


def commit_id():
    short = git("rev-parse", "--short", "HEAD")
    dirty = bool(git("status", "--porcelain", "--untracked-files=no"))
    return short + ("-dirty" if dirty else ""), short, dirty


def build_orochi(work, ident):
    """go build -o <work>/builds/<id>/bin/orochi, with a pyvenv.cfg beside bin/
    so that orochi finds its prefix (the stdlib itself is embedded)."""
    root = os.path.join(work, "builds", ident)
    bindir = os.path.join(root, "bin")
    os.makedirs(bindir, exist_ok=True)
    gobin = shutil.which("go") or "/usr/local/go/bin/go"
    binary = os.path.join(bindir, "orochi")
    cmd = clean_env(passthrough=True, path=f"{SAFE_PATH}:{os.path.dirname(gobin)}") + [gobin, "build", "-o", binary, "./cmd/orochi"]
    p = subprocess.run(cmd, cwd=REPO, capture_output=True, text=True)
    if p.returncode:
        raise SystemExit("go build failed:\n" + p.stderr)
    with open(os.path.join(root, "pyvenv.cfg"), "w", encoding="utf-8") as f:
        f.write(f"home = {bindir}\ninclude-system-site-packages = false\nversion = 3.14.0\n")
    return binary


def requirement_lines(text):
    lines = (l.split("#", 1)[0].strip() for l in text.splitlines())
    return [l for l in lines if l]


def requirement_name(line):
    return re.match(r"[A-Za-z0-9_.\-]+", line).group(0).lower().replace("_", "-")


def relax(line):
    """A requirement without its version pin (name and extras only)."""
    return re.split(r"\s*(?:==|>=|<=|~=|!=|<|>)", line, maxsplit=1)[0]


def install_requirements(args, base, site, req):
    """pip install of the wheels of req into site. With --relax-pins, a pinned
    requirement that has no wheel for this Python loses its pin (one at a time,
    the others keep theirs). Returns (names of the relaxed requirements, None) or
    (None, the first pip error)."""
    lines = requirement_lines(open(req, encoding="utf-8").read())
    pinned = {requirement_name(l) for l in lines if "==" in l}
    relaxed = []
    while True:
        use = os.path.join(base, "requirements-used.txt")
        with open(use, "w", encoding="utf-8") as f:
            f.write("".join((relax(l) if requirement_name(l) in relaxed else l) + "\n" for l in lines))
        shutil.rmtree(site, ignore_errors=True)
        cmd = clean_env(passthrough=True) + [
            args.cpython, "-I", "-m", "pip", "install", "--quiet",
            "--disable-pip-version-check", "--no-input", "--upgrade",
            "--only-binary=:all:", "--target", site, "-r", use]
        rc, _, out, errtext = run_process(cmd, base, 1800, os.path.join(args.work, "tmp"))
        with open(os.path.join(base, "pip.log"), "w", encoding="utf-8") as f:
            f.write(out + errtext)
        if rc == 0:
            return relaxed, None
        errors = [l for l in errtext.splitlines() if l.startswith("ERROR")]
        err = (errors[0] if errors else (errtext.strip().splitlines() or ["pip failed"])[-1])[:300]
        m = re.search(r"requirement ([A-Za-z0-9_.\-]+)(?:\[[^\]]*\])?==", errtext)
        name = m and m.group(1).lower().replace("_", "-")
        if not (args.relax_pins and name in pinned and name not in relaxed):
            return None, err
        relaxed.append(name)


def setup_deps(args, bmdir):
    """Install bmdir's requirements.txt (wheels only) into <work>/deps/<bm>/site,
    once. Returns (site dirs per implementation, note, error).

    A failure is cached in failed.txt (retry with --retry-deps). The orochi
    environment is the same tree without the compiled extension modules, which
    orochi cannot load: packages with a pure-Python fallback use it, the others
    fail to import.
    """
    req = os.path.join(BENCH_DIR, bmdir, "requirements.txt")
    if not os.path.exists(req):
        return {i: [] for i in IMPLS}, "", None
    base = os.path.join(args.work, "deps", bmdir)
    site, osite = os.path.join(base, "site"), os.path.join(base, "site-orochi")
    done, failed = os.path.join(base, "installed.txt"), os.path.join(base, "failed.txt")
    if (args.retry_deps or args.reinstall_deps) and os.path.exists(failed):
        os.remove(failed)
    if args.reinstall_deps and os.path.exists(done):
        os.remove(done)
    if not os.path.exists(done):
        if os.path.exists(failed):
            with open(failed, encoding="utf-8") as f:
                mode, _, err = f.read().partition("\n")
            if mode == "relaxed" or not args.relax_pins:
                return None, "", err.strip()
        os.makedirs(base, exist_ok=True)
        relaxed, err = install_requirements(args, base, site, req)
        if err:
            with open(failed, "w", encoding="utf-8") as f:
                f.write(f"{'relaxed' if args.relax_pins else 'pinned'}\n{err}\n")
            return None, "", err
        with open(done, "w", encoding="utf-8") as f:
            f.write(("relaxed: " + ", ".join(relaxed) if relaxed else "pinned") + "\n" + "\n".join(sorted(
                n[:-len(".dist-info")] for n in os.listdir(site) if n.endswith(".dist-info"))) + "\n")
        natives = []
        for dp, dns, fns in os.walk(site):
            natives += [os.path.relpath(os.path.join(dp, n), site) for n in fns
                        if n.endswith(NATIVE_SUFFIXES)]
        with open(os.path.join(base, "native.txt"), "w", encoding="utf-8") as f:
            f.write("".join(n + "\n" for n in sorted(natives)))
        shutil.rmtree(osite, ignore_errors=True)
        if natives:
            shutil.copytree(site, osite, symlinks=True,
                            ignore=shutil.ignore_patterns(*("*" + s for s in NATIVE_SUFFIXES),
                                                          "__pycache__"))
    with open(done, encoding="utf-8") as f:
        mode = f.readline().strip()
    with open(os.path.join(base, "native.txt"), encoding="utf-8") as f:
        natives = f.read().split()
    notes = []
    if mode.startswith("relaxed"):
        notes.append("pin dropped" + mode[len("relaxed"):])
    if natives:
        mods = sorted({n.split(os.sep)[0].split(".")[0] for n in natives})
        notes.append("compiled modules only for CPython: " + ", ".join(mods))
    return {"cpython": [site], "orochi": [osite if natives else site]}, "; ".join(notes), None


# --- running a row ---------------------------------------------------------

class Impl:
    def __init__(self, name, python, env=()):
        self.name, self.python, self.env = name, python, list(env)


def run_row(args, row, impls, sites, tmpdir):
    bm = os.path.join(BENCH_DIR, row["dir"])
    vendor = os.path.join(bm, "vendor", "src")
    cwd = os.path.join(args.work, "run")
    os.makedirs(cwd, exist_ok=True)
    runs = {i.name: [] for i in impls}
    for rep in range(args.repeat):
        for impl in (impls if rep % 2 == 0 else impls[::-1]):
            paths = list(sites[impl.name])
            extra = [f"HARNESS_PATH={os.pathsep.join(paths + ([vendor] if os.path.isdir(vendor) else []))}",
                     f"TMPDIR={os.path.join(args.work, 'tmp')}",
                     f"PYTHONPYCACHEPREFIX={os.path.join(args.work, 'pycache', impl.name)}",
                     f"SHIM_VALUES={args.shim_values}", f"SHIM_TARGET={args.shim_target}",
                     f"SHIM_OUT={os.path.join(tmpdir, 'shim.jsonl')}"] + impl.env
            if os.path.isdir(vendor):
                extra.append(f"PYTHONPATH={vendor}")
            cmd = clean_env(extra) + [impl.python, "-I", os.path.join(HERE, "harness.py"),
                                      os.path.join(bm, row["runscript"]), *row["extra_opts"]]
            if os.path.exists(os.path.join(tmpdir, "shim.jsonl")):
                os.remove(os.path.join(tmpdir, "shim.jsonl"))
            rc, wall, out, err = run_process(cmd, cwd, args.timeout, tmpdir)
            meas = []
            if os.path.exists(os.path.join(tmpdir, "shim.jsonl")):
                with open(os.path.join(tmpdir, "shim.jsonl"), encoding="utf-8") as f:
                    meas = [(d["name"], d["ms"]) for d in map(json.loads, f)]
            run = {"seconds": round(wall, 2), "measurements": meas, "command": " ".join(cmd)}
            if rc == 0 and meas:
                run["total_ms"] = sum(ms for _, ms in meas)
            else:
                run["error"] = first_error(err, rc, args.timeout) if rc != 0 else \
                    "no measurement was reported"
                run["stderr_tail"] = "\n".join(err.splitlines()[-15:])
            runs[impl.name].append(run)
        if any("error" in r for rs in runs.values() for r in rs):
            break
    return runs


def summarize_row(row, runs, note):
    """One row's JSON: per implementation the runs, the median total in ms and the
    status; the ratio orochi/CPython of the medians."""
    res = {"name": row["name"], "bm": row["dir"], "extra_opts": row["extra_opts"],
           "note": note, "runs": runs}
    names = {impl: {tuple(n for n, _ in r["measurements"]) for r in rs if "error" not in r}
             for impl, rs in runs.items()}
    if any(len(v) > 1 for v in names.values()):
        res["note"] = (note + "; " if note else "") + "measurement names differ between runs"
    elif all(names.values()) and names["cpython"] != names["orochi"]:
        c, o = next(iter(names["cpython"])), next(iter(names["orochi"]))
        res["note"] = (note + "; " if note else "") + \
            f"measurement names differ (CPython {c[0]}, orochi {o[0]}): the totals compare different code"
    for impl, rs in runs.items():
        good = [r["total_ms"] for r in rs if "error" not in r]
        bad = [r["error"] for r in rs if "error" in r]
        res[impl] = {"ok": bool(good) and not bad, "n": len(good),
                     "median_ms": statistics.median(good) if good else None,
                     "spread": (max(good) - min(good)) / statistics.median(good) if len(good) > 1 else 0.0,
                     "error": bad[0] if bad else None}
    c, o = res["cpython"], res["orochi"]
    res["ratio"] = o["median_ms"] / c["median_ms"] if c["ok"] and o["ok"] else None
    res["status"] = "ok" if res["ratio"] else (
        "both FAIL" if not c["ok"] and not o["ok"] else
        "orochi FAIL" if not o["ok"] else "CPython FAIL")
    return res


# --- results and report ----------------------------------------------------

def geomean(xs):
    xs = list(xs)
    return math.exp(sum(math.log(x) for x in xs) / len(xs)) if xs else None


def load_ratios(path):
    """name -> ratio, from a results dir, a results.json or a ratios list."""
    if os.path.isdir(path):
        path = os.path.join(path, "results.json")
    with open(path, encoding="utf-8") as f:
        data = json.load(f)
    if isinstance(data, dict):
        return {r["name"]: r["ratio"] for r in data["rows"] if r.get("ratio")}
    return {r[0]: r[1] for r in data if r[1]}


def fmt(x, digits=4):
    return "-" if x is None else f"{x:.{digits}g}"


def make_report(rows, meta, prev):
    ok = [r for r in rows if r["ratio"]]
    ratios = {r["name"]: r["ratio"] for r in ok}
    gm = geomean(ratios.values())
    gm_nt = geomean(v for k, v in ratios.items() if k != OUTLIER)
    L = [f"# pyperformance 1.14.0, orochi {meta['orochi']} vs CPython {meta['cpython_version']}", ""]
    L += [f"- Date: {meta['date']}; machine: {meta['machine']}.",
          f"- Each row ran {meta['repeat']} time(s) per implementation, alternating, one process at a time; "
          f"the table shows the median of the runs' total time per loop (a row that prints several "
          f"measurements adds them up). In-process timing with shim/pyperf.py "
          f"(SHIM_VALUES={meta['shim_values']}, SHIM_TARGET={meta['shim_target']}).",
          f"- Rows selected: {len(rows)}; ran on both: {len(ok)}; failed: {len(rows) - len(ok)}.",
          f"- Geometric mean of orochi/CPython time over the {len(ok)} rows that ran on both: "
          f"**{fmt(gm, 4)}**; without {OUTLIER}: **{fmt(gm_nt, 4)}**. "
          f"Faster than CPython: {sum(1 for v in ratios.values() if v < 1)} rows."]
    if prev:
        common = [k for k in ratios if k in prev]
        if common:
            g_new = geomean(ratios[k] for k in common)
            g_old = geomean(prev[k] for k in common)
            nt = [k for k in common if k != OUTLIER]
            L.append(f"- Against the previous result ({meta['previous']}): over the {len(common)} rows in "
                     f"both, the geometric mean was {fmt(g_old, 4)} and is now {fmt(g_new, 4)} "
                     f"({g_new / g_old - 1:+.1%}); without {OUTLIER}: {fmt(geomean(prev[k] for k in nt), 4)} "
                     f"-> {fmt(geomean(ratios[k] for k in nt), 4)}.")
    L += ["", "## Slowest rows (orochi/CPython)", ""]
    for n, r in enumerate(sorted(ok, key=lambda r: -r["ratio"])[:15], 1):
        L.append(f"{n}. `{r['name']}`: {r['ratio']:.2f}x ({fmt(r['cpython']['median_ms'])} ms vs "
                 f"{fmt(r['orochi']['median_ms'])} ms)")
    L += ["", "## All rows", "",
          "| row | CPython ms | orochi ms | ratio | previous | change | noise | note |",
          "|---|---:|---:|---:|---:|---:|---:|---|"]
    for r in sorted(ok, key=lambda r: -r["ratio"]):
        p = prev.get(r["name"]) if prev else None
        noise = max(r["cpython"]["spread"], r["orochi"]["spread"])
        L.append(f"| `{r['name']}` | {fmt(r['cpython']['median_ms'])} | {fmt(r['orochi']['median_ms'])} | "
                 f"{r['ratio']:.3f} | {fmt(p, 3)} | {f'{r['ratio'] / p - 1:+.1%}' if p else '-'} | "
                 f"{noise:.0%} | {r['note']} |")
    bad = [r for r in rows if not r["ratio"]]
    if bad:
        L += ["", "## Failures", "", "| row | status | CPython ms | first error |", "|---|---|---:|---|"]
        for r in bad:
            err = (r["orochi"]["error"] if not r["orochi"]["ok"] else r["cpython"]["error"]) or ""
            if r["status"] == "both FAIL" and r["cpython"]["error"] and r["orochi"]["error"]:
                err = f"CPython: {r['cpython']['error']} / orochi: {r['orochi']['error']}"
            L.append(f"| `{r['name']}` | {r['status']} | {fmt(r['cpython']['median_ms'])} | "
                     f"{err.replace('|', '/')} |")
    return "\n".join(L) + "\n"


# --- main ------------------------------------------------------------------

def main():
    ap = argparse.ArgumentParser(description=__doc__.split("\n\n")[0],
                                 formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("names", nargs="*", help="rows to run (exact names, or @file with names); default: the 99 default rows")
    ap.add_argument("--all", action="store_true", help="also run bm_ directories outside the default 99 (barnes_hut, decimal_*)")
    ap.add_argument("--list", action="store_true", help="list the rows and exit")
    ap.add_argument("--repeat", type=int, default=3, help="runs per implementation and row (default 3)")
    ap.add_argument("--work", default=DEFAULT_WORK, help=f"scratch, environments, results (default {DEFAULT_WORK})")
    ap.add_argument("--cpython", default="/opt/homebrew/bin/python3")
    ap.add_argument("--orochi", help="use this orochi binary instead of building HEAD")
    ap.add_argument("--label", help="result directory name under <work>/results (default <commit>-<date>)")
    ap.add_argument("--previous", help="results dir, results.json or ratios json to compare with")
    ap.add_argument("--ratios-out", help="also write the [[name, ratio]] list here")
    ap.add_argument("--timeout", type=int, default=900, help="seconds per benchmark process")
    ap.add_argument("--shim-values", type=int, default=5)
    ap.add_argument("--shim-target", type=float, default=0.2)
    ap.add_argument("--relax-pins", action="store_true", help="if a requirements.txt cannot be installed from wheels, retry without version pins")
    ap.add_argument("--retry-deps", action="store_true", help="retry dependency installs that failed before")
    ap.add_argument("--reinstall-deps", action="store_true", help="install the dependencies of the selected rows again")
    ap.add_argument("--setup-only", action="store_true", help="build and install dependencies only")
    ap.add_argument("--resume", action="store_true", help="skip rows that already have a JSON in the result directory (unless named)")
    ap.add_argument("--report-only", action="store_true", help="rewrite the report of an existing result directory (--label)")
    args = ap.parse_args()

    all_rows = load_rows()
    if args.list:
        for r in all_rows:
            print(f"{r['name']:34} {r['dir']:26} {'default' if r['default'] else 'extra'}  {' '.join(r['extra_opts'])}")
        return
    rows = select_rows(all_rows, args.names, args.all)
    args.work = os.path.abspath(args.work)
    os.makedirs(os.path.join(args.work, "tmp"), exist_ok=True)

    ident, short, dirty = commit_id()
    label = args.label or f"{short}-{datetime.datetime.now():%Y%m%d-%H%M}"
    out = os.path.join(args.work, "results", label)
    rowdir = os.path.join(out, "rows")
    os.makedirs(rowdir, exist_ok=True)

    if not args.report_only:
        orochi = args.orochi or build_orochi(args.work, ident)
        impls = [Impl("cpython", args.cpython),
                 Impl("orochi", orochi, [f"OROCHI_EXECUTABLE={orochi}"])]
        sites = {}
        for bm in sorted({r["dir"] for r in rows}):
            s, note, err = setup_deps(args, bm)
            sites[bm] = (s, note, err)
            print(f"deps {bm}: {err and 'FAILED: ' + err or note or 'ok'}", flush=True)
        if args.setup_only:
            return
        tmpdir = os.path.join(args.work, "tmp", "run")
        for n, row in enumerate(rows, 1):
            path = os.path.join(rowdir, row["name"] + ".json")
            if args.resume and not args.names and os.path.exists(path):
                continue
            s, note, err = sites[row["dir"]]
            if err:
                res = {"name": row["name"], "bm": row["dir"], "extra_opts": row["extra_opts"],
                       "note": "", "runs": {}, "ratio": None, "status": "no deps",
                       **{i: {"ok": False, "n": 0, "median_ms": None, "spread": 0.0, "error": err}
                          for i in IMPLS}}
            else:
                res = summarize_row(row, run_row(args, row, impls, s, tmpdir), note)
            with open(path, "w", encoding="utf-8") as f:
                json.dump(res, f, indent=1)
            print(f"[{n}/{len(rows)}] {row['name']}: {res['status']}"
                  + (f", ratio {res['ratio']:.3f} (CPython {res['cpython']['median_ms']:.4g} ms, "
                     f"orochi {res['orochi']['median_ms']:.4g} ms)" if res["ratio"] else
                     f" {res['orochi']['error'] or res['cpython']['error'] or ''}"), flush=True)

    results = []
    for row in all_rows:
        path = os.path.join(rowdir, row["name"] + ".json")
        if os.path.exists(path):
            with open(path, encoding="utf-8") as f:
                results.append(json.load(f))
    versions = {}
    for name, py in (("cpython", args.cpython), ("orochi", args.orochi or os.path.join(args.work, "builds", ident, "bin", "orochi"))):
        p = subprocess.run(clean_env() + [py, "-I", "-c", "import sys; print(sys.version.split()[0])"],
                           capture_output=True, text=True)
        versions[name] = p.stdout.strip() or "?"
    meta = {"orochi": ident, "commit": short, "dirty": dirty, "cpython_version": versions["cpython"],
            "orochi_python_version": versions["orochi"], "repeat": args.repeat,
            "shim_values": args.shim_values, "shim_target": args.shim_target,
            "date": datetime.datetime.now().strftime("%Y-%m-%d %H:%M"),
            "machine": f"{platform.machine()} {platform.system()} {platform.release()}",
            "previous": args.previous}
    prev = load_ratios(args.previous) if args.previous else None
    for r in results:
        if r["ratio"] and prev and r["name"] in prev:
            r["previous_ratio"] = prev[r["name"]]
    ratios = [[r["name"], r["ratio"]] for r in results if r["ratio"]]
    ok_ratios = [v for _, v in ratios]
    meta["geomean"] = geomean(ok_ratios)
    meta["geomean_without_" + OUTLIER] = geomean(v for k, v in ratios if k != OUTLIER)
    with open(os.path.join(out, "results.json"), "w", encoding="utf-8") as f:
        json.dump({"meta": meta, "rows": results}, f, indent=1)
    with open(os.path.join(out, "ratios.json"), "w", encoding="utf-8") as f:
        json.dump(ratios, f)
    with open(os.path.join(out, "report.md"), "w", encoding="utf-8") as f:
        f.write(make_report(results, meta, prev))
    if args.ratios_out:
        with open(args.ratios_out, "w", encoding="utf-8") as f:
            json.dump(ratios, f)
    print(f"\n{len(ok_ratios)}/{len(results)} rows ran on both; geomean {fmt(meta['geomean'])}, "
          f"without {OUTLIER} {fmt(meta['geomean_without_' + OUTLIER])}\nresults: {out}")


if __name__ == "__main__":
    main()
