package core

// Tests of the inner loops of loops*.go, called directly on Go-allocated
// buffers, against testdata/loops.expected, which
// internal/numpy/tools/gen_loops_expected.py writes from NumPy 2.5.5 built
// with -Ddisable-optimization=true.

import (
	"bufio"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

var loopsExpected map[string][]string

func loopsWant(t testing.TB, name string) []string {
	t.Helper()
	if loopsExpected == nil {
		f, err := os.Open(filepath.Join("testdata", "loops.expected"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		m := map[string][]string{}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 1<<24)
		for sc.Scan() {
			line := sc.Text()
			if line == "" || line[0] == '#' {
				continue
			}
			fs := strings.Fields(line)
			m[fs[0]] = fs[1:]
		}
		if err := sc.Err(); err != nil {
			t.Fatal(err)
		}
		loopsExpected = m
	}
	v, ok := loopsExpected[name]
	if !ok {
		t.Fatalf("loops.expected has no %s", name)
	}
	return v
}

func wantF64(t testing.TB, name string) []float64 {
	t.Helper()
	var r []float64
	for _, s := range loopsWant(t, name) {
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		r = append(r, f)
	}
	return r
}

func wantInt(t testing.TB, name string) []int64 {
	t.Helper()
	var r []int64
	for _, s := range loopsWant(t, name) {
		v, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		r = append(r, v)
	}
	return r
}

// Raw element values: float64 bits, int64 values or bool bytes, as uint64.
func f64raw(v []float64) []uint64 {
	r := make([]uint64, len(v))
	for i, f := range v {
		r[i] = math.Float64bits(f)
	}
	return r
}

func i64raw(v []int64) []uint64 {
	r := make([]uint64, len(v))
	for i, x := range v {
		r[i] = uint64(x)
	}
	return r
}

// strided is an operand: a buffer holding vals at base + i*stride.
func strided(vals []uint64, esize, stride npy_intp) dataptr {
	n := npy_intp(len(vals))
	span := stride
	if span < 0 {
		span = -span
	}
	if span < esize {
		span = esize
	}
	nbytes := span*n + esize
	buf := npy_alloc_buffer(nbytes, false)
	base := npy_intp(0)
	if stride < 0 {
		base = -stride * (n - 1)
	}
	p := dataptr{buf, base}
	for i, v := range vals {
		putRaw(p.add(npy_intp(i)*stride), esize, v)
	}
	return p
}

func putRaw(p dataptr, esize npy_intp, v uint64) {
	if esize == 1 {
		*(*uint8)(p.raw()) = uint8(v)
	} else {
		*(*uint64)(p.raw()) = v
	}
}

func getRaw(p dataptr, esize npy_intp) uint64 {
	if esize == 1 {
		return uint64(*(*uint8)(p.raw()))
	}
	return *(*uint64)(p.raw())
}

type loopCase struct {
	loop       PyUFuncGenericFunction
	esize      npy_intp // input element size
	osize      npy_intp // output element size
	float      bool     // output is float64 (NaN compares as NaN)
	x, y, want []uint64 // all pairs: x = repeat(v, m), y = tile(v, m)
}

func (c loopCase) check(t *testing.T, layout string, i int, got, want uint64) {
	t.Helper()
	if c.float {
		g, w := math.Float64frombits(got), math.Float64frombits(want)
		if math.IsNaN(w) && math.IsNaN(g) {
			return
		}
	}
	if got != want {
		t.Errorf("%s: element %d: got %#x, want %#x", layout, i, got, want)
	}
}

func (c loopCase) run(t *testing.T) {
	t.Helper()
	n := len(c.x)
	m := int(math.Sqrt(float64(n)))
	call := func(args []dataptr, steps []npy_intp, cnt int) {
		c.loop(nil, args, []npy_intp{cnt}, steps, nil)
	}
	out := func(p dataptr, s npy_intp, k int) uint64 { return getRaw(p.add(npy_intp(k)*s), c.osize) }

	// contiguous
	a, b, o := strided(c.x, c.esize, c.esize), strided(c.y, c.esize, c.esize), strided(make([]uint64, n), c.osize, c.osize)
	call([]dataptr{a, b, o}, []npy_intp{c.esize, c.esize, c.osize}, n)
	for i := range n {
		c.check(t, "contiguous", i, out(o, c.osize, i), c.want[i])
	}
	// strided, the second operand backwards
	a, b, o = strided(c.x, c.esize, 3*c.esize), strided(c.y, c.esize, -2*c.esize), strided(make([]uint64, n), c.osize, 2*c.osize)
	call([]dataptr{a, b, o}, []npy_intp{3 * c.esize, -2 * c.esize, 2 * c.osize}, n)
	for i := range n {
		c.check(t, "strided", i, out(o, 2*c.osize, i), c.want[i])
	}
	// first operand a scalar (stride 0): x[k*m+j] = v[k]
	for k := range m {
		a = strided(c.x[k*m:k*m+1], c.esize, c.esize)
		b = strided(c.y[k*m:(k+1)*m], c.esize, c.esize)
		o = strided(make([]uint64, m), c.osize, c.osize)
		call([]dataptr{a, b, o}, []npy_intp{0, c.esize, c.osize}, m)
		for j := range m {
			c.check(t, "scalar1", k*m+j, out(o, c.osize, j), c.want[k*m+j])
		}
	}
	// second operand a scalar: y[j*m+k] = v[k]
	for k := range m {
		xs, ws := make([]uint64, m), make([]uint64, m)
		for j := range m {
			xs[j], ws[j] = c.x[j*m+k], c.want[j*m+k]
		}
		a = strided(xs, c.esize, c.esize)
		b = strided(c.y[k:k+1], c.esize, c.esize)
		o = strided(make([]uint64, m), c.osize, c.osize)
		call([]dataptr{a, b, o}, []npy_intp{c.esize, 0, c.osize}, m)
		for j := range m {
			c.check(t, "scalar2", j*m+k, out(o, c.osize, j), ws[j])
		}
		// and strided, not contiguous, with the scalar
		a = strided(xs, c.esize, 2*c.esize)
		o = strided(make([]uint64, m), c.osize, 3*c.osize)
		call([]dataptr{a, b, o}, []npy_intp{2 * c.esize, 0, 3 * c.osize}, m)
		for j := range m {
			c.check(t, "scalar2-strided", j*m+k, out(o, 3*c.osize, j), ws[j])
		}
	}
	// in place: the output is the first operand
	if c.esize == c.osize {
		a, b = strided(c.x, c.esize, c.esize), strided(c.y, c.esize, c.esize)
		call([]dataptr{a, b, a}, []npy_intp{c.esize, c.esize, c.esize}, n)
		for i := range n {
			c.check(t, "inplace", i, out(a, c.esize, i), c.want[i])
		}
	}
}

func boolRaw(t *testing.T, name string) []uint64 { return i64raw(wantInt(t, name)) }

var loopCmpNames = []string{"equal", "not_equal", "less", "less_equal", "greater", "greater_equal"}

func TestLoopDOUBLE(t *testing.T) {
	x, y := f64raw(wantF64(t, "f_x")), f64raw(wantF64(t, "f_y"))
	arith := map[string]PyUFuncGenericFunction{
		"add": DOUBLE_add, "subtract": DOUBLE_subtract, "multiply": DOUBLE_multiply, "divide": DOUBLE_divide,
	}
	cmp := map[string]PyUFuncGenericFunction{
		"equal": DOUBLE_equal, "not_equal": DOUBLE_not_equal, "less": DOUBLE_less,
		"less_equal": DOUBLE_less_equal, "greater": DOUBLE_greater, "greater_equal": DOUBLE_greater_equal,
	}
	for _, name := range []string{"add", "subtract", "multiply", "divide"} {
		t.Run(name, func(t *testing.T) {
			c := loopCase{arith[name], 8, 8, true, x, y, f64raw(wantF64(t, "f_"+name))}
			c.run(t)
			checkFlags(t, c, wantInt(t, "f_"+name+"_flags")[0])
		})
	}
	for _, name := range loopCmpNames {
		t.Run(name, func(t *testing.T) {
			c := loopCase{cmp[name], 8, 1, false, x, y, boolRaw(t, "f_"+name)}
			c.run(t)
			checkFlags(t, c, wantInt(t, "f_"+name+"_flags")[0])
		})
	}
}

// checkFlags runs the contiguous case inside a floating-point status bracket
// and compares the flags with those NumPy reports for the same operation.
func checkFlags(t *testing.T, c loopCase, want int64) {
	t.Helper()
	if !fpstatus.Supported {
		t.Log("no floating-point status on this platform")
		return
	}
	n := len(c.x)
	a, b, o := strided(c.x, c.esize, c.esize), strided(c.y, c.esize, c.esize), strided(make([]uint64, n), c.osize, c.osize)
	var bar fpstatus.Barrier
	fpstatus.ClearFloatstatusBarrier(&bar)
	c.loop(nil, []dataptr{a, b, o}, []npy_intp{n}, []npy_intp{c.esize, c.esize, c.osize}, nil)
	got := fpstatus.GetFloatstatusBarrier(&bar)
	if int64(got) != want {
		t.Errorf("floating-point status: got %d, want %d", got, want)
	}
}

func TestLoopLONG(t *testing.T) {
	x, y := i64raw(wantInt(t, "l_x")), i64raw(wantInt(t, "l_y"))
	loops := map[string]PyUFuncGenericFunction{
		"add": LONG_add, "subtract": LONG_subtract, "multiply": LONG_multiply,
		"equal": LONG_equal, "not_equal": LONG_not_equal, "less": LONG_less,
		"less_equal": LONG_less_equal, "greater": LONG_greater, "greater_equal": LONG_greater_equal,
	}
	for _, name := range []string{"add", "subtract", "multiply"} {
		t.Run(name, func(t *testing.T) {
			loopCase{loops[name], 8, 8, false, x, y, i64raw(wantInt(t, "l_"+name))}.run(t)
			// reduce over x: io = x[0], the loop over x[1:]
			want := wantInt(t, "l_"+name+"_reduce")[0]
			for _, stride := range []npy_intp{8, 16} {
				io := strided(x[:1], 8, 8)
				in := strided(x[1:], 8, stride)
				loops[name](nil, []dataptr{io, in, io}, []npy_intp{len(x) - 1}, []npy_intp{0, stride, 0}, nil)
				if got := *(*int64)(io.raw()); got != want {
					t.Errorf("reduce, stride %d: got %d, want %d", stride, got, want)
				}
			}
		})
	}
	for _, name := range loopCmpNames {
		t.Run(name, func(t *testing.T) {
			loopCase{loops[name], 8, 1, false, x, y, boolRaw(t, "l_"+name)}.run(t)
		})
	}
}

func TestLoopBOOL(t *testing.T) {
	x, y := boolRaw(t, "b_x"), boolRaw(t, "b_y")
	loops := map[string]PyUFuncGenericFunction{
		"add": BOOL_logical_or, "multiply": BOOL_logical_and,
		"equal": BOOL_equal, "not_equal": BOOL_not_equal, "less": BOOL_less,
		"less_equal": BOOL_less_equal, "greater": BOOL_greater, "greater_equal": BOOL_greater_equal,
	}
	for _, name := range append([]string{"add", "multiply"}, loopCmpNames...) {
		t.Run(name, func(t *testing.T) {
			loopCase{loops[name], 1, 1, false, x, y, boolRaw(t, "b_"+name)}.run(t)
		})
	}
	// The inputs of gen_loops_expected.py's bool reductions.
	arrs := [][]uint64{{0, 0, 0}, {0, 2, 0}, {1, 1, 1}, {1, 0, 1}, append(make([]uint64, 5000), 3), nil}
	for range 4097 {
		arrs[5] = append(arrs[5], 1)
	}
	for k, arr := range arrs {
		for _, red := range []struct {
			name string
			loop PyUFuncGenericFunction
		}{{"b_or_reduce_", BOOL_logical_or}, {"b_and_reduce_", BOOL_logical_and}} {
			want := uint64(wantInt(t, fmt.Sprint(red.name, k))[0])
			// stride 1 takes the memchr/memcmp branch, stride 3 the loop
			for _, stride := range []npy_intp{1, 3} {
				io := strided(arr[:1], 1, 1)
				in := strided(arr[1:], 1, stride)
				red.loop(nil, []dataptr{io, in, io}, []npy_intp{len(arr) - 1}, []npy_intp{0, stride, 0}, nil)
				if got := getRaw(io, 1); got != want {
					t.Errorf("%s%d, stride %d: got %d, want %d", red.name, k, stride, got, want)
				}
			}
		}
	}
}

var pairwiseSizes = []int{1, 2, 7, 8, 9, 15, 16, 17, 127, 128, 129, 255, 256, 257, 1000, 4097, 8192, 100001}

// pwInput is gen_loops_expected.py's pw_input: x[i] = sqrt(i*0.1 + 0.5),
// negated where i % 3 == 0 (only correctly rounded operations, so the bits
// are NumPy's; checked against loops.expected up to n = 1000).
func pwInput(n int) []float64 {
	x := make([]float64, n)
	for i := range x {
		x[i] = math.Sqrt(float64(float64(i)*0.1) + 0.5)
		if i%3 == 0 {
			x[i] *= -1.0
		}
	}
	return x
}

// reduceF64 runs loop as a reduce: io = init, the loop over in with stride.
func reduceF64(loop PyUFuncGenericFunction, init float64, in []float64, stride npy_intp) float64 {
	io := strided(f64raw([]float64{init}), 8, 8)
	var ip dataptr
	if len(in) > 0 {
		ip = strided(f64raw(in), 8, stride)
	} else {
		ip = strided(f64raw([]float64{0}), 8, 8)
	}
	loop(nil, []dataptr{io, ip, io}, []npy_intp{len(in)}, []npy_intp{0, stride, 0}, nil)
	return *(*float64)(io.raw())
}

func sameF64(a, b float64) bool { return math.Float64bits(a) == math.Float64bits(b) }

func TestPairwiseLoopReduce(t *testing.T) {
	for _, n := range pairwiseSizes {
		x := pwInput(n)
		if n <= 1000 {
			for i, w := range wantF64(t, fmt.Sprint("pw_input_", n)) {
				if !sameF64(x[i], w) {
					t.Fatalf("pw_input_%d[%d]: %x, NumPy %x", n, i, x[i], w)
				}
			}
		}
		chk := func(name string, got float64) {
			t.Helper()
			if w := wantF64(t, fmt.Sprint(name, "_", n))[0]; !sameF64(got, w) {
				t.Errorf("%s_%d: got %x, want %x", name, n, got, w)
			}
		}
		// np.add.reduce(x): the identity 0.0 is the initial value
		chk("add_reduce", reduceF64(DOUBLE_add, 0.0, x, 8))
		// np.add.reduce(x[1:], initial=x[0])
		chk("add_reduce_initial", reduceF64(DOUBLE_add, x[0], x[1:], 8))
		// np.add.reduce(x[::3]), through a stride of 24
		x3 := make([]float64, 0, n/3+1)
		for i := 0; i < n; i += 3 {
			x3 = append(x3, x[i])
		}
		chk("add_reduce_stride3", reduceF64(DOUBLE_add, 0.0, x3, 24))
		chk("subtract_reduce", reduceF64(DOUBLE_subtract, x[0], x[1:], 8))
		chk("subtract_reduce", reduceF64(DOUBLE_subtract, x[0], x[1:], 16))
		k := min(n, 300)
		chk("multiply_reduce", reduceF64(DOUBLE_multiply, x[0], x[1:k], 8))
		chk("divide_reduce", reduceF64(DOUBLE_divide, x[0], x[1:k], 8))
		chk("divide_reduce", reduceF64(DOUBLE_divide, x[0], x[1:k], 24))
	}
}

func benchLoopData(n int) (a, b, o dataptr) {
	x := pwInput(n)
	return strided(f64raw(x), 8, 8), strided(f64raw(x), 8, 8), strided(make([]uint64, n), 8, 8)
}

func BenchmarkLoopDOUBLE_add(b *testing.B) {
	for _, n := range []int{1000, 100000} {
		b.Run(strconv.Itoa(n), func(b *testing.B) {
			a, c, o := benchLoopData(n)
			args, dims, steps := []dataptr{a, c, o}, []npy_intp{n}, []npy_intp{8, 8, 8}
			for b.Loop() {
				DOUBLE_add(nil, args, dims, steps, nil)
			}
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N)/float64(n), "ns/elem")
		})
	}
}

func BenchmarkPairwiseLoopReduce(b *testing.B) {
	for _, n := range []int{1000, 100000} {
		b.Run(strconv.Itoa(n), func(b *testing.B) {
			a, _, _ := benchLoopData(n)
			io := strided([]uint64{0}, 8, 8)
			args, dims, steps := []dataptr{io, a, io}, []npy_intp{n}, []npy_intp{0, 8, 0}
			for b.Loop() {
				*(*float64)(io.raw()) = 0
				DOUBLE_add(nil, args, dims, steps, nil)
			}
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N)/float64(n), "ns/elem")
		})
	}
}
