"""A minimal stand-in for pyperf, used by scripts/pyperfrun/harness.py.

pyperf's own Runner starts worker processes and calibrates by wall time, so two
implementations do different amounts of work. This runs each benchmark in the
current process with a loop count chosen the same way for both: double the
loops until one timed call takes SHIM_TARGET seconds (default 0.2), warm up
once, then take SHIM_VALUES (default 5) values and report their median in
milliseconds per loop. Each measurement is printed as
"<name>\t<ms> ms\tloops=<n>" and, when SHIM_OUT names a file, appended to it
as a JSON line.
"""
import argparse
import asyncio
import json
import os
import statistics
import subprocess
import sys
import time

perf_counter = time.perf_counter
VALUES = int(os.environ.get("SHIM_VALUES", "5"))
TARGET = float(os.environ.get("SHIM_TARGET", "0.2"))
OUT = os.environ.get("SHIM_OUT")


def python_implementation():
    return sys.implementation.name


def _report(name, ms, loops):
    print(f"{name}\t{ms:.6f} ms\tloops={loops}", flush=True)
    if OUT:
        with open(OUT, "a", encoding="utf-8") as f:
            f.write(json.dumps({"name": name, "ms": ms, "loops": loops}) + "\n")


class Runner:
    def __init__(self, values=None, add_cmdline_args=None, **kw):
        self.metadata = {}
        self.argparser = argparse.ArgumentParser()
        self.args = None
        self._values = values

    def parse_args(self, args=None):
        self.args, _ = self.argparser.parse_known_args(args)
        return self.args

    def _run(self, name, timed, inner_loops):
        if self.args is None:
            self.parse_args()
        loops = 1
        while timed(loops) < TARGET and loops < 1 << 20:
            loops *= 2
        timed(loops)
        vals = [timed(loops) / loops / (inner_loops or 1) for _ in range(VALUES)]
        _report(name, statistics.median(vals) * 1e3, loops)

    def bench_time_func(self, name, func, *args, inner_loops=None):
        self._run(name, lambda n: func(n, *args), inner_loops)

    def bench_func(self, name, func, *args, inner_loops=None):
        def timed(n):
            t = perf_counter()
            for _ in range(n):
                func(*args)
            return perf_counter() - t
        self._run(name, timed, inner_loops)

    def bench_async_func(self, name, func, *args, inner_loops=None):
        def timed(n):
            async def many():
                t = perf_counter()
                for _ in range(n):
                    await func(*args)
                return perf_counter() - t
            return asyncio.run(many())
        self._run(name, timed, inner_loops)

    def bench_command(self, name, command):
        """Wall time of one run of a command: one warm-up, then the median."""
        if self.args is None:
            self.parse_args()

        def once():
            t = perf_counter()
            proc = subprocess.run(command, stdout=subprocess.DEVNULL,
                                  stderr=subprocess.PIPE)
            elapsed = perf_counter() - t
            if proc.returncode:
                sys.stderr.write(proc.stderr.decode("utf-8", "replace"))
                raise RuntimeError(f"command {command!r} exited with status "
                                   f"{proc.returncode}")
            return elapsed

        once()
        vals = [once() for _ in range(self._values or VALUES)]
        _report(name, statistics.median(vals) * 1e3, 1)
