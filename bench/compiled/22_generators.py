import time
from collections.abc import Iterator


def randoms(seed: int, n: int) -> Iterator[int]:
    for _ in range(n):
        seed = (seed * 48271) % 2147483647
        yield seed


def evens(source: Iterator[int]) -> Iterator[int]:
    for x in source:
        if x % 2 == 0:
            yield x


def pairs(source: Iterator[int]) -> Iterator[tuple[int, int]]:
    previous = 0
    for x in source:
        yield previous, x
        previous = x


def windows(values: list[int], size: int) -> Iterator[int]:
    total = sum(values[:size])
    yield total
    for i in range(size, len(values)):
        total += values[i] - values[i - size]
        yield total


class Tree:
    def __init__(self, value: int) -> None:
        self.value = value
        self.left: Tree | None = None
        self.right: Tree | None = None

    def insert(self, value: int) -> None:
        node = self
        while True:
            if value < node.value:
                if node.left is None:
                    node.left = Tree(value)
                    return
                node = node.left
            else:
                if node.right is None:
                    node.right = Tree(value)
                    return
                node = node.right

    def __iter__(self) -> Iterator[int]:
        if self.left is not None:
            yield from self.left
        yield self.value
        if self.right is not None:
            yield from self.right


def run() -> tuple[int, int, int, int, bool]:
    rising = 0
    for a, b in pairs(evens(randoms(1, 300_000))):
        if a < b:
            rising += 1
    values = [x % 1000 for x in randoms(5, 120_000)]
    widest = 0
    for total in windows(values, 25):
        if total > widest:
            widest = total
    squares = sum(x * x for x in values if x % 3 == 0)
    tree = Tree(500_000)
    for x in randoms(9, 10_000):
        tree.insert(x % 1_000_000)
    count = 0
    ordered = True
    last = -1
    for x in tree:
        count += 1
        if x < last:
            ordered = False
        last = x
    return rising, widest, squares, count, ordered


start = time.perf_counter()
result = run()
elapsed = time.perf_counter() - start
if result != (75143, 19756, 13_389_991_668, 10001, True):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")
