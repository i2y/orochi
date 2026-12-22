# The global variables of a module: constants, counters that functions write,
# and names that other code writes.
import math
import math as m
from math import floor as down, pi as PI, sqrt, tau

LIMIT = 100
EPS: float = 1e-6
SCALE = 2.5
NEG = -3
FLAG = True
NAME = "vars"
TABLE = [1, 2]
PAIR = (1, 2.5)
NOTHING = None
counter = 0
kept = 0
anything = None
total = 0.0
last = None
big = 1


def limit(n: int) -> int:
    return n if n < LIMIT else LIMIT


def close(x: float, y: float) -> bool:
    return abs(x - y) < EPS


def scaled(x: float) -> float:
    return x * SCALE + NEG


def flagged(n: int) -> int:
    return n if FLAG else -n


def name():
    return NAME


def entry(i: int) -> int:
    return TABLE[i]


def pair():
    return PAIR


def nothing():
    return NOTHING


def area(r: float) -> float:
    return math.pi * r * r


def turns(x: float) -> float:
    return x / tau + PI


def constants() -> float:
    return math.e + math.inf - math.nan


def count(n: int) -> int:
    global counter
    for i in range(n % 10):
        counter += 1
    return counter


def add(x: float) -> float:
    global total
    total += x
    return total


def remember(x):
    global last
    before = last
    last = x
    return before


def grow(n: int) -> int:
    # The variable goes past int64, and the interpreter goes on.
    global big
    big = big * 1000 + 1
    if n == 0:
        big = 1
    return n


def swap(n: int) -> int:
    # The callee writes the variable that the caller reads after it.
    global counter
    counter = n
    a = count(2)
    b = counter
    counter = 0
    return a * 1000 + b


def new_name(n: int) -> int:
    # A name that the module has only after the first call.
    global created
    created = n
    return created + 1


def put(x: int) -> int:
    # A store without a read.
    global kept
    kept = x
    return x


def fetch():
    # A read without a test of the type.
    return anything


def makes(n: int):
    # The names that this function makes move the variables of the module to a
    # larger table, between calls of functions that read and write them.
    global made_a, made_b, made_c
    x = fetch()
    for i in range(n % 3):
        put(i)
        made_a = i
        put(i + 1)
        made_b = i
        x = fetch()
        made_c = i
        put(i + 3)
    return x


def imported(x: float, n: int):
    # Functions of math that the module imports by name.
    s = sqrt(x) + m.cos(x)
    for i in range(n % 4):
        s += sqrt(x + i) * down(s)
    return s


def imported_floor(x: float):
    return down(x)
