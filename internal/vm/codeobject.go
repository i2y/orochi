// Translates parts of Objects/codeobject.c and Include/cpython/code.h of
// CPython 3.15.3: code objects; and the constant cache of Python/compile.c
// (const_cache_insert, _PyCompile_ConstCacheMergeOne) with the merging of
// Python/assemble.c's makecode, which orochi applies where it makes the
// objects of the compiler's code (_PyCode_FromBytecode).
//
// orochi: a code object holds orochi's register bytecode
// (internal/bytecode), not CPython's. co_code, co_linetable and
// co_exceptiontable are made from it when a program asks for them, in
// CPython's code units (codeunits.go). marshal writes orochi's instructions
// (marshal_code.go).

package vm

import (
	"math"
	"slices"
	"sync/atomic"
	"unsafe"

	"github.com/i2y/orochi/internal/bytecode"
)

// Masks for co_flags.
const (
	CO_OPTIMIZED               = 0x0001
	CO_NEWLOCALS               = 0x0002
	CO_VARARGS                 = 0x0004
	CO_VARKEYWORDS             = 0x0008
	CO_NESTED                  = 0x0010
	CO_GENERATOR               = 0x0020
	CO_COROUTINE               = 0x0080
	CO_ITERABLE_COROUTINE      = 0x0100
	CO_ASYNC_GENERATOR         = 0x0200
	CO_FUTURE_DIVISION         = 0x20000
	CO_FUTURE_ABSOLUTE_IMPORT  = 0x40000
	CO_FUTURE_WITH_STATEMENT   = 0x80000
	CO_FUTURE_PRINT_FUNCTION   = 0x100000
	CO_FUTURE_UNICODE_LITERALS = 0x200000
	CO_FUTURE_BARRY_AS_BDFL    = 0x400000
	CO_FUTURE_GENERATOR_STOP   = 0x800000
	CO_FUTURE_ANNOTATIONS      = 0x1000000
	CO_NO_MONITORING_EVENTS    = 0x2000000
	CO_HAS_DOCSTRING           = 0x4000000
	CO_METHOD                  = 0x8000000
)

// The kinds of the variables of co_localsplusnames.
const (
	CO_FAST_ARG_POS = 0x02 // pos-only, pos-or-kw, varargs
	CO_FAST_ARG_KW  = 0x04 // kw-only, pos-or-kw, varkwargs
	CO_FAST_ARG_VAR = 0x08 // varargs, varkwargs
	CO_FAST_ARG     = CO_FAST_ARG_POS | CO_FAST_ARG_KW | CO_FAST_ARG_VAR
	CO_FAST_HIDDEN  = 0x10
	CO_FAST_LOCAL   = 0x20
	CO_FAST_CELL    = 0x40
	CO_FAST_FREE    = 0x80
)

// PyCodeObject is a code object.
type PyCodeObject struct {
	Object

	// What a call, the instructions of the frame and the return to it read
	// comes first, so that it is on one or two lines of the data cache.

	// code holds the instructions. coInline is the first of the coInlineCount
	// inline caches of those that have one (Instr.Cache; DESIGN.md).
	// It is nil until a frame first runs the code (codeReady), which
	// specializes the instructions then, and after the caches were dropped
	// (codecaches.go).
	code []bytecode.Instr
	// coExactArgs is the number of arguments of a positional call that has
	// nothing to do but to bind each of them to a parameter of its own, in the
	// interpreter: coArgcount for a coSimpleCall, and -1 for other code and
	// while calls enter the compiled function of the code (aotHasEntry). It is
	// all that OpCallPySimple asks of a callee. The thread that holds the GIL
	// writes it (setExactArgs), as it writes the instructions: no two
	// interpreters share a code object.
	coExactArgs int32
	// coEntry is the index of the instruction that a call of a function that
	// makes no generator goes on at when no work is pending: the one after the
	// NOP that has the position of RESUME, which does nothing.
	coEntry uint8
	// coSimpleCall is whether a positional call can bind its arguments
	// directly: not a generator or variadic function, keyword-only-free,
	// optimized, and without cell or free variables. The properties are
	// immutable, so the eval loop need not re-test each one per call.
	coSimpleCall bool
	// coAOTEntry says whether calls of the code use the entry of its compiled
	// function: aotEntryOn, aotEntryTimed or aotEntryOff (aot_use.go).
	coAOTEntry uint8
	// coFirsttraceable is the index of the instruction that a frame of the
	// code starts at (_co_firsttraceable, bytecode.FirstTraceable).
	coFirsttraceable uint8
	coFramesize      int
	coNlocalsplus    int
	coInline         *inlineCache
	// consts are the constants that the specialized instructions load by
	// their index: those of coConsts, followed by the small ints and the
	// common constants that combined forms of the instructions read
	// (bytecode.PoolConst). They are set when co is quickened.
	consts []Value
	// coNamesAt points to the names of co_names, coNnames of them, and then of the
	// coNlocalsplus variables, or is nil when there are none (allNames).
	coNamesAt        **StrObject
	coArgcount       int
	coKwonlyargcount int32
	coNfreevars      int32
	coFlags          int32
	coNnames         int32

	// The rest is not read by an ordinary call.

	coPosonlyargcount int32
	coFirstlineno     int32
	coNcellvars       int32
	coVersion         uint32
	coInlineCount     int32

	// coGenFinalize says whether closing a generator of this code, when
	// it is collected suspended, can do anything but free it: 0 is not
	// known yet, 1 no, 2 yes (finalize.go: codeGenFinalizable).
	coGenFinalize atomic.Uint32

	// coRawLinetable is whether linetableData is, in CPython's format, the
	// line table that code() or code.replace() was given, which the positions
	// alone would not give back (linetable.go).
	coRawLinetable bool

	// coQuickened is whether the instructions are specialized, which they stay
	// when the caches are dropped, coCacheDrops counts that (for the body of a
	// module or a class it is bodyNotRun, bodyLent or bodyRun), and coRunning
	// marks the code of the running frames meanwhile (codecaches.go).
	coQuickened  bool
	coRunning    bool
	coCacheDrops uint8

	coConsts *TupleObject
	// coKindsAt points to the coNlocalsplus bytes of co_localspluskinds
	// (kinds).
	coKindsAt  *byte
	coFilename *StrObject
	coName     *StrObject
	coQualname *StrObject

	// coInstrsAt and coInstrsLen are the encoding of the instructions
	// (marshal_code.go), instrsData, of which the code object that marshal
	// read from the executable or from a file of bytecode, or that the
	// compiler made for a constant of another one, decodes them when a frame
	// first runs it: code is nil until then. Most of what an import loads
	// never runs. It is empty for other code objects, and does not change.
	//
	// coLinetableAt and coLinetableLen are that of the positions, relative to
	// coFirstlineno, linetableData, for a code object that has not decoded
	// them from the start (positions).
	coInstrsAt     *byte
	coLinetableAt  *byte
	coInstrsLen    uint32
	coLinetableLen uint32

	// orochi: coLazy is what the code object computes of itself when it is
	// needed: the decoded positions, the per-instruction register liveness,
	// which the export conflict scan reads (frame_liveness.go), and CPython's
	// code units (codeunits.go). It is behind a pointer that stays nil until
	// then. Threads race to publish it, and the scan of one thread reads
	// another thread's code objects while that thread may be making its own.
	coLazy atomic.Pointer[codeLazy]

	// codeStress is the framestress build's state of the code object,
	// which a normal build has no fields of (framestress_off.go).
	codeStress

	// coAOT is the compiled function of the code (orochi's; aot.go), or nil.
	// It is set when the code object is made and does not change.
	coAOT *AOTFunc

	coWeakreflist *weakrefList // to support weakrefs to code objects

	// codeRare are the fields that most code objects never set. Those that
	// have set none of them share noCodeRare: rare() comes before every write.
	*codeRare
}

// codeRare are the fields of a code object that few code objects need.
type codeRare struct {
	coExceptiontable []bytecode.Handler

	// coNamesTuple is the tuple co_names, or nil until a program asks for it
	// (namesTuple).
	coNamesTuple *TupleObject

	// coMonitoring is the PEP 669 instrumentation state of monitoring.go,
	// or nil while the code object has never had a local event set.
	coMonitoring *pyCodeMonitoring

	// coAOTState is what is known of the use of coAOT: that of compiled loops
	// and a compiled start from the time when the code first runs
	// (aot_loop.go).
	coAOTState *aotCodeState
}

// noCodeRare is the codeRare of the code objects that have none. Nothing
// writes it.
var noCodeRare codeRare

// newCodeObject returns a code object without contents.
func newCodeObject() *PyCodeObject {
	return &PyCodeObject{Object: Object{ObType: &PyCode_Type}, codeRare: &noCodeRare}
}

// rare returns the rare fields of co to write to. The caller holds the GIL of
// co's interpreter, or has just made co.
func (co *PyCodeObject) rare() *codeRare {
	if co.codeRare == &noCodeRare {
		co.codeRare = new(codeRare)
	}
	return co.codeRare
}

// kinds returns co_localspluskinds: the kind of each variable of
// localsplusnames. Nothing writes to it.
func (co *PyCodeObject) kinds() []byte {
	if co.coKindsAt == nil {
		return nil
	}
	return unsafe.Slice(co.coKindsAt, co.coNlocalsplus)
}

// kindsObject returns the bytes object co_localspluskinds, as marshal writes
// it: a new one, unless co was made with one of those that exist once.
func (co *PyCodeObject) kindsObject() Value {
	k := unsafe.String(co.coKindsAt, len(co.kinds()))
	if len(k) == 1 && co.coKindsAt != unsafe.StringData(CHARACTER(k[0]).obSval) {
		return valueOf(newBytesObject(k))
	}
	return PyBytes_FromStringAndSize(k)
}

// stacksize returns the number of the temporary registers after the
// localsplus.
func (co *PyCodeObject) stacksize() int { return co.coFramesize - co.coNlocalsplus }

// nlocals returns the number of the local variables of co (co_nlocals).
func (co *PyCodeObject) nlocals() int {
	n, _, _ := get_localsplus_counts(co.kinds())
	return n
}

// instrsData returns the encoding of the instructions of co, or "".
func (co *PyCodeObject) instrsData() string { return unsafe.String(co.coInstrsAt, co.coInstrsLen) }

// setInstrsData sets instrsData.
func (co *PyCodeObject) setInstrsData(data string) {
	co.coInstrsAt, co.coInstrsLen = unsafe.StringData(data), uint32(len(data))
}

// linetableData returns the encoding of the positions of co, or "".
func (co *PyCodeObject) linetableData() string {
	return unsafe.String(co.coLinetableAt, co.coLinetableLen)
}

// setLinetableData sets linetableData.
func (co *PyCodeObject) setLinetableData(data string) {
	co.coLinetableAt, co.coLinetableLen = unsafe.StringData(data), uint32(len(data))
}

