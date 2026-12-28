import time


class Cell:
    def __init__(self, item: int, rest: "Cell | None") -> None:
        self.item = item
        self.rest = rest


def random_list(n: int, seed: int) -> Cell | None:
    cells = None
    for _ in range(n):
        seed = seed * 48271 % 2147483647
        cells = Cell(seed % 100_000, cells)
    return cells


def merged(a: Cell | None, b: Cell | None) -> Cell | None:
    first = last = Cell(0, None)
    while a is not None and b is not None:
        if b.item < a.item:
            last.rest = b
            b = b.rest
        else:
            last.rest = a
            a = a.rest
        last = last.rest
    last.rest = b if a is None else a
    return first.rest


def merge_sorted(cells: Cell | None) -> Cell | None:
    if cells is None or cells.rest is None:
        return cells
    slow, fast = cells, cells.rest
    while fast is not None and fast.rest is not None:
        slow = slow.rest
        fast = fast.rest.rest
    second = slow.rest
    slow.rest = None
    return merged(merge_sorted(cells), merge_sorted(second))


def reverse(cells: Cell | None) -> Cell | None:
    done = None
    while cells is not None:
        cells.rest, done, cells = done, cells, cells.rest
    return done


def drop_repeats(cells: Cell | None) -> int:
    dropped = 0
    while cells is not None and cells.rest is not None:
        if cells.item == cells.rest.item:
            cells.rest = cells.rest.rest
            dropped += 1
        else:
            cells = cells.rest
    return dropped


def checksum(cells: Cell | None) -> int:
    total = 0
    place = 1
    while cells is not None:
        total += cells.item * place
        place = place % 7 + 1
        cells = cells.rest
    return total


def work() -> tuple[int, int, int]:
    cells = merge_sorted(random_list(60_000, 17))
    dropped = drop_repeats(cells)
    forward = checksum(cells)
    for _ in range(9):
        cells = reverse(cells)
    return dropped, forward, checksum(cells)


start = time.perf_counter()
result = work()
elapsed = time.perf_counter() - start
if result != (14996, 8_999_349_142, 8_998_849_050):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")
