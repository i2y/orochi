import time


class Rejected(Exception):
    def __init__(self, code: int) -> None:
        super().__init__(code)
        self.code = code


def check(n: int) -> int:
    if n % 50 == 0:
        raise Rejected(n // 50)
    return n * 2


def divide(a: int, b: int) -> int:
    try:
        return a // b
    except ZeroDivisionError:
        return 0


def lookups(table: dict[int, int], n: int) -> int:
    missing = 0
    for i in range(n):
        try:
            missing += table[i % 100]
        except KeyError:
            missing += 1
    return missing


def checked_sum(n: int) -> tuple[int, int, int]:
    total = 0
    codes = 0
    done = 0
    for i in range(n):
        try:
            total += check(i)
        except Rejected as e:
            codes += e.code
        finally:
            done += 1
    return total, codes, done


def quiet(n: int) -> int:
    total = 0
    for i in range(n):
        try:
            total += i % 7
        except ValueError:
            total = -1
    return total


def first_bad(values: list[int], start: int) -> int:
    i = start
    try:
        while True:
            if values[i] < 0:
                return i
            i += 1
    except IndexError:
        return -1


def run() -> tuple[int, tuple[int, int, int], int, int, int]:
    quotients = 0
    for i in range(200_000):
        quotients += divide(1000, i % 20)
    table = {k: k % 3 for k in range(95)}
    bad = 0
    values = [i % 1000 - 1 for i in range(1, 900)]
    for start_at in range(0, 900, 3):
        bad += first_bad(values, start_at)
    return quotients, checked_sum(400_000), lookups(table, 200_000), quiet(600_000), bad


start = time.perf_counter()
result = run()
elapsed = time.perf_counter() - start
if result != (35_400_000, (156_800_000_000, 31_996_000, 400_000), 198_000, 1_799_995, -300):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")
