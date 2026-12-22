import time


def polynomial(a, b, c):
    def value(x):
        return (a * x + b) * x + c

    return value


def counter(step):
    n = 0

    def tick():
        nonlocal n
        n += step
        return n

    return tick


def integrate(f, low, high, n):
    h = (high - low) / n

    def at(i):
        return low + (i + 0.5) * h

    total = 0.0
    for i in range(n):
        total += f(at(i))
    return total * h


def queens(n):
    columns = [False] * n
    rising = [False] * (2 * n)
    falling = [False] * (2 * n)

    def place(row):
        if row == n:
            return 1
        found = 0
        for column in range(n):
            if columns[column] or rising[row + column] or falling[row - column + n]:
                continue
            columns[column] = rising[row + column] = falling[row - column + n] = True
            found += place(row + 1)
            columns[column] = rising[row + column] = falling[row - column + n] = False
        return found

    return place(0)


def run():
    area = integrate(polynomial(1.5, -2.0, 0.25), 0.0, 4.0, 400_000)
    tick = counter(3)
    last = 0
    for _ in range(500_000):
        last = tick()
    adders = [lambda x, k=k: x + k for k in range(5)]
    total = 0
    for i in range(200_000):
        total = adders[i % 5](total)
    return area, last, total, queens(8)


start = time.perf_counter()
result = run()
elapsed = time.perf_counter() - start
if result != (16.999999999949893, 1_500_000, 400_000, 92):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")