// codeLiveIn is the liveness of a code object, computed once under once.
type codeLiveIn struct {
	once  retryOnce
	regs  [][]uint64
	stale []int32 // the output of each instruction (bytecode.LiveInOrWrittenRegisters)
}

// PyCode_Type is the type of code objects.
var PyCode_Type TypeObject

// PyCode_Check reports whether op is a code object.
func PyCode_Check(op Value) bool { return Py_IS_TYPE(op, &PyCode_Type) }

// asCode returns the code object op refers to.
func asCode(op Value) *PyCodeObject { return cast[PyCodeObject](op.O) }

// value returns the Value that refers to co.
func (co *PyCodeObject) value() Value { return valueOf(co) }

// code_repr is repr(code).
func code_repr(ts *ThreadState, op Value) Value {
	co := asCode(op)
	lineno := int(co.coFirstlineno)
	if lineno == 0 {
		lineno = -1
	}
	if co.coFilename != nil && PyUnicode_Check(co.coFilename.value()) {
		return PyUnicode_FromFormat(ts, "<code object %U at %p, file \"%U\", line %d>",
			co.coName, op, co.coFilename, lineno)
	}
	return PyUnicode_FromFormat(ts, "<code object %U at %p, file ???, line %d>", co.coName, op, lineno)
}

// code_richcompare is code == other and code != other.
func code_richcompare(ts *ThreadState, self, other Value, op int) Value {
	var co, cp *PyCodeObject
	var eq int
	var consts1, consts2 Value
	var coGeneric, cpGeneric []bytecode.Instr
	var res Value

	if (op != Py_EQ && op != Py_NE) ||
		!PyCode_Check(self) ||
		!PyCode_Check(other) {
		return Py_NotImplemented
	}

	co = asCode(self)
	cp = asCode(other)

	eq = PyObject_RichCompareBool(ts, co.coName.value(), cp.coName.value(), Py_EQ)
	if eq <= 0 {
		goto unequal
	}
	eq = boolToInt(co.coArgcount == cp.coArgcount)
	if eq == 0 {
		goto unequal
	}
	eq = boolToInt(co.coPosonlyargcount == cp.coPosonlyargcount)
	if eq == 0 {
		goto unequal
	}
	eq = boolToInt(co.coKwonlyargcount == cp.coKwonlyargcount)
	if eq == 0 {
		goto unequal
	}
	eq = boolToInt(co.coFlags == cp.coFlags)
	if eq == 0 {
		goto unequal
	}
	eq = boolToInt(co.coFirstlineno == cp.coFirstlineno)
	if eq == 0 {
		goto unequal
	}
	eq = boolToInt(co.ninstrs() == cp.ninstrs()) // Py_SIZE(co) == Py_SIZE(cp)
	if eq == 0 {
		goto unequal
	}
	// orochi: C compares the code units of the instructions without their
	// specializations and instrumentation (_Py_GetBaseCodeUnit), skipping
	// their inline caches. The load-time forms of orochi's instructions
	// likewise disappear here: their generic inverse is compared whole,
	// operation, flags and operands.
	coGeneric, cpGeneric = genericInstructions(co), genericInstructions(cp)
	for i := range coGeneric {
		if coGeneric[i] != cpGeneric[i] {
			goto unequal
		}
	}

	/* compare constants */
	consts1 = _PyCode_ConstantKey(ts, co.coConsts.value())
	if consts1.IsNULL() {
		return NULL
	}
	consts2 = _PyCode_ConstantKey(ts, cp.coConsts.value())
	if consts2.IsNULL() {
		return NULL
	}
	eq = PyObject_RichCompareBool(ts, consts1, consts2, Py_EQ)
	if eq <= 0 {
		goto unequal
	}

	eq = boolToInt(slices.EqualFunc(co.names(), cp.names(), _PyUnicode_Equal) &&
		slices.EqualFunc(co.localsplusnames(), cp.localsplusnames(), _PyUnicode_Equal))
	if eq <= 0 {
		goto unequal
	}
	// orochi: C compares the bytes of co_linetable and co_exceptiontable;
	// here the positions and the exception tables that they encode, which
	// is the same: their encoding is one-to-one (marshal_code.go), the
	// positions' relative to co_firstlineno, compared above.
	eq = boolToInt(slices.Equal(co.positions(), cp.positions()) &&
		(!co.coRawLinetable && !cp.coRawLinetable || code_linetable(co) == code_linetable(cp)))
	if eq <= 0 {
		goto unequal
	}
	eq = boolToInt(slices.Equal(co.coExceptiontable, cp.coExceptiontable))
	if eq <= 0 {
		goto unequal
	}

	if op == Py_EQ {
		res = Py_True
	} else {
		res = Py_False
	}
	goto done

unequal:
	if eq < 0 {
		return NULL
	}
	if op == Py_NE {
		res = Py_True
	} else {
		res = Py_False
	}

done:
	return res
}

// code_hash is hash(code), which code_richcompare's equal code objects
// share.
func code_hash(ts *ThreadState, self Value) Py_hash_t {
	co := asCode(self)
	// orochi: Py_uhash_t is uint64.
	var uhash uint64 = 20221211
	SCRAMBLE_IN := func(H uint64) {
		uhash ^= H
		uhash *= _PyHASH_MULTIPLIER
	}
	SCRAMBLE_IN_HASH := func(EXPR Value) bool {
		h := PyObject_Hash(ts, EXPR)
		if h == -1 {
			return false
		}
		SCRAMBLE_IN(uint64(h))
		return true
	}

	// orochi: the instructions, the lines and the exception table are hashed
	// as marshal writes them, not as CPython's code units.
	if !SCRAMBLE_IN_HASH(co.coName.value()) ||
		!SCRAMBLE_IN_HASH(co.coConsts.value()) {
		return -1
	}
	// The hashes of the tuples of the names.
	SCRAMBLE_IN(uint64(tuple_hash_strs(co.names())))
	SCRAMBLE_IN(uint64(tuple_hash_strs(co.localsplusnames())))
	if !SCRAMBLE_IN_HASH(marshal_linetable(co)) ||
		co.coRawLinetable && !SCRAMBLE_IN_HASH(PyBytes_FromString(co.linetableData())) ||
		!SCRAMBLE_IN_HASH(marshal_exceptiontable(co)) {
		return -1
	}
	SCRAMBLE_IN(uint64(int64(co.coArgcount)))
	SCRAMBLE_IN(uint64(int64(co.coPosonlyargcount)))
	SCRAMBLE_IN(uint64(int64(co.coKwonlyargcount)))
	SCRAMBLE_IN(uint64(int64(co.coFlags)))
	SCRAMBLE_IN(uint64(int64(co.coFirstlineno)))
	SCRAMBLE_IN(uint64(co.ninstrs())) // Py_SIZE(co)
	// orochi: C scrambles in the operation and the argument of each
	// instruction (see code_richcompare); here the generic inverse's
	// operation, flags and operands.
	for _, in := range genericInstructions(co) {
		SCRAMBLE_IN(uint64(in.Op))
		SCRAMBLE_IN(uint64(in.Flags))
		SCRAMBLE_IN(uint64(int64(in.A)))
		SCRAMBLE_IN(uint64(int64(in.B)))
		SCRAMBLE_IN(uint64(int64(in.C)))
	}
	if Py_hash_t(uhash) == -1 {
		return -2
	}
	return Py_hash_t(uhash)
}

func init() {
	PyCode_Type = TypeObject{
		TpName:        "code",
		TpBasicsize:   208,
		TpItemsize:    2,
		TpRepr:        code_repr,
		TpHash:        code_hash,
		TpGetattro:    PyObject_GenericGetAttr,
		TpFlags:       Py_TPFLAGS_DEFAULT,
		TpDoc:         code_new__doc__,
		TpRichcompare: code_richcompare,
		TpNew:         code_new,
		// offsetof(PyCodeObject, co_weakreflist)
		TpWeaklistoffset: 144,
		TpMembers: []PyMemberDef{
			readonlyIntMember("co_argcount", func(c *PyCodeObject) int { return c.coArgcount }),
			readonlyIntMember("co_posonlyargcount", func(c *PyCodeObject) int { return int(c.coPosonlyargcount) }),
			readonlyIntMember("co_kwonlyargcount", func(c *PyCodeObject) int { return int(c.coKwonlyargcount) }),
			readonlyIntMember("co_stacksize", func(c *PyCodeObject) int { return c.stacksize() }),
			readonlyIntMember("co_flags", func(c *PyCodeObject) int { return int(c.coFlags) }),
			readonlyIntMember("co_nlocals", func(c *PyCodeObject) int { return c.nlocals() }),
			readonlyIntMember("co_firstlineno", func(c *PyCodeObject) int { return int(c.coFirstlineno) }),
			readonlyValueMember("co_consts", func(c *PyCodeObject) Value { return c.coConsts.value() }),
			{Name: "co_names", Get: func(ts *ThreadState, obj Value) Value { return asCode(obj).namesTuple(ts).value() },
				Flags: Py_READONLY, ReadOnly: true},
			readonlyValueMember("co_filename", func(c *PyCodeObject) Value { return c.coFilename.value() }),
			readonlyValueMember("co_name", func(c *PyCodeObject) Value { return c.coName.value() }),
			readonlyValueMember("co_qualname", func(c *PyCodeObject) Value { return c.coQualname.value() }),
			readonlyValueMember("co_linetable", func(c *PyCodeObject) Value { return PyBytes_FromString(code_linetable(c)) }),
			readonlyValueMember("co_exceptiontable", func(c *PyCodeObject) Value { return code_exceptiontable(c) }),
		},
		layout: layoutOfWeak(0, func(c *PyCodeObject) **weakrefList { return &c.coWeakreflist }),
	}
	registerStaticType(&PyCode_Type)
}

// readonlyIntMember returns a read-only member of type Py_T_INT of a T.
func readonlyIntMember[T any](name string, get func(*T) int) PyMemberDef {
	return PyMemberDef{
		Name:     name,
		Get:      func(ts *ThreadState, obj Value) Value { return MakeInt(int64(get(cast[T](obj.O)))) },
		Flags:    Py_READONLY,
		ReadOnly: true,
	}
}

// readonlyValueMember returns a read-only member of type _Py_T_OBJECT of a
// T whose value is never NULL.
func readonlyValueMember[T any](name string, get func(*T) Value) PyMemberDef {
	return PyMemberDef{
		Name:     name,
		Get:      func(ts *ThreadState, obj Value) Value { return get(cast[T](obj.O)) },
		Flags:    Py_READONLY,
		ReadOnly: true,
	}
}

// _PyLocals_GetKind returns the kind of the local variable i.
func _PyLocals_GetKind(kinds []byte, i int) byte { return kinds[i] }

// PyUnstable_Code_GetFirstFree returns the index of the first free
// variable of co in its localsplus.
func PyUnstable_Code_GetFirstFree(co *PyCodeObject) int {
	return co.coNlocalsplus - int(co.coNfreevars)
}

