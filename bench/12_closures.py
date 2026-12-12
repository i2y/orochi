import time

def make_adder(x):
    def add(y):
        return x + y
    return add

adders = [make_adder(i) for i in range(16)]
n = 1_000_000
start = time.perf_counter()
acc = 0
i = 0
while i < n:
    acc = (acc + adders[i & 15](i)) & 0xffff
    i += 1
elapsed = time.perf_counter() - start
if acc == -1:
    print("impossible")
print(f"{elapsed * 1000:.3f}")
