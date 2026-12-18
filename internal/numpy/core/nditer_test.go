package core

import (
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/vm"
)

// The flags of np.nditer by name (nditer_pywrap.c).
var nditerGlobalFlags = map[string]uint32{
	"buffered":        NPY_ITER_BUFFERED,
	"c_index":         NPY_ITER_C_INDEX,
	"copy_if_overlap": NPY_ITER_COPY_IF_OVERLAP,
	"common_dtype":    NPY_ITER_COMMON_DTYPE,
	"delay_bufalloc":  NPY_ITER_DELAY_BUFALLOC,
	"external_loop":   NPY_ITER_EXTERNAL_LOOP,
	"f_index":         NPY_ITER_F_INDEX,
	"grow_inner":      NPY_ITER_GROWINNER,
	"growinner":       NPY_ITER_GROWINNER,
	"multi_index":     NPY_ITER_MULTI_INDEX,
	"ranged":          NPY_ITER_RANGED,
	"refs_ok":         NPY_ITER_REFS_OK,
	"reduce_ok":       NPY_ITER_REDUCE_OK,
	"zerosize_ok":     NPY_ITER_ZEROSIZE_OK,
}

var nditerOpFlags = map[string]uint32{
	"aligned":                    NPY_ITER_ALIGNED,
	"allocate":                   NPY_ITER_ALLOCATE,
	"arraymask":                  NPY_ITER_ARRAYMASK,
	"copy":                       NPY_ITER_COPY,
	"contig":                     NPY_ITER_CONTIG,
	"nbo":                        NPY_ITER_NBO,
	"no_subtype":                 NPY_ITER_NO_SUBTYPE,
	"no_broadcast":               NPY_ITER_NO_BROADCAST,
	"overlap_assume_elementwise": NPY_ITER_OVERLAP_ASSUME_ELEMENTWISE,
	"readonly":                   NPY_ITER_READONLY,
	"readwrite":                  NPY_ITER_READWRITE,
	"updateifcopy":               NPY_ITER_UPDATEIFCOPY,
	"virtual":                    NPY_ITER_VIRTUAL,
	"writeonly":                  NPY_ITER_WRITEONLY,
	"writemasked":                NPY_ITER_WRITEMASKED,
}

// nditerTup formats ints as the oracle script's tup does.
func nditerTup(v []npy_intp) string {
	s := make([]string, len(v))
	for i, x := range v {
		s[i] = strconv.Itoa(x)
	}
	return "(" + strings.Join(s, ",") + ")"
}

// nditerCase is a case of testdata/nditer_cases.py converted to the
// arguments of NpyIter_AdvancedNew.
type nditerCase struct {
	name       string
	ops        []*PyArrayObject
	flags      uint32
	opFlags    []uint32
	dtypes     []*PyArray_Descr
	oaNdim     int
	opAxes     [][]int
	itershape  []npy_intp
	buffersize npy_intp
}

func nditerStrings(t *testing.T, ts *vm.ThreadState, v vm.Value) []string {
	var out []string
	n := vm.PySequence_Size(ts, v)
	for i := 0; i < n; i++ {
		item := vm.PySequence_GetItem(ts, v, i)
		out = append(out, vm.PyUnicode_AsUTF8(vm.ObjectOf[vm.StrObject](item)))
	}
	return out
}

func nditerInts(ts *vm.ThreadState, v vm.Value) []int {
	var out []int
	n := vm.PySequence_Size(ts, v)
	for i := 0; i < n; i++ {
		out = append(out, int(vm.PyLong_AsLong(ts, vm.PySequence_GetItem(ts, v, i))))
	}
	return out
}