// should_intern_string reports whether the str constant o matches
// [a-zA-Z0-9_]: such constants are interned.
func should_intern_string(o *StrObject) bool {
	if !PyUnicode_IS_ASCII(o) {
		return false
	}
	s := PyUnicode_AsUTF8(o)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return true
}

// get_localsplus_counts counts the locals, cells and free variables of the
// kinds kinds.
func get_localsplus_counts(kinds []byte) (nlocals, ncellvars, nfreevars int) {
	for _, kind := range kinds {
		if kind&CO_FAST_LOCAL != 0 {
			nlocals++
			if kind&CO_FAST_CELL != 0 {
				ncellvars++
			}
		} else if kind&CO_FAST_CELL != 0 {
			ncellvars++
		} else if kind&CO_FAST_FREE != 0 {
			nfreevars++
		}
	}
	return
}

// get_localsplus_names returns the names of the localsplus of co of the
// kind kind.
func get_localsplus_names(co *PyCodeObject, kind byte, num int) Value {
	names := make([]Value, 0, num)
	for i, k := range co.kinds() {
		if k&kind != 0 {
			names = append(names, co.varNameAt(i))
		}
	}
	return tupleFromSlice(names).value()
}

// _PyCode_GetVarnames returns co_varnames.
func _PyCode_GetVarnames(co *PyCodeObject) Value {
	return get_localsplus_names(co, CO_FAST_LOCAL, co.nlocals())
}

// _PyCode_GetCellvars returns co_cellvars.
func _PyCode_GetCellvars(co *PyCodeObject) Value {
	return get_localsplus_names(co, CO_FAST_CELL, int(co.coNcellvars))
}

// _PyCode_GetFreevars returns co_freevars.
func _PyCode_GetFreevars(co *PyCodeObject) Value {
	return get_localsplus_names(co, CO_FAST_FREE, int(co.coNfreevars))
}

// _PyCode_var_counts_t counts the variables of a code object
// (Include/internal/pycore_code.h).
type _PyCode_var_counts_t struct {
	total  int
	locals co_locals_counts
	// numfree counts the nonlocal variables.
	numfree int
	unbound co_unbound_counts
}

// co_locals_counts counts the locals of a code object.
type co_locals_counts struct {
	total int
	args  struct {
		total      int
		numposonly int
		numposorkw int
		numkwonly  int
		varargs    int
		varkwargs  int
	}
	numpure int
	cells   struct {
		total int
		// numargs does not contribute to locals.total.
		numargs   int
		numothers int
	}
	hidden struct {
		total    int
		numpure  int
		numcells int
	}
}

// co_unbound_counts counts the names of a code object that are not
// locals.
type co_unbound_counts struct {
	total   int
	globals struct {
		total      int
		numglobal  int
		numbuiltin int
		numunknown int
	}
	numattrs   int
	numunknown int
}

// identify_unbound_names counts the names that the instructions of co
// load as globals and as attributes, adding them to the sets globalnames
// and attrnames. orochi: CPython's LOAD_GLOBAL is OpLoadGlobal, whose
// name is Names[B], and its LOAD_ATTR, with or without the method flag,
// is OpLoadAttr and OpLoadMethod, whose name is Names[C]; the instructions
// are the generic ones (bytecode.Generalize of what monitoring has not
// changed), as C reads them with _Py_GetBaseCodeUnit.
func identify_unbound_names(ts *ThreadState, co *PyCodeObject,
	globalnames, attrnames Value, globalsns, builtinsns Value,
	counts *co_unbound_counts, p_numdupes *int) int {
	// This function is inspired by inspect.getclosurevars().
	// It would be nicer if we had something similar to co_localspluskinds,
	// but for co_names.
	var unbound co_unbound_counts
	numdupes := 0
	for _, inst := range genericInstructions(co) {
		if inst.Op == bytecode.OpLoadAttr || inst.Op == bytecode.OpLoadMethod {
			name := co.nameAt(int(inst.C))
			if r := PySet_Contains(ts, attrnames, name); r != 0 {
				if r < 0 {
					return -1
				}
				continue
			}
			unbound.total += 1
			unbound.numattrs += 1
			if PySet_Add(ts, attrnames, name) < 0 {
				return -1
			}
			if r := PySet_Contains(ts, globalnames, name); r != 0 {
				if r < 0 {
					return -1
				}
				numdupes += 1
			}
		} else if inst.Op == bytecode.OpLoadGlobal {
			name := co.nameAt(int(inst.B))
			if r := PySet_Contains(ts, globalnames, name); r != 0 {
				if r < 0 {
					return -1
				}
				continue
			}
			unbound.total += 1
			unbound.globals.total += 1
			if r := dictContainsOpt(ts, globalsns, name); r != 0 {
				if r < 0 {
					return -1
				}
				unbound.globals.numglobal += 1
			} else if r := dictContainsOpt(ts, builtinsns, name); r != 0 {
				if r < 0 {
					return -1
				}
				unbound.globals.numbuiltin += 1
			} else {
				unbound.globals.numunknown += 1
			}
			if PySet_Add(ts, globalnames, name) < 0 {
				return -1
			}
			if r := PySet_Contains(ts, attrnames, name); r != 0 {
				if r < 0 {
					return -1
				}
				numdupes += 1
			}
		}
	}
	if counts != nil {
		*counts = unbound
	}
	if p_numdupes != nil {
		*p_numdupes = numdupes
	}
	return 0
}

// dictContainsOpt is C's "ns != NULL && PyDict_Contains(ns, name)": 0
// for a NULL ns.
func dictContainsOpt(ts *ThreadState, ns, name Value) int {
	if ns.IsNULL() {
		return 0
	}
	return PyDict_Contains(ts, ns, name)
}

// _PyCode_GetVarCounts counts the variables of co into counts: the
// locals, cells and free variables from co_localspluskinds, and every
// name of co_names as unbound and unknown (_PyCode_SetUnboundVarCounts
// tells them apart).
func _PyCode_GetVarCounts(co *PyCodeObject, counts *_PyCode_var_counts_t) {
	// Count the locals, cells, and free vars.
	var locals co_locals_counts
	numfree := 0
	for _, kind := range co.kinds() {
		if kind&CO_FAST_FREE != 0 {
			numfree += 1
		} else {
			// Apparently not all non-free vars a CO_FAST_LOCAL.
			locals.total += 1
			if kind&CO_FAST_ARG != 0 {
				locals.args.total += 1
				if kind&CO_FAST_ARG_VAR != 0 {
					if kind&CO_FAST_ARG_POS != 0 {
						locals.args.varargs = 1
					} else {
						locals.args.varkwargs = 1
					}
				} else if kind&CO_FAST_ARG_POS != 0 {
					if kind&CO_FAST_ARG_KW != 0 {
						locals.args.numposorkw += 1
					} else {
						locals.args.numposonly += 1
					}
				} else {
					locals.args.numkwonly += 1
				}
				if kind&CO_FAST_CELL != 0 {
					locals.cells.total += 1
					locals.cells.numargs += 1
				}
				// Args are never hidden currently.
			} else {
				if kind&CO_FAST_CELL != 0 {
					locals.cells.total += 1
					locals.cells.numothers += 1
					if kind&CO_FAST_HIDDEN != 0 {
						locals.hidden.total += 1
						locals.hidden.numcells += 1
					}
				} else {
					locals.numpure += 1
					if kind&CO_FAST_HIDDEN != 0 {
						locals.hidden.total += 1
						locals.hidden.numpure += 1
					}
				}
			}
		}
	}

	// Get the unbound counts.
	numunbound := int(co.coNnames)
	unbound := co_unbound_counts{
		total: numunbound,
		// numglobal and numattrs can be set later
		// with _PyCode_SetUnboundVarCounts().
		numunknown: numunbound,
	}

	// "Return" the result.
	*counts = _PyCode_var_counts_t{
		total:   locals.total + numfree + unbound.total,
		locals:  locals,
		numfree: numfree,
		unbound: unbound,
	}
}

// _PyCode_SetUnboundVarCounts counts the unbound names of co, which
// counts has from _PyCode_GetVarCounts, as globals (found in globalsns,
// in builtinsns, or neither) and attributes. globalnames and attrnames
// are sets that collect the names, or NULL.
func _PyCode_SetUnboundVarCounts(ts *ThreadState, co *PyCodeObject, counts *_PyCode_var_counts_t,
	globalnames, attrnames, globalsns, builtinsns Value) int {
	// Prep the name sets.
	if globalnames.IsNULL() {
		globalnames = PySet_New(ts, NULL)
		if globalnames.IsNULL() {
			return -1
		}
	} else if !PySet_Check(globalnames) {
		PyErr_Format(ts, PyExc_TypeError,
			"expected a set for \"globalnames\", got %R", globalnames)
		return -1
	}
	if attrnames.IsNULL() {
		attrnames = PySet_New(ts, NULL)
		if attrnames.IsNULL() {
			return -1
		}
	} else if !PySet_Check(attrnames) {
		PyErr_Format(ts, PyExc_TypeError,
			"expected a set for \"attrnames\", got %R", attrnames)
		return -1
	}

	// Fill in unbound.globals and unbound.numattrs.
	var unbound co_unbound_counts
	numdupes := 0
	if identify_unbound_names(ts, co, globalnames, attrnames, globalsns, builtinsns,
		&unbound, &numdupes) < 0 {
		return -1
	}
	// There may be a name that is both a global and an attr.
	totalunbound := counts.unbound.total + numdupes
	unbound.numunknown = totalunbound - unbound.total
	unbound.total = totalunbound
	counts.unbound = unbound
	counts.total += numdupes
	return 0
}

// _PyCode_CheckNoInternalState reports whether co has no state of its
// own, storing why not in *p_errmsg. orochi: a code object has no
// co_extra (PyUnstable_Code_SetExtra), the only state that C checks, so
// every code object passes.
func _PyCode_CheckNoInternalState(co *PyCodeObject, p_errmsg *string) bool {
	// We don't worry about co_executors, co_instrumentation,
	// or co_monitoring.  They are essentially ephemeral.
	return true
}

// _PyCode_CheckNoExternalState reports whether co, with the variable
// counts counts, uses no state outside it (closures, globals), storing
// why not in *p_errmsg.
func _PyCode_CheckNoExternalState(co *PyCodeObject, counts *_PyCode_var_counts_t, p_errmsg *string) bool {
	errmsg := ""
	if counts.numfree > 0 { // It's a closure.
		errmsg = "closures not supported"
	} else if counts.unbound.globals.numglobal > 0 {
		errmsg = "globals not supported"
	} else if counts.unbound.globals.numbuiltin > 0 &&
		counts.unbound.globals.numunknown > 0 {
		errmsg = "globals not supported"
	}
	// Otherwise we don't check counts.unbound.globals.numunknown since we can't
	// distinguish beween globals and builtins here.

	if errmsg != "" {
		if p_errmsg != nil {
			*p_errmsg = errmsg
		}
		return false
	}
	return true
}

