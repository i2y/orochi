import time
from collections import deque


def last_of_circle(n: int, step: int) -> int:
    circle = deque(range(n))
    while len(circle) > 1:
        circle.rotate(-step)
        circle.pop()
    return circle[0]


def window_maxima(values: list[int], width: int) -> int:
    window: deque[int] = deque()
    total = 0
    for i in range(len(values)):
        while window and values[window[-1]] <= values[i]:
            window.pop()
        window.append(i)
        if window[0] <= i - width:
            window.popleft()
        if i >= width - 1:
            total += values[window[0]]
    return total


def round_robin(jobs: list[int], slice_: int) -> int:
    waiting = deque(jobs)
    clock = finished = 0
    while waiting:
        left = waiting.popleft()
        if left > slice_:
            clock += slice_
            waiting.append(left - slice_)
        else:
            clock += left
            finished += clock
    return finished


def two_stacks(n: int) -> int:
    line = deque(range(n))
    other: deque[int] = deque()
    moves = 0
    while line:
        other.appendleft(line.popleft())
        if line:
            other.append(line.pop())
        moves += other[0] - other[-1]
    return moves


def work() -> tuple[int, int, int, int]:
    values = []
    x = 23
    for _ in range(120_000):
        x = x * 48271 % 2147483647
        values.append(x % 100_000)
    return (last_of_circle(80_000, 7), window_maxima(values, 50),
            round_robin([v % 500 + 1 for v in values[:25_000]], 40), two_stacks(300_000))


start = time.perf_counter()
result = work()
elapsed = time.perf_counter() - start
if result != (65663, 11_760_965_650, 102_977_471_955, -22_500_000_000):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")
