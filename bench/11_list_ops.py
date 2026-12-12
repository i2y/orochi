import time

size = 120_000
rounds = 8
start = time.perf_counter()
items = []
for i in range(size):
    items.append(i)
acc = 0
for _ in range(rounds):
    j = 0
    while j < size:
        acc += items[j]
        j += 1
    for item in items:
        acc += item
elapsed = time.perf_counter() - start
if acc < 0:
    print("impossible")
print(f"{elapsed * 1000:.3f}")
