# Module attributes that the driver rebinds and deletes while the program
# runs.

import math


def norm2(x: float, y: float) -> float:
    return math.sqrt(x * x + y * y)


def hook(x: int) -> int:
    return x


def poke(x: int) -> int:
    return hook(x) + 1


def area(i: int) -> int:
    return i * i
