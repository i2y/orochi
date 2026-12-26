package orochi

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"unsafe"

	"github.com/i2y/orochi/internal/vm"
)

// bufferModule has functions that use the memory of their argument, and Grid, a
// class whose instances lend theirs.
func bufferModule(kept *[]*Buffer) *Module {
	numbers := func(b *Buffer) (any, error) {
		switch b.Format() {
		case "d":
			return BufferOf[float64](b)
		case "f":
			return BufferOf[float32](b)
		case "b":
			return BufferOf[int8](b)
		case "h":
			return BufferOf[int16](b)
		case "i":
			return BufferOf[int32](b)
		case "q":
			return BufferOf[int](b)
		case "H":
			return BufferOf[uint16](b)
		case "I":
			return BufferOf[uint32](b)
		case "Q":
			return BufferOf[uint64](b)
		}
		return b.Bytes(), nil
	}
	return NewModule("buf", Members{
		"info": Func("info", func(t *Thread, args Args) (Object, error) {
			b, err := t.Buffer(args.Arg(0), false)
			if err != nil {
				return Object{}, err
			}
			defer b.Release()
			items, err := numbers(b)
			if err != nil {
				return Object{}, err
			}
			return t.FromGo([]any{b.Format(), b.ItemSize(), b.Shape(), len(b.Bytes()), items})
		}),
		"reverse": Func("reverse", func(t *Thread, args Args) (Object, error) {
			b, err := t.Buffer(args.Arg(0), true)
			if err != nil {
				return Object{}, err
			}
			items, err := BufferOf[float64](b)
			t.Detach(func() { slices.Reverse(items) })
			return None, err // without a Release
		}),
		"held": Func("held", func(t *Thread, args Args) (Object, error) {
			b, err := t.Buffer(args.Arg(0), true)
			if err != nil {
				return Object{}, err
			}
			*kept = append(*kept, b)
			res, err := t.Call(args.Arg(1))
			if args.Len() == 3 {
				panicked := func() (r any) {
					defer func() { r = recover() }()
					b.Release()
					b.Release()
					return nil
				}()
				if panicked != nil || b.Bytes() != nil || b.Shape() != nil {
					return Object{}, errors.New("Release is wrong")
				}
				return t.Call(args.Arg(2))
			}
			return res, err
		}),
		"floats": Func("floats", func(t *Thread, args Args) (Object, error) {
			b, err := t.Buffer(args.Arg(0), false)
			if err != nil {
				return Object{}, err
			}
			f, err := BufferOf[float64](b)
			return t.NewInt(int64(len(f))), err
		}),
		"Grid": NewClass(ClassDef[*protoGrid]{
			Name: "Grid", Owned: true,
			New: func(t *Thread, args Args) (*protoGrid, error) {
				g := &protoGrid{}
				if err := t.ToGo(args.Arg(0), &g.items); err != nil {
					return nil, err
				}
				if err := t.ToGo(args.Arg(1), &g.shape); err != nil {
					return nil, err
				}
				err := t.ToGo(args.Arg(2), &g.mode)
				return g, err
			},
			Buffer: func(t *Thread, g *protoGrid) (*Buffer, error) {
				switch g.mode {
				case "read":
					return NewBuffer(g.items, false, g.shape...), nil
				case "none":
					return nil, nil
				case "error":
					return nil, ValueError.Errorf("no memory")
				case "other":
					return t.Buffer(t.NewBytes([]byte("abc")), false)
				}
				return NewBuffer(g.items, true, g.shape...), nil
			},
			Attrs: map[string]Attr[*protoGrid]{"items": {Get: func(t *Thread, g *protoGrid) (Object, error) { return t.FromGo(g.items) }}},
		}),
	})
}

type protoGrid struct {
	items []float64
	shape []int
	mode  string
}

