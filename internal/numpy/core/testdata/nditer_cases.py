# The cases of TestNditer (nditer_test.go): `mu` is
# numpy._core._multiarray_umath. The oracle script
# (../tools/gen_nditer_expected.py) runs each case with np.nditer under
# NumPy itself; the Go test runs the same case with NpyIter_AdvancedNew.
#
# A case is (name, operands, flags, op_flags, op_dtypes, op_axes,
# itershape, buffersize); None stands for C's NULL.

R = (1 << 30) - 1  # NPY_ITER_REDUCTION_AXIS(-1)


def arr(n, shape=None, dt='f8'):
    a = mu.array([i % 7 for i in range(n)], dtype=dt) if dt == '?' else \
        mu.array(list(range(n)), dtype=dt)
    return a if shape is None else a.reshape(shape)


# The flags of execute_ufunc_loop (ufunc_object.c) and of
# PyUFunc_ReduceWrapper (reduction.c, without DONT_NEGATE_STRIDES, which
# np.nditer does not offer).
UFUNC = ['external_loop', 'refs_ok', 'zerosize_ok', 'buffered', 'growinner',
         'delay_bufalloc', 'copy_if_overlap']
IN = ['readonly', 'aligned', 'overlap_assume_elementwise']
OUT = ['writeonly', 'updateifcopy', 'aligned', 'allocate', 'no_broadcast',
       'no_subtype', 'overlap_assume_elementwise']
OUTGIVEN = ['writeonly', 'updateifcopy', 'aligned', 'no_broadcast',
            'no_subtype', 'overlap_assume_elementwise']
REDUCE = ['buffered', 'external_loop', 'growinner', 'zerosize_ok', 'refs_ok',
          'delay_bufalloc', 'copy_if_overlap']
ROUT = ['readwrite', 'aligned', 'allocate', 'no_subtype']
RIN = ['readonly', 'aligned', 'no_broadcast']


def binary(name, a, b, dt='f8', out=None):
    ops = [a, b, out]
    return (name, ops, UFUNC, [IN, IN, OUTGIVEN if out is not None else OUT],
            [None, None, mu.dtype(dt) if out is None else None], None, None, 0)


def unary(name, a, dt='f8'):
    return (name, [a, None], UFUNC, [IN, OUT], [None, mu.dtype(dt)], None, None, 0)


def reduce(name, x, axes, keepdims=False, dt='f8', buffersize=0):
    """The iterator of PyUFunc_ReduceWrapper for x reduced over axes."""
    result_axes = []
    curr_axis = 0
    for i in range(x.ndim):
        if i in axes:
            result_axes.append(R + 1 + curr_axis if keepdims else R)
            if keepdims:
                curr_axis += 1
        else:
            result_axes.append(curr_axis)
            curr_axis += 1
    return (name, [None, x], REDUCE, [ROUT, RIN], [mu.dtype(dt), None],
            [result_axes, None], None, buffersize)


_X = arr(12, (3, 4))
_S = arr(20)[::2]
_T = arr(12, (3, 4)).T
_Z = arr(10)
_W = arr(11)
_V = arr(20)
_U = arr(12, (3, 4))

