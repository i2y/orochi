"""The functions of math that the picker accepts, on float, int and bool
arguments."""

import math


def m_acos(x: float) -> float:
    return math.acos(x)


def m_acosh(x: float) -> float:
    return math.acosh(x)


def m_asin(x: float) -> float:
    return math.asin(x)


def m_asinh(x: float) -> float:
    return math.asinh(x)


def m_atan(x: float) -> float:
    return math.atan(x)


def m_atan2(y: float, x: float) -> float:
    return math.atan2(y, x)


def m_atanh(x: float) -> float:
    return math.atanh(x)


def m_cbrt(x: float) -> float:
    return math.cbrt(x)


def m_ceil(x: float) -> int:
    return math.ceil(x)


def m_copysign(x: float, y: float) -> float:
    return math.copysign(x, y)


def m_cos(x: float) -> float:
    return math.cos(x)


def m_cosh(x: float) -> float:
    return math.cosh(x)


def m_erf(x: float) -> float:
    return math.erf(x)


def m_erfc(x: float) -> float:
    return math.erfc(x)


def m_exp(x: float) -> float:
    return math.exp(x)


def m_exp2(x: float) -> float:
    return math.exp2(x)


def m_expm1(x: float) -> float:
    return math.expm1(x)


def m_fabs(x: float) -> float:
    return math.fabs(x)


def m_floor(x: float) -> int:
    return math.floor(x)


def m_fmod(x: float, y: float) -> float:
    return math.fmod(x, y)


def m_isfinite(x: float) -> bool:
    return math.isfinite(x)


def m_isinf(x: float) -> bool:
    return math.isinf(x)


def m_isnan(x: float) -> bool:
    return math.isnan(x)


def m_log(x: float) -> float:
    return math.log(x)


def m_log10(x: float) -> float:
    return math.log10(x)


def m_log1p(x: float) -> float:
    return math.log1p(x)


def m_log2(x: float) -> float:
    return math.log2(x)


def m_pow(x: float, y: float) -> float:
    return math.pow(x, y)


def m_sin(x: float) -> float:
    return math.sin(x)


def m_sinh(x: float) -> float:
    return math.sinh(x)


def m_sqrt(x: float) -> float:
    return math.sqrt(x)


def m_tan(x: float) -> float:
    return math.tan(x)


def m_tanh(x: float) -> float:
    return math.tanh(x)


def mi_sqrt(a: int) -> float:
    return math.sqrt(a)


def mi_exp(a: int) -> float:
    return math.exp(a)


def mi_log(a: int) -> float:
    return math.log(a)


def mi_log2(a: int) -> float:
    return math.log2(a)


def mi_log10(a: int) -> float:
    return math.log10(a)


def mb_log(c: bool) -> float:
    return math.log(c)


def mi_floor(a: int) -> int:
    return math.floor(a)


def mi_ceil(a: int) -> int:
    return math.ceil(a)


def mb_floor(c: bool) -> int:
    return math.floor(c)


def mi_isnan(a: int) -> bool:
    return math.isnan(a)


def mb_isinf(c: bool) -> bool:
    return math.isinf(c)


def mi_atan2(a: int, x: float) -> float:
    return math.atan2(a, x)


def mi_copysign(x: float, a: int) -> float:
    return math.copysign(x, a)


def mi_fmod(a: int, b: int) -> float:
    return math.fmod(a, b)


def mi_pow(a: int, x: float) -> float:
    return math.pow(a, x)


def mb_cos(c: bool) -> float:
    return math.cos(c)


def m_hyp(x: float, y: float) -> float:
    return math.sqrt(x * x + y * y) + math.atan2(y, x)


def m_loop(n: int) -> float:
    s = 0.0
    for i in range(n):
        s += math.sin(i) * math.cos(i) + math.sqrt(i)
    return s
