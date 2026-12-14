# An inlined comprehension (PEP 709) saves the local variables that it binds
# (LOAD_FAST_AND_CLEAR) and restores them afterwards (STORE_FAST_MAYBE_NULL):
# a variable that was unbound is unbound again, the comprehension's own
# variable is unbound until its loop binds it, and both are unbound on the
# path of an exception. A load of such a variable keeps its check.

def show(f, *args):
    try:
        print(f.__name__, f(*args))
    except BaseException as e:
        print(f.__name__, type(e).__name__, e)


# The shape of timeit.main's format_time: the for loop below binds scale and
# unit only when scales is not empty.
def format_time(dt, time_unit, units):
    unit = time_unit

    if unit is not None:
        scale = units[unit]
    else:
        scales = [(scale, unit) for unit, scale in units.items()]
        scales.sort(reverse=True)
        for scale, unit in scales:
            if dt >= scale:
                break

    return "%.*g %s" % (3, dt / scale, unit)


units = {"nsec": 1e-9, "usec": 1e-6, "msec": 1e-3, "sec": 1.0}
show(format_time, 0.0025, "msec", units)
show(format_time, 0.0025, None, units)
show(format_time, 0.0025, None, {})


# The restored variable was never bound.
def unbound_after_comprehension():
    if False:
        x = 0
    [x for x in [1]]
    return x


show(unbound_after_comprehension)


def unbound_after_comprehension_in_loop(items):
    for _ in items:
        if not items:
            y = 0
        [y for y in items]
    return y


show(unbound_after_comprehension_in_loop, [])
show(unbound_after_comprehension_in_loop, [1, 2])


# The restored variable was bound, and is bound again.
def bound_before_and_after(y):
    x = 1
    r = [x for x in y]
    return x, r


show(bound_before_and_after, [2, 3])


def argument_restored(x, y):
    r = [x for x in y]
    return x, r


show(argument_restored, 1, [2, 3])


# The comprehension's variable is unbound where the comprehension reads it
# before its loop binds it, although a variable of that name was bound outside.
def argument_unbound_inside(x, w, v):
    return [x for z in w for q in x for x in v]


def local_unbound_inside(w, v):
    x = 5
    return [x for z in w for q in x for x in v]


show(argument_unbound_inside, (1, 2), [1], [2])
show(local_unbound_inside, [1], [2])


# An exception leaves the comprehension: the cleanup restores the variable.
def gen():
    yield 1
    raise ZeroDivisionError("from the iterator")


def bound_after_exception(y):
    x = 7
    try:
        [x for x in y]
    except ZeroDivisionError:
        pass
    return x


def unbound_after_exception():
    try:
        [1 / 0 for x in [1]]
    except ZeroDivisionError:
        pass
    return x


show(bound_after_exception, gen())
show(unbound_after_exception)


# The comprehension's variable is a cell.
def cell_unbound(flag):
    if flag:
        x = 1
    r = [lambda: x for x in range(2)]
    return [f() for f in r], x


def cell_bound():
    x = "outer"
    r = [lambda: x for x in range(2)]
    return [f() for f in r], x


show(cell_unbound, True)
show(cell_unbound, False)
show(cell_bound)


# Other comprehensions and the same name used by several of them.
def several(flag):
    if flag:
        k = "kept"
    a = [k for k in "ab"]
    b = {k: 1 for k in "cd"}
    c = {k for k in "e"}
    d = list(k for k in "f")
    return a, b, c, d, k


show(several, True)
show(several, False)


class K:
    x = 10
    ys = [x for x in range(3)]
    z = x


print(K.ys, K.z)
