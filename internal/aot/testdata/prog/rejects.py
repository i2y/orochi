# A function that the picker rejects, whose callers in this module and in
# the entry are rejected too.


def bad(x: int) -> int:
    return len(eval("str(x)"))


def worse(x: int) -> int:
    return bad(x) * 2


# A function that never returns is rejected. A path that only leads to a call of
# it keeps no function from being accepted.


def fail(x: int, why: str) -> int:
    raise ValueError(why % x)


def checked(x: int) -> int:
    if x < 0:
        return fail(x, "%d is negative")
    assert x != 3, "three"
    return x


def recovers(x: int) -> int:
    try:
        return checked(x) + 1
    except AssertionError:
        return -1
