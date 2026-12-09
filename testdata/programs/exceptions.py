# Exceptions.
def risky(n):
    if n == 0:
        raise ValueError("zero")
    if n == 1:
        raise KeyError("one")
    return 10 / (n - 2)

for n in range(4):
    try:
        r = risky(n)
    except ValueError as e:
        print("ValueError", e, e.args)
    except (KeyError, ZeroDivisionError) as e:
        print(type(e).__name__, e)
    else:
        print("ok", r)
    finally:
        print("finally", n)

try:
    try:
        1 / 0
    except ZeroDivisionError as e:
        raise RuntimeError("wrapped") from e
except RuntimeError as e:
    print(e, repr(e.__cause__), e.__suppress_context__)

try:
    try:
        {}["missing"]
    except KeyError:
        raise TypeError("during handling")
except TypeError as e:
    print(e, repr(e.__context__), e.__cause__)

def finally_return():
    try:
        return "try"
    finally:
        print("finally runs")
print(finally_return())

class MyError(Exception):
    def __init__(self, code):
        super().__init__(f"code {code}")
        self.code = code

try:
    raise MyError(42)
except Exception as e:
    print(e, e.code, isinstance(e, MyError), MyError.__mro__[1].__name__)

try:
    raise ExceptionGroup("group", [ValueError(1), TypeError(2), ValueError(3)])
except* ValueError as eg:
    print("values", eg.exceptions)
except* TypeError as eg:
    print("types", eg.exceptions)

e = None
try:
    raise ValueError("x")
except ValueError as e:
    pass
try:
    e
except NameError as err:
    print("e unbound:", err)

def gen_exc():
    try:
        yield 1
    finally:
        print("gen cleanup")
g = gen_exc()
next(g)
g.close()

import sys
try:
    raise ValueError("info")
except ValueError:
    print(sys.exception(), sys.exc_info()[0].__name__)
print(sys.exception())

err = ValueError("note")
err.add_note("first note")
print(err.__notes__)
try:
    int("abc")
except ValueError as e:
    print(e)
try:
    [].pop()
except IndexError as e:
    print(e)
try:
    None.attr
except AttributeError as e:
    print(e)
try:
    undefined_name
except NameError as e:
    print(e, e.name)
try:
    "a" + 1
except TypeError as e:
    print(e)
