# Generator expressions that a builtin or str.join consumes at once. Compiled
# code has them in place of the calls.

from math import sqrt

def total(xs: list[int]):
    return sum(x for x in xs)

def total_if(xs: list[int], k: int):
    return sum(x * k for x in xs if x > k)

def total_floats(xs: list[float]):
    return sum(x for x in xs)

def total_scaled(xs: list[float], k: float):
    return sum(x * k + 1.0 for x in xs if x != k)

def total_products(xs: list[float], ys: list[float]):
    return sum(x * y for x, y in zip(xs, ys))

def total_roots(xs: list[float]):
    return sum(sqrt(x) for x in xs if x >= 0.0)

def total_bools(xs: list[int], k: int):
    return sum(x == k for x in xs)

def count(xs: list[int]):
    return sum(1 for x in xs if x % 2)

def least(xs: list[int]):
    return min(x for x in xs)

def least_if(xs: list[int], k: int):
    return min(x + k for x in xs if x != k)

def greatest(xs: list[int], k: int):
    return max(x - k for x in xs)

def least_float(xs: list[float]):
    return min(x for x in xs)

def greatest_float(xs: list[float]):
    return max(-x for x in xs)

def some(xs: list[int], k: int):
    return any(x == k for x in xs)

def some_items(xs: list[int]):
    return any(x for x in xs)

def every(xs: list[int], k: int):
    return all(x < k for x in xs)

def every_float(xs: list[float]):
    return all(x == x for x in xs)

def as_list(xs: list[int], k: int):
    return list(x + k for x in xs)

def as_tuple(xs: list[int], k: int):
    return tuple(x * 2 for x in xs if x != k)

def as_set(xs: list[int], k: int):
    return set(x % 5 for x in xs if x > k)

def as_sorted(xs: list[int], k: int):
    return sorted(x ^ k for x in xs)

def sorted_strs(xs: list[str]):
    return sorted(s + 'x' for s in xs)

def joined(xs: list[int], sep: str):
    return sep.join(str(x) for x in xs)

def joined_strs(xs: list[str]):
    return ', '.join(s for s in xs if s)

def joined_formats(xs: list[int], k: int):
    return '-'.join(f'<{x}:{k}>' for x in xs)

def nested(xss: list[list[int]]):
    return sum(sum(x for x in xs) for xs in xss)

def nested_captured(xs: list[int], ys: list[int], k: int):
    return sum(sum(x * y + k for y in ys) for x in xs)

def nested_uses(xss: list[list[int]], k: int):
    return any(all(x > k for x in xs) for xs in xss)

def nested_list(xss: list[list[int]]):
    return list(tuple(x + 1 for x in xs) for xs in xss)

def nested_max(xss: list[list[int]]):
    return max(max(x for x in xs) for xs in xss)

def two_loops(xs: list[int], ys: list[int]):
    return sum(x * y for x in xs for y in ys if x != y)

def over_range(n: int, k: int):
    return sum(i * k for i in range(n))

def over_items(d: dict[int, int]):
    return sum(k * 3 + v for k, v in d.items())

def over_values(d: dict[str, int]):
    return max(v for v in d.values())

def over_keys(d: dict[int, int]):
    return sorted(k for k in d)

def over_str(s: str, c: str):
    return sum(1 for x in s if x == c)

def over_numbered(xs: list[int]):
    return sum(i * x for i, x in enumerate(xs))

def over_pairs(ps: list[tuple[int, int]]):
    return sum(a * b for a, b in ps)

def over_set(s: set[int]):
    return sum(x for x in s)

def over_tuple(t: tuple[int, ...], k: int):
    return all(x != k for x in t)

def square(x: int):
    return x * x

def over_calls(xs: list[int]):
    return sum(square(x) + square(1) for x in xs)

def depth(n: int):
    if n <= 0 or n > 6:
        return 1
    return sum(depth(i) for i in range(n))

def strs(xs: list[str]):
    return sum(len('abc' + s) for s in xs if 'a' in s)

def in_loop(xs: list[int], n: int):
    t = 0
    for i in range(n):
        t += sum(x * i for x in xs)
    return t

def in_while(xs: list[int], n: int):
    t = []
    while n > 0:
        t.append(any(x == n for x in xs))
        n -= 1
    return t

def one_after_the_other(xs: list[int], k: int):
    a = sum(x + k for x in xs)
    k += 1
    b = max(x + k for x in xs)
    k *= 2
    return a, b, k, all(x > k for x in xs)

def handled(xs: list[int]):
    try:
        return max(x for x in xs)
    except ValueError as e:
        return str(e)

