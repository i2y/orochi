import math
import time

EPS = 1e-6
FAR = 1e30
MAX_DEPTH = 3


class Vec:
    def __init__(self, x: float, y: float, z: float) -> None:
        self.x = x
        self.y = y
        self.z = z

    def add(self, o: "Vec") -> "Vec":
        return Vec(self.x + o.x, self.y + o.y, self.z + o.z)

    def sub(self, o: "Vec") -> "Vec":
        return Vec(self.x - o.x, self.y - o.y, self.z - o.z)

    def scale(self, k: float) -> "Vec":
        return Vec(self.x * k, self.y * k, self.z * k)

    def dot(self, o: "Vec") -> float:
        return self.x * o.x + self.y * o.y + self.z * o.z

    def unit(self) -> "Vec":
        return self.scale(1.0 / math.sqrt(self.dot(self)))


class Shape:
    def __init__(self, color: float, mirror: float) -> None:
        self.color = color
        self.mirror = mirror

    def hit(self, origin: Vec, direction: Vec) -> float:
        raise NotImplementedError

    def normal(self, p: Vec) -> Vec:
        raise NotImplementedError

    def color_at(self, p: Vec) -> float:
        return self.color


class Sphere(Shape):
    def __init__(self, center: Vec, radius: float, color: float, mirror: float) -> None:
        super().__init__(color, mirror)
        self.center = center
        self.radius = radius

    def hit(self, origin: Vec, direction: Vec) -> float:
        oc = origin.sub(self.center)
        b = oc.dot(direction)
        c = oc.dot(oc) - self.radius * self.radius
        disc = b * b - c
        if disc < 0.0:
            return FAR
        root = math.sqrt(disc)
        t = -b - root
        if t > EPS:
            return t
        t = -b + root
        if t > EPS:
            return t
        return FAR

    def normal(self, p: Vec) -> Vec:
        return p.sub(self.center).scale(1.0 / self.radius)


class Floor(Shape):
    def __init__(self, height: float, color: float, mirror: float) -> None:
        super().__init__(color, mirror)
        self.height = height

    def hit(self, origin: Vec, direction: Vec) -> float:
        if abs(direction.y) < EPS:
            return FAR
        t = (self.height - origin.y) / direction.y
        if t > EPS:
            return t
        return FAR

    def normal(self, p: Vec) -> Vec:
        return Vec(0.0, 1.0, 0.0)

    def color_at(self, p: Vec) -> float:
        if (math.floor(p.x) + math.floor(p.z)) % 2 == 0:
            return self.color
        return self.color * 0.4


class Scene:
    def __init__(self, shapes: list[Shape], light: Vec) -> None:
        self.shapes = shapes
        self.light = light
        self.rays = 0

    def nearest(self, origin: Vec, direction: Vec) -> tuple[Shape | None, float]:
        self.rays += 1
        best = FAR
        found = None
        for shape in self.shapes:
            t = shape.hit(origin, direction)
            if t < best:
                best = t
                found = shape
        return found, best

    def trace(self, origin: Vec, direction: Vec, depth: int) -> float:
        shape, t = self.nearest(origin, direction)
        if shape is None:
            return 0.2 + 0.3 * max(direction.y, 0.0)
        p = origin.add(direction.scale(t))
        n = shape.normal(p)
        to_light = self.light.sub(p).unit()
        diffuse = n.dot(to_light)
        if diffuse > 0.0:
            blocker, _ = self.nearest(p, to_light)
            if blocker is not None:
                diffuse = 0.0
        else:
            diffuse = 0.0
        color = shape.color_at(p) * (0.1 + 0.9 * diffuse)
        if shape.mirror > 0.0 and depth < MAX_DEPTH:
            reflected = direction.sub(n.scale(2.0 * direction.dot(n)))
            color = color * (1.0 - shape.mirror) + shape.mirror * self.trace(p, reflected, depth + 1)
        return color


def render(scene: Scene, width: int, height: int) -> float:
    eye = Vec(0.0, 1.0, -4.0)
    total = 0.0
    for y in range(height):
        for x in range(width):
            direction = Vec(2.0 * x / width - 1.0, 1.0 - 2.0 * y / height, 1.5).unit()
            total += scene.trace(eye, direction, 0)
    return total


start = time.perf_counter()
scene = Scene(
    [
        Floor(-0.5, 0.9, 0.1),
        Sphere(Vec(0.0, 0.5, 0.0), 1.0, 0.8, 0.5),
        Sphere(Vec(1.5, 0.0, -0.5), 0.5, 0.6, 0.0),
        Sphere(Vec(-1.5, 0.1, -0.3), 0.6, 0.7, 0.3),
    ],
    Vec(-3.0, 5.0, -4.0),
)
result = (render(scene, 160, 120), scene.rays)
elapsed = time.perf_counter() - start
if result != (6365.584501357255, 48458):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")
