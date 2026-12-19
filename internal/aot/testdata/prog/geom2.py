# A module of the program with a norm2 of its own, which the driver binds
# to the entry's global geom.


def norm2(x: float, y: float) -> float:
    return x + y


def area(i: int) -> int:
    return -i
