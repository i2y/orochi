# The other half of the import cycle of cyc_a.

import cyc_a
from cyc_a import ping


def pong(n: int) -> int:
    if n <= 0:
        return 100
    return ping(n - 1) * 2


def pong_attr(n: int) -> int:
    return cyc_a.ping(n) + pong(n)
