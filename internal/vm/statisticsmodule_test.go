package vm

// Tests of statisticsmodule.go: Python programs that use the _statistics
// module run with orochi and with CPython 3.15, whose outputs must be the
// same.

import "testing"

// TestStatisticsInvCdf checks _normal_dist_inv_cdf's results, bit for bit,
// over the three ranges of the approximation and their boundaries, for
// several mu and sigma.
func TestStatisticsInvCdf(t *testing.T) {
	checkSameAsCPython(t, `
from _statistics import _normal_dist_inv_cdf as f
import struct

def show(*a):
    try:
        r = f(*a)
    except Exception as e:
        print(a, '->', type(e).__name__ + ':', e)
    else:
        print(a, '->', repr(r), struct.pack('<d', r).hex())

# the central range, |p - 0.5| <= 0.425, and its edges
n = 400
for i in range(1, n):
    show(i / n, 0.0, 1.0)
for p in (0.075, 0.925, 0.07500000000000001, 0.9249999999999999, 0.5,
          0.5000000000000001, 0.4999999999999999):
    show(p, 0.0, 1.0)
    show(p, 10.5, 0.25)
# the tails: r = sqrt(-log(min(p, 1 - p))) <= 5 and above
for e in range(2, 14):
    show(10.0 ** -e, 0.0, 1.0)
    show(1.0 - 10.0 ** -e, 0.0, 1.0)
    show(10.0 ** -e, -2.5, 3.5)
for p in (1e-17, 1e-20, 1e-50, 1e-100, 1e-200, 1e-300, 1e-320, 5e-324,
          1.1102230246251565e-16, 0.9999999999999999, 0.9999999999999998):
    show(p, 0.0, 1.0)
    show(p, 1.0, 1e-3)
# sigma and mu
for s in (0.0, -1.0, 1e300, 1e-300, float('inf'), float('nan')):
    show(0.3, 1.0, s)
for m in (-1e308, 1e308, float('inf'), float('nan')):
    show(0.3, m, 2.0)
# values that are not in (0, 1)
for p in (0.0, 1.0, -0.0, -1.0, 2.0, float('inf'), -float('inf'), float('nan')):
    show(p, 0.0, 1.0)
`)
}

// TestStatisticsInvCdfRandom checks results for p of random bits, tails
// included.
func TestStatisticsInvCdfRandom(t *testing.T) {
	checkSameAsCPython(t, `
from _statistics import _normal_dist_inv_cdf as f
import struct, random, hashlib
random.seed(20240229)
out = []
for i in range(600):
    p = random.random()
    mu = random.uniform(-100, 100)
    sigma = random.uniform(0, 10)
    out.append(struct.pack('<d', f(p, mu, sigma)).hex())
for i in range(300):
    p = 2.0 ** -random.uniform(0, 1000)
    out.append(struct.pack('<d', f(p, 0.0, 1.0)).hex())
    out.append(struct.pack('<d', f(1.0 - p, 0.0, 1.0)).hex() if p > 1e-16 else '-')
print(len(out))
print(hashlib.sha256(' '.join(out).encode()).hexdigest())
`)
}

// TestStatisticsInvCdfArguments checks the parsing of the arguments.
func TestStatisticsInvCdfArguments(t *testing.T) {
	checkSameAsCPython(t, `
import _statistics
from _statistics import _normal_dist_inv_cdf as f

def show(*a, **k):
    shown = tuple(type(x).__name__ if type(x).__module__ == '__main__' else x for x in a)
    try:
        r = f(*a, **k)
    except Exception as e:
        print(shown, k, '->', type(e).__name__ + ':', e)
    else:
        print(shown, k, '->', repr(r))

class F:
    def __float__(self): return 0.25
class I:
    def __index__(self): return 1
class Bad:
    def __float__(self): return 'x'
class Boom:
    def __float__(self): raise ZeroDivisionError('boom')
class Fl(float): pass

show()
show(0.5)
show(0.5, 0.0)
show(0.5, 0.0, 1.0, 2.0)
show(0.5, 0.0, sigma=1.0)
show(p=0.5, mu=0.0, sigma=1.0)
show(1, 0, 1)
show(True, 0, 1)
show(F(), F(), F())
show(I(), 0, 2)
show(0.5, 'x', 1)
show(0.5, 0, None)
show(Bad(), 0, 1)
show(Boom(), 0, 1)
show(0.5, Boom(), 1)
show(0.5, 0, Boom())
show(Fl(0.75), Fl(1), Fl(2))
show(10**400, 0, 1)
show(0.25, 10**400, 1)
show(0.25, 0, -10**400)
show(0.5, 0.0, 1.0)
show(0.5, 0.0, 0.0)
show(0.5, -0.0, 1.0)
print(type(f(0.3, 0.0, 1.0)))
print(f.__doc__, f.__text_signature__, f.__name__, f.__module__, f.__qualname__, f.__self__ is _statistics)
print(_statistics.__doc__, _statistics.__name__)
print(sorted(n for n in dir(_statistics) if not n.startswith('__')))
`)
}

// TestStatisticsNormalDist checks that statistics uses the function: the
// inv_cdf of NormalDist and what depends on it.
func TestStatisticsNormalDist(t *testing.T) {
	checkSameAsCPython(t, `
import statistics, _statistics
print(statistics._normal_dist_inv_cdf is _statistics._normal_dist_inv_cdf)
nd = statistics.NormalDist(10, 2.5)
for p in (0.001, 0.01, 0.1, 0.3, 0.5, 0.7, 0.9, 0.99, 0.999):
    print(p, repr(nd.inv_cdf(p)))
print([repr(x) for x in nd.quantiles(n=10)])
print([repr(x) for x in statistics.NormalDist().samples(3, seed=8675309)])
try:
    nd.inv_cdf(1.0)
except statistics.StatisticsError as e:
    print(e)
`)
}
