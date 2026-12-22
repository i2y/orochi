# Variables that other modules read, and that a function here writes.

RATE = 1.5
DEPTH = 4
TOP = 100
WHAT = None
count = 0


def bump(n: int) -> int:
    global count
    count += n
    return count
