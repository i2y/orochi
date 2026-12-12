import time

size = 30_000
rounds = 8
start = time.perf_counter()
d = {}
for i in range(size):
    d["key" + str(i)] = i
acc = 0
for _ in range(rounds):
    for key in d:
        acc += len(key)
    for value in d.values():
        acc += value
    for key, value in d.items():
        acc += len(key) + value
elapsed = time.perf_counter() - start
if acc < 0:
    print("impossible")
print(f"{elapsed * 1000:.3f}")
