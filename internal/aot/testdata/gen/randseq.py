"""Seeded random functions of lists and tuples for the AOT differential test (randgen.SequencesSeed, randgen.SequencesN)."""

import math


def rs000(p0: float, p1: list[bool], p2: int) -> list[bool]:
    v0 = float(p0)
    v1 = len(p1)
    for x2 in p1:
        x2 = (not math.copysign(v1, len(p1)))
        x2 = ((v1 // (abs(p2) + 1)) != len(p1) == float(1e-5))
    s3 = [p2, (-v1), math.floor((-1e308)), len(p1)]
    return [bool(p0)]


def rs001(p0: int, p1: list[int]) -> int:
    v0 = (p0 <= p1[-1])
    v1 = (((abs(float(0.25)) % 2.0) + 0.5) ** (len(p1) % 4))
    p1[len(p1) % len(p1)] += len(p1)
    s1 = [p0, p1[(2**53 + 1)], p1[p1[p0 % len(p1)] % len(p1)]]
    if len(p1) == 2:
        u2, u3 = p1
        pass
    v0 = ((v1 > p0) if v0 else (len(p1) != p0))
    return (2**31 - 1)


def rs002(p0: list[int], p1: bool) -> float:
    v0 = (p0[(2**31 - 1) % len(p0)] > 1e-310)
    v1 = int(min(9e18, max((-9e18), float(0.0))))
    for x2 in p0:
        p0[-1 % len(p0)] = (v1 - x2) % 1000000007
        v0 = (bool(1e308) if p1 else (5e-324 < x2))
        x2 = (~math.floor(len(p0))) % 1000000007
    return 1e309


def rs003(p0: list[float], p1: int, p2: bool) -> float:
    v0 = p1
    v1 = float(len(p0))
    if len(p0) == 2:
        u1, u2 = p0
        v1 = u1
    for x4 in p0:
        p0 = p0
        x4 = (v1 and (-0.0))
    s5 = [v1, v1, v1]
    return p0[p1 % len(p0)]


def rs004(p0: tuple[int, ...], p1: int, p2: list[int]) -> bool:
    v0 = ((abs(p0[1]) + 1) ** (p1 % 4))
    v1 = (-6808884153742805395 + 10)
    v0 = (p0[v0 % len(p0)] if (p1 != False) else (len(p0) % (abs(v0) + 1)))
    for x2 in p2:
        for i3 in range(v1 % 5):
            if len(p2) == 3:
                u4, u5, u6 = p2
                i3 = u5
    return ((7 - p1) > (p2[v1 % len(p2)] % (abs(len(p2)) + 1)))


def rs005(p0: bool, p1: list[float]) -> list[float]:
    v0 = bool(p1[len(p1) % len(p1)])
    v1 = p1[-4794831720807337831]
    if p0:
        if False:
            v0 = (bool(v1) if (p1[2] != (2**31 - 1)) else (1 > p1[-2]))
    if len(p1) == 3:
        u1, u2, u3 = p1
        v1 = u3
    p1 = [v1, float(5), math.asin(((float((-2**63)) % 2.0) - 1.0))]
    return p1


def rs006(p0: tuple[bool, ...], p1: int) -> int:
    v0 = int(min(9e18, max((-9e18), float(0.1))))
    v1 = False
    v1 = (2.5 < (((abs(float(2.0)) % 2.0) + 0.5) ** (v0 % 4)) == (v0 + v0))
    v1 = ((1e-310 >= 17) if True else p0[-2])
    v0 = ((-p1) and 1)
    v0 *= v0
    return math.floor(v0)


def rs007(p0: list[int], p1: tuple[float, ...], p2: float) -> float:
    v0 = True
    v1 = p2
    p0 = p0
    s1 = [v0, False]
    v1 = ((len(p0) - (-0.0)) if (3 >= 18) else (p1[-2] + p1[1]))
    s2 = p0
    u3, u4 = p1
    return v1


def rs008(p0: int, p1: tuple[float, ...], p2: tuple[bool, ...]) -> bool:
    v0 = (5e-324 // (abs(float(0.25)) + 1.0))
    v1 = (v0 >= (-2**63))
    if len(p2) == 2:
        u1, u2 = p2
        v1 = u2
    if len(p2) == 2:
        u3, u4 = p2
        v1 = u4
    return False


def rs009(p0: float, p1: list[int], p2: list[bool]) -> int:
    v0 = int(4)
    v1 = (p1[v0 % len(p1)] % (abs(v0) + 1))
    v1 = (int(v0) >> (2**62 % 40))
    if min((p0 <= 1), p2[2]):
        v0 = rs001(v1, p1)
    else:
        for x2 in p2:
            p1 = [v1, v1]
    return p1[0]


def rs010(p0: float, p1: tuple[bool, ...]) -> tuple[bool, ...]:
    v0 = int(min(9e18, max((-9e18), float(p0))))
    v1 = ((-7.75) >= p0)
    for i1 in range(len(p1)):
        for i2 in range(i1 % 5):
            p1 = (v1, (len(p1) <= 1.5), v1)
    v1 = ((3 < 0.25) & p1[2**62 % len(p1)])
    u3, u4, u5 = p1
    u4 = (int(v0) <= (v0 % (abs((2**53 + 1)) + 1)) == v0)
    v1 = ((2.0 // (abs(float((2**53 + 1))) + 1.0)) != v0 < (v0 + v0))
    return (u3, (False < 15), math.isinf(v0), (len(p1) > p0))


def rs011(p0: bool, p1: list[int], p2: int) -> float:
    v0 = (1e308 * (-7.75))
    v1 = 0.0
    p1 = p1
    if len(p1) == 3:
        u1, u2, u3 = p1
        p2 = u2
    v1 = ((-v0) or v1)
    p1[p2] = p1[p2]
    return max(math.exp(((float((-7.75)) % 20.0) - 10.0)), v1)
