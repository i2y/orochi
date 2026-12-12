import time

n = 1_000_000
start = time.perf_counter()
d = {}
i = 0
while i < n:
    d[i & 1023] = i
    i += 1
elapsed = time.perf_counter() - start
if len(d) != 1024:
    print("impossible")
print(f"{elapsed * 1000:.3f}")
