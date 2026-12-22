# Attributes of instances of the classes of a program: what TestObjects reads
# and writes, on the objects that the code expects and on others.


class Vec:
    kind = 7
    label = "vec"
    unit: float = 1.0

    def __init__(self, x: float, y: float, n: int = 0):
        self.x = x
        self.y = y
        self.n = n
        self.up: "Vec | None" = None
        self.tags: list[int] = []

    def length2(self) -> float:
        return self.x * self.x + self.y * self.y

    def move(self, dx: float, dy: float) -> None:
        self.x += dx
        self.y += dy
        self.n += 1

    def scale(self, k: float):
        self.x = self.x * k
        self.y = self.y * k
        return self

    def reset(self) -> None:
        self.x = 0.0
        self.y = 0.0
        self.n = 0
        self.up = None

    def set_extra(self, v: int) -> int:
        # extra is new in most objects.
        x = self.x
        self.extra = v
        y = self.x
        if x == y:
            return self.extra + self.n
        return self.extra

    def set_two(self, v: int) -> int:
        self.first = v
        n = self.first
        self.second = n + 1
        return self.first + self.second

    def constants(self) -> float:
        if self.label is None:
            return 0.0
        return self.kind * self.unit

    def swap(self) -> None:
        x = self.x
        self.x = self.y
        self.y = x

    def parent(self):
        return self.up

    def tag(self, i: int) -> int:
        return self.tags[i]

    def put_tag(self, i: int, v: int) -> None:
        self.tags[i] = v


class Vec3(Vec):
    def __init__(self, x: float, y: float, z: float):
        self.z = z
        self.x = x
        self.y = y
        self.n = -1
        self.up = self
        self.tags = [1, 2, 3]

    def sum3(self) -> float:
        return self.x + self.y + self.z


class Slots:
    __slots__ = ("a", "b", "next")

    def __init__(self, a: int, b: float):
        self.a = a
        self.b = b
        self.next: "Slots | None" = None

    def total(self) -> float:
        return self.a + self.b

    def bump(self, by: int) -> int:
        self.a += by
        return self.a

    def after(self):
        return self.next


class SlotsAndDict(Slots):
    def both(self) -> int:
        self.c = self.a
        self.a = self.c + 1
        return self.a + self.c


class Node:
    def __init__(self, value: int, next: "Node | None"):
        self.value = value
        self.next = next


class Late:
    # What tells the types of these is only the code that stores them.
    def fill(self, n: int, x: float, b: bool) -> None:
        self.count = n
        self.ratio = x
        self.flag = b
        self.none = None

    def read(self) -> float:
        if self.flag:
            return self.count * self.ratio
        return self.ratio

    def is_empty(self) -> bool:
        return self.none is None

    def missing(self):
        return self.nothing_stores_this


def dot(a: Vec, b: Vec) -> float:
    return a.x * b.x + a.y * b.y


def add_to(a: Vec, b: Vec) -> None:
    a.x += b.x
    a.y += b.y
    b.n = a.n


def same_twice(a: Vec, b: Vec) -> float:
    # a and b can be one object, which gets an attribute here.
    a.first = 1
    b.x = 2.5
    a.second = 2
    return a.x + b.x


def chain(v: Vec) -> float:
    w = v.up
    if w is None:
        return -1.0
    return w.x


def grand(v: Vec) -> float:
    return v.up.up.x


def total(head: Node | None) -> int:
    n = 0
    while head is not None:
        n += head.value
        head = head.next
    return n


def count_down(v: Vec) -> int:
    k = 0
    while v.n > 0:
        v.n -= 1
        k += v.n
    return k


def two_paths(v: Vec, w: Vec, first: bool) -> float:
    if first:
        v.x = 1.0
        u = v
    else:
        w.y = 2.0
        u = w
    return u.x + u.y


def none_x() -> int:
    v = None
    return v.x


def none_store() -> int:
    v = None
    v.x = 1
    return 1


def store_objects(a: Vec, o) -> bool:
    a.up = o
    return a.up is o


def swap_next(a: Slots, b: Slots) -> int:
    t = a.next
    a.next = b.next
    b.next = t
    a.a = b.a
    return a.a


def fill_many(v: Vec) -> int:
    v.a1 = 1
    v.a2 = 2
    v.a3 = 3
    v.a4 = 4
    v.a5 = 5
    v.a6 = 6
    v.a7 = 7
    v.a8 = 8
    v.a9 = 9
    v.b1 = v.a1
    v.b2 = v.a2
    v.b3 = v.a3
    v.b4 = v.a4
    v.b5 = v.a5
    v.b6 = v.a6
    return v.a1 + v.a9 + v.b6 + v.b1