// _PyCode_VerifyStateless raises ValueError unless co is stateless: no
// closure, and no globals but those of builtinsns (when not NULL).
func _PyCode_VerifyStateless(ts *ThreadState, co *PyCodeObject,
	globalnames, globalsns, builtinsns Value) int {
	var errmsg string
	var counts _PyCode_var_counts_t
	_PyCode_GetVarCounts(co, &counts)
	if _PyCode_SetUnboundVarCounts(ts, co, &counts, globalnames, NULL,
		globalsns, builtinsns) < 0 {
		return -1
	}
	// We may consider relaxing the internal state constraints
	// if it becomes a problem.
	if !_PyCode_CheckNoInternalState(co, &errmsg) {
		PyErr_SetString(ts, PyExc_ValueError, errmsg)
		return -1
	}
	if !builtinsns.IsNULL() {
		// Make sure the next check will fail for globals,
		// even if there aren't any builtins.
		counts.unbound.globals.numbuiltin += 1
	}
	if !_PyCode_CheckNoExternalState(co, &counts, &errmsg) {
		PyErr_SetString(ts, PyExc_ValueError, errmsg)
		return -1
	}
	// Note that we don't check co->co_flags & CO_NESTED for anything here.
	return 0
}

// _PyCode_CheckPureFunction reports whether co is a plain function, not
// a generator or coroutine, storing why not in *p_errmsg.
func _PyCode_CheckPureFunction(co *PyCodeObject, p_errmsg *string) bool {
	errmsg := ""
	if co.coFlags&CO_GENERATOR != 0 {
		errmsg = "generators not supported"
	} else if co.coFlags&CO_COROUTINE != 0 {
		errmsg = "coroutines not supported"
	} else if co.coFlags&CO_ITERABLE_COROUTINE != 0 {
		errmsg = "coroutines not supported"
	} else if co.coFlags&CO_ASYNC_GENERATOR != 0 {
		errmsg = "generators not supported"
	}

	if errmsg != "" {
		if p_errmsg != nil {
			*p_errmsg = errmsg
		}
		return false
	}
	return true
}

/* Here "value" means a non-None value, since a bare return is identical
 * to returning None explicitly.  Likewise a missing return statement
 * at the end of the function is turned into "return None". */
// orochi: C's RETURN_VALUE returns what the instruction before it pushed,
// and it ignores the returns whose instruction before is a
// LOAD_COMMON_CONSTANT of None or a LOAD_CONST of None. orochi's OpReturn
// returns its register A: it ignores the returns whose instruction
// before loads None into that register (OpLoadNone, an OpLoadCommonConstant
// of None or an OpLoadConst of None), when it is a temporary register
// (past the localsplus), as C's value stack is; a local that is set to
// None and then returned is a LOAD_FAST in C. The instructions are the
// generic ones (see identify_unbound_names).
func code_returns_only_none(co *PyCodeObject) bool {
	if !_PyCode_CheckPureFunction(co, nil) {
		return false
	}
	instrs := genericInstructions(co)
	for i, inst := range instrs {
		if inst.Op != bytecode.OpReturn {
			continue
		}
		// Ignore it if it returns None.
		if i > 0 && int(inst.A) >= co.coNlocalsplus {
			prev := instrs[i-1]
			if prev.A == inst.A && (prev.Op == bytecode.OpLoadNone ||
				prev.Op == bytecode.OpLoadCommonConstant && prev.B == CONSTANT_NONE ||
				prev.Op == bytecode.OpLoadConst &&
					Is(PyTuple_GET_ITEM(co.coConsts, int(prev.B)), Py_None)) {
				continue
			}
		}
		return false
	}
	return true
}

// _PyCode_ReturnsOnlyNone reports whether co returns only None (see
// code_returns_only_none). orochi: C's critical section is the GIL.
func _PyCode_ReturnsOnlyNone(co *PyCodeObject) bool {
	return code_returns_only_none(co)
}

// codeConst returns the object of the constant c, merged with the
// constant cache const_cache, or NULL with an exception set.
//
// orochi: CPython's compiler merges each constant with the cache as it
// adds it: codegen's constants with merge_consts_recursive
// (_PyCompile_AddConst), and the tuples and frozensets that the optimizer
// folds from constants that codegen added with _PyCompile_ConstCacheMergeOne
// (add_const of Python/flowgraph.c). orochi's compiler gives its constants
// as values, so each one is merged as its object is made, without
// recursion, after the items of a tuple or frozenset, which the object is
// made of: the objects and the cache are those of either way of CPython's,
// and a frozenset keeps the order its items were added in, as the
// optimizer's do.
func codeConst(ts *ThreadState, c *bytecode.Const, filename *StrObject, const_cache Value) Value {
	var v Value
	switch c.Kind {
	case bytecode.ConstNone:
		v = Py_None
	case bytecode.ConstEllipsis:
		v = Py_Ellipsis
	case bytecode.ConstBool:
		v = PyBool_FromLong(c.Bool)
	case bytecode.ConstInt:
		if c.Big != nil {
			v = PyLong_FromBig(c.Big)
		} else {
			v = MakeInt(c.Int)
		}
	case bytecode.ConstFloat:
		v = MakeFloat(c.Float)
	case bytecode.ConstComplex:
		v = PyComplex_FromDoubles(c.Float, c.Imag)
	case bytecode.ConstStr:
		// _PyCode_New interns some of them (intern_constants). orochi:
		// they are interned as they are made. CPython's interned strs
		// die with their last reference, so a str that no code object
		// keeps is not interned when the next compilation makes it,
		// and the first intern_constants makes the object itself the
		// interned one: nothing is replaced, and a frozenset or tuple
		// that two code objects share stays shared. orochi's table
		// keeps its strs, so a str that an earlier compilation interned
		// would be replaced by that one, and the frozenset of the
		// cache by a new one for each code object that has it: the
		// same source would give code objects with other sharing, and
		// other marshal bytes, each time it is compiled.
		s := unicodeFromString(c.Str)
		if should_intern_string(s) {
			s = PyUnicode_InternMortal(ts, s)
		}
		v = s.value()
	case bytecode.ConstBytes:
		v = PyBytes_FromString(c.Str)
	case bytecode.ConstSlice:
		if len(c.Items) != 3 {
			PyErr_SetString(ts, PyExc_SystemError, "orochi: malformed slice constant")
			return NULL
		}
		var parts [3]Value
		for i := range parts {
			if parts[i] = codeConst(ts, &c.Items[i], filename, const_cache); parts[i].IsNULL() {
				return NULL
			}
		}
		v = PySlice_New(parts[0], parts[1], parts[2])
	case bytecode.ConstTuple, bytecode.ConstFrozenset:
		items := make([]Value, len(c.Items))
		for i := range c.Items {
			if items[i] = codeConst(ts, &c.Items[i], filename, const_cache); items[i].IsNULL() {
				return NULL
			}
		}
		v = tupleFromSlice(items).value()
		if c.Kind == bytecode.ConstFrozenset {
			if v = PyFrozenSet_New(ts, v); v.IsNULL() {
				return NULL
			}
		}
	case bytecode.ConstCode:
		co := makecode(ts, c.Code, filename, const_cache, true)
		if co == nil {
			return NULL
		}
		v = co.value()
	default:
		PyErr_SetString(ts, PyExc_SystemError, "orochi: unknown kind of constant")
		return NULL
	}
	if _PyCompile_ConstCacheMergeOne(ts, const_cache, &v) < 0 {
		return NULL
	}
	return v
}

// codeFirstInstrs is the number of instructions at the start of a code object
// that init_code reads (bytecode.FirstTraceable).
const codeFirstInstrs = 3

// codeReady makes co ready to run, the first time a frame is set up to
// run it: codeQuicken.
func codeReady(ts *ThreadState, co *PyCodeObject) {
	if co.coInline == nil {
		codeQuicken(ts, co)
	}
}

// codeQuicken specializes the instructions of co in place
// (bytecode.Specialize) and makes its inline caches: CPython's
// _PyCode_Quicken, which init_code calls when it makes the code object.
// orochi: it runs when a frame first runs co (codeReady), with the GIL of
// co's interpreter, or before instrumentation changes co's instructions,
// so that code that never runs (most of what the start-up unmarshals)
// costs neither the rewriting nor an inline cache per instruction.
// Code units, marshal and code comparison see the generic instructions
// either way (bytecode.Generalize). It is not inlined: with its body, codeReady
// would not be inlined where frames are set up, and each would call it.
//
//go:noinline
func codeQuicken(ts *ThreadState, co *PyCodeObject) {
	if co.coQuickened {
		co.makeCaches(ts)
		return
	}
	co.coQuickened = true
	co.consts = co.coConsts.ObItem
	var pool []bytecode.PoolConst
	shared := sharedSpecialized(co)
	if made := shared.load(); made != nil {
		co.code, pool, co.coInlineCount = slices.Clone(made.instrs), made.pool, made.ncaches
	} else {
		co.code = co.instructions()
		pool = bytecode.Specialize(co.code, co.coExceptiontable, co.coNlocalsplus, len(co.consts))
		co.coInlineCount = numberCaches(co.code)
		if shared != nil {
			shared.leave(&specializedInstrs{slices.Clone(co.code), pool, co.coInlineCount})
		}
	}
	if len(pool) != 0 {
		consts := make([]Value, len(co.consts), len(co.consts)+len(pool))
		copy(consts, co.consts)
		common := commonConstantValues()
		for _, p := range pool {
			if b, ok := p.Common(); ok {
				consts = append(consts, common[b-CONSTANT_NONE])
			} else {
				consts = append(consts, MakeInt(int64(p)))
			}
		}
		co.consts = consts
	}
	co.makeCaches(ts)
	if co.coAOT != nil {
		aotInstall(co)
	}
	if ts != nil && ts.monitoringActive {
		monitoringFirstRun(ts, co)
	}
}

// instructions returns the instructions of co, which it decodes, without
// keeping them, if no frame has run co yet (instrsData).
func (co *PyCodeObject) instructions() []bytecode.Instr {
	if co.code == nil && co.instrsData() != "" {
		return marshal_decode_code(co.instrsData())
	}
	return co.code
}

// ninstrs returns the number of instructions of co. Any goroutine may call
// it: the encoding of the instructions, unlike code, never changes.
func (co *PyCodeObject) ninstrs() int {
	if co.instrsData() != "" {
		return marshal_count_code(co.instrsData())
	}
	return len(co.code)
}