def handled_division(xs: list[int], k: int):
    try:
        r = sum(k // x for x in xs)
    except ZeroDivisionError:
        r = -1
    return r

def in_expressions(xs: list[int], k: int):
    return k + 2 * sum(x for x in xs), [sum(x - 1 for x in xs), k], k if any(x for x in xs) else -k

def in_arguments(xs: list[int], k: int):
    return divmod(sum(x for x in xs), max(k, 1)), square(sum(1 for _ in xs))

def in_conditions(xs: list[int], k: int):
    if any(x > k for x in xs) and not all(x > k for x in xs):
        return 'some'
    return 'all or none'

def in_comprehension(xss: list[list[int]], k: int):
    return [sum(x * k for x in xs) for xs in xss]

def with_comprehension(xss: list[list[int]]):
    return sum(len([x for x in xs if x]) for xs in xss)

def same_names(xs: list[int], x: int):
    y = sum(x for x in xs)
    return x, y

def shared_with_function(xs: list[int], k: int):
    f = lambda: k
    k += 1
    return sum(x * k for x in xs), f()

def unbound(xs: list[int], given: bool):
    if given:
        k = 2
    return sum(x * k for x in xs)

def many_constants(xs: list[int]):
    return sum(x * 1000003 + 77 for x in xs if x != 12345678901) + 99

def nested_constants(xs: list[int]):
    return ' '.join(' and '.join('no' if x < y else 'yes' for y in xs) for x in xs)

def tuple_and_more(xs: list[int], k: int):
    return (*xs, k)

LIMIT = 3

def of_global(xs: list[int]):
    return sum(1 for x in xs if x > LIMIT)

class Vector:
    def __init__(self, items: list[float]):
        self.items = items
        self.scale = 2.0

    def dot(self, other: 'Vector'):
        return sum(a * b for a, b in zip(self.items, other.items)) * self.scale

    def norm(self):
        return sqrt(sum(a * a * self.scale for a in self.items))

    def biggest(self):
        return max(abs(a) for a in self.items)

    def item(self, i: int):
        return self.items[i]

    def by_calls(self):
        return sum(self.item(i) for i in range(len(self.items)))

def vector_dot(xs: list[float], ys: list[float]):
    return Vector(xs).dot(Vector(ys))

def vector_norm(xs: list[float]):
    return Vector(xs).norm()

def vector_biggest(xs: list[float]):
    return Vector(xs).biggest()

def vector_by_calls(xs: list[float]):
    return Vector(xs).by_calls()

def down(n: int):
    if n <= 0:
        return 0
    return 1 + sum(down(n - 1) for _ in (0,))

def down_any(n: int):
    return n <= 0 or any(down_any(n - 1) for _ in (0,))

def down_nested(n: int):
    if n <= 0:
        return 0
    return sum(sum(down_nested(n - 1) + k for k in (1,)) for _ in (0,))

def down_max(n: int):
    if n <= 0:
        return 0
    return max(down_max(n - k) + k for k in (1,))

# Sums whose items have no type before the function returns: it begins with that
# of the sum of no items.

class Tree:
    def __init__(self, weight: float, trees: 'list[Tree]'):
        self.weight = weight
        self.trees = trees

    def __repr__(self):
        return f'Tree({self.weight!r}, {len(self.trees)})'

    def size(self):
        return 1 + sum(t.size() for t in self.trees)

    def total(self):
        return self.weight + sum(t.total() for t in self.trees)

    def ones(self):
        return 1 + sum(t.twos() for t in self.trees)

    def twos(self):
        return 2 + sum(t.ones() for t in self.trees)

    def nothing(self):
        return sum(t.nothing() for t in self.trees)

def tree(n: int):
    return Tree(n * 0.5, [tree(k) for k in range(min(n, 5))])

def tree_sums(n: int):
    t = tree(n)
    return t.size(), t.total(), t.ones(), t.twos(), t.nothing()

def paths(n: int, width: int):
    return 1 + sum(paths(k, width) for k in range(min(n, 6)) if k < width)

def endless(n: int):
    return endless(n + 1)

def over_endless(xs: list[int]):
    return sum(endless(x) for x in xs)

# Comprehensions whose variables the generator expressions in them use: each run
# of such a comprehension has a cell of its own for the variable.

def product(a: list[list[int]], b: list[list[int]], n: int):
    return [[sum(a[i][k] * b[k][j] for k in range(n)) for j in range(n)] for i in range(n)]

def column_sums(rows: list[list[int]], n: int):
    return [sum(row[i] for row in rows) for i in range(n)]

def shadowed(xs: list[int], i: int):
    ys = [sum(x * i for x in xs) for i in range(3)]
    return i, ys, sum(x + i for x in xs)

def shadowed_later(xs: list[int], late: bool):
    if late:
        i = 7
    ys = [any(x == i for x in xs) for i in range(4)]
    if late:
        return ys, i, sum(i for _ in xs)
    return ys, 0, 0

def shadowed_twice(xs: list[int], i: int):
    return [[i, sum(x + i for x in xs)] for i in xs], [max(x * i for x in xs) for i in (2, 3)], i, all(x < i for x in xs)

def kept_functions(xs: list[int], i: int):
    fs = [lambda: i for i in xs]
    return [g() for g in fs], i, [sum(f() + x for x in xs) for f in fs]

def counts(words: list[str], letters: str):
    return {c: sum(1 for w in words if c in w) for c in letters}

def divisions(xs: list[int], i: int):
    try:
        return [sum(x // i for x in xs) for i in range(2, -1, -1)]
    except ZeroDivisionError:
        return [i]

# Operations that run code of the program where the values are other ones.

def members(xs: list[int], ys: list[int]):
    return sum(x for x in xs if x in ys), all(y not in xs for y in ys)

def lookups(ks: list[int], d: dict[int, int]):
    return sum(d[k] for k in ks if k in d), [d.get(k, 0) for k in ks if any(k == j for j in d)]

def texts(xs: list[int]):
    return ','.join(f'{x}' for x in xs), ' '.join(repr(x) for x in xs)

def in_displays(xs: list[int]):
    return set(x for x in xs), any(x in (1, 2) for x in xs), len(tuple((x, x) for x in xs)), max((x, 1) for x in xs)
