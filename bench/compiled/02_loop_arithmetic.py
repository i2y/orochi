import time


def loop(n: int) -> int:
    acc = 0
    i = 0
    while i < n:
        acc += (i * 3) - (i // 2)
        i += 1
    return acc


start = time.perf_counter()
acc = loop(3_000_000)
elapsed = time.perf_counter() - start
if acc != 11249997000000:
    print("wrong")
print(f"{elapsed * 1000:.3f}")
