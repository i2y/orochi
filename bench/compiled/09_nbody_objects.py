import math
import time


class Body:
    def __init__(self, x: float, y: float, z: float, vx: float, vy: float, vz: float, mass: float) -> None:
        self.x = x
        self.y = y
        self.z = z
        self.vx = vx
        self.vy = vy
        self.vz = vz
        self.mass = mass

    def move(self, dt: float) -> None:
        self.x += dt * self.vx
        self.y += dt * self.vy
        self.z += dt * self.vz

    def kinetic(self) -> float:
        return 0.5 * self.mass * (self.vx * self.vx + self.vy * self.vy + self.vz * self.vz)


def attract(a: Body, b: Body, dt: float) -> None:
    dx = a.x - b.x
    dy = a.y - b.y
    dz = a.z - b.z
    d2 = dx * dx + dy * dy + dz * dz
    mag = dt / (d2 * math.sqrt(d2))
    a.vx -= dx * b.mass * mag
    a.vy -= dy * b.mass * mag
    a.vz -= dz * b.mass * mag
    b.vx += dx * a.mass * mag
    b.vy += dy * a.mass * mag
    b.vz += dz * a.mass * mag


def energy(bodies: list[Body]) -> float:
    e = 0.0
    for i in range(len(bodies)):
        a = bodies[i]
        e += a.kinetic()
        for j in range(i + 1, len(bodies)):
            b = bodies[j]
            dx = a.x - b.x
            dy = a.y - b.y
            dz = a.z - b.z
            e -= a.mass * b.mass / math.sqrt(dx * dx + dy * dy + dz * dz)
    return e


def advance(bodies: list[Body], dt: float, steps: int) -> None:
    n = len(bodies)
    for _ in range(steps):
        for i in range(n):
            a = bodies[i]
            for j in range(i + 1, n):
                attract(a, bodies[j], dt)
        for body in bodies:
            body.move(dt)


def system() -> list[Body]:
    return [
        Body(0.0, 0.0, 0.0, 0.0, 0.0, 0.0, 39.5),
        Body(4.84, -1.16, -0.10, 0.60, 2.81, -0.02, 0.037),
        Body(8.34, 4.12, -0.40, -1.01, 1.82, 0.008, 0.011),
        Body(12.89, -15.11, -0.22, 1.08, 0.86, -0.01, 0.0017),
        Body(15.37, -25.92, 0.18, 0.97, 0.59, -0.03, 0.0020),
    ]


start = time.perf_counter()
bodies = system()
before = energy(bodies)
advance(bodies, 0.01, 25_000)
result = (before, energy(bodies))
elapsed = time.perf_counter() - start
if result != (-0.16684473894248605, -0.16679104784194762):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")
