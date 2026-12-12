import math
import time

# Standalone form of pyperformance's nbody benchmark: the same bodies,
# equations and all-pairs force calculation, with a smaller fixed step count.
pi = math.pi
solar_mass = 4 * pi * pi
days_per_year = 365.24

sun = ([0.0, 0.0, 0.0], [0.0, 0.0, 0.0], solar_mass)
jupiter = (
    [4.84143144246472090e+00, -1.16032004402742839e+00, -1.03622044471123109e-01],
    [1.66007664274403694e-03 * days_per_year, 7.69901118419740425e-03 * days_per_year, -6.90460016972063023e-05 * days_per_year],
    9.54791938424326609e-04 * solar_mass,
)
saturn = (
    [8.34336671824457987e+00, 4.12479856412430479e+00, -4.03523417114321381e-01],
    [-2.76742510726862411e-03 * days_per_year, 4.99852801234917238e-03 * days_per_year, 2.30417297573763929e-05 * days_per_year],
    2.85885980666130812e-04 * solar_mass,
)
uranus = (
    [1.28943695621391310e+01, -1.51111514016986312e+01, -2.23307578892655734e-01],
    [2.96460137564761618e-03 * days_per_year, 2.37847173959480950e-03 * days_per_year, -2.96589568540237556e-05 * days_per_year],
    4.36624404335156298e-05 * solar_mass,
)
neptune = (
    [1.53796971148509165e+01, -2.59193146099879641e+01, 1.79258772950371181e-01],
    [2.68067772490389322e-03 * days_per_year, 1.62824170038242295e-03 * days_per_year, -9.51592254519715870e-05 * days_per_year],
    5.15138902046611451e-05 * solar_mass,
)
system = [sun, jupiter, saturn, uranus, neptune]
pairs = []
for i in range(len(system)):
    for j in range(i + 1, len(system)):
        pairs.append((system[i], system[j]))


def offset_momentum():
    px = py = pz = 0.0
    for pos, vel, mass in system:
        px -= vel[0] * mass
        py -= vel[1] * mass
        pz -= vel[2] * mass
    system[0][1][0] = px / solar_mass
    system[0][1][1] = py / solar_mass
    system[0][1][2] = pz / solar_mass


def advance(dt, steps):
    for _ in range(steps):
        for (pos1, vel1, mass1), (pos2, vel2, mass2) in pairs:
            dx = pos1[0] - pos2[0]
            dy = pos1[1] - pos2[1]
            dz = pos1[2] - pos2[2]
            mag = dt * ((dx * dx + dy * dy + dz * dz) ** -1.5)
            mass1_mag = mass1 * mag
            mass2_mag = mass2 * mag
            vel1[0] -= dx * mass2_mag
            vel1[1] -= dy * mass2_mag
            vel1[2] -= dz * mass2_mag
            vel2[0] += dx * mass1_mag
            vel2[1] += dy * mass1_mag
            vel2[2] += dz * mass1_mag
        for pos, vel, mass in system:
            pos[0] += dt * vel[0]
            pos[1] += dt * vel[1]
            pos[2] += dt * vel[2]


def report_energy():
    energy = 0.0
    for pos, vel, mass in system:
        energy += mass * (vel[0] * vel[0] + vel[1] * vel[1] + vel[2] * vel[2]) / 2
    for (pos1, vel1, mass1), (pos2, vel2, mass2) in pairs:
        dx = pos1[0] - pos2[0]
        dy = pos1[1] - pos2[1]
        dz = pos1[2] - pos2[2]
        energy -= (mass1 * mass2) / ((dx * dx + dy * dy + dz * dz) ** 0.5)
    return energy


offset_momentum()
start = time.perf_counter()
advance(0.01, 20_000)
energy = report_energy()
elapsed = time.perf_counter() - start
if energy == 0.0:
    print("impossible")
print(f"{elapsed * 1000:.3f}")
