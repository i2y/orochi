import time

n = 80_000
start = time.perf_counter()
acc = 0
parts = []
for i in range(n):
    s = "item" + str(i)
    parts.append(s.upper().lower().replace("1", "x"))
for s in parts:
    acc += len(s)
joined = ",".join(parts)
acc += len(joined)
acc += joined.count("item")
elapsed = time.perf_counter() - start
if acc < 0:
    print("impossible")
print(f"{elapsed * 1000:.3f}")
