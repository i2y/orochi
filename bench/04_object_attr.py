import time

class C:
    def __init__(self, x):
        self.x = x

n = 1_000_000
start = time.perf_counter()
acc = 0
i = 0
while i < n:
    obj = C(i)
    acc += obj.x
    i += 1
elapsed = time.perf_counter() - start
if acc < 0:
    print("impossible")
print(f"{elapsed * 1000:.3f}")