// codeConstantPool returns what bytecode.Specialize returned for co: the
// constants of co.consts after those of co_consts.
func codeConstantPool(co *PyCodeObject) []bytecode.PoolConst {
	n := len(co.coConsts.ObItem)
	if len(co.consts) <= n {
		return nil
	}
	common := commonConstantValues()
	pool := make([]bytecode.PoolConst, 0, len(co.consts)-n)
	for _, v := range co.consts[n:] {
		if i := slices.IndexFunc(common[:], func(c Value) bool { return Is(c, v) }); i >= 0 {
			pool = append(pool, bytecode.PoolConst(^(CONSTANT_NONE + i)))
		} else {
			pool = append(pool, bytecode.PoolConst(v.smallInt()))
		}
	}
	return pool
}

// genericInstructions returns the generic instructions of co, which the code
// units, marshal and code comparison are made from, without its specializations and
// instrumentation.
func genericInstructions(co *PyCodeObject) []bytecode.Instr {
	instrs := bytecode.Generalize(monitoringBaseInstructions(co), len(co.coConsts.ObItem), codeConstantPool(co))
	for i := range instrs {
		instrs[i].Cache = 0
	}
	return instrs
}

// commonConstantValues returns the values of the common constants from
// CONSTANT_NONE to CONSTANT_MINUS_ONE, in that order. orochi: they are
// objects of the process, as C's are immortal ones.
func commonConstantValues() [bytecode.NumCommonConstantValues]Value {
	return [...]Value{Py_None, unicode_empty.value(), Py_True, Py_False, MakeInt(-1)}
}

// _PyCode_FromBytecode returns the code object of the compiled code c, or
// nil with an exception set: the code object that the compiler makes of
// its code unit and those nested in it (optimize_and_assemble_code_unit,
// with the constant cache of the compilation). filename, when not nil, is
// the filename object to share with the nested code objects (CPython's
// compiler gives them all the same one).
func _PyCode_FromBytecode(ts *ThreadState, c *bytecode.Code, filename *StrObject) *PyCodeObject {
	if filename == nil {
		filename = unicodeFromString(c.Filename)
	}
	return makecode(ts, c, filename, PyDict_New(), false)
}

// makecode returns the code object of the code unit c, or nil with an
// exception set: Python/assemble.c's makecode, which merges the names,
// the constants and the localsplus names of the code unit with the
// constant cache const_cache and makes the code object with _PyCode_New.
// orochi: the constants, which CPython's compiler has merged with the
// cache as it added them, are merged as codeConst makes them. nested is
// whether the code object is a constant of another one.
func makecode(ts *ThreadState, c *bytecode.Code, filename *StrObject, const_cache Value, nested bool) *PyCodeObject {
	consts := make([]Value, len(c.Consts))
	for i := range c.Consts {
		if consts[i] = codeConst(ts, &c.Consts[i], filename, const_cache); consts[i].IsNULL() {
			return nil
		}
	}
	names := make([]Value, len(c.Names))
	for i, n := range c.Names {
		names[i] = unicodeFromString(n).value()
	}
	lpNames := make([]Value, len(c.LocalsPlusNames))
	for i, n := range c.LocalsPlusNames {
		lpNames[i] = unicodeFromString(n).value()
	}
	namesTuple := tupleFromSlice(names).value()
	if _PyCompile_ConstCacheMergeOne(ts, const_cache, &namesTuple) < 0 {
		return nil
	}
	constsTuple := tupleFromSlice(consts).value()
	if _PyCompile_ConstCacheMergeOne(ts, const_cache, &constsTuple) < 0 {
		return nil
	}
	localsplusnames := tupleFromSlice(lpNames).value()
	if _PyCompile_ConstCacheMergeOne(ts, const_cache, &localsplusnames) < 0 {
		return nil
	}
	// orochi: a constant of the compilation can be one of these tuples. Its strs
	// are interned then too, as _PyCode_New does it with the tuples.
	if intern_strings(ts, asTuple(namesTuple)) < 0 || intern_strings(ts, asTuple(localsplusnames)) < 0 {
		return nil
	}
	// compute_localsplus_info writes the kinds into a new bytes object;
	// orochi's compiler has computed them.
	localspluskinds := PyBytes_FromStringAndSizeNULL(ts, len(c.LocalsPlusKinds))
	if localspluskinds.IsNULL() {
		return nil
	}
	copy(bytesData(localspluskinds), c.LocalsPlusKinds)
	// orochi: makecode also merges the bytes of co_code, co_linetable
	// and co_exceptiontable (assemble_emit), which orochi's code objects
	// do not keep.
	return _PyCode_New(ts, &_PyCodeConstructor{
		filename:        filename,
		name:            unicodeFromString(c.Name),
		qualname:        unicodeFromString(c.QualName),
		flags:           c.Flags,
		code:            c.Instrs,
		firstlineno:     c.FirstLineNo,
		linetable:       c.Positions,
		consts:          asTuple(constsTuple),
		names:           codeNamesOf(asTuple(namesTuple), asTuple(localsplusnames)),
		localspluskinds: localspluskinds,
		argcount:        c.ArgCount,
		posonlyargcount: c.PosOnlyArgCount,
		kwonlyargcount:  c.KwOnlyArgCount,
		stacksize:       c.NRegs,
		exceptiontable:  c.Handlers,
		// Most functions of a program never run, and the positions of the
		// others are seldom needed. The body of a module runs at once.
		encode: nested,
	})
}

/* The constant cache of Python/compile.c */

/* Merge const *o* and return constant key object.
 * If recursive, insert all elements if o is a tuple or frozen set.
 */
// const_cache_insert returns NULL with an exception set on error.
// orochi: without recursion only (merge_consts_recursive has no caller),
// as codeConst merges the items of a tuple or frozenset before it.
func const_cache_insert(ts *ThreadState, const_cache, o Value) Value {
	// None and Ellipsis are immortal objects, and key is the singleton.
	// No need to merge object and key.
	if Is(o, Py_None) || Is(o, Py_Ellipsis) {
		return o
	}

	key := _PyCode_ConstantKey(ts, o)
	if key.IsNULL() {
		return NULL
	}

	var t Value
	res := PyDict_SetDefaultRef(ts, const_cache, key, key, &t)
	if res != 0 {
		// o was not inserted into const_cache. t is either the existing value
		// or NULL (on error).
		if res < 0 {
			return NULL
		}
		return t
	}

	return key
}

// Merge *obj* with constant cache, without recursion.
func _PyCompile_ConstCacheMergeOne(ts *ThreadState, const_cache Value, obj *Value) int {
	key := const_cache_insert(ts, const_cache, *obj)
	if key.IsNULL() {
		return -1
	}
	if PyTuple_CheckExact(key) {
		*obj = PyTuple_GET_ITEM(asTuple(key), 1)
	} else {
		*obj = key
	}
	return 0
}

/******************
 * _PyCode_New()
 ******************/

// _PyCodeConstructor holds the fields of a new code object: CPython's
// struct _PyCodeConstructor (Include/internal/pycore_code.h). orochi: C's
// code, linetable and exceptiontable are bytes objects, which hold
// CPython's encoding of the instructions, their positions and the
// exception table; here they are orochi's instructions, positions and
// handlers (marshal decodes its encoding of them).
type _PyCodeConstructor struct {
	/* metadata */
	filename *StrObject
	name     *StrObject
	qualname *StrObject
	flags    int

	/* the code */
	code []bytecode.Instr
	// orochi: codeEnc, when it is not empty, is the encoding of the
	// instructions, which marshal validated: the code object decodes them
	// when it first runs, and code is the first codeFirstInstrs of them.
	codeEnc     string
	firstlineno int
	linetable   []bytecode.Position
	// orochi: linetableEnc is the encoding of the positions (marshal_code.go's
	// linetable), which marshal validated, when encoded is true: the code
	// object decodes them at their first need, and linetable is nil.
	linetableEnc string
	encoded      bool
	// orochi: encode is whether the code object is to keep the encodings of
	// code and linetable, a third of their size, and to decode them at their
	// first need, as one that marshal read.
	encode bool

	/* used by the code */
	consts *TupleObject
	names  codeNames // orochi: and localsplusnames

	/* mapping frame offsets to information */
	localspluskinds Value // Bytes object, one byte per variable

	/* args (within varnames) */
	argcount        int
	posonlyargcount int
	kwonlyargcount  int

	/* needed to create the frame */
	stacksize int

	/* used by the eval loop */
	exceptiontable []bytecode.Handler

	// ownSlices is true when the caller gives code, linetable and
	// exceptiontable away: marshal decodes them into new slices only for
	// this code object. init_code may then move them instead of copying.
	ownSlices bool
}

// intern_strings interns the strs of tuple, raising SystemError for an
// item that is not a str. orochi: C makes them immortal
// (_PyUnicode_InternImmortal), which orochi has no equivalent of.
func intern_strings(ts *ThreadState, tuple *TupleObject) int {
	for i := PyTuple_GET_SIZE(tuple) - 1; i >= 0; i-- {
		v := tuple.ObItem[i]
		if v.IsNULL() || !PyUnicode_CheckExact(v) {
			PyErr_SetString(ts, PyExc_SystemError, "non-string found in code slot")
			return -1
		}
		// orochi: interpreters may share a tuple whose strs are interned
		// (code_shared.go), which nothing may write to.
		if w := PyUnicode_InternMortal(ts, asStr(v)).value(); !Is(w, v) {
			tuple.ObItem[i] = w
		}
	}
	return 0
}

/* Intern constants. In the default build, this interns selected string
   constants. In the free-threaded build, this also interns non-string
   constants. */
// orochi: the default build's.
func intern_constants(ts *ThreadState, tuple *TupleObject, modified *bool) int {
	if _Py_CheckVisit(ts) {
		return -1
	}
	// orochi: C recurses into the tuples without a check.
	if _Py_EnterRecursiveCall(ts, " during compilation") != 0 {
		return -1
	}
	defer _Py_LeaveRecursiveCall(ts)
	for i := PyTuple_GET_SIZE(tuple) - 1; i >= 0; i-- {
		v := tuple.ObItem[i]
		if PyUnicode_CheckExact(v) {
			if should_intern_string(asStr(v)) {
				w := v
				v = PyUnicode_InternMortal(ts, asStr(v)).value()
				if !Is(w, v) {
					PyTuple_SET_ITEM(tuple, i, v)
					if modified != nil {
						*modified = true
					}
				}
			}
		} else if PyTuple_CheckExact(v) {
			if intern_constants(ts, asTuple(v), nil) < 0 {
				return -1
			}
		} else if PyFrozenSet_CheckExact(v) {
			tmp := PySequence_Tuple(ts, v)
			if tmp.IsNULL() {
				return -1
			}
			tmpModified := false
			if intern_constants(ts, asTuple(tmp), &tmpModified) < 0 {
				return -1
			}
			if tmpModified {
				v = PyFrozenSet_New(ts, tmp)
				if v.IsNULL() {
					return -1
				}

				PyTuple_SET_ITEM(tuple, i, v)
				if modified != nil {
					*modified = true
				}
			}
		}
	}
	return 0
}

