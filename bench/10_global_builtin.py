import time

value = 17
items = [1, 2, 3, 4]
n = 1_000_000
start = time.perf_counter()
acc = 0
i = 0
while i < n:
    acc = (acc + value + len(items)) & 0xffff
    i += 1
elapsed = time.perf_counter() - start
if acc == -1:
    print("impossible")
print(f"{elapsed * 1000:.3f}")
