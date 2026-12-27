# Properties whose getters are compiled, for TestGetters.


class Base:
    def __init__(self, v: int, other: "Base | None" = None):
        self.v = v
        self.other = other

    @property
    def twice(self) -> int:
        return self.v * 2

    @property
    def size(self) -> int:
        return self.v

    @property
    def ratio(self) -> float:
        return 100.0 / self.v

    @property
    def checked(self) -> int:
        if self.v < 0:
            raise AttributeError("negative")
        return self.v + 1

    @property
    def chain(self) -> int:
        return self.twice + self.size + self.checked

    @property
    def deep(self) -> int:
        if self.v <= 0:
            return 0
        self.v -= 1
        return self.deep + 1

    @property
    def text(self):
        return str(self.v)

    @property
    def settable(self) -> int:
        return self.v

    @settable.setter
    def settable(self, v: int):
        self.v = v


class Derived(Base):
    @property
    def size(self) -> int:
        return self.v + 1000


def twice(b: Base) -> int:
    return b.twice


def size(b: Base) -> int:
    return b.size


def ratio(b: Base) -> float:
    return b.ratio


def chain(b: Base) -> int:
    return b.chain + b.v


def deep(b: Base) -> int:
    return b.deep


def text(b: Base):
    return b.text


def settable(b: Base) -> int:
    print(b.v * 3 + b.v * 5 + b.v * 7 + b.v * 9)
    return b.settable + b.v * 2 + b.v * 4


def in_place(b: Base) -> int:
    b = b.size
    return b


def tried(b: Base) -> int:
    kept = 5
    try:
        n = b.checked
    except AttributeError:
        return kept
    return n


def of_other(b: Base) -> int:
    o = b.other
    if o is None:
        return -1
    return o.twice


def in_loop(b: Base, n: int) -> int:
    s = 0
    for i in range(n):
        s += b.twice + i
        b.v += 1
    return s


def over(bs: list[Base]) -> int:
    s = 0
    for b in bs:
        s += b.size + b.checked
    return s


def reader(o: Base, n: int) -> int:
    s = n
    s += o.size * 3 + o.twice
    print(s)
    return s + o.size
