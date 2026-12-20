# The sentinel cases of CPython 3.15.3's Lib/test/test_builtin.py
# (test_sentinel, test_sentinel_attributes, test_sentinel_repr,
# test_sentinel_pickle, test_sentinel_union), as a plain script:
# test.support's flag constants are their values, gc_collect is gc.collect,
# and the assertions print their outcome.
import copy
import gc
import pickle
import typing
import weakref

_TPFLAGS_IMMUTABLETYPE = 1 << 8
_TPFLAGS_HAVE_GC = 1 << 14
_TPFLAGS_BASETYPE = 1 << 10

A_SENTINEL = sentinel("A_SENTINEL")


class SentinelContainer:
    CLASS_SENTINEL = sentinel("SentinelContainer.CLASS_SENTINEL")


def check(label, cond):
    print(label, "ok" if cond else "FAIL")


# test_sentinel
missing = sentinel("MISSING")
other = sentinel("MISSING")
check("isinstance", isinstance(missing, sentinel))
check("type", type(missing) is sentinel)
check("name", missing.__name__ == "MISSING")
check("module", missing.__module__ == "__main__")
check("distinct", missing is not other)
check("repr", repr(missing) == "MISSING")
check("true", bool(missing))
check("copy", copy.copy(missing) is missing)
check("deepcopy", copy.deepcopy(missing) is missing)
check("eq", missing == missing)
check("ne", missing != other)
for args in [(), ("MISSING", "EXTRA")]:
    try:
        sentinel(*args)
        print("ctor", "FAIL")
    except TypeError:
        print("ctor", "ok")
try:
    sentinel(name="MISSING")
    print("kwarg", "FAIL")
except TypeError:
    print("kwarg", "ok")
try:
    sentinel(1)
    print("ctor-int", "FAIL")
except TypeError as e:
    print("ctor-int", "ok" if "must be str" in str(e) else "FAIL " + str(e))
check("immutable-flag", bool(sentinel.__flags__ & _TPFLAGS_IMMUTABLETYPE))
check("gc-flag", bool(sentinel.__flags__ & _TPFLAGS_HAVE_GC))
check("no-basetype", not sentinel.__flags__ & _TPFLAGS_BASETYPE)
try:
    class SubSentinel(sentinel):
        pass
    print("subclass", "FAIL")
except TypeError:
    print("subclass", "ok")

# test_sentinel_attributes
try:
    sentinel.attribute = "value"
    print("type-attr", "FAIL")
except TypeError:
    print("type-attr", "ok")
try:
    missing.attribute = "value"
    print("inst-attr", "FAIL")
except AttributeError:
    print("inst-attr", "ok")
try:
    missing.__name__ = "CHANGED"
    print("name-set", "FAIL")
except AttributeError:
    print("name-set", "ok")
missing.__module__ = "changed"
check("module-set", missing.__module__ == "changed")
missing.__module__ = "__main__"
try:
    del missing.__name__
    print("name-del", "FAIL")
except AttributeError:
    print("name-del", "ok")
del missing.__module__
try:
    missing.__module__
    print("module-del", "FAIL")
except AttributeError:
    print("module-del", "ok")

# test_sentinel_repr
with_repr = sentinel("WITH_REPR", repr="custom")
without_repr = sentinel("WITHOUT_REPR", repr=None)
check("custom-repr", repr(with_repr) == "custom")
check("none-repr", repr(without_repr) == "WITHOUT_REPR")
check("custom-str", str(with_repr) == "custom")
check("none-str", str(without_repr) == "WITHOUT_REPR")
try:
    sentinel("BAD_REPR", repr=42)
    print("bad-repr", "FAIL")
except TypeError as e:
    print("bad-repr", "ok" if "str or None" in str(e) else "FAIL " + str(e))

# test_sentinel_pickle
proto_results = []
for proto in range(pickle.HIGHEST_PROTOCOL + 1):
    proto_results.append(pickle.loads(pickle.dumps(A_SENTINEL, protocol=proto)) is A_SENTINEL)
    proto_results.append(pickle.loads(pickle.dumps(
        SentinelContainer.CLASS_SENTINEL, protocol=proto)) is SentinelContainer.CLASS_SENTINEL)
check("pickle-ref", all(proto_results) and len(proto_results) > 0)
missing2 = sentinel("MISSING2")
err_results = []
for proto in range(pickle.HIGHEST_PROTOCOL + 1):
    try:
        pickle.dumps(missing2, protocol=proto)
        err_results.append(False)
    except pickle.PicklingError:
        err_results.append(True)
    except Exception:
        err_results.append(None)
check("pickle-error", all(err_results) and len(err_results) > 0)

# test_sentinel_union
u = sentinel("U")
check("union-r", isinstance(u | int, typing.Union))
check("union-r-args", (u | int).__args__ == (u, int))
check("union-l", isinstance(int | u, typing.Union))
check("union-l-args", (int | u).__args__ == (int, u))
check("union-self", (u | u) is u)
check("union-repr", repr(int | u) == "int | U")
check("union-none", isinstance(u | None, typing.Union))
check("union-none-args", (u | None).__args__ == (u, type(None)))
check("union-none-l", isinstance(None | u, typing.Union))
check("union-none-l-args", (None | u).__args__ == (type(None), u))