// init_code fills co with the fields of con and the values derived from
// them.
func init_code(ts *ThreadState, co *PyCodeObject, con *_PyCodeConstructor) {
	nlocalsplus := con.names.nlocalsplus()
	_, ncellvars, nfreevars := get_localsplus_counts(bytesData(con.localspluskinds))
	// orochi: C raises a stacksize of 0 to 1, a slot of the evaluation
	// stack; orochi's stacksize counts the temporary registers, which may
	// be none.

	co.coFilename = PyUnicode_InternMortal(ts, con.filename)
	co.coName = PyUnicode_InternMortal(ts, con.name)
	co.coQualname = PyUnicode_InternMortal(ts, con.qualname)
	co.coFlags = int32(con.flags)

	co.coFirstlineno = int32(con.firstlineno)
	if con.encoded {
		co.setLinetableData(con.linetableEnc)
	} else {
		positions := con.linetable
		co.lazy().positions.Store(&positions)
	}

	co.coConsts = con.consts
	co.setNames(&con.names)

	co.coKindsAt = unsafe.SliceData(bytesData(con.localspluskinds))

	co.coArgcount = con.argcount
	co.coPosonlyargcount = int32(con.posonlyargcount)
	co.coKwonlyargcount = int32(con.kwonlyargcount)

	if len(con.exceptiontable) != 0 {
		co.rare().coExceptiontable = con.exceptiontable
	}

	/* derived values */
	co.coNlocalsplus = nlocalsplus
	// orochi: a frame has no specials (FRAME_SPECIALS_SIZE) in its
	// registers.
	co.coFramesize = nlocalsplus + con.stacksize
	co.coNcellvars = int32(ncellvars)
	co.coNfreevars = int32(nfreevars)
	co.coSimpleCall = co.coFlags&(CO_GENERATOR|CO_COROUTINE|CO_ASYNC_GENERATOR) == 0 &&
		co.coKwonlyargcount == 0 &&
		co.coFlags&(CO_VARARGS|CO_VARKEYWORDS|CO_OPTIMIZED) == CO_OPTIMIZED &&
		ncellvars == 0 && nfreevars == 0
	co.setExactArgs()
	co.coVersion = ts.interp.nextCodeVersion()

	if con.codeEnc != "" {
		co.setInstrsData(con.codeEnc)
	} else if con.ownSlices {
		co.code = con.code
	} else {
		co.code = slices.Clone(con.code)
	}
	co.coFirsttraceable = uint8(bytecode.FirstTraceable(con.code, co.coFlags&(CO_GENERATOR|CO_COROUTINE|CO_ASYNC_GENERATOR) != 0))
	if co.coFirsttraceable == 0 && len(con.code) > 1 && con.code[0].Op == bytecode.OpNop {
		co.coEntry = 1
	}
	// orochi: the instructions are specialized and the inline caches made
	// when a frame first runs the code (codeReady), not here.
}

// remove_column_info returns the positions of locations without their
// columns, as C rewrites each entry of the line table that has a position
// as an entry of the kind PY_CODE_LOCATION_INFO_NO_COLUMNS: its end line
// becomes its line.
func remove_column_info(locations []bytecode.Position) []bytecode.Position {
	positions := slices.Clone(locations)
	for i := range positions {
		p := &positions[i]
		if p.Line < 0 {
			continue
		}
		p.EndLine, p.Col, p.EndCol = p.Line, -1, -1
	}
	return positions
}

// intern_code_constants interns the names, the str constants and the
// localsplus names of con.
func intern_code_constants(ts *ThreadState, con *_PyCodeConstructor) int {
	if con.names.intern(ts) < 0 {
		return -1
	}
	if intern_constants(ts, con.consts, nil) < 0 {
		return -1
	}
	return 0
}

// encode_code sets codeEnc and linetableEnc to the encodings of the
// instructions and the positions of con, two parts of one string.
func encode_code(con *_PyCodeConstructor) {
	for _, p := range con.linetable {
		if min(p.Line, p.EndLine, p.Col, p.EndCol) < -1 {
			// Of an AST with such numbers: marshal does not read them.
			return
		}
	}
	var mem [1024]byte
	buf := marshal_encode_code(mem[:0], con.code)
	n := len(buf)
	enc := string(marshal_encode_positions(buf, con.linetable, con.firstlineno))
	con.codeEnc, con.linetableEnc, con.encoded = enc[:n], enc[n:], true
}

/* The caller is responsible for ensuring that the given data is valid. */

// _PyCode_New returns the code object of con, or nil with an exception
// set.
func _PyCode_New(ts *ThreadState, con *_PyCodeConstructor) *PyCodeObject {
	if intern_code_constants(ts, con) < 0 {
		return nil
	}

	// Compact the linetable if we are opted out of debug
	// ranges.
	if _Py_GetConfig(ts).CodeDebugRanges == 0 {
		// orochi: positions that marshal read are decoded here, to be
		// compacted, as before they were decoded at their first need.
		if con.encoded {
			con.linetable = marshal_decode_linetable(con.linetableEnc, con.firstlineno)
			con.linetableEnc, con.encoded = "", false
		}
		if con.ownSlices {
			for i := range con.linetable {
				p := &con.linetable[i]
				if p.Line >= 0 {
					p.EndLine, p.Col, p.EndCol = p.Line, -1, -1
				}
			}
		} else {
			con.linetable = remove_column_info(con.linetable)
		}
	}

	if con.encode {
		encode_code(con)
	}

	co := newCodeObject()
	init_code(ts, co, con)
	// orochi: the binding of compiled code (aot.go), when a program has
	// registered any.
	if aotRegistry.n.Load() != 0 {
		aotBind(co)
	}
	return co
}

// PyCode_NewEmpty returns a code object with no variables whose three
// instructions raise AssertionError, named funcname in the file filename
// and at the line firstlineno, or nil with an exception set. C's code is
// RESUME, LOAD_COMMON_CONSTANT AssertionError and RAISE_VARARGS 1, all at
// firstlineno; orochi's has no RESUME and its code is not run: it only
// gives a frame, and a traceback entry, a name and a line
// (_PyTraceback_Add).
func PyCode_NewEmpty(ts *ThreadState, filename, funcname string, firstlineno int) *PyCodeObject {
	filenameOb := PyUnicode_DecodeFSDefault(ts, filename)
	if filenameOb.IsNULL() {
		return nil
	}
	funcnameOb := unicodeFromString(funcname)
	pos := bytecode.Position{
		Line: int32(firstlineno), EndLine: int32(firstlineno), Col: -1, EndCol: -1,
	}
	return _PyCode_New(ts, &_PyCodeConstructor{
		filename: asStr(filenameOb),
		name:     funcnameOb,
		qualname: funcnameOb,
		code: []bytecode.Instr{
			{Op: bytecode.OpNop},
			{Op: bytecode.OpLoadCommonConstant, A: 0, B: 0},
			{Op: bytecode.OpRaise, A: 0, B: -1},
		},
		firstlineno:     firstlineno,
		linetable:       []bytecode.Position{pos, pos, pos},
		consts:          emptyTuple,
		localspluskinds: valueOf(emptyBytes),
		stacksize:       1,
		ownSlices:       true,
	})
}

// validateAndCopyCodeTuple returns a tuple of exact strs equal to tup, or
// NULL with an exception set: code_new's validate_and_copy_tuple.
func validateAndCopyCodeTuple(ts *ThreadState, tup Value) Value {
	items := make([]Value, PyTuple_GET_SIZE(asTuple(tup)))
	for i := range items {
		item := PyTuple_GET_ITEM(asTuple(tup), i)
		if PyUnicode_CheckExact(item) {
			items[i] = item
		} else if !PyUnicode_Check(item) {
			PyErr_Format(ts, PyExc_TypeError,
				"name tuples must contain only strings, not '%.500s'",
				Py_TYPE(item).TpName)
			return NULL
		} else {
			item = _PyUnicode_Copy(asStr(item)).value()
			if item.IsNULL() {
				return NULL
			}
			items[i] = item
		}
	}
	return tupleFromSlice(items).value()
}

// code_new is types.CodeType's constructor. orochi: its codestring is the
// co_code of a code object, whose instructions are read from the
// co_exceptiontable that comes with it (codeFromTables).
func code_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	if kwds != nil && kwds.maUsed != 0 {
		PyErr_SetString(ts, PyExc_TypeError, "code() takes no keyword arguments")
		return NULL
	}
	nargs := len(args.ObItem)
	if nargs < 16 {
		PyErr_Format(ts, PyExc_TypeError, "code expected at least 16 arguments, got %d", nargs)
		return NULL
	}
	if nargs > 18 {
		PyErr_Format(ts, PyExc_TypeError, "code expected at most 18 arguments, got %d", nargs)
		return NULL
	}
	ints := make([]int, 14)
	intAt := func(i int) bool {
		v := PyLong_AsInt(ts, args.ObItem[i])
		if v == -1 && PyErr_Occurred(ts) != nil {
			return false
		}
		ints[i] = v
		return true
	}
	for _, i := range []int{0, 1, 2, 3, 4, 5, 13} {
		if !intAt(i) {
			return NULL
		}
	}
	checkType := func(i int, ok func(Value) bool, name string) bool {
		if !ok(args.ObItem[i]) {
			PyErr_Format(ts, PyExc_TypeError, "code() argument %d must be %s, not %.200s", i+1, name, Py_TYPE(args.ObItem[i]).TpName)
			return false
		}
		return true
	}
	isBytes := func(v Value) bool { return PyBytes_Check(v) }
	isTuple := func(v Value) bool { return PyTuple_Check(v) }
	isUnicode := func(v Value) bool { return PyUnicode_Check(v) }
	for _, c := range []struct {
		i    int
		ok   func(Value) bool
		name string
	}{
		{6, isBytes, "bytes"}, {7, isTuple, "tuple"}, {8, isTuple, "tuple"}, {9, isTuple, "tuple"},
		{10, isUnicode, "str"}, {11, isUnicode, "str"}, {12, isUnicode, "str"},
		{14, isBytes, "bytes"}, {15, isBytes, "bytes"},
	} {
		if !checkType(c.i, c.ok, c.name) {
			return NULL
		}
	}
	freevars, cellvars := PyTuple_New(0).value(), PyTuple_New(0).value()
	if nargs >= 17 {
		if !checkType(16, isTuple, "tuple") {
			return NULL
		}
		freevars = args.ObItem[16]
	}
	if nargs == 18 {
		if !checkType(17, isTuple, "tuple") {
			return NULL
		}
		cellvars = args.ObItem[17]
	}

	argcount, posonlyargcount, kwonlyargcount := ints[0], ints[1], ints[2]
	nlocals, stacksize, flags := ints[3], ints[4], ints[5]
	firstlineno := ints[13]
	coCode, coFilename, coName := args.ObItem[6], args.ObItem[10], args.ObItem[11]
	if PySys_Audit(ts, "code.__new__", coCode, coFilename, coName,
		argcount, posonlyargcount, kwonlyargcount, nlocals, stacksize, flags) < 0 {
		return NULL
	}
	for _, c := range []struct {
		v    int
		name string
	}{
		{argcount, "argcount"}, {posonlyargcount, "posonlyargcount"},
		{kwonlyargcount, "kwonlyargcount"}, {nlocals, "nlocals"},
	} {
		if c.v < 0 {
			PyErr_Format(ts, PyExc_ValueError, "code: %s must not be negative", c.name)
			return NULL
		}
	}

	names := validateAndCopyCodeTuple(ts, args.ObItem[8])
	if names.IsNULL() {
		return NULL
	}
	varnames := validateAndCopyCodeTuple(ts, args.ObItem[9])
	if varnames.IsNULL() {
		return NULL
	}
	freevars = validateAndCopyCodeTuple(ts, freevars)
	if freevars.IsNULL() {
		return NULL
	}
	cellvars = validateAndCopyCodeTuple(ts, cellvars)
	if cellvars.IsNULL() {
		return NULL
	}
	localsplusnames, localspluskinds, ok := code_combine_localsplus(ts, varnames, cellvars, freevars)
	if !ok {
		return NULL
	}
	con := &marshalCodeConstructor{
		filename:        coFilename,
		name:            coName,
		qualname:        args.ObItem[12],
		flags:           flags,
		code:            coCode,
		firstlineno:     firstlineno,
		linetable:       args.ObItem[14],
		consts:          args.ObItem[7],
		names:           codeNamesOf(asTuple(names), asTuple(localsplusnames)),
		localspluskinds: localspluskinds,
		argcount:        argcount,
		posonlyargcount: posonlyargcount,
		kwonlyargcount:  kwonlyargcount,
		stacksize:       stacksize,
		exceptiontable:  args.ObItem[15],
	}
	con.names.tuple = asTuple(names) // a copy, not the tuple of another code object
	return codeFromTables(ts, con, nlocals, varnames, nil)
}

