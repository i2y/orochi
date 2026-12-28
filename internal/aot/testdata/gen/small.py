# Small functions, methods and constructors, whose code the compiler writes in
# place of their calls, and objects whose attributes it keeps in variables.


class Point:
    def __init__(self, x: float, y: float):
        self.x = x
        self.y = y

    def plus(self, o: "Point") -> "Point":
        return Point(self.x + o.x, self.y + o.y)

    def minus(self, o: "Point") -> "Point":
        return Point(self.x - o.x, self.y - o.y)

    def times(self, k: float) -> "Point":
        return Point(self.x * k, self.y * k)

    def dot(self, o: "Point") -> float:
        return self.x * o.x + self.y * o.y

    def __add__(self, o) -> "Point":
        return Point(self.x + o.x, self.y + o.y)

    def norm(self) -> float:
        return self.dot(self)

    def unit(self) -> "Point":
        n = self.norm()
        v = Point(self.x, self.y)
        if n > 1.0:
            v.x = v.x / n
            v.y = v.y / n
        return v

    def over(self, k: float) -> "Point":
        return Point(self.x / k, self.y / k)


class Line:
    def __init__(self, a: Point, b: Point):
        self.a = a
        self.b = b

    def along(self) -> Point:
        return self.b.minus(self.a)

    def swap(self) -> None:
        self.a, self.b = self.b, self.a


class Node:
    def __init__(self, key: int, next: "Node | None" = None):
        self.key = key
        self.next = next
        self.seen = 0

    def __repr__(self) -> str:
        return f"Node({self.key})"

    def is_even(self) -> bool:
        return self.key % 2 == 0

    def see(self) -> None:
        self.seen = self.seen + 1

    def last(self) -> bool:
        return self.next is None


class Counter:
    def __init__(self, most: int):
        self.n = 0
        self.most = most

    def add(self, k: int) -> int:
        n = self.n + k
        if n > self.most:
            n = 0
        self.n = n
        return n

    def item(self, items: list[int], i: int) -> int:
        return items[i] + self.n


class Many:
    def __init__(self, v: int):
        self.a = v
        self.b = v + 1
        self.c = v + 2
        self.d = v + 3
        self.e = v + 4
        self.f = v + 5
        self.g = v + 6
        self.h = v + 7
        self.i = v + 8
        self.j = v + 9
        self.k = v + 10
        self.l = v + 11
        self.m = v + 12
        self.n = v + 13
        self.o = v + 14
        self.p = v + 15
        self.q = v + 16
        self.r = v + 17


def is_red(n: Node | None) -> bool:
    return n is not None and n.key > 3


def first(items: list[int]) -> int:
    return items[0]


def distance(p: Point, q: Point) -> float:
    # The difference is an object that nothing else gets.
    d = p.minus(q)
    return d.dot(d)


def hit(line: Line, c: Point, r: float) -> float:
    rel = line.a.minus(c)
    b = rel.dot(line.b)
    e = rel.dot(rel) - r * r
    k = b * b - e
    if k > 0.0:
        t = -b - k
        return t / r
    return rel.x


def chain(p: Point, q: Point, k: float) -> float:
    return p.plus(q).times(k).minus(q).norm()


def kept(p: Point, q: Point) -> Point:
    d = p.minus(q)
    if d.x > 0.0:
        return d
    return d.unit()


def two_names(p: Point, q: Point) -> bool:
    d = p.minus(q)
    e = d
    e.x = 5.0
    return d is e and d.x == 5.0


def in_turn(ps: list[Point]) -> float:
    # The object of one turn is there in the next one.
    last = Point(0.0, 0.0)
    total = 0.0
    for p in ps:
        d = p.minus(last)
        total = total + d.dot(last)
        last = d
    return total


def alternating(ps: list[Point], n: int) -> float:
    a = Point(1.0, 2.0)
    b = Point(3.0, 4.0)
    for i in range(n):
        c = a.plus(ps[i % len(ps)])
        a = b
        b = c
    return a.x * 100.0 + a.y * 10.0 + b.x + b.y


def divided(p: Point, q: Point, k: float) -> float:
    d = p.minus(q)
    return d.over(k).dot(d)


def of_items(p: Point, items: list[float], i: int) -> float:
    d = p.plus(p)
    return d.x + items[i] + d.y


def ends(line: Line) -> float:
    before = line.a.x
    line.swap()
    return before * 10.0 + line.a.x


def aliases(p: Point, q: Point) -> float:
    a = p.x
    q.x = a + 1.0
    return p.x + q.x


def walk(n: Node | None) -> int:
    total = 0
    while n is not None:
        if n.is_even():
            total += n.key
        n.see()
        if is_red(n) or n.last():
            total += n.seen
        n = n.next
    return total


def build(n: int) -> Node | None:
    head = None
    for i in range(n):
        head = Node(i, head)
    return head


def counts(c: Counter, items: list[int]) -> int:
    total = 0
    for x in items:
        total += c.add(x)
        if c.n > 5:
            total -= c.most
    return total


def item_of(c: Counter, items: list[int], i: int) -> int:
    c.add(1)
    return c.item(items, i) + first(items)


def many(v: int) -> int:
    m = Many(v)
    t = 0
    for _ in range(3):
        t += m.a + m.b + m.c + m.d + m.e + m.f + m.g + m.h + m.i + m.j + m.k + m.l + m.m + m.n + m.o + m.p + m.q + m.r
        m.a = m.r
        m.r = m.b
    return t


def total_x(ps: list[Point]) -> float:
    t = 0.0
    for p in ps:
        t += p.x
        p.y = t
        t += p.y
    return t


def called(p: Point, q: Point, f) -> float:
    # f can do anything while d is there.
    d = p.minus(q)
    e = d.x
    f(p)
    return d.dot(q) + e


def turns(p: Point, q: Point, n: int) -> float:
    # A stop at the first call of a turn has the second object of the last one.
    t = 0.0
    for i in range(n):
        a = p.plus(q)
        t += a.x
        b = a.times(t)
        t -= b.y
    return t


def added(k: float, items: list) -> float:
    # The operator asks both operands for their classes.
    d = Point(k, 1.0)
    t = 0.0
    for o in items:
        e = d + o
        t += e.x * e.y
    return t
