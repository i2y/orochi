import time

class C:
    def __init__(self, x):
        self.x = x

    def method(self):
        return self.x + 1

n = 500_000
start = time.perf_counter()
acc = 0
i = 0
while i < n:
    acc += C(i).method()
    i += 1
elapsed = time.perf_counter() - start
if acc < 0:
    print("impossible")
print(f"{elapsed * 1000:.3f}")