const code_new__doc__ = "code(argcount, posonlyargcount, kwonlyargcount, nlocals, stacksize,\n" +
	"     flags, codestring, constants, names, varnames, filename, name,\n" +
	"     qualname, firstlineno, linetable, exceptiontable, freevars=(),\n" +
	"     cellvars=(), /)\n--\n\nCreate a code object.  Not for the faint of heart."

const code__varname_from_oparg__doc__ = "_varname_from_oparg($self, /, oparg)\n--\n\n" +
	"(internal-only) Return the local variable name for the given oparg.\n\n" +
	"WARNING: this method is for internal use only and may change or go\naway."

var code__varname_from_oparg_parser = &_PyArg_Parser{keywords: []string{"oparg"}, fname: "_varname_from_oparg"}

// code_sizeof is code.__sizeof__. orochi: there is no co_extra, and the
// size is that of orochi's instructions.
func code_sizeof(ts *ThreadState, self Value) Value {
	typ := Py_TYPE(self)
	// _PyObject_VAR_SIZE rounds up to the size of a pointer.
	return PyLong_FromSsize_t((typ.TpBasicsize + Py_SIZE(self)*typ.TpItemsize + 7) &^ 7)
}

// code__varname_from_oparg is code._varname_from_oparg: the internal helper
// dis uses to resolve a localsplus operand.
func code__varname_from_oparg(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	co := asCode(self)
	var argsbuf [1]Value
	args = _PyArg_UnpackKeywords(ts, args, builtinNargs(args, kwnames), nil, kwnames,
		code__varname_from_oparg_parser, 1, 1, 0, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	index := PyLong_AsInt(ts, args[0])
	if index == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if index < 0 || index >= co.coNlocalsplus {
		PyErr_SetString(ts, PyExc_IndexError, "tuple index out of range")
		return NULL
	}
	return co.varNameAt(index)
}

// branchesiterator is the iterator that code.co_branches() returns
// (branchesiterator of Python/instrumentation.c, whose type is named
// line_iterator too).
type branchesiterator struct {
	Object
	bi_code   *PyCodeObject
	bi_offset int // orochi: the index of an instruction of orochi's
	bi_end    int // the number of them (ninstrs), which code that has not run counts anew at each call
}

// branchesiter_next returns the (src, left, right) byte offsets of the next
// branch.
func branchesiter_next(ts *ThreadState, self Value) Value {
	bi := cast[branchesiterator](self.O)
	u := bi.bi_code.units()
	for bi.bi_offset < bi.bi_end {
		pc := bi.bi_offset
		bi.bi_offset++
		if pc > 0 && u.jumpUnit(pc) == u.jumpUnit(pc-1) {
			continue // an instruction of the same branch (branchAtOffset)
		}
		if src, left, right, ok := u.branchUnits(pc); ok {
			return tupleFromSlice([]Value{
				MakeInt(int64(2 * src)),
				MakeInt(int64(2 * left)),
				MakeInt(int64(2 * right)),
			}).value()
		}
	}
	return NULL
}

// _PyBranchesIterator is the type of the iterators of co_branches().
var _PyBranchesIterator TypeObject

func init() {
	_PyBranchesIterator = TypeObject{
		TpName:      "line_iterator",
		TpBasicsize: 32, // sizeof(branchesiterator)
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
		TpIter:      PyObject_SelfIter,
		TpIternext:  branchesiter_next,
		layout:      layoutOf[branchesiterator](0),
	}
	registerStaticType(&_PyBranchesIterator)
}

// code_branchesiterator is code.co_branches().
func code_branchesiterator(ts *ThreadState, self Value) Value {
	co := asCode(self)
	bi := &branchesiterator{Object: Object{ObType: &_PyBranchesIterator}, bi_code: co, bi_end: co.ninstrs()}
	return Value{O: &bi.Object}
}

// code_replace_parser is the parser of code.replace's keyword-only
// arguments.
var code_replace_parser = _PyArg_Parser{
	keywords: []string{
		"co_argcount", "co_posonlyargcount", "co_kwonlyargcount",
		"co_nlocals", "co_stacksize", "co_flags", "co_firstlineno",
		"co_code", "co_consts", "co_names", "co_varnames", "co_freevars",
		"co_cellvars", "co_filename", "co_name", "co_qualname",
		"co_linetable", "co_exceptiontable",
	},
	fname: "replace",
}

const code_replace__doc__ = "replace($self, /, **changes)\n" +
	"--\n" +
	"\n" +
	"Return a copy of the code object with new values for the specified fields."

// code_combine_localsplus makes localsplusnames and localspluskinds of
// varnames, cellvars and freevars, as PyCode_NewWithPosOnlyArgs does. It
// returns false with an exception set.
func code_combine_localsplus(ts *ThreadState, varnames, cellvars, freevars Value) (Value, Value, bool) {
	nvarnames := PyTuple_GET_SIZE(asTuple(varnames))
	ncellvars := PyTuple_GET_SIZE(asTuple(cellvars))
	nfreevars := PyTuple_GET_SIZE(asTuple(freevars))
	names := make([]Value, 0, nvarnames+ncellvars+nfreevars)
	kinds := make([]byte, 0, nvarnames+ncellvars+nfreevars)
	for i := 0; i < nvarnames; i++ {
		names = append(names, PyTuple_GET_ITEM(asTuple(varnames), i))
		kinds = append(kinds, CO_FAST_LOCAL)
	}
	for i := 0; i < ncellvars; i++ {
		name := PyTuple_GET_ITEM(asTuple(cellvars), i)
		argoffset := -1
		for j := 0; j < nvarnames; j++ {
			vname := PyTuple_GET_ITEM(asTuple(varnames), j)
			if !PyUnicode_Check(vname) || !PyUnicode_Check(name) {
				continue
			}
			if PyUnicode_Compare(ts, vname, name) == 0 {
				argoffset = j
				break
			}
		}
		if argoffset >= 0 {
			kinds[argoffset] |= CO_FAST_CELL
			continue
		}
		names = append(names, name)
		kinds = append(kinds, CO_FAST_CELL)
	}
	for i := 0; i < nfreevars; i++ {
		names = append(names, PyTuple_GET_ITEM(asTuple(freevars), i))
		kinds = append(kinds, CO_FAST_FREE)
	}
	kindsObject := PyBytes_FromStringAndSizeNULL(ts, len(kinds))
	if kindsObject.IsNULL() {
		return NULL, NULL, false
	}
	copy(bytesData(kindsObject), kinds)
	return tupleFromSlice(names).value(), kindsObject, true
}

// code_replace is code.replace (METH_FASTCALL|METH_KEYWORDS).
func code_replace(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	co := asCode(self)
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	var argsbuf [18]Value
	noptargs := len(args) - nargs
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &code_replace_parser,
		/*minpos*/ 0 /*maxpos*/, 0 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}

	coArgcount := co.coArgcount
	coPosonlyargcount := int(co.coPosonlyargcount)
	coKwonlyargcount := int(co.coKwonlyargcount)
	coNlocals := co.nlocals()
	coStacksize := co.stacksize()
	coFlags := int(co.coFlags)
	coFirstlineno := int(co.coFirstlineno)
	coCode := NULL
	coConsts := co.coConsts.value()
	coNames := co.namesTuple(ts).value()
	coVarnames := NULL
	coFreevars := NULL
	coCellvars := NULL
	coFilename := co.coFilename.value()
	coName := co.coName.value()
	coQualname := co.coQualname.value()
	coLinetable := NULL
	coExceptiontable := NULL

	intArg := func(index int, dest *int) bool {
		if args[index].IsNULL() {
			return true
		}
		v := PyLong_AsInt(ts, args[index])
		if v == -1 && PyErr_Occurred(ts) != nil {
			return false
		}
		*dest = v
		return true
	}
	tupleArg := func(index int, name string, dest *Value) bool {
		if args[index].IsNULL() {
			return true
		}
		if !PyTuple_Check(args[index]) {
			_PyArg_BadArgument(ts, "replace", "argument '"+name+"'", "tuple", args[index])
			return false
		}
		*dest = args[index]
		return true
	}
	strArg := func(index int, name string, dest *Value) bool {
		if args[index].IsNULL() {
			return true
		}
		if !PyUnicode_Check(args[index]) {
			_PyArg_BadArgument(ts, "replace", "argument '"+name+"'", "str", args[index])
			return false
		}
		*dest = args[index]
		return true
	}
	bytesArg := func(index int, name string, dest *Value) bool {
		if args[index].IsNULL() {
			return true
		}
		if !PyBytes_Check(args[index]) {
			_PyArg_BadArgument(ts, "replace", "argument '"+name+"'", "bytes", args[index])
			return false
		}
		*dest = args[index]
		return true
	}

	if noptargs != 0 {
		if !intArg(0, &coArgcount) || !intArg(1, &coPosonlyargcount) ||
			!intArg(2, &coKwonlyargcount) || !intArg(3, &coNlocals) ||
			!intArg(4, &coStacksize) || !intArg(5, &coFlags) ||
			!intArg(6, &coFirstlineno) ||
			!bytesArg(7, "co_code", &coCode) ||
			!tupleArg(8, "co_consts", &coConsts) ||
			!tupleArg(9, "co_names", &coNames) ||
			!tupleArg(10, "co_varnames", &coVarnames) ||
			!tupleArg(11, "co_freevars", &coFreevars) ||
			!tupleArg(12, "co_cellvars", &coCellvars) ||
			!strArg(13, "co_filename", &coFilename) ||
			!strArg(14, "co_name", &coName) ||
			!strArg(15, "co_qualname", &coQualname) ||
			!bytesArg(16, "co_linetable", &coLinetable) ||
			!bytesArg(17, "co_exceptiontable", &coExceptiontable) {
			return NULL
		}
	}

	checkIntArg := func(arg int, name string) bool {
		if arg < 0 {
			PyErr_SetString(ts, PyExc_ValueError, name+" must be a positive integer")
			return false
		}
		return true
	}
	if !checkIntArg(coArgcount, "co_argcount") ||
		!checkIntArg(coPosonlyargcount, "co_posonlyargcount") ||
		!checkIntArg(coKwonlyargcount, "co_kwonlyargcount") ||
		!checkIntArg(coNlocals, "co_nlocals") ||
		!checkIntArg(coStacksize, "co_stacksize") ||
		!checkIntArg(coFlags, "co_flags") ||
		!checkIntArg(coFirstlineno, "co_firstlineno") {
		return NULL
	}

	// orochi: codeFromTables takes the co_code and the tables that are not
	// given from co. An audit hook sees co_code.
	auditCode := coCode
	if auditCode.IsNULL() && should_audit(ts.interp) != 0 {
		auditCode = _PyCode_GetCode(co)
	}
	if PySys_Audit(ts, "code.__new__", auditCode, coFilename, coName,
		coArgcount, coPosonlyargcount, coKwonlyargcount, coNlocals,
		coStacksize, coFlags) < 0 {
		return NULL
	}

	var names codeNames
	var localspluskinds Value
	if coVarnames.IsNULL() && coFreevars.IsNULL() && coCellvars.IsNULL() {
		// The unchanged localsplus keeps its kinds exactly, CO_FAST_HIDDEN
		// included (co_varnames does not expose which names are hidden).
		if noptargs == 0 || args[9].IsNULL() {
			names = codeNames{strs: co.allNames(), n: int(co.coNnames)}
		} else {
			names = codeNamesOf(asTuple(coNames), tupleOfStrs(co.localsplusnames()))
		}
		localspluskinds = co.kindsObject()
		coVarnames = _PyCode_GetVarnames(co)
	} else {
		if coVarnames.IsNULL() {
			coVarnames = _PyCode_GetVarnames(co)
		}
		if coCellvars.IsNULL() {
			coCellvars = _PyCode_GetCellvars(co)
		}
		if coFreevars.IsNULL() {
			coFreevars = _PyCode_GetFreevars(co)
		}
		localsplusnames, kinds, ok := code_combine_localsplus(ts, coVarnames, coCellvars, coFreevars)
		if !ok {
			return NULL
		}
		names, localspluskinds = codeNamesOf(asTuple(coNames), asTuple(localsplusnames)), kinds
	}
	names.tuple = asTuple(coNames)

	con := &marshalCodeConstructor{
		filename:        coFilename,
		name:            coName,
		qualname:        coQualname,
		flags:           coFlags,
		code:            coCode,
		firstlineno:     coFirstlineno,
		linetable:       coLinetable,
		consts:          coConsts,
		names:           names,
		localspluskinds: localspluskinds,
		argcount:        coArgcount,
		posonlyargcount: coPosonlyargcount,
		kwonlyargcount:  coKwonlyargcount,
		stacksize:       coStacksize,
		exceptiontable:  coExceptiontable,
	}
	return codeFromTables(ts, con, coNlocals, coVarnames, co)
}