func TestBuffer(t *testing.T) {
	var kept []*Buffer
	k := startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{bufferModule(&kept)} })
	defer closeTestInterpreter(t, k)
	if err := k.Exec(context.Background(), `
import array, buf, mmap, struct

def fails(kind, text, f, *args):
    try:
        r = f(*args)
    except kind as e:
        assert text in str(e), (e, text)
    else:
        assert False, (r, text)

assert buf.info(b'abc') == ['B', 1, [3], 3, b'abc']
assert buf.info(b'') == ['B', 1, [0], 0, b''], buf.info(b'')
assert buf.info(bytearray(b'abc')) == ['B', 1, [3], 3, b'abc']
for code in 'bhiqHIQfd':
    a = array.array(code, [1, 2, 3])
    assert buf.info(a) == [code, a.itemsize, [3], 3 * a.itemsize, [1, 2, 3]], (code, buf.info(a))
    assert buf.info(memoryview(a)[1:]) == [code, a.itemsize, [2], 2 * a.itemsize, [2, 3]]
m = memoryview(bytearray(struct.pack('6d', *range(6)))).cast('d', (2, 3))
assert buf.info(m) == ['d', 8, [2, 3], 48, [0, 1, 2, 3, 4, 5]]
with mmap.mmap(-1, 4096) as mm:
    mm[:2] = b'xy'
    assert buf.info(mm)[4][:3] == b'xy\0'
fails(BufferError, 'not C-contiguous', buf.info, memoryview(b'abcd')[::2])
fails(TypeError, "a bytes-like object is required, not 'str'", buf.info, 'abc')

a = array.array('d', [1, 2, 3])
buf.reverse(a)
assert a.tolist() == [3, 2, 1]
a.append(4) # The Buffer without a Release has ended with the function.
fails(BufferError, 'Object is not writable', buf.reverse, b'12345678')
fails(TypeError, "a buffer of float64 items is needed, not one with the format 'B'", buf.floats, b'12345678')
fails(TypeError, "not one with the format 'q'", buf.floats, array.array('q', [1]))
m = memoryview(bytearray(24))
fails(BufferError, 'not aligned for float64', buf.floats, m[1:17].cast('d'))
assert buf.floats(m[8:].cast('d')) == 2

b = bytearray(b'12345678')
fails(BufferError, 'cannot be re-sized', buf.held, b, lambda: b.append(1))
b.append(1)
assert len(b) == 9 and buf.held(b, lambda: 1, lambda: b.append(2)) is None and len(b) == 10
fails(ZeroDivisionError, '', buf.held, b, lambda: 1 / 0)
b.clear()

# A class of Python that wants its buffer back.
class Exporter:
    log = []
    def __buffer__(self, flags):
        self.log.append(flags)
        return memoryview(bytearray(b'12345678'))
    def __release_buffer__(self, view):
        self.log.append(bytes(view))
fails(ZeroDivisionError, '', buf.held, Exporter(), lambda: 1 / 0)
assert Exporter.log[1:] == [b'12345678'], Exporter.log
`); err != nil {
		t.Fatal(err, asyncTraceback(err))
	}
	for _, b := range kept {
		if b.Bytes() != nil {
			t.Error("a Buffer outlives its function")
		}
		b.Release()
	}

	// The Buffer of a Run ends with it.
	if err := k.Run(context.Background(), func(t *Thread) error {
		obj, err := t.Eval("b")
		if err == nil {
			_, err = t.Buffer(obj, true)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := k.Exec(context.Background(), "b.append(1)"); err != nil {
		t.Fatal(err)
	}
}

func TestClassBuffer(t *testing.T) {
	var kept []*Buffer
	k := startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{bufferModule(&kept)} })
	defer closeTestInterpreter(t, k)
	if err := k.Exec(context.Background(), `
import array, buf, inspect, io, itertools, struct
from buf import Grid

def outcome(f, *args):
    try:
        return f(*args)
    except Exception as e:
        return type(e)

values = [0.0, 1.0, 2.0, 3.0, 4.0, 5.0]
flags = [f for f in inspect.BufferFlags]
flags += [a | b for a, b in itertools.combinations(flags, 2)]
for shape in [(6,), (2, 3), (3, 2, 1), (1, 6), (6, 1), (2, 3, 1)]:
    for mode in ('write', 'read'):
        g = Grid(values, shape, mode)
        base = memoryview(bytearray(struct.pack('6d', *values))).cast('B').cast('d', shape)
        want = base if mode == 'write' else base.toreadonly()
        m = memoryview(g)
        for name in ('format', 'itemsize', 'ndim', 'shape', 'strides', 'readonly', 'nbytes', 'c_contiguous', 'f_contiguous', 'contiguous'):
            assert getattr(m, name) == getattr(want, name), (shape, mode, name, getattr(m, name), getattr(want, name))
        assert m.tolist() == want.tolist() and m.tobytes() == want.tobytes() and m == want and m.obj is g
        for f in flags:
            def view(o):
                with o.__buffer__(f) as v:
                    return (v.format, v.itemsize, v.ndim, v.shape, v.strides, v.readonly, v.nbytes)
            assert outcome(view, g) == outcome(view, want), (shape, mode, f, outcome(view, g), outcome(view, want))
        assert bytes(g) == want.tobytes() and b''.join([g]) == want.tobytes()
        assert io.BytesIO(g).read() == want.tobytes()

g = Grid(values, (2, 3), 'write')
m = memoryview(g)
m[1, 2] = 50.0
m.cast('B').cast('d')[0] = -1.0
assert g.items == [-1.0, 1.0, 2.0, 3.0, 4.0, 50.0]
buf.reverse(g)
assert g.items == [50.0, 4.0, 3.0, 2.0, 1.0, -1.0] and buf.info(g)[2] == [2, 3]
io.BytesIO(struct.pack('6d', *values)).readinto(g)
assert g.items == values
del g
assert m[0, 1] == 1.0

r = memoryview(Grid(values, (6,), 'read'))
assert outcome(r.__setitem__, 0, 1.0) is TypeError
assert outcome(buf.reverse, Grid(values, (6,), 'read')) is BufferError
e = Grid([], (0,), 'write')
assert memoryview(e).tolist() == [] and bytes(Grid([], (3, 0), 'write')) == b''
def text(*args):
    try:
        memoryview(Grid(*args))
    except Exception as e:
        return f'{type(e).__name__}: {e}'
assert text(values, (4, 2), 'write') == 'RuntimeError: NewBuffer: 6 items do not have the shape [4 2]', text(values, (4, 2), 'write')
assert text(values, (-2, -3), 'write') == 'RuntimeError: NewBuffer: 6 items do not have the shape [-2 -3]'
assert text([], (0, 1 << 62, 8), 'write') is None, text([], (0, 1 << 62, 8), 'write')
assert text(values, (1 << 62, 8, 1 << 62), 'write').startswith('RuntimeError: NewBuffer: 6 items')
assert text(values, (1,) * 65, 'write').startswith('RuntimeError: NewBuffer: 6 items')
assert text(values, (6,), 'none') == 'RuntimeError: buf.Grid Buffer returned no buffer and no error'
assert text(values, (6,), 'error') == 'ValueError: no memory'
assert text(values, (6,), 'other') == 'RuntimeError: buf.Grid Buffer returned a buffer that NewBuffer did not make'
`); err != nil {
		t.Fatal(err, asyncTraceback(err))
	}
}

