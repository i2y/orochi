"""Per-call times of a few ufunc operations, for internal/numpy/tools/bench_ufunc.sh.

The body runs with `mu` bound to numpy._core._multiarray_umath: under NumPy
(the oracles) through this file's main, and under orochi through
TestBenchUfunc of internal/numpy/core (which adds the stub-package prelude).
Each line is `<operation> <n> <ns per call>`, the median of 5 timing loops
of about 0.1 s each.
"""

import time


def bench(mu):
    out = []

    def timeit(label, n, f):
        # calibrate
        k = 1
        while True:
            t0 = time.perf_counter_ns()
            for _ in range(k):
                f()
            dt = time.perf_counter_ns() - t0
            if dt > 20_000_000:
                break
            k *= 4
        k = max(1, int(k * 100_000_000 / dt))
        samples = []
        for _ in range(5):
            t0 = time.perf_counter_ns()
            for _ in range(k):
                f()
            samples.append((time.perf_counter_ns() - t0) / k)
        samples.sort()
        out.append('%s %d %.1f' % (label, n, samples[2]))

    for n in (1, 1000, 100000):
        x = mu.array([0.5 + 0.25 * i for i in range(n)])
        y = mu.array([1.5 - 0.125 * i for i in range(n)])
        add = mu.add
        reduce = mu.add.reduce
        timeit('mu.add(x,y)', n, lambda: add(x, y))
        timeit('x+y', n, lambda: x + y)
        timeit('mu.add.reduce(x)', n, lambda: reduce(x))
        if n > 1:
            timeit('x[1:]', n, lambda: x[1:])
    return out


if __name__ == '__main__':
    import numpy._core._multiarray_umath as mu
    print('\n'.join(bench(mu)))
