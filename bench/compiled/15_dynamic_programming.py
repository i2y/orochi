import time


def sequence(n: int, seed: int, letters: int) -> list[int]:
    out = []
    for _ in range(n):
        seed = (seed * 48271) % 2147483647
        out.append(seed % letters)
    return out


def common(a: list[int], b: list[int]) -> int:
    table = [[0] * (len(b) + 1) for _ in range(len(a) + 1)]
    for i in range(1, len(a) + 1):
        for j in range(1, len(b) + 1):
            if a[i - 1] == b[j - 1]:
                table[i][j] = table[i - 1][j - 1] + 1
            elif table[i - 1][j] >= table[i][j - 1]:
                table[i][j] = table[i - 1][j]
            else:
                table[i][j] = table[i][j - 1]
    return table[len(a)][len(b)]


def distance(a: list[int], b: list[int]) -> int:
    row = list(range(len(b) + 1))
    for i in range(1, len(a) + 1):
        previous = row[0]
        row[0] = i
        for j in range(1, len(b) + 1):
            cost = 0 if a[i - 1] == b[j - 1] else 1
            best = min(previous + cost, row[j] + 1, row[j - 1] + 1)
            previous = row[j]
            row[j] = best
    return row[-1]


def knapsack(weights: list[int], values: list[int], capacity: int) -> int:
    best = [0] * (capacity + 1)
    for i in range(len(weights)):
        w = weights[i]
        v = values[i]
        for c in range(capacity, w - 1, -1):
            candidate = best[c - w] + v
            if candidate > best[c]:
                best[c] = candidate
    return best[capacity]


start = time.perf_counter()
a = sequence(700, 1, 4)
b = sequence(720, 5, 4)
weights = [w + 3 for w in sequence(120, 9, 40)]
values = [v + 1 for v in sequence(120, 11, 100)]
result = (common(a, b), distance(a, b), knapsack(weights, values, 2500))
elapsed = time.perf_counter() - start
if result != (459, 368, 5543):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")
