# Calls of classes and of the methods of their instances: what TestMethods
# calls, with the classes that the code expects and with others.


class Shape:
    sides = 0

    def __init__(self, name: str, scale: float = 1.0):
        self.name = name
        self.scale = scale

    def area(self) -> float:
        return 0.0

    def grow(self, k: float) -> None:
        self.scale = self.scale * k

    def grown(self, k: float) -> "Shape":
        self.grow(k)
        return self

    def describe(self):
        # area is one of four functions.
        return self.area() + self.scale

    def corners(self) -> int:
        return self.sides

    @staticmethod
    def clamp(x: float, lo: float = 0.0, hi: float = 10.0) -> float:
        if x < lo:
            return lo
        if x > hi:
            return hi
        return x

    def clamped(self) -> float:
        return self.clamp(self.scale, hi=5.0)


class Square(Shape):
    sides = 4

    def __init__(self, side: float):
        super().__init__("square")
        self.side = side

    def area(self) -> float:
        return self.side * self.side * self.scale

    def grow(self, k: float) -> None:
        super().grow(k)
        self.side = self.side + k


class Circle(Shape):
    def __init__(self, r: float, *, scale: float = 2.0):
        Shape.__init__(self, "circle", scale)
        self.r = r

    def area(self) -> float:
        return 3.0 * self.r * self.r


class Rect(Square):
    def __init__(self, w: float, h: float):
        super().__init__(w)
        self.h = h

    def area(self) -> float:
        return super().area() / self.side * self.h


class Shadow(Square):
    # super in the methods is the builtin all the same.
    super = 5

    def corners(self) -> int:
        return super().corners() + 1


class Empty:
    pass


class Counter:
    __slots__ = ("n", "step")

    def __init__(self, step=1, *more):
        self.n = 0
        self.step = step + len(more)

    def next(self) -> int:
        self.n = self.n + self.step
        return self.n

    def run(self, times: int) -> int:
        # A loop, which needs a frame.
        for i in range(times):
            self.next()
        return self.n

    def down(self, k: int) -> int:
        # A recursion through a method.
        if k <= 0:
            return self.n
        self.n -= 1
        return self.down(k - 1)


class Filled:
    # An __init__ with a frame.
    def __init__(self, n: int):
        total = 0
        for i in range(n):
            total += i
        self.total = total

    def get(self) -> int:
        return self.total


class Options:
    def __init__(self, a: int, **kw):
        self.a = a
        self.kw = kw


class Tree:
    def __init__(self, depth: int):
        self.left = None
        self.right = None
        self.depth = depth
        if depth > 0:
            self.left = Tree(depth - 1)
            self.right = Tree(depth - 1)

    def count(self) -> int:
        if self.left is None:
            return 1
        return self.left.count() + self.right.count() + 1


class Node:
    def value(self):
        return None

    def twice(self):
        return self.value()


class IntNode(Node):
    def __init__(self, v: int):
        self.v = v

    def value(self):
        return self.v


class FloatNode(Node):
    def __init__(self, v: float):
        self.v = v

    def value(self):
        return self.v


class LoopNode(Node):
    # An override with a frame.
    def __init__(self, v: int):
        self.v = v

    def value(self):
        n = 0
        for i in range(self.v):
            n += i
        return n


class Left(Node):
    def path(self) -> int:
        return 1


class Middle(Left):
    def path(self) -> int:
        return super().path() * 10 + 2


class Other(Left):
    def path(self) -> int:
        return super().path() * 10 + 3


class Bottom(Middle, Other):
    # super() in Middle finds Other here.
    def path(self) -> int:
        return super().path() * 10 + 4


def make_square(side: float) -> Square:
    return Square(side)


def make_rect(w: float, h: float):
    return Rect(w, h)


def make_circle(r: float):
    c = Circle(scale=1.5, r=r)
    c.grow(Circle(r).area())
    return c


def make_empty():
    return Empty()


def make_counter(n: int):
    a = Counter()
    b = Counter(n)
    c = Counter(n, 1.5, None)
    return a.next() + b.next() + c.next()


def make_filled(n: int) -> int:
    return Filled(n).get()


def make_options(a: int):
    first = Options(a, b=1)
    first.a = Options(c="x", a=a).a + 1
    return first


def make_no_options(a: int):
    return Options(a)


def make_tree(depth: int) -> int:
    return Tree(depth).count()


def area(s: Shape) -> float:
    return s.area()


def describe(s: Shape, k: float) -> float:
    s.grow(k)
    return s.describe() + s.corners()


