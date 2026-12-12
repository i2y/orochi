import time

def count(n):
    i = 0
    while i < n:
        yield i
        i += 1

size = 150_000
rounds = 6
start = time.perf_counter()
acc = 0
for _ in range(rounds):
    for x in count(size):
        acc += x
elapsed = time.perf_counter() - start
if acc < 0:
    print("impossible")
print(f"{elapsed * 1000:.3f}")