func TestNewBuffer(t *testing.T) {
	type celsius float32
	for _, c := range []struct {
		b      *Buffer
		format string
		size   int
	}{
		{NewBuffer([]celsius{1}, true), "f", 4}, {NewBuffer([]float64{1}, true), "d", 8},
		{NewBuffer([]int8{1}, true), "b", 1}, {NewBuffer([]uint8{1}, true), "B", 1},
		{NewBuffer([]int16{1}, true), "h", 2}, {NewBuffer([]uint16{1}, true), "H", 2},
		{NewBuffer([]int32{1}, true), "i", 4}, {NewBuffer([]uint32{1}, true), "I", 4},
		{NewBuffer([]int64{1}, true), "q", 8}, {NewBuffer([]uint64{1}, true), "Q", 8},
	} {
		if c.b.Format() != c.format || c.b.ItemSize() != c.size || len(c.b.Bytes()) != c.size || !slices.Equal(c.b.Shape(), []int{1}) {
			t.Errorf("%q %d %v, want %q %d", c.b.Format(), c.b.ItemSize(), c.b.Shape(), c.format, c.size)
		}
		c.b.Release()
	}
	data := []int{1, 2}
	b := NewBuffer(data, true)
	got, err := BufferOf[int64](b)
	if err != nil || len(got) != 2 || unsafe.Pointer(&got[0]) != unsafe.Pointer(&data[0]) {
		t.Errorf("BufferOf: %v, %v", got, err)
	}
	if _, err := BufferOf[uint64](b); !errors.Is(err, TypeError) || !strings.Contains(err.Error(), "uint64") {
		t.Errorf("BufferOf another type: %v", err)
	}
	for _, c := range []struct {
		format string
		want   bool
	}{{"d", true}, {"@d", true}, {"=d", true}, {"<d", true}, {">d", false}, {"!d", false}, {"q", false}, {"dd", false}, {"", false}, {"<", false}, {"2d", false}} {
		if _, err := BufferOf[float64](&Buffer{view: vm.HostBuffer{Data: make([]byte, 8), Itemsize: 8, Format: c.format}}); (err == nil) != c.want {
			t.Errorf("format %q: %v", c.format, err)
		}
	}
	defer func() {
		if r := recover(); r == nil || !strings.Contains(r.(string), "Buffer needs Owned") {
			t.Errorf("panic %v", r)
		}
	}()
	NewClass(ClassDef[int]{Name: "C", Buffer: func(*Thread, int) (*Buffer, error) { return nil, nil }})
}

// BenchmarkBuffer measures a call that gets the memory of an array and gives it
// back, with Release and without.
func BenchmarkBuffer(b *testing.B) {
	use := func(release bool) *HostFunction {
		return Func("use", func(t *Thread, args Args) (Object, error) {
			b, err := t.Buffer(args.Arg(0), true)
			if err != nil {
				return Object{}, err
			}
			items, err := BufferOf[float64](b)
			if err == nil {
				items[0]++
			}
			if release {
				b.Release()
			}
			return None, err
		})
	}
	module := NewModule("bench", Members{"released": use(true), "left": use(false)})
	for _, name := range []string{"released", "left"} {
		b.Run(name, func(b *testing.B) {
			it := startTestInterpreter(b, func(o *Options) { o.Modules = []*Module{module} })
			defer closeTestInterpreter(b, it)
			if err := it.Exec(context.Background(), "import array, bench\na = array.array('d', [1, 2])\nf = bench."+name); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			if err := it.Exec(context.Background(), fmt.Sprintf("for _ in range(%d): f(a)", b.N)); err != nil {
				b.Fatal(err)
			}
		})
	}
}
