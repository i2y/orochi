import math
import time

# Standalone form of pyperformance's float benchmark.

class Point:
    def __init__(self, i):
        self.x = math.sin(i)
        self.y = math.cos(i) * 3.0
        self.z = self.x * self.x

    def normalize(self):
        x = self.x
        y = self.y
        z = self.z
        norm = math.sqrt(x * x + y * y + z * z)
        self.x = x / norm
        self.y = y / norm
        self.z = z / norm


def maximize(points):
    best = points[0]
    for point in points[1:]:
        if point.z > best.z:
            best = point
    return best


n = 90_000
start = time.perf_counter()
points = [None] * n
for i in range(n):
    points[i] = Point(i)
for point in points:
    point.normalize()
best = maximize(points)
elapsed = time.perf_counter() - start
if best.z == 0.0:
    print("impossible")
print(f"{elapsed * 1000:.3f}")
