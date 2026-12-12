import time

n = 300_000
start = time.perf_counter()
acc = 0
i = 0
while i < n:
    try:
        if i & 1:
            raise ValueError(i)
        acc += i
    except ValueError as exc:
        acc += exc.args[0]
    i += 1
elapsed = time.perf_counter() - start
if acc < 0:
    print("impossible")
print(f"{elapsed * 1000:.3f}")
