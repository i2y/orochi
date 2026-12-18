# The body of a test script: `mu` is numpy._core._multiarray_umath (see
# core_basic.py and ufunc_basic.py). The ndarray number slots that do not
# call a ufunc (number.c).

def show(label, f):
    try:
        r = f()
    except Exception as e:
        print(label, '!', type(e).__name__, str(e))
    else:
        print(label, '=', r)

def arr(r):
    if type(r).__name__ == 'ndarray':
        return (r.tolist(), r.dtype.str, r.shape)
    return (type(r).__name__, r)

f = mu.array([1.5, -2.0, 3.0])
i = mu.array([3, -4, 5])
b = mu.array([True, False])

# nb_bool, nb_int, nb_float, nb_index
show('bool 1', lambda: bool(mu.array([2.0])))
show('bool 0-d false', lambda: bool(mu.array(0)))
show('bool bool', lambda: bool(mu.array([False])))
show('bool empty', lambda: bool(mu.array([])))
show('bool many', lambda: bool(f))
show('if', lambda: 'yes' if mu.array([[1]]) else 'no')
show('float 0-d', lambda: float(mu.array(2.5)))
show('float int 0-d', lambda: float(mu.array(7)))
show('float 1-d', lambda: float(mu.array([2.5])))
show('int 0-d', lambda: int(mu.array(-3.75)))
show('int bool', lambda: int(mu.array(True)))
show('int 2-d', lambda: int(f))
show('index', lambda: [10, 20, 30][mu.array(1)])
show('index float', lambda: [10, 20, 30][mu.array(1.0)])
show('index 1-d', lambda: [10, 20, 30][mu.array([1])])
show('operator.index', lambda: __import__('operator').index(mu.array(-2)))
show('range', lambda: list(range(mu.array(3))))

# nb_power with a modulo
show('power mod', lambda: pow(f, 2, 3))

# orochi: the operators whose ufunc loops are not translated yet
# (negative, absolute, floor_divide, power, ...) raise NotImplementedError
# naming the loop; NumPy runs them, so they are not compared here.
