# A function that the picker rejects, whose callers in this module and in
# the entry are rejected too.


def bad(x: int) -> int:
    return len(eval("str(x)"))


def worse(x: int) -> int:
    return bad(x) * 2