func nditerConvert(t *testing.T, ts *vm.ThreadState, c vm.Value) nditerCase {
	item := func(v vm.Value, i int) vm.Value { return vm.PySequence_GetItem(ts, v, i) }
	isNone := func(v vm.Value) bool { return vm.Is(v, vm.Py_None) }
	var nc nditerCase
	nc.name = vm.PyUnicode_AsUTF8(vm.ObjectOf[vm.StrObject](item(c, 0)))
	ops := item(c, 1)
	nop := vm.PySequence_Size(ts, ops)
	for i := 0; i < nop; i++ {
		o := item(ops, i)
		if isNone(o) {
			nc.ops = append(nc.ops, nil)
		} else {
			nc.ops = append(nc.ops, asArray(o))
		}
	}
	for _, f := range nditerStrings(t, ts, item(c, 2)) {
		fl, ok := nditerGlobalFlags[f]
		if !ok {
			t.Fatalf("%s: unknown flag %q", nc.name, f)
		}
		nc.flags |= fl
	}
	opFlags := item(c, 3)
	for i := 0; i < nop; i++ {
		var fl uint32
		for _, f := range nditerStrings(t, ts, item(opFlags, i)) {
			x, ok := nditerOpFlags[f]
			if !ok {
				t.Fatalf("%s: unknown op flag %q", nc.name, f)
			}
			fl |= x
		}
		nc.opFlags = append(nc.opFlags, fl)
	}
	if dts := item(c, 4); !isNone(dts) {
		for i := 0; i < nop; i++ {
			d := item(dts, i)
			if isNone(d) {
				nc.dtypes = append(nc.dtypes, nil)
			} else {
				nc.dtypes = append(nc.dtypes, asDescr(d))
			}
		}
	}
	nc.oaNdim = -1
	if axes := item(c, 5); !isNone(axes) {
		nc.opAxes = make([][]int, nop)
		for i := 0; i < nop; i++ {
			a := item(axes, i)
			if !isNone(a) {
				nc.opAxes[i] = nditerInts(ts, a)
				nc.oaNdim = len(nc.opAxes[i])
			}
		}
	}
	if shape := item(c, 6); !isNone(shape) {
		for _, x := range nditerInts(ts, shape) {
			nc.itershape = append(nc.itershape, x)
		}
	}
	nc.buffersize = int(vm.PyLong_AsLong(ts, item(c, 7)))
	return nc
}

// nditerItems returns the n items of itemsize bytes at p, stride apart.
func nditerItems(p dataptr, n, stride, itemsize npy_intp) []byte {
	var b []byte
	for k := 0; k < n; k++ {
		b = append(b, p.add(k*stride).bytes(itemsize)...)
	}
	return b
}

// nditerCBytes returns the bytes of a in C order (ndarray.tobytes).
func nditerCBytes(a *PyArrayObject) []byte {
	nd := PyArray_NDIM(a)
	dims, strides := PyArray_DIMS(a), PyArray_STRIDES(a)
	itemsize := PyArray_ITEMSIZE(a)
	if PyArray_SIZE(a) == 0 {
		return nil
	}
	var b []byte
	idx := make([]npy_intp, nd)
	for {
		off := npy_intp(0)
		for d := 0; d < nd; d++ {
			off += idx[d] * strides[d]
		}
		b = append(b, PyArray_DATA(a).add(off).bytes(itemsize)...)
		d := nd - 1
		for ; d >= 0; d-- {
			if idx[d]++; idx[d] < dims[d] {
				break
			}
			idx[d] = 0
		}
		if d < 0 {
			return b
		}
	}
}

// nditerWrite writes item k of the inner loop at p as the oracle script
// does: a read-write operand gets the item plus one, a write-only one the
// value 1000*step + k (converted to the dtype as NumPy's assignment does).
func nditerWrite(p dataptr, descr *PyArray_Descr, readwrite bool, step, k npy_intp) {
	ptr := p.raw()
	switch descr.TypeNum {
	case NPY_BOOL:
		if readwrite || 1000*step+k != 0 {
			*(*uint8)(ptr) = 1
		} else {
			*(*uint8)(ptr) = 0
		}
	case NPY_LONG:
		if readwrite {
			*(*int64)(ptr) += 1
		} else {
			*(*int64)(ptr) = int64(1000*step + k)
		}
	case NPY_DOUBLE:
		if readwrite {
			*(*float64)(ptr) += 1
		} else {
			*(*float64)(ptr) = float64(1000*step + k)
		}
	default:
		panic("nditerWrite: dtype")
	}
}

