import time

n = 3_000_000
start = time.perf_counter()
acc = 0
i = 0
while i < n:
    acc += (i * 3) - (i // 2)
    i += 1
elapsed = time.perf_counter() - start
if acc == -1:
    print("impossible")
print(f"{elapsed * 1000:.3f}")
