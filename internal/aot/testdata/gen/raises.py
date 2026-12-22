"""Raise, assert and try statements. Compiled code stops where a path begins
that leads to an exception and nowhere else, and leaves what handles an
exception to the interpreter: the exceptions of typed operations, of calls and
of raise statements, in loops, in recursions and through chains of calls,
caught at other depths, with handlers that change locals or return something
of another type."""


class Low(Exception):
    pass


def check_low(n: int, lo: int) -> int:
    if n < lo:
        raise ValueError(f"{n} is less than {lo!r}")
    return n - lo


def check_float(x: float, y: float) -> float:
    if x != x:
        raise ValueError("x is not a number")
    elif y == 0.0:
        raise ZeroDivisionError("y is %r" % y)
    return x / y


def check_bool(b: bool, x: float) -> bool:
    if b and x > 1.0:
        raise Low
    return not b


def asserts(a: int, b: int) -> int:
    assert a != 3, "a is three"
    assert b
    return a + b


def assert_calls(a: int, b: int) -> int:
    assert check_low(a, b) >= 0 and a < 10, [a, b]
    return a


def raise_from(a: int) -> int:
    if a > 2:
        try:
            raise KeyError(a)
        except KeyError as e:
            raise ValueError(a) from e
    return a


def last_raises(a: int, b: int) -> int:
    if a < b:
        return a
    if a == b:
        return b
    raise ValueError((a, b))


def join_raises(a: int, x: float) -> int:
    if a > 5:
        k = a
    elif x > 2.0:
        k = a + 1
    else:
        return a
    raise ValueError(k, x)


def raises_wrongly(a: int, b: int) -> int:
    if a < b:
        a()
        raise AssertionError
    elif a == b:
        raise a
    return a


def loop_raises(n: int, m: int) -> int:
    total = 0
    for i in range(n):
        if i == m:
            raise IndexError(f"{i} of {n}")
        total += i
    return total


def loop_until(n: int) -> int:
    while True:
        if n > 20:
            return n
        if n <= 0:
            raise StopIteration(n)
        n = n * 2 + 1


def loop_forever(n: int) -> int:
    while True:
        n -= 7
        if n < 0:
            raise Low(n)


def while_else_raises(n: int, m: int) -> int:
    while n > 0:
        if n == m:
            break
        n -= 1
    else:
        raise LookupError(n, m)
    return n


def div_or(a: int, b: int) -> int:
    try:
        q = a // b
    except ZeroDivisionError:
        q = -1
    return q


def div_or_none(a: int, b: int):
    try:
        return a // b
    except ZeroDivisionError:
        return None


def nested_try(a: int, b: int) -> int:
    r = 0
    try:
        try:
            r = a // b
        except TypeError:
            r = 1
    except ZeroDivisionError as e:
        r = len(str(e))
    return r


def with_finally(a: int, b: int) -> int:
    r = a
    try:
        r = a // b
    finally:
        r += 1
    return r


def else_clause(a: int, b: int) -> int:
    try:
        c = a % b
    except ZeroDivisionError:
        return -1
    else:
        c += 100
    return c


def else_raises(a: int, b: int) -> int:
    try:
        c = a % b
    except ZeroDivisionError:
        return -1
    else:
        if c == 1:
            raise Low(c)
    finally:
        a = 0
    return c + a


def unbound_after(a: int, b: int) -> int:
    try:
        c = a // b
    except ZeroDivisionError:
        pass
    return c


def catches_callee(a: int, b: int) -> int:
    try:
        return check_low(a, b)
    except ValueError as e:
        return -len(e.args)


def chain1(a: int, b: int) -> int:
    return check_low(a, b) + div_or(a, b)


def chain2(a: int, b: int) -> int:
    if a == 10:
        raise Low(a)
    return chain1(a, b) * 2


def chain3(a: int, b: int) -> int:
    return chain2(a, b) + 1


def catches_chain(a: int, b: int) -> int:
    n = 1
    try:
        n = chain3(a, b)
    except (ValueError, Low):
        n = -2
    return n + chain1(a, -1000)


def rec_raises(n: int, m: int) -> int:
    if n == m:
        raise Low(n)
    if n <= 0:
        return 0
    return rec_raises(n - 1, m) + n


def rec_catches(n: int, m: int) -> int:
    if n <= 0:
        return 0
    try:
        return rec_raises(n, m) + rec_catches(n - 1, m)
    except Low:
        return -n


def rec_catches_deep(n: int, m: int) -> int:
    try:
        if n == m:
            raise Low(n)
        r = 0 if n <= 0 else rec_catches_deep(n - 1, m) + 1
    except Low as e:
        if n - m < 2:
            raise
        r = e.args[0]
    return r


def loop_catches(n: int, m: int) -> int:
    total = 0
    for i in range(n):
        try:
            total += check_low(i, m)
        except ValueError:
            total -= 1
    return total


def loop_breaks(n: int, m: int) -> int:
    total = 0
    for i in range(n):
        try:
            total += 100 // (i - m)
        except ZeroDivisionError:
            break
    return total


def loop_continues(n: int, m: int) -> int:
    total = 0
    for i in range(n):
        try:
            total += 100 // (i - m)
        except ZeroDivisionError:
            continue
        total += 1
    return total


def loop_retypes(n: int, m: int) -> int:
    k = 0
    for i in range(n):
        try:
            if i == m:
                raise KeyError(i)
        except KeyError:
            k = 2.5
        k += i
    return k


def loop_deletes(n: int, m: int) -> int:
    k = 1
    for i in range(n):
        try:
            if i == m:
                raise KeyError(i)
        except KeyError:
            del k
        k += i
    return k


def loop_finally(n: int, m: int) -> int:
    k = 0
    for i in range(n):
        try:
            if i == m:
                break
            if i == m - 1:
                continue
            k += 12 // (i - 7)
        finally:
            k += 1000
    return k


def loop_returns(n: int, m: int) -> int:
    # The handler goes on with the loop, whose iterator the return does not
    # need.
    for i in range(n):
        try:
            return check_low(i, m)
        except ValueError:
            continue
    return -1


def loops_return(xs: list[int], m: int) -> int:
    for x in xs:
        for i in range(m, m + 3):
            try:
                return div_checked(x, i) + check_low(x, i)
            except (ValueError, ZeroDivisionError):
                if i == m + 1:
                    break
    return -1


def div_checked(a: int, b: int) -> int:
    if b == 0:
        raise ZeroDivisionError(a)
    return a // b


def item_or(xs: list[int], i: int) -> int:
    try:
        return xs[i]
    except IndexError:
        return len(xs)


def items_until(xs: list[int], n: int) -> int:
    k = 0
    try:
        while True:
            if k > 50:
                return -1
            n += xs[k]
            k += 1
    except IndexError:
        pass
    return n


def char_or(s: str, i: int) -> str:
    if i > 9:
        raise IndexError(s, i)
    try:
        return s[i]
    except IndexError as e:
        return str(e)
