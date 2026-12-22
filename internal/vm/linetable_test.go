package vm

import "testing"

// Tests of the tables of code objects (linetable.go).

// TestCodeLinetableReplaced reads tables that code.replace() is given with
// co_lines() and co_positions(), which follow the table alone, whatever the
// instructions are, and looks at what depends on them: ==, hash(),
// co_linetable, another first line and the types of the iterators.
func TestCodeLinetableReplaced(t *testing.T) {
	checkSameAsCPython(t, `
def f():
    1/0
code = f.__code__
tables = [b'', b'\xf8', b'\xff', b'\xf8\xf9\xff', b'\x80\x00', b'\xe8\x00', b'\xe8\x03', b'\xe9\x02\xe8\x01',
          b'\xd0\x01\x02\xd9\x03\x04\xe2\x7f\x7f', b'\x88\x7f\x97\x01', b'\xf0\x04\x02\x05\x0b\xf0\x05\x00\x00\x00',
          b'\xf0\x40\x41\x02\x05\x0b\xf8\xf8\xd0\x00\x00', b'\xe8\x02\xf8\xe8\x03\x80\x11\x80\x11', b'\xff' * 100,
          b'\xe8\x00\xe8\x00\xe8\x02\xe8\x00', b'\x00\x80\x00', b'\x05\x01\xf8']
seed = 12345
def rand(n):
    global seed
    seed = (seed * 1103515245 + 12345) & 0x7fffffff
    return (seed >> 8) % n
# Tables of well-formed entries.
def varint(v):
    out = []
    while v >= 64:
        out.append(64 | v & 63)
        v >>= 6
    return out + [v]
def signed(v):
    return varint((-v << 1) | 1 if v < 0 else v << 1)
for _ in range(100):
    b = []
    for _ in range(rand(30)):
        kind, n = rand(16), rand(8)
        b.append(0x80 | kind << 3 | n)
        if kind < 10:
            b.append(rand(128))
        elif kind < 13:
            b += [rand(128), rand(128)]
        elif kind == 13:
            b += signed(rand(400) - 200)
        elif kind == 14:
            b += signed(rand(100000) - 100) + varint(rand(300)) + varint(rand(300)) + varint(rand(5000))
    tables.append(bytes(b))
# Entries whose data have the wrong length, before an end that is well-formed.
for _ in range(100):
    b = []
    run = 0
    for _ in range(rand(60)):
        c = rand(256)
        run = run + 1 if c & 64 else 0
        if run > 3:
            c, run = c & ~64, 0
        b.append(c)
    tables.append(bytes(b) + bytes(12) + b'\xf8')
for table in tables:
    c = code.replace(co_linetable=table)
    print(table, c.co_linetable == table)
    print(list(c.co_lines()))
    print(list(c.co_positions()))
    d = c.replace(co_firstlineno=100)
    print(d.co_linetable == table, d == c, list(d.co_lines())[:3])
    e = code.replace(co_linetable=table)
    print(e == c, hash(e) == hash(c), c == code, {c: 1}[e])
    print(c.replace(co_linetable=code.co_linetable) == code)
for it in code.co_lines(), code.co_positions():
    T = type(it)
    print(T, T.__name__, T.__module__, T.__basicsize__, T.__flags__ & 0xf00, iter(it) is it, next(it) is not None)
    print(len(list(it)) == len(list(it)), next(it, 'end'))
    try:
        T()
    except TypeError as e:
        print(e)
for bad in 'x', None, 1, bytearray():
    try:
        code.replace(co_linetable=bad)
    except TypeError as e:
        print(e)
`)
}

// TestCodeLinetableTracebacks raises in code whose line table was replaced:
// a line that the table does not have is None.
func TestCodeLinetableTracebacks(t *testing.T) {
	checkSameAsCPython(t, `
import sys, traceback, marshal, types, warnings
def f():
    1/0
def g(table):
    h = types.FunctionType(f.__code__.replace(co_linetable=table), globals())
    try:
        h()
    except ZeroDivisionError as e:
        tb = e.__traceback__.tb_next
        print(tb.tb_lineno, tb.tb_frame.f_lineno)
        try:
            print([x.lineno for x in traceback.extract_tb(tb)])
            print(''.join(traceback.format_exception(e)[2:]))
        except Exception as e2:
            # Lib/traceback.py expects a position for tb_lasti.
            print(type(e2), e2)
g(b'')
g(b'\xf8' * 30)
g(b'\xff\xff\xff\xff')
g(b'\xef\x02\xef\x00\xef\x00\xef\x00')
g(b'\xef\x15\xef\x00\xef\x00\xef\x00') # a line before the first
def trace(frame, event, arg):
    print(event, frame.f_lineno)
    return trace
h = types.FunctionType((lambda: 5).__code__.replace(co_linetable=b''), globals())
sys.settrace(trace)
h()
sys.settrace(None)
c = marshal.loads(marshal.dumps(h.__code__))
print([line for *_, line in c.co_lines()] in ([], [None]), types.FunctionType(c, {})())
def w():
    warnings.warn('x')
w.__code__ = w.__code__.replace(co_linetable=b'')
with warnings.catch_warnings(record=True) as log:
    warnings.simplefilter('always')
    try:
        w()
    except Exception as e:
        print(type(e), e)
    print([(str(m.message), m.lineno) for m in log])
`)
}