// nditerRun runs a case as np.nditer of the oracle script does and
// returns its lines.
func nditerRun(t *testing.T, ts *vm.ThreadState, c nditerCase) []string {
	out := []string{"case " + c.name}
	nop := len(c.ops)
	iter := NpyIter_AdvancedNew(ts, nop, c.ops, c.flags, NPY_KEEPORDER, NPY_SAFE_CASTING,
		c.opFlags, c.dtypes, c.oaNdim, c.opAxes, c.itershape, c.buffersize)
	if iter == nil {
		exc := vm.PyErr_GetRaisedException(ts)
		msg := vm.PyUnicode_AsUTF8(vm.ObjectOf[vm.StrObject](vm.PyObject_Str(ts, exc)))
		if vm.Py_TYPE(exc).TpName == "NotImplementedError" &&
			strings.Contains(msg, "npyiter_check_casting") {
			return append(out, "needs a cast")
		}
		if vm.Py_TYPE(exc).TpName == "NotImplementedError" &&
			strings.Contains(msg, "npyiter_allocate_arrays (a temporary copy") {
			return append(out, "needs a copy")
		}
		return append(out, fmt.Sprintf("error %s: %s", vm.Py_TYPE(exc).TpName, msg))
	}
	defer func() {
		if NpyIter_Deallocate(ts, iter) != NPY_SUCCEED {
			t.Errorf("%s: NpyIter_Deallocate failed", c.name)
		}
	}()
	reads := make([]bool, nop)
	writes := make([]bool, nop)
	for i, f := range c.opFlags {
		reads[i] = f&(NPY_ITER_READONLY|NPY_ITER_READWRITE) != 0
		writes[i] = f&(NPY_ITER_WRITEONLY|NPY_ITER_READWRITE) != 0
	}
	operands := NpyIter_GetOperandArray(iter)
	if c.flags&NPY_ITER_DELAY_BUFALLOC != 0 {
		// An allocated operand that is read starts as zeros, which
		// PyArray_NewFromDescr already gives (the oracle script sets them).
		for i := range operands {
			if c.ops[i] == nil && reads[i] {
				for k := range PyArray_DATA(operands[i]).buf.b {
					PyArray_DATA(operands[i]).buf.b[k] = 0
				}
			}
		}
		if NpyIter_Reset(ts, iter, nil) != NPY_SUCCEED {
			t.Fatalf("%s: NpyIter_Reset failed", c.name)
		}
	}
	out = append(out, fmt.Sprintf("ndim %d itersize %d", NpyIter_GetNDim(iter), NpyIter_GetIterSize(iter)))
	for i, o := range operands {
		str := vm.PyObject_GetAttrString(ts, descrValue(PyArray_DESCR(o)), "str")
		out = append(out, fmt.Sprintf("op %d %s %s %s", i, vm.PyUnicode_AsUTF8(vm.ObjectOf[vm.StrObject](str)),
			nditerTup(PyArray_DIMS(o)), nditerTup(PyArray_STRIDES(o))))
	}
	if NpyIter_GetIterSize(iter) != 0 {
		nditerSteps(t, ts, c, iter, operands, reads, writes, &out)
	}
	for i, o := range operands {
		if writes[i] {
			out = append(out, fmt.Sprintf("final %d %d", i, crc32.ChecksumIEEE(nditerCBytes(o))))
		}
	}
	return out
}

// nditerSteps runs the external loop of a case.
func nditerSteps(t *testing.T, ts *vm.ThreadState, c nditerCase, iter *NpyIter,
	operands []*PyArrayObject, reads, writes []bool, out *[]string) {
	nop := len(c.ops)
	iternext := NpyIter_GetIterNext(ts, iter, nil)
	if iternext == nil {
		t.Fatalf("%s: NpyIter_GetIterNext failed", c.name)
	}
	dataptrs := NpyIter_GetDataPtrArray(iter)
	strides := NpyIter_GetInnerStrideArray(iter)
	countptr := NpyIter_GetInnerLoopSizePtr(iter)
	fixed := make([]npy_intp, nop)
	NpyIter_GetInnerFixedStrideArray(iter, fixed)
	// For a reduction (operand 0 allocated and read-write) that is not
	// buffered, NpyIter_IsFirstVisit must say whether the output elements of
	// the inner loop are seen for the first time.
	reduction := c.opFlags[0]&(NPY_ITER_READWRITE|NPY_ITER_ALLOCATE) == NPY_ITER_READWRITE|NPY_ITER_ALLOCATE
	seen := map[npy_intp]bool{}
	for step := npy_intp(0); ; step++ {
		size := *countptr
		offs := make([]string, nop)
		crcs := make([]string, nop)
		for i := 0; i < nop; i++ {
			if dataptrs[i].buf == PyArray_DATA(operands[i]).buf {
				offs[i] = strconv.Itoa(int(dataptrs[i].addr() - PyArray_DATA(operands[i]).addr()))
			} else {
				offs[i] = "buf"
			}
			if strides[i] != fixed[i] {
				t.Errorf("%s: inner stride %d changed from %d to %d", c.name, i, fixed[i], strides[i])
			}
			crcs[i] = "-"
			if reads[i] {
				items := nditerItems(dataptrs[i], size, strides[i], PyArray_ITEMSIZE(operands[i]))
				crcs[i] = strconv.Itoa(int(crc32.ChecksumIEEE(items)))
			}
		}
		*out = append(*out, fmt.Sprintf("%d %s (%s) (%s)", size, nditerTup(strides[:nop]),
			strings.Join(offs, ","), strings.Join(crcs, ",")))
		if reduction && offs[0] != "buf" {
			off0 := npy_intp(dataptrs[0].addr() - PyArray_DATA(operands[0]).addr())
			if first := NpyIter_IsFirstVisit(iter, 0); first == seen[off0] {
				t.Errorf("%s: NpyIter_IsFirstVisit is %v at output offset %d", c.name, first, off0)
			}
			for k := 0; k < size; k++ {
				seen[off0+k*strides[0]] = true
			}
		}
		for i := 0; i < nop; i++ {
			if !writes[i] {
				continue
			}
			for k := 0; k < size; k++ {
				nditerWrite(dataptrs[i].add(k*strides[i]), PyArray_DESCR(operands[i]), reads[i], step, k)
			}
		}
		if iternext(ts, iter) == 0 {
			break
		}
	}
	if vm.PyErr_Occurred(ts) != nil {
		t.Errorf("%s: iternext raised: %v", c.name, vm.PyErr_GetRaisedException(ts))
	}
}

