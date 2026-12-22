import math
import time


def advance(pos: list[list[float]], vel: list[list[float]], mass: list[float], dt: float, steps: int) -> None:
    n = len(mass)
    for _ in range(steps):
        for i in range(n):
            pi = pos[i]
            vi = vel[i]
            for j in range(i + 1, n):
                pj = pos[j]
                vj = vel[j]
                dx = pi[0] - pj[0]
                dy = pi[1] - pj[1]
                dz = pi[2] - pj[2]
                d2 = dx * dx + dy * dy + dz * dz
                mag = dt / (d2 * math.sqrt(d2))
                mi = mass[i] * mag
                mj = mass[j] * mag
                vi[0] -= dx * mj
                vi[1] -= dy * mj
                vi[2] -= dz * mj
                vj[0] += dx * mi
                vj[1] += dy * mi
                vj[2] += dz * mi
        for i in range(n):
            for k in range(3):
                pos[i][k] += dt * vel[i][k]


def energy(pos: list[list[float]], vel: list[list[float]], mass: list[float]) -> float:
    e = 0.0
    for i in range(len(mass)):
        v = vel[i]
        e += 0.5 * mass[i] * (v[0] * v[0] + v[1] * v[1] + v[2] * v[2])
        for j in range(i + 1, len(mass)):
            d2 = 0.0
            for k in range(3):
                d = pos[i][k] - pos[j][k]
                d2 += d * d
            e -= mass[i] * mass[j] / math.sqrt(d2)
    return e


start = time.perf_counter()
pos = [[0.0, 0.0, 0.0], [4.84, -1.16, -0.10], [8.34, 4.12, -0.40], [12.89, -15.11, -0.22], [15.37, -25.92, 0.18]]
vel = [[0.0, 0.0, 0.0], [0.60, 2.81, -0.02], [-1.01, 1.82, 0.008], [1.08, 0.86, -0.01], [0.97, 0.59, -0.03]]
mass = [39.5, 0.037, 0.011, 0.0017, 0.0020]
before = energy(pos, vel, mass)
advance(pos, vel, mass, 0.01, 25_000)
result = (before, energy(pos, vel, mass))
elapsed = time.perf_counter() - start
if result != (-0.16684473894248605, -0.1667910478419472):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")
