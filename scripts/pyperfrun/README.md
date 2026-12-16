# pyperfrun: pyperformance 1.14.0 on CPython and orochi

Runs the benchmarks of `third_party/pyperformance/pyperformance-1.14.0`
(fetch them with `tools/fetch-pyperformance.sh`) on CPython and on orochi,
alternating between the two, and reports orochi's time divided by CPython's.

    /opt/homebrew/bin/python3 -I scripts/pyperfrun/runner.py [options] [NAME ...]

With no names it runs the 99 default rows: the 97 rows of the MANIFEST plus
`yaml` and `hg_startup` (`--all` adds `barnes_hut`, `decimal_factorial` and
`decimal_pi`). Names are exact row names; `@file` reads names from a file;
`--list` prints every row.

What it does, in order:

1. Builds orochi from this repository's working tree with
   `go build -o <work>/builds/<commit>/bin/orochi ./cmd/orochi` (a `-dirty`
   suffix when tracked files are modified) and writes a `pyvenv.cfg` beside
   `bin/`. `--orochi BIN` uses an existing binary instead.
2. Installs each benchmark's `requirements.txt` from wheels only into
   `<work>/deps/<bm_dir>/site` (CPython's environment). Compiled extension
   modules (`.so`) that orochi cannot load are left out of a copy,
   `site-orochi`, which orochi's runs use; the rows say so in the note column.
   A failed install is remembered in `failed.txt` (`--retry-deps` retries).
   `--relax-pins` drops the pin of a requirement that has no wheel for
   Python 3.14, one requirement at a time (the others keep theirs); the row's
   note says which. Some packages
   have no wheel at all (pyaes): the row fails with "no deps".
3. Runs each row `--repeat` times (default 3) per implementation, alternating
   (CPython, orochi, then orochi, CPython, and so on), one process at a time,
   under `env -i PATH=/usr/bin:/bin:/usr/sbin:/sbin:/opt/homebrew/bin HOME=$HOME ...`
   (the shell environment may hold secrets). The benchmark runs in process
   through `harness.py` with `shim/pyperf.py` instead of pyperf, so both
   implementations do the same work: double the loop count until a timed call
   takes `--shim-target` seconds (0.2), warm up once, take `--shim-values` values
   (5), report the median. A row that prints several measurements (xml_etree
   prints four) is the sum of them. A row's time is the median of its runs; the
   ratio is the ratio of the two medians; the noise column is the larger
   (max - min) / median of the two implementations.
4. Writes `<work>/results/<label>/`: `rows/<name>.json` (every run with its
   measurements, the command line, the first error line and the stderr tail of
   failures), `results.json`, `ratios.json` (`[[name, ratio], ...]`) and
   `report.md` (summary, the 15 slowest rows, the table, the failures). The
   label defaults to `<commit>-<date>`. `--ratios-out FILE` also copies
   `ratios.json` there.

The summary has the geometric mean over the rows that ran on both, with and
without `telco` (whose ratio was in the tens while orochi's `decimal` was
the pure-Python one).
`--previous` takes a results directory, a `results.json` or a ratios list (such
as a `ratios.json`, or a file written by `--ratios-out`): the table gets the
previous ratio and the change per row, and the summary compares the geometric
means over the rows in both.

Other options: `--work DIR` (default `~/orochi-work/pyperf`; keep it outside
`/tmp`, which a reboot clears), `--cpython PATH`, `--timeout SECONDS` per
process (900), `--resume` (run again only the rows without a JSON in the
label's directory, plus the rows named on the command line; the report always
covers every row of the directory), `--retry-deps` and `--reinstall-deps`,
`--setup-only`, `--report-only` (rewrite the report of `--label`).

A failure is a row where either implementation exited with an error, timed
out or printed no measurement. The first error line is the first
`SomeError: ...` line of stderr. If the two implementations print different
measurement names (xml_etree on orochi prints `xml_etree_pure_python_*`, as it
has no `_elementtree` accelerator) the row is still compared and says so.

`compat/distutils` supplies `distutils.version` for the old Django and SymPy
that pyperformance pins; Python 3.12 removed distutils. It is on `sys.path` for
both implementations, after the benchmark's own dependencies.

One full pass takes about 25 minutes per repeat on an Apple M-series laptop;
single runs vary by 10% or more, hence the repeats.
