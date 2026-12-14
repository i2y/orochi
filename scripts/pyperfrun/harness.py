# harness.py <benchmark file> [args]: runs a pyperformance benchmark under the
# pyperf stand-in in shim/. HARNESS_PATH lists directories (os.pathsep
# separated) to put first on sys.path, such as a benchmark's dependencies; it
# works under `python -I`, which ignores PYTHONPATH. The compat directory
# (modules that pyperformance's pinned dependencies still import but that
# Python 3.14 removed, such as distutils.version) goes last.
import builtins, os, runpy, sys
here = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, os.path.join(here, "shim"))
for p in reversed([p for p in os.environ.get("HARNESS_PATH", "").split(os.pathsep) if p]):
    sys.path.insert(0, p)
sys.path.append(os.path.join(here, "compat"))
# -I ignores PYTHONPYCACHEPREFIX too: keep the bytecode of the benchmarks and
# their dependencies out of the source trees.
if os.environ.get("PYTHONPYCACHEPREFIX"):
    sys.pycache_prefix = os.environ["PYTHONPYCACHEPREFIX"]
path = os.path.abspath(sys.argv[1])
sys.argv = [path] + sys.argv[2:]
sys.path.insert(1, os.path.dirname(path))
# A script run as __main__ has the builtins module in __builtins__ (bm_sphinx
# assigns to it), runpy would leave a dict.
runpy.run_path(path, init_globals={"__builtins__": builtins}, run_name="__main__")