// TestNditer runs the cases of testdata/nditer_cases.py with
// NpyIter_AdvancedNew and compares the inner loops (size, strides, data
// pointer offsets or "buf", and the CRC-32 of the items read) and the
// written operands with what np.nditer yields under NumPy
// (testdata/nditer_cases.expected, from ../tools/gen_nditer_expected.py).
func TestNditer(t *testing.T) {
	src, err := filepath.Abs("../../../third_party/numpy-src")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(src, "numpy", "_core", "_exceptions.py")); err != nil {
		t.Skipf("NumPy's sources are not in %s: %v", src, err)
	}
	cases, err := os.ReadFile(filepath.Join("testdata", "nditer_cases.py"))
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("testdata", "nditer_cases.expected"))
	if err != nil {
		t.Fatal(err)
	}
	prelude := fmt.Sprintf(`import sys, types
_np = types.ModuleType('numpy'); _np.__path__ = [%[1]s + '/numpy']; sys.modules['numpy'] = _np
_core = types.ModuleType('numpy._core'); _core.__path__ = [%[1]s + '/numpy/_core']
sys.modules['numpy._core'] = _core; _np._core = _core
import numpy._core._multiarray_umath as mu
del sys, types, _np, _core
`, strconv.Quote(src))

	var output strings.Builder
	var config vm.PyConfig
	vm.PyConfig_InitIsolatedConfig(&config)
	config.Stdin = strings.NewReader("")
	config.Stdout = &output
	config.Stderr = &output
	config.WriteBytecode = 0
	ts, status := vm.Py_InitializeFromConfig(&config)
	if vm.PyStatus_Exception(status) {
		t.Fatalf("start-up: %s: %s", status.Func, status.ErrMsg)
	}
	defer vm.Py_FinalizeEx(ts)
	if vm.PyRun_SimpleStringFlags(ts, []byte(prelude+string(cases)), nil) != 0 {
		t.Fatalf("the cases raised:\n%s", output.String())
	}
	main := vm.PyModule_GetDict(ts, vm.PyImport_AddModule(ts, "__main__"))
	list := vm.PyDict_GetItemString(ts, main, "CASES")
	var got []string
	n := vm.PySequence_Size(ts, list)
	for i := 0; i < n; i++ {
		c := nditerConvert(t, ts, vm.PySequence_GetItem(ts, list, i))
		got = append(got, nditerRun(t, ts, c)...)
	}
	wantLines := strings.Split(strings.TrimSuffix(string(want), "\n"), "\n")
	bad := 0
	for i := 0; i < len(got) || i < len(wantLines); i++ {
		var g, w string
		if i < len(got) {
			g = got[i]
		}
		if i < len(wantLines) {
			w = wantLines[i]
		}
		if g != w {
			t.Errorf("line %d:\n got: %s\nwant: %s", i+1, g, w)
			if bad++; bad > 30 {
				t.Fatal("too many differences")
			}
		}
	}
}