// TestCodeTablesOfInstructions decodes the tables that orochi makes, with
// the parsers of Lib/test/test_code.py and Lib/dis.py, against co_lines()
// and co_positions(), and gives them back to code.replace().
func TestCodeTablesOfInstructions(t *testing.T) {
	checkSameAsCPython(t, `
import dis, types, marshal
def parse_varint(it):
    b = next(it)
    val = b & 63
    shift = 0
    while b & 64:
        b = next(it)
        shift += 6
        val |= (b & 63) << shift
    return val
def parse_signed_varint(it):
    uval = parse_varint(it)
    return -(uval >> 1) if uval & 1 else uval >> 1
def parse_location_table(code):
    line = code.co_firstlineno
    it = iter(code.co_linetable)
    while True:
        try:
            first_byte = next(it)
        except StopIteration:
            return
        kind = (first_byte >> 3) & 15
        length = (first_byte & 7) + 1
        if kind == 15:
            yield (kind, length, None, None, None, None)
        elif kind == 14:
            line += parse_signed_varint(it)
            end_line = line + parse_varint(it)
            col, end_col = parse_varint(it), parse_varint(it)
            yield (kind, length, line, end_line, col - 1 if col else None, end_col - 1 if end_col else None)
        elif kind == 13:
            line += parse_signed_varint(it)
            yield (kind, length, line, line, None, None)
        elif kind in (10, 11, 12):
            line += kind - 10
            yield (kind, length, line, line, next(it), next(it))
        else:
            second_byte = next(it)
            column = kind << 3 | (second_byte >> 4)
            yield (kind, length, line, line, column, column + (second_byte & 15))
def codes(code):
    yield code
    for c in code.co_consts:
        if isinstance(c, types.CodeType):
            yield from codes(c)
src = """
import os
def f(a, *b, c=1, **d):
    try:
        for x in a:
            with b as (y, z), c:
                yield x if y else (
                    z,
                    '''long
                    string''',
                )
    except (ValueError, OSError) as e:
        raise TypeError from e
    except KeyError:
        return
    finally:
        g(a)
""" + " " * 0 + "x = [" + "f(1), " * 40 + "]\n" + "\n" * 300 + "class C:\n  async def m(self):\n    async with a: await [b async for b in c]\n"
n = 0
for co in codes(compile(src, 'm', 'exec')):
    pos, lines = [], []
    for kind, length, line, end_line, col, end_col in parse_location_table(co):
        pos += [(line, end_line, col, end_col)] * length
    assert pos == list(co.co_positions()), co
    i = 0
    for start, end, line in co.co_lines():
        assert start == 2 * i and all(p[0] == line for p in pos[i:end // 2])
        i = end // 2
    assert i == len(pos)
    for start, end, target, depth, lasti in dis._parse_exception_table(co):
        assert 0 <= start < end <= 2 * len(pos) and 0 <= target < 2 * len(pos) and depth >= 0
        n += 1
    same = co.replace(co_linetable=co.co_linetable, co_exceptiontable=co.co_exceptiontable)
    assert same == co and hash(same) == hash(co) and marshal.loads(marshal.dumps(same)) == co
    # orochi: co_exceptiontable is never empty, as it holds the instructions
    # after CPython's entries.
    if dis._parse_exception_table(co):
        print(co.co_name, co.replace(co_exceptiontable=b'') == co)
print(n > 3)
`)
}

// TestCodeExceptiontableMalformed gives code.replace() exception tables
// that do not decode or that the loop could not follow: CPython takes them
// and reads them when an exception looks for its handler, where orochi
// raises ValueError at once. None may crash.
func TestCodeExceptiontableMalformed(t *testing.T) {
	out, stderr, status := runOrochi(`
def f():
    try:
        1/0
    except ZeroDivisionError:
        return 1
seed = 99
n = 0
for i in range(300):
    b = []
    for _ in range(1 + i % 13):
        seed = (seed * 1103515245 + 12345) & 0x7fffffff
        b.append((seed >> 8) % 256)
    try:
        c = f.__code__.replace(co_exceptiontable=bytes(b))
    except ValueError:
        n += 1
    else:
        f2 = type(f)(c, globals())
        try:
            f2()
        except ZeroDivisionError:
            pass
print(n > 200)
`)
	if status != 0 || out != "True\n" {
		t.Errorf("status %d, stdout %q, stderr:\n%s", status, out, stderr)
	}
}