CASES = [
    binary('add 1d', arr(10), arr(10)),
    binary('add 2d contiguous', arr(12, (3, 4)), arr(12, (3, 4))),
    binary('add 3d contiguous', arr(60, (3, 4, 5)), arr(60, (3, 4, 5))),
    binary('add broadcast row', arr(12, (3, 4)), arr(4)),
    binary('add broadcast column', arr(3, (3, 1)), arr(4, (1, 4))),
    binary('add broadcast 3d', arr(20, (4, 1, 5)), arr(3, (3, 1))),
    binary('add transposed', arr(12, (3, 4)).T, arr(12, (4, 3))),
    binary('add both transposed', arr(12, (3, 4)).T, arr(12, (3, 4)).T),
    binary('add transposed 3d', arr(60, (3, 4, 5)).transpose(2, 0, 1),
           arr(60, (3, 4, 5)).transpose(2, 0, 1)),
    binary('add strided', arr(24, (3, 8))[:, ::2], arr(12, (3, 4))),
    binary('add strided 1d', arr(20)[::2], arr(10)),
    binary('add sliced rows', arr(40, (5, 8))[1:4, :], arr(24, (3, 8))),
    binary('add sliced columns', arr(40, (5, 8))[:, 2:6], arr(20, (5, 4))),
    binary('add negative stride 1d', arr(10)[::-1], arr(10)),
    binary('add negative strides', arr(10)[::-1], arr(10)[::-1]),
    binary('add negative strides out', arr(10)[::-1], arr(10)[::-1],
           out=mu.zeros(10)[::-1]),
    binary('add negative 2d out', arr(12, (3, 4))[::-1, ::-1], arr(12, (3, 4))[::-1, ::-1],
           out=mu.zeros(12).reshape(3, 4)[::-1, ::-1]),
    binary('add zero-size', arr(0, (0, 3)), arr(0, (0, 3))),
    binary('add zero-size broadcast', arr(0, (0, 1)), arr(3)),
    binary('add 0-d', mu.array(5.0), mu.array(2.0)),
    binary('add 0-d and 1d', mu.array(5.0), arr(6)),
    binary('add large', arr(20000), arr(20000)),
    binary('add large 2d', arr(30000, (100, 300)), arr(30000, (100, 300))),
    binary('add large strided rows', arr(60000, (200, 300))[::2, :], arr(30000, (100, 300))),
    binary('add large broadcast', arr(30000, (100, 300)), arr(300)),
    binary('add int64', arr(12, (3, 4), 'i8'), arr(4, None, 'i8'), 'i8'),
    binary('add bool', arr(12, (3, 4), '?'), arr(12, (3, 4), '?'), '?'),
    binary('add out same as input', _X, arr(12, (3, 4)), out=_X),
    binary('inplace strided', _S, arr(10), out=_S),
    binary('inplace transposed', _T, _T, out=_T),
    binary('overlap reversed', _Z, arr(10), out=_Z[::-1]),
    binary('overlap shifted', _W[1:], arr(10), out=_W[:-1]),
    binary('no overlap interleaved', _V[::2], arr(10), out=_V[1::2]),
    binary('overlap broadcast input', _U, _U[0], out=_U),
    binary('add int64 contiguous', arr(12, (3, 4), 'i8'), arr(12, (3, 4), 'i8'), 'i8'),
    binary('add incompatible', arr(3), arr(4)),
    binary('add out wrong shape', arr(12, (3, 4)), arr(12, (3, 4)), out=mu.zeros(4)),
    unary('negative 1d', arr(7)),
    unary('negative transposed', arr(12, (3, 4)).T),
    unary('negative 0-d', mu.array(3.0)),
    reduce('sum 1d', arr(10), [0]),
    reduce('sum 1d large', arr(20000), [0]),
    reduce('sum 2d axis None', arr(12, (3, 4)), [0, 1]),
    reduce('sum 2d axis 0', arr(12, (3, 4)), [0]),
    reduce('sum 2d axis 1', arr(12, (3, 4)), [1]),
    reduce('sum 2d axis 0 keepdims', arr(12, (3, 4)), [0], keepdims=True),
    reduce('sum 2d axis 1 keepdims', arr(12, (3, 4)), [1], keepdims=True),
    reduce('sum large axis 0', arr(10000, (1000, 10)), [0]),
    reduce('sum large axis 1', arr(10000, (1000, 10)), [1]),
    reduce('sum wide axis 0', arr(10000, (10, 1000)), [0]),
    reduce('sum wide axis 1', arr(10000, (10, 1000)), [1]),
    reduce('sum 3d axis 1', arr(60, (3, 4, 5)), [1]),
    reduce('sum 3d axis 0 2', arr(60, (3, 4, 5)), [0, 2]),
    reduce('sum 3d sliced axis 2', arr(2000, (20, 10, 10))[::2], [2]),
    reduce('sum 3d sliced axis 1', arr(2000, (20, 10, 10))[::2], [1]),
    reduce('sum transposed axis 0', arr(12, (3, 4)).T, [0]),
    reduce('sum transposed axis 1', arr(12, (3, 4)).T, [1]),
    reduce('sum negative axis 0', arr(12, (3, 4))[::-1], [0]),
    reduce('sum zero-size', arr(0, (0, 3)), [0]),
    reduce('sum zero-size axis 1', arr(0, (0, 3)), [1]),
    reduce('sum 0-d', mu.array(4.0), []),
    reduce('sum int64 axis 1', arr(12, (3, 4), 'i8'), [1], dt='i8'),
    reduce('sum bool axis 0', arr(12, (3, 4), '?'), [0], dt='?'),
    reduce('sum small buffersize', arr(1000, (100, 10)), [1], buffersize=64),
    reduce('sum small buffersize axis 0', arr(1000, (100, 10)), [0], buffersize=64),
    ('external loop unbuffered', [arr(12, (3, 4)).T, None], ['external_loop'],
     [['readonly'], ['writeonly', 'allocate']], None, None, None, 0),
    ('external loop unbuffered strided', [arr(24, (3, 8))[:, ::2], arr(4)], ['external_loop'],
     [['readonly'], ['readonly']], None, None, None, 0),
    ('zero-size not enabled', [arr(0)], ['external_loop'], [['readonly']], None, None, None, 0),
    ('implicit reduction', [arr(12, (3, 4)), mu.zeros(4)],
     ['external_loop', 'reduce_ok', 'buffered', 'delay_bufalloc', 'growinner'],
     [['readonly'], ['readwrite']], None, None, None, 0),
    ('implicit reduction not enabled', [arr(12, (3, 4)), mu.zeros(4)],
     ['external_loop', 'buffered', 'delay_bufalloc'],
     [['readonly'], ['readwrite']], None, None, None, 0),
    ('implicit reduction writeonly', [arr(12, (3, 4)), mu.zeros(4)],
     ['external_loop', 'reduce_ok'], [['readonly'], ['writeonly']], None, None, None, 0),
    ('buffered not growinner', [arr(20000), None], ['external_loop', 'buffered'],
     [['readonly'], ['writeonly', 'allocate']], None, None, None, 0),
    ('buffered reduce not growinner', [None, arr(3000, (300, 10))], ['external_loop', 'buffered', 'delay_bufalloc'],
     [ROUT, RIN], [mu.dtype('f8'), None], [[R, 0], None], None, 1000),
    ('add requested dtypes', [arr(12, (3, 4)), arr(12, (3, 4)), None], UFUNC, [IN, IN, OUT],
     [mu.dtype('f8'), mu.dtype('<f8'), mu.dtype('=f8')], None, None, 0),
    ('add cast int64 to float64', [arr(12, (3, 4), 'i8'), arr(12, (3, 4)), None], UFUNC, [IN, IN, OUT],
     [mu.dtype('f8'), mu.dtype('f8'), mu.dtype('f8')], None, None, 0),
    ('itershape', [arr(4), None], UFUNC, [IN, OUT], [None, mu.dtype('f8')],
     [[-1, 0], [0, 1]], [-1, 4], 0),
    ('itershape broadcast', [arr(4), None], UFUNC, [IN, OUT], [None, mu.dtype('f8')],
     [[-1, 0], [0, 1]], [3, 4], 0),
    # Buffered outputs: the iterator copies the buffer back to the array.
    binary('add out transposed', arr(12, (3, 4)), arr(4), out=mu.zeros(12).reshape(4, 3).T),
    binary('add out strided broadcast', arr(12, (3, 4)), arr(4),
           out=mu.zeros(24).reshape(3, 8)[:, ::2]),
    binary('add out sliced columns', arr(40, (5, 8))[:, 2:6], arr(4),
           out=mu.zeros(40).reshape(5, 8)[:, 1:5]),
    binary('add out large strided', arr(30000, (100, 300)), arr(300),
           out=mu.zeros(60000).reshape(200, 300)[::2]),
    binary('add out 3d transposed', arr(60, (3, 4, 5)), arr(5),
           out=mu.zeros(60).reshape(5, 4, 3).T),
    binary('add int64 out transposed', arr(12, (3, 4), 'i8'), arr(4, None, 'i8'),
           out=mu.zeros(12, dtype='i8').reshape(4, 3).T),
    binary('add bool broadcast', arr(12, (3, 4), '?'), arr(4, None, '?'), '?'),
    binary('add bool out transposed', arr(12, (3, 4), '?'), arr(4, None, '?'),
           out=mu.zeros(12, dtype='?').reshape(4, 3).T),
    ('implicit reduction buffered input',
     [arr(24000, (20, 30, 40))[:, ::2, ::2], mu.zeros(600).reshape(15, 40)[:, ::2]],
     ['external_loop', 'reduce_ok', 'buffered', 'delay_bufalloc', 'growinner'],
     [['readonly'], ['readwrite']], None, [[0, 1, 2], [-1, 0, 1]], None, 100),
]
