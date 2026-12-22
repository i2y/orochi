import math
import time


class Vec:
    __slots__ = ("x", "y", "z")

    def __init__(self, x: float, y: float, z: float) -> None:
        self.x = x
        self.y = y
        self.z = z

    def __add__(self, other: "Vec") -> "Vec":
        return Vec(self.x + other.x, self.y + other.y, self.z + other.z)

    def __sub__(self, other: "Vec") -> "Vec":
        return Vec(self.x - other.x, self.y - other.y, self.z - other.z)

    def __mul__(self, k: float) -> "Vec":
        return Vec(self.x * k, self.y * k, self.z * k)

    def __neg__(self) -> "Vec":
        return Vec(-self.x, -self.y, -self.z)

    def __eq__(self, other: object) -> bool:
        return isinstance(other, Vec) and self.x == other.x and self.y == other.y and self.z == other.z

    def dot(self, other: "Vec") -> float:
        return self.x * other.x + self.y * other.y + self.z * other.z

    def cross(self, other: "Vec") -> "Vec":
        return Vec(
            self.y * other.z - self.z * other.y,
            self.z * other.x - self.x * other.z,
            self.x * other.y - self.y * other.x,
        )

    def length(self) -> float:
        return math.sqrt(self.dot(self))

    def unit(self) -> "Vec":
        return self * (1.0 / self.length())


def run(n: int) -> tuple[float, float, float, int]:
    p = Vec(1.0, 0.0, 0.5)
    v = Vec(0.0, 0.8, 0.1)
    axis = Vec(0.2, 0.3, 0.9).unit()
    dt = 0.01
    same = 0
    for _ in range(n):
        spin = axis.cross(p)
        pull = -p * (1.0 / (0.5 + p.dot(p)))
        v = v + (spin * 0.1 + pull) * dt
        q = p + v * dt
        if q == v * dt + p:
            same += 1
        p = q
        if p.length() > 3.0:
            p = p.unit()
    return p.x, p.y, p.z, same


start = time.perf_counter()
result = run(60_000)
elapsed = time.perf_counter() - start
if result != (-1.3795132978758355, -2.3095924156010947, 1.0764226491727724, 60000):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")
