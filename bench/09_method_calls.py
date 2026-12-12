import time

class C:
    def __init__(self):
        self.x = 1

    def method(self, y):
        return self.x + y

obj = C()
n = 1_000_000
start = time.perf_counter()
acc = 0
i = 0
while i < n:
    acc = (acc + obj.method(i)) & 0xffff
    i += 1
elapsed = time.perf_counter() - start
if acc == -1:
    print("impossible")
print(f"{elapsed * 1000:.3f}")