def chained(s: Shape) -> float:
    return s.grown(2.0).grown(0.5).area()


def clamped(s: Shape) -> float:
    return s.clamped() + s.clamp(20.0) + Shape.clamp(-1.0) + Square.clamp(3.0, 4.0)


def value(n: Node):
    return n.value()


def value_twice(n: Node):
    return n.twice()


def path(n: Left) -> int:
    return n.path()


def run(c: Counter, times: int) -> int:
    return c.run(times) + c.next() + c.down(times)


def sum_areas(n: int) -> float:
    total = 0.0
    sq = Square(1.0)
    for i in range(n):
        c = Circle(i + 0.5)
        total += c.area() + sq.area()
        sq.grow(1.0)
    return total


def which(x):
    if isinstance(x, Square):
        return 1
    if isinstance(x, Shape):
        return 2
    return 3


def number_is(n: int, x: float) -> bool:
    return isinstance(n, Shape) or isinstance(x, Shape) or isinstance(None, Shape)


def call_or_not(s: Shape, first: bool) -> float:
    # The method and the arguments are on paths that meet.
    return s.clamp(1.0 if first else s.area())


def none_method():
    x = None
    return x.area()


def base_call(s: Square, k: float) -> float:
    Shape.grow(s, k)
    return Shape.area(s) + Square.area(s)


def with_keywords(k: float) -> float:
    s = Square(side=k)
    s.grow(k=2.0)
    return s.area() + s.clamp(hi=1.0, x=k)


# Constructors and methods that raise, in a try.
class Strict:
    def __init__(self, n: int) -> None:
        self.n = n
        if n < 0:
            raise ValueError(n)

    def need(self, k: int) -> int:
        if k > self.n:
            raise KeyError(k)
        return self.n - k


class Stricter(Strict):
    def __init__(self, n: int) -> None:
        super().__init__(n - 1)

    def need(self, k: int) -> int:
        return super().need(k) * 2


def tried_new(n: int) -> int:
    done = 0
    for i in range(n):
        try:
            done += Strict(i - 1).n
            done += Stricter(i - 1).n
        except ValueError:
            done += 100
    return done


def tried_need(s: Strict, k: int) -> int:
    kept = k * 3
    try:
        kept += s.need(k)
    except KeyError:
        kept = -kept
    return kept


def need_or_raise(s: Strict, k: int) -> int:
    n = 0
    try:
        n = s.need(k)
    finally:
        s.n += 1
    return n


# Objects of which nothing is known.
def unknown_area(s):
    return s.area() + s.scale


def unknown_next(c, times: int):
    for _ in range(times):
        c.next()
    return c.n


def unknown_set(o, v):
    o.scale = v
    o.side = v
    return o.scale, o.side


# super() with arguments.
class Step:
    def __init__(self, name: str) -> None:
        self.name = name

    def cost(self, k: float) -> float:
        return k + 1.5


class Plan(Step):
    def __init__(self, name: str, n: int) -> None:
        super(Plan, self).__init__(name)
        self.n = n

    def cost(self, k: float) -> float:
        return super(Plan, self).cost(k) + self.n


class Detail(Plan):
    def __init__(self, n: int) -> None:
        super(Detail, self).__init__("detail", n + 1)

    # It leaves out Plan.
    def cost(self, k: float) -> float:
        return super(Plan, self).cost(k) * 2.0


def step_cost(s: Step, k: float) -> float:
    return s.cost(k)


def detail(n: int, k: float) -> float:
    d = Detail(n)
    return step_cost(d, k) + Plan("p", n).cost(k) + d.n


# super().__init__ of builtin exceptions.
class Rejected(Exception):
    def __init__(self, code: int) -> None:
        super().__init__(code)
        self.code = code


class Named(KeyError):
    def __init__(self, name: str, *more) -> None:
        super().__init__(name, len(more))
        self.name = name


class Bare(ValueError):
    def __init__(self) -> None:
        super().__init__()


class Both(Rejected, LookupError):
    def __init__(self, code: int) -> None:
        super().__init__(code + 1)


class Divided(Exception):
    def __init__(self, a: int, b: int) -> None:
        super().__init__(a // b, b, 2.5, None, "s")


def rejected(n: int) -> int:
    total = 0
    for i in range(n):
        try:
            if i % 3 == 0:
                raise Rejected(i)
            if i % 3 == 1:
                raise Both(i)
        except Rejected as e:
            total += e.code
    return total
