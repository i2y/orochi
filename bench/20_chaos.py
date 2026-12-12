import math
import time

# Standalone chaos-game benchmark in the spirit of pyperformance's chaos:
# affine transforms over floating-point points, with a deterministic linear
# congruential generator instead of the random module (the benchmark may use
# only builtins, time and math).

class Point:
    def __init__(self, x, y):
        self.x = x
        self.y = y


def chaos_game(width, height, iterations):
    vertices = []
    vertex_count = 7
    for i in range(vertex_count):
        angle = 2.0 * math.pi * i / vertex_count
        vertices.append(Point((math.cos(angle) + 1.0) * width * 0.5,
                              (math.sin(angle) + 1.0) * height * 0.5))
    point = Point(width * 0.31, height * 0.47)
    counts = [0] * vertex_count
    seed = 0x12345678
    ratio = 0.42
    for _ in range(iterations):
        seed = (1103515245 * seed + 12345) & 0x7fffffff
        which = seed % vertex_count
        vertex = vertices[which]
        point.x += (vertex.x - point.x) * ratio
        point.y += (vertex.y - point.y) * ratio
        # A cheap nonlinear perturbation keeps the workload floating-point
        # heavy and prevents the orbit from collapsing to a fixed point.
        point.x += math.sin(point.y * 0.001) * 0.01
        point.y += math.cos(point.x * 0.001) * 0.01
        counts[which] += int(point.x + point.y) & 1
    total = 0
    for count in counts:
        total += count
    return total


start = time.perf_counter()
answer = chaos_game(500, 500, 120_000)
elapsed = time.perf_counter() - start
if answer < 0:
    print("impossible")
print(f"{elapsed * 1000:.3f}")
