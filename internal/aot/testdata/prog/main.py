# The entry of the program corpus of package gentest. Its functions call
# the functions of the other modules in each way that the picker of a
# program resolves: by a from-import, by an alias, by a module attribute
# (import m, import p.q as m, from p import m), through a package's
# re-export, through an import cycle and through this module imported
# under its own name (back.py). Run as a script, it runs the driver whose
# path is its first argument, in its own globals.

import sys
import back
import cyc_a
import geom
import geom2
import kern, names
import rejects
import twin_a
import twin_b
import pkg.sub.deep as deep
from arith import add as plus
from arith import idiv, mul
from pkg import scale, sub
from twin_b import f as fb


def twice(x: int) -> int:
    return x * 2


def by_from(a: int, b: int) -> int:
    return mul(a, b) + 1


def by_alias(a: int, b: int) -> int:
    return plus(a, b) * 3


def by_attr(x: float, y: float) -> float:
    return geom.norm2(x, y) + 1.0


def by_dotted(n: int) -> int:
    return deep.depth(n) + sub.level(n)


def by_reexport(x: float) -> float:
    return scale(x, 3.0) - 1.0


def by_cycle(n: int) -> int:
    return cyc_a.ping(n) * 2


def same_names(x: int) -> int:
    return twin_a.f(x) * 10 + twin_b.f(x) + fb(x) + twin_a.g(x) + twin_b.g(x)


def raises_across(a: int, b: int) -> int:
    return idiv(a, b) + 1


def via_rejected(x: int) -> int:
    return rejects.bad(x) + 1


def via_back(x: int) -> int:
    return back.via_main(x) + 1


def loop_attr(n: int) -> int:
    s = 0
    for i in range(n):
        s += geom.poke(i) + geom.area(i)
    return s


def kern_calls(a: int, x: float, p: bool) -> float:
    k = 0.0
    if kern.eq_none(a):
        k += 1.0
    if kern.lt_bool(p, a):
        k += 2.0
    if kern.lt_mixed(a, x):
        k += 4.0
    return k + kern.lo(a, 3) + kern.hi(x, 0.5) + kern.ab(a) + kern.fl(a) + kern.at2(x, 1.0)


def kern_here(a: int, x: float, p: bool) -> bool:
    return (a < x) == (p == None) or p < a


import settings
from limits import TOP
from settings import DEPTH, RATE as R


def by_variable(x: float) -> float:
    return x * R + settings.RATE


def by_constant(n: int) -> int:
    return n + DEPTH + TOP + settings.TOP


def bumps(n: int) -> int:
    # The variable changes between its two reads.
    before = settings.count
    settings.bump(n)
    return settings.count - before


def any_variable():
    return settings.WHAT


if __name__ == "__main__":
    with open(sys.argv[1]) as driver:
        exec(driver.read())
