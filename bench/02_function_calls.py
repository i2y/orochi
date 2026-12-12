import time

def add(a, b):
    return a + b

n = 1_000_000
start = time.perf_counter()
acc = 0
i = 0
while i < n:
    acc = add(acc, i) & 0xffff
    i += 1
elapsed = time.perf_counter() - start
if acc == -1:
    print("impossible")
print(f"{elapsed * 1000:.3f}")
