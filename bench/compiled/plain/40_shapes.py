import math
import time


class Shape:
    def __init__(self, x, y):
        self.x = x
        self.y = y

    def area(self):
        raise NotImplementedError

    def contains(self, x, y):
        raise NotImplementedError

    def move(self, dx, dy):
        self.x = (self.x + dx) % 100.0
        self.y = (self.y + dy) % 100.0


class Circle(Shape):
    def __init__(self, x, y, radius):
        super().__init__(x, y)
        self.radius = radius

    def area(self):
        return math.pi * self.radius * self.radius

    def contains(self, x, y):
        dx = x - self.x
        dy = y - self.y
        return dx * dx + dy * dy <= self.radius * self.radius


class Rectangle(Shape):
    def __init__(self, x, y, width, height):
        super().__init__(x, y)
        self.width = width
        self.height = height

    def area(self):
        return self.width * self.height

    def contains(self, x, y):
        return self.x <= x <= self.x + self.width and self.y <= y <= self.y + self.height


class Square(Rectangle):
    def __init__(self, x, y, side):
        super().__init__(x, y, side, side)


class Triangle(Shape):
    """A right triangle, its legs along the axes."""

    def __init__(self, x, y, a, b):
        super().__init__(x, y)
        self.a = a
        self.b = b

    def area(self):
        return self.a * self.b / 2.0

    def contains(self, x, y):
        dx = x - self.x
        dy = y - self.y
        return dx >= 0.0 and dy >= 0.0 and dx / self.a + dy / self.b <= 1.0


def make_shapes(n):
    shapes = []
    x = 41
    for i in range(n):
        x = x * 48271 % 2147483647
        a = float(x % 100)
        b = float(x // 100 % 100)
        size = float(x // 10_000 % 20 + 1)
        if i % 4 == 0:
            shapes.append(Circle(a, b, size))
        elif i % 4 == 1:
            shapes.append(Rectangle(a, b, size, size / 2.0))
        elif i % 4 == 2:
            shapes.append(Square(a, b, size))
        else:
            shapes.append(Triangle(a, b, size, size + 1.0))
    return shapes


def work():
    shapes = make_shapes(200)
    covered = 0.0
    hits = 0
    for turn in range(2_000):
        x = float(turn * 37 % 100)
        y = float(turn * 59 % 100)
        for shape in shapes:
            shape.move(1.5, 0.75)
            if shape.contains(x, y):
                hits += 1
                covered += shape.area()
    return f"{covered:.6f}", hits


start = time.perf_counter()
result = work()
elapsed = time.perf_counter() - start
if result != ("4430720.880735", 7305):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")