func init() {
	// code_getsetlist
	getset := func(name string, get func(*PyCodeObject) Value) PyGetSetDef {
		return PyGetSetDef{Name: name, Get: func(ts *ThreadState, self Value, closure any) Value { return get(asCode(self)) }}
	}
	PyCode_Type.TpGetset = []PyGetSetDef{
		getset("_co_code_adaptive", _PyCode_GetCode),
		// The following old names are kept for backward compatibility.
		getset("co_varnames", _PyCode_GetVarnames),
		getset("co_cellvars", _PyCode_GetCellvars),
		getset("co_freevars", _PyCode_GetFreevars),
		getset("co_code", _PyCode_GetCode),
	}
	PyCode_Type.TpMethods = append(PyCode_Type.TpMethods,
		PyMethodDef{MlName: "__sizeof__", MlMeth: methNoargs(code_sizeof), MlFlags: METH_NOARGS},
		PyMethodDef{MlName: "co_positions", MlMeth: methNoargs(code_positions), MlFlags: METH_NOARGS},
		PyMethodDef{MlName: "co_lines", MlMeth: methNoargs(code_lines), MlFlags: METH_NOARGS},
		PyMethodDef{MlName: "co_branches", MlMeth: methNoargs(code_branchesiterator), MlFlags: METH_NOARGS},
		PyMethodDef{MlName: "_varname_from_oparg", MlMeth: methFastcallKw(code__varname_from_oparg), MlFlags: METH_FASTCALL | METH_KEYWORDS,
			MlDoc: code__varname_from_oparg__doc__},
		PyMethodDef{MlName: "replace", MlMeth: methFastcallKw(code_replace), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: code_replace__doc__},
		PyMethodDef{MlName: "__replace__", MlMeth: methFastcallKw(code_replace), MlFlags: METH_FASTCALL | METH_KEYWORDS,
			MlDoc: "__replace__($self, /, **changes)\n--\n\nThe same as replace()."},
	)
}

/******************
 * other API
 ******************/

// _PyCode_ConstantKey returns the key of the constant op, which compares
// equal to the key of another constant only when the two are the same
// constant: 0, 0.0, -0.0 and False compare equal but have different keys.
// The compiler merges the constants of equal keys, and code_richcompare
// compares the keys of the constants.
func _PyCode_ConstantKey(ts *ThreadState, op Value) Value {
	if _Py_CheckVisit(ts) {
		return NULL
	}
	var key Value

	if PyTuple_CheckExact(op) || PyFrozenSet_CheckExact(op) || PySlice_Check(op) {
		// orochi: C recurses into the items without a check.
		if _Py_EnterRecursiveCall(ts, " during compilation") != 0 {
			return NULL
		}
		defer _Py_LeaveRecursiveCall(ts)
	}

	/* Py_None and Py_Ellipsis are singletons. */
	if Is(op, Py_None) || Is(op, Py_Ellipsis) ||
		PyLong_CheckExact(op) ||
		PyUnicode_CheckExact(op) ||
		/* code_richcompare() uses _PyCode_ConstantKey() internally */
		PyCode_Check(op) {
		/* Objects of these types are always different from object of other
		 * type and from tuples. */
		key = op
	} else if PyBool_Check(op) || PyBytes_CheckExact(op) {
		/* Make booleans different from integers 0 and 1.
		 * Avoid BytesWarning from comparing bytes with strings. */
		key = PyTuple_Pack(typeValue(Py_TYPE(op)), op)
	} else if PyFloat_CheckExact(op) {
		d := PyFloat_AS_DOUBLE(op)
		/* all we need is to make the tuple different in either the 0.0
		 * or -0.0 case from all others, just to avoid the "coercion".
		 */
		if d == 0.0 && math.Copysign(1.0, d) < 0.0 {
			key = PyTuple_Pack(typeValue(Py_TYPE(op)), op, Py_None)
		} else {
			key = PyTuple_Pack(typeValue(Py_TYPE(op)), op)
		}
	} else if PyComplex_CheckExact(op) {
		/* For the complex case we must make complex(x, 0.)
		   different from complex(x, -0.) and complex(0., y)
		   different from complex(-0., y), for any x and y.
		   All four complex zeros must be distinguished.*/
		z := PyComplex_AsCComplex(ts, op)
		real_negzero := z.real == 0.0 && math.Copysign(1.0, z.real) < 0.0
		imag_negzero := z.imag == 0.0 && math.Copysign(1.0, z.imag) < 0.0
		/* use True, False and None singleton as tags for the real and imag
		 * sign, to make tuples different */
		if real_negzero && imag_negzero {
			key = PyTuple_Pack(typeValue(Py_TYPE(op)), op, Py_True)
		} else if imag_negzero {
			key = PyTuple_Pack(typeValue(Py_TYPE(op)), op, Py_False)
		} else if real_negzero {
			key = PyTuple_Pack(typeValue(Py_TYPE(op)), op, Py_None)
		} else {
			key = PyTuple_Pack(typeValue(Py_TYPE(op)), op)
		}
	} else if PyTuple_CheckExact(op) {
		items := asTuple(op).ObItem
		tuple := make([]Value, len(items))

		for i, item := range items {
			item_key := _PyCode_ConstantKey(ts, item)
			if item_key.IsNULL() {
				return NULL
			}

			tuple[i] = item_key
		}

		key = PyTuple_Pack(tupleFromSlice(tuple).value(), op)
	} else if PyFrozenSet_CheckExact(op) {
		pos := 0
		var item Value
		var hash Py_hash_t

		tuple := make([]Value, 0, PySet_GET_SIZE(op))

		for _PySet_NextEntry(op, &pos, &item, &hash) {
			item_key := _PyCode_ConstantKey(ts, item)
			if item_key.IsNULL() {
				return NULL
			}

			tuple = append(tuple, item_key)
		}
		set := PyFrozenSet_New(ts, tupleFromSlice(tuple).value())
		if set.IsNULL() {
			return NULL
		}

		key = PyTuple_Pack(set, op)
		return key
	} else if PySlice_Check(op) {
		slice := asSlice(op)

		start_key := _PyCode_ConstantKey(ts, slice.start)
		if start_key.IsNULL() {
			return NULL
		}

		stop_key := _PyCode_ConstantKey(ts, slice.stop)
		if stop_key.IsNULL() {
			return NULL
		}

		step_key := _PyCode_ConstantKey(ts, slice.step)
		if step_key.IsNULL() {
			return NULL
		}

		slice_key := PySlice_New(start_key, stop_key, step_key)
		if slice_key.IsNULL() {
			return NULL
		}

		key = PyTuple_Pack(slice_key, op)
	} else {
		/* for other types, use the object identifier as a unique identifier
		 * to ensure that they are seen as unequal. */
		obj_id := builtin_id_of(op) // PyLong_FromVoidPtr(op)
		if obj_id.IsNULL() {
			return NULL
		}

		key = PyTuple_Pack(obj_id, op)
	}
	return key
}
