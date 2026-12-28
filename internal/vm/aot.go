package vm

// The runtime of compiled code (Hybrid AOT): orochi-compile translates some
// functions of a program to Go, and this file binds the code objects of
// those functions to the Go code, calls it in place of the interpreter, and
// gives it the interpreter's frames, guards and continuation. Package aotrt
// is the API of the generated code over it.
//
// orochi: none of this is CPython's. The rules that keep results,
// exceptions, tracebacks and frames the interpreter's:
//
//   - A compiled function runs in a frame of the interpreter's own, pushed
//     and popped as CALL_PY_EXACT_ARGS and RETURN_VALUE push and pop it, with
//     the same counts of the Python recursion. Before each call and each
//     stop it writes the registers that the interpreter would read from
//     there on, and the bound locals, to frame.localsplus, and the
//     instruction's index to frame.instrPtr.
//   - It performs an operation only when its result is the interpreter's.
//     Otherwise it stops: it continues the same frame in the interpreter at
//     that instruction (AOTContinue), or, after a callee's error, unwinds it
//     from the call (AOTContinueError). A float operation of two NaNs is
//     one of these: its result is the NaN that the machine code puts first,
//     and Go orders the operands of the interpreter's a + b as it likes. A
//     call of a builtin is another, except where it would be the
//     interpreter's cache hit, which changes no state of the interpreter
//     (AOTSqrt).
//   - Its code runs only while nothing needs the interpreter's own steps:
//     no monitoring and no step budget (AOTNoEntry). It enters only then,
//     and it tests them again after the code that could have turned them
//     on: a callee, and the pending work that it does itself (a signal, a
//     pending call, a GIL drop request, a collection, a frame sweep), where
//     the interpreter does it: at the frame's entry, at a back edge and
//     after the call of a C function (_CHECK_PERIODIC), with the frame's
//     registers written as the interpreter has them there (AOTDoPending).
//     The work can also write the frame's locals through a frame object's
//     f_locals: compiled code continues the frame in the interpreter when
//     the work changed one, or turned monitoring or a step budget on.
//   - The C recursion count of compiled code is one more than the
//     interpreter's at the same point, so that a continuation, whose
//     _PyEval_EvalFrameDefault counts one, runs at the interpreter's count:
//     CALL_PY_AOT counts one back around the compiled call, and a call from
//     Go (_PyFunction_Vectorcall) does not count the frame that the
//     interpreter would.
//   - At the first run of the CALL of a builtin, whose cache is empty, it
//     fills the cache with the interpreter's own code, as the interpreter's
//     run does, where the interpreter's generic call there and the cache
//     hit agree (aotFillNativeCall); then it computes the call as at the
//     hit.

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/tokenizer"
)

// AOTArg is the representation that a parameter of a compiled function
// needs, from its annotation: the entry guards check it at each call.
type AOTArg uint8

// The representations of the parameters of compiled functions.
const (
	AOTArgInt       AOTArg = iota + 1 // an int held in a Value (not a bool, an int subclass or an int past int64)
	AOTArgFloat                       // an exact float
	AOTArgBool                        // True or False
	AOTArgList                        // an exact list (not a subclass's instance); its items are checked where they are read
	AOTArgTuple                       // an exact tuple; its items are checked where they are read
	AOTArgAny                         // any object: nothing is checked
	AOTArgStr                         // an exact str
	AOTArgDict                        // an exact dict
	AOTArgSet                         // an exact set
	AOTArgDeque                       // an exact collections.deque
	AOTArgBytes                       // an exact bytes
	AOTArgByteArray                   // an exact bytearray
	aotArgKinds
)

// AOTFunc is a function that orochi-compile translated to Go: the key of the
// code object that it was compiled from, and its entry.
type AOTFunc struct {
	// Path is the path of the function's file inside the program, with
	// '/' separators. A code object whose co_filename is Path, or ends in
	// '/' and Path, can be bound.
	Path string
	// Qualname and Firstlineno are the code object's co_qualname and
	// co_firstlineno.
	Qualname    string
	Firstlineno int
	// Hash is AOTCodeHash of the code object.
	Hash [32]byte
	// Args are the representations of the parameters, in the order of their
	// registers: those by position, the keyword-only ones, *args (a tuple)
	// and **kwargs (a dict).
	Args []AOTArg
	// Entry runs the function on args, whose representations are Args, and
	// returns its result, or NULL with the exception set, or AOTRefused
	// when it did nothing and the interpreter has to make the call. It is
	// nil for a code object of which only loops are compiled. It reads args
	// before anything else runs.
	Entry func(ts *ThreadState, fn *PyFunctionObject, args []Value) Value
	// Start runs the code object from its first instruction in the frame that
	// the interpreter has pushed for it, for the calls that Entry does not
	// take and for code that no call runs. Its results are those of
	// AOTLoop.Enter. It is nil where there is none.
	Start func(ts *ThreadState, frame *AOTFrame) int
	// Loops are the compiled loops of the code object.
	Loops []AOTLoop
	// Closure is, of a function that frameless code calls as a method, the
	// names that it reads (AOTReady), or nil when there are none. It is
	// registered.
	Closure *AOTClosure
	// Small says that a call of Entry by the interpreter takes longer than to
	// interpret the function: only compiled code calls it.
	Small bool

	slot int // its index in aotEnv.funcs; 0 before AOTRegister
}

// aotKey is the part of a code object's key that the registry is indexed by.
type aotKey struct {
	qualname    string
	firstlineno int
}

// aotRegistry holds the registered compiled functions. n is their number,
// which _PyCode_New reads before it looks a code object up; slots, closures and
// globals are the numbers of the slots that AOTFuncs, AOTClosures and AOTGlobals
// have got.
var aotRegistry struct {
	n                        atomic.Int32
	mu                       sync.RWMutex
	funcs                    map[aotKey][]*AOTFunc
	slots, closures, globals int
}

// AOTRegister registers the compiled function f, for the code objects made
// from then on.
func AOTRegister(f *AOTFunc) {
	if f == nil || f.Entry == nil && f.Start == nil && len(f.Loops) == 0 || f.Path == "" || f.Qualname == "" {
		panic("orochi: AOTRegister of an incomplete AOTFunc")
	}
	for _, a := range f.Args {
		if a < AOTArgInt || a >= aotArgKinds {
			panic("orochi: AOTRegister of an AOTFunc with an unknown AOTArg")
		}
	}
	key := aotKey{f.Qualname, f.Firstlineno}
	aotRegistry.mu.Lock()
	defer aotRegistry.mu.Unlock()
	if aotRegistry.funcs == nil {
		aotRegistry.funcs = make(map[aotKey][]*AOTFunc)
	}
	aotRegistry.funcs[key] = append(aotRegistry.funcs[key], f)
	aotRegistry.n.Add(1)
	aotRegistry.slots++
	f.slot = aotRegistry.slots
}

// aotBind binds co to its compiled function, if one is registered: one of
// its key whose hash is co's. _PyCode_New calls it once the registry is not
// empty.
func aotBind(co *PyCodeObject) {
	f := aotRegistered(co)
	if f == nil && aotTestCode != nil {
		f = aotTestCode(co)
	}
	co.setAOT(f)
}

// setAOT makes f, which may be nil, the compiled function of co.
func (co *PyCodeObject) setAOT(f *AOTFunc) {
	co.coAOT = f
	if f != nil && f.Small && !aotKeep.Load() {
		co.coAOTEntry = aotEntryOff
	}
	co.setExactArgs()
}

// setAOTEntry sets coAOTEntry.
func (co *PyCodeObject) setAOTEntry(entry uint8) {
	co.coAOTEntry = entry
	co.setExactArgs()
}

// setExactArgs sets coExactArgs after a change of what it depends on.
func (co *PyCodeObject) setExactArgs() {
	co.coExactArgs = -1
	if co.coSimpleCall && !aotHasEntry(co) {
		co.coExactArgs = int32(co.coArgcount)
	}
}

// aotTestCode, which only tests set, returns compiled code for a code object
// for which none is registered, or nil.
var aotTestCode func(co *PyCodeObject) *AOTFunc

// aotRegistered returns the registered compiled function of co, or nil.
func aotRegistered(co *PyCodeObject) *AOTFunc {
	if co.coQualname == nil || co.coFilename == nil {
		return nil
	}
	key := aotKey{co.coQualname.goString(), int(co.coFirstlineno)}
	aotRegistry.mu.RLock()
	funcs := aotRegistry.funcs[key]
	aotRegistry.mu.RUnlock()
	if len(funcs) == 0 {
		return nil
	}
	filename := co.coFilename.goString()
	if os.PathSeparator != '/' {
		filename = strings.ReplaceAll(filename, string(os.PathSeparator), "/")
	}
	var hash [32]byte
	hashed := false
	for _, f := range funcs {
		if f.Entry != nil && !aotCanEnter(co, len(f.Args)) || filename != f.Path && !strings.HasSuffix(filename, "/"+f.Path) {
			continue
		}
		if !hashed {
			h, ok := AOTCodeHash(co)
			if !ok {
				return nil
			}
			hash, hashed = h, true
		}
		if hash == f.Hash {
			return f
		}
	}
	return nil
}

// AOTCodeHash returns the SHA-256 of what binds compiled code to the code
// object co: its instructions, constants, names, variables, flags, sizes,
// exception table, name, qualified name and first line, and those of the
// code objects among its constants. It leaves out co_filename, which is
// where the program runs from, and the positions of the instructions,
// which the frames take from the code object. ok is false when a constant
// is of a type that the hash does not cover. Making the hash runs no
// Python code.
func AOTCodeHash(co *PyCodeObject) (sum [32]byte, ok bool) {
	var w aotHashWriter
	if !w.code(co, 0) {
		return sum, false
	}
	return sha256.Sum256(w.buf), true
}

// aotHashWriter writes the canonical form of code objects and constants
// that AOTCodeHash hashes. It does not use marshal, which raises an audit
// event and writes the interned state of strings.
type aotHashWriter struct {
	buf []byte
	// noLines leaves the first lines of the code objects out (AOTBodyHash).
	noLines bool
}

func (w *aotHashWriter) tag(b byte)      { w.buf = append(w.buf, b) }
func (w *aotHashWriter) uint(v uint64)   { w.buf = binary.AppendUvarint(w.buf, v) }
func (w *aotHashWriter) int(v int64)     { w.buf = binary.AppendVarint(w.buf, v) }
func (w *aotHashWriter) bytes(b []byte)  { w.uint(uint64(len(b))); w.buf = append(w.buf, b...) }
func (w *aotHashWriter) string(s string) { w.uint(uint64(len(s))); w.buf = append(w.buf, s...) }
func (w *aotHashWriter) float(f float64) {
	w.buf = binary.LittleEndian.AppendUint64(w.buf, math.Float64bits(f))
}
func (w *aotHashWriter) str(s *StrObject) { w.tag('s'); w.codePoints(s) }

func (w *aotHashWriter) codePoints(s *StrObject) {
	n := PyUnicode_GET_LENGTH(s)
	w.uint(uint64(n))
	for i := 0; i < n; i++ {
		w.buf = binary.LittleEndian.AppendUint32(w.buf, uint32(PyUnicode_READ_CHAR(s, i)))
	}
}

// aotHashMaxDepth bounds the nesting of the constants that the hash takes.
const aotHashMaxDepth = 100

func (w *aotHashWriter) code(co *PyCodeObject, depth int) bool {
	w.tag('c')
	w.int(int64(co.coArgcount))
	w.int(int64(co.coPosonlyargcount))
	w.int(int64(co.coKwonlyargcount))
	w.int(int64(co.stacksize()))
	w.int(int64(co.coFlags))
	if !w.noLines {
		w.int(int64(co.coFirstlineno))
	}
	w.string(PyBytes_AS_STRING(marshal_code_bytes(co)))
	w.string(PyBytes_AS_STRING(marshal_exceptiontable(co)))
	if !w.object(co.coConsts.value(), depth+1) || !w.names(co.names(), depth+1) || !w.names(co.localsplusnames(), depth+1) {
		return false
	}
	w.bytes(co.kinds())
	w.str(co.coName)
	w.str(co.coQualname)
	return true
}

// names writes the tuple of the strs names, as object does.
func (w *aotHashWriter) names(names []*StrObject, depth int) bool {
	if depth > aotHashMaxDepth || depth == aotHashMaxDepth && len(names) != 0 {
		return false
	}
	w.tag('t')
	w.uint(uint64(len(names)))
	for _, s := range names {
		w.str(s)
	}
	return true
}

func (w *aotHashWriter) object(v Value, depth int) bool {
	if depth > aotHashMaxDepth {
		return false
	}
	switch {
	case Is(v, Py_None):
		w.tag('N')
	case Is(v, Py_Ellipsis):
		w.tag('E')
	case Is(v, Py_True):
		w.tag('T')
	case Is(v, Py_False):
		w.tag('F')
	case v.isSmallInt():
		w.tag('i')
		w.int(v.smallInt())
	case Py_IS_TYPE(v, &PyLong_Type):
		small, b := longValue(v)
		if b == nil {
			w.tag('i')
			w.int(small)
		} else {
			w.tag('I')
			w.int(int64(b.Sign()))
			w.bytes(b.Bytes())
		}
	case v.isInlineFloat():
		w.tag('f')
		w.float(v.inlineFloat())
	case Py_IS_TYPE(v, &PyFloat_Type):
		w.tag('f')
		w.float(PyFloat_AS_DOUBLE(v))
	case PyComplex_CheckExact(v):
		c := asComplex(v).cval
		w.tag('j')
		w.float(c.real)
		w.float(c.imag)
	case PyUnicode_CheckExact(v):
		w.str(asStr(v))
	case PyBytes_CheckExact(v):
		w.tag('b')
		w.string(PyBytes_AS_STRING(v))
	case PyTuple_CheckExact(v):
		items := asTuple(v).ObItem
		w.tag('t')
		w.uint(uint64(len(items)))
		for _, item := range items {
			if !w.object(item, depth+1) {
				return false
			}
		}
	case PyFrozenSet_CheckExact(v):
		// The items in the order of their canonical forms, as marshal
		// orders them by theirs (bpo-37596).
		var items [][]byte
		pos := 0
		var item Value
		var hash Py_hash_t
		for _PySet_NextEntryRef(v, &pos, &item, &hash) {
			iw := aotHashWriter{noLines: w.noLines}
			if !iw.object(item, depth+1) {
				return false
			}
			items = append(items, iw.buf)
		}
		slices.SortFunc(items, func(a, b []byte) int { return strings.Compare(string(a), string(b)) })
		w.tag('z')
		w.uint(uint64(len(items)))
		for _, item := range items {
			w.bytes(item)
		}
	case PySlice_Check(v):
		s := asSlice(v)
		w.tag('l')
		if !w.object(s.start, depth+1) || !w.object(s.stop, depth+1) || !w.object(s.step, depth+1) {
			return false
		}
	case PyCode_Check(v):
		return w.code(asCode(v), depth+1)
	default:
		return false
	}
	return true
}

// The calls of compiled code.

// aotHasEntry reports whether a call of a function whose code is co can run
// compiled code (AOTFunc.Entry): aotEnterGeneric makes it when it is a simple
// positional one (coSimpleCall), and aotEnterBound otherwise.
func aotHasEntry(co *PyCodeObject) bool {
	return co.coAOT != nil && co.coAOT.Entry != nil && co.coAOTEntry != aotEntryOff
}

// aotEnter runs the compiled code of fn on args, for a call that has passed
// aotEntryGuards.
func aotEnter(ts *ThreadState, fn *PyFunctionObject, args []Value) Value {
	if fn.funcCode.coAOTEntry != aotEntryOn {
		return aotEntryTiming(ts, fn, args)
	}
	if env := aotTimed(ts); env != nil {
		return aotEnterWatched(ts, env, fn, args)
	}
	return fn.funcCode.coAOT.Entry(ts, fn, args)
}

// AOTNoEntry reports whether compiled code may not run now: monitoring is
// on (the interpreter fires the events of the frame's code, and PY_START at
// its entry), or the thread's Run has a step budget (the interpreter counts
// the steps of the entry and of the back edges, steps.go). Compiled code
// tests it at its entry, and again after the code that could have turned
// either on: a callee, and the pending work that it does. Pending work does
// not keep compiled code out: it does the work at its entry, as the
// interpreter does it at RESUME.
func AOTNoEntry(ts *ThreadState) bool {
	return ts.evalBreakerBits.Load()&(_PY_MONITORING_ACTIVE_BIT|_PY_STEPS_BIT) != 0
}

// aotEntryGuards reports whether compiled code may run the call of f with
// args, a call whose frame the interpreter would push now: no monitoring or
// step budget (AOTNoEntry), room in both recursion counts, and arguments of
// the representations of f's parameters. The C count is the compiled one:
// a call from Go has the interpreter's, whose _PyEval_EvalFrameDefault
// would count one and raise at zero, and CALL_PY_AOT has counted one back.
// Compiled code also needs room on the goroutine's stack (aotStackRoom).
func aotEntryGuards(ts *ThreadState, f *AOTFunc, args []Value) bool {
	if AOTNoEntry(ts) || ts.pyRecursionRemaining <= 0 || ts.cRecursionRemaining <= 1 || len(args) != len(f.Args) || !aotStackRoom() {
		return false
	}
	for i, a := range f.Args {
		v := args[i]
		switch a {
		case AOTArgInt:
			if v.O != smallIntObject {
				return false
			}
		case AOTArgFloat:
			if v.O != floatObject {
				return false
			}
		case AOTArgBool:
			if v.O != Py_True.O && v.O != Py_False.O {
				return false
			}
		case AOTArgList:
			if v.O == nil || v.O.ObType != &PyList_Type {
				return false
			}
		case AOTArgTuple:
			if v.O == nil || v.O.ObType != &PyTuple_Type {
				return false
			}
		case AOTArgAny:
		case AOTArgStr:
			if v.O == nil || v.O.ObType != &PyUnicode_Type {
				return false
			}
		case AOTArgDict:
			if v.O == nil || v.O.ObType != &PyDict_Type {
				return false
			}
		case AOTArgSet:
			if v.O == nil || v.O.ObType != &PySet_Type {
				return false
			}
		case AOTArgDeque:
			if v.O == nil || v.O.ObType != &deque_type {
				return false
			}
		case AOTArgBytes:
			if v.O == nil || v.O.ObType != &PyBytes_Type {
				return false
			}
		case AOTArgByteArray:
			if v.O == nil || v.O.ObType != &PyByteArray_Type {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// fillAOTCallCache turns the cacheCallPySimple entry that
// fillSimpleCallCache has just made at pc into CALL_PY_AOT, for a callee
// whose code is compiled: the same cache, in an OpCallNative, so that the
// inline call paths of OpCallPySimple test nothing for it, and evalFast
// reaches it through its one call (callNativeRun, then callNativeFast).
func fillAOTCallCache(ownerCode *PyCodeObject, pc int) {
	cacheAt(ownerCode, pc).kind = cacheCallPyAOT
	ownerCode.code[pc].Op = bytecode.OpCallNative
}

// aotCallSite is CALL_PY_AOT, the case cacheCallPyAOT of callNativeFast for
// the OpCallNative in at pc: the guard of the cache (a function with the code
// of the cached one, as each run of a def statement makes one, and the number
// of arguments) and, when exec is set, the entry
// guards and the compiled call. A call whose entry guards fail is
// nativeCallRefused: the interpreter makes it, and the site keeps its cache.
func aotCallSite(ts *ThreadState, frame *_PyInterpreterFrame, in *bytecode.Instr, c *inlineCache, pc int, regs []Value, args0, total int32, exec bool) int {
	callable := regLoad(regs, in.B)
	if !Py_IS_TYPE(callable, &PyFunction_Type) {
		return nativeCallMiss
	}
	fn := asFunction(callable)
	code := fn.funcCode
	if !c.entry.is(unsafe.Pointer(code)) || int(total) != code.coArgcount {
		return nativeCallMiss
	}
	if !aotHasEntry(code) {
		// The site calls the interpreter's function from now on, which does
		// not count as one more kind of call.
		if exec {
			c.kind = cacheEmpty
		}
		return nativeCallMiss
	}
	if !exec {
		return nativeCallHit
	}
	args := regs[args0 : args0+total : args0+total]
	// The compiled count of the C recursion is one more than the
	// interpreter's (see the top of the file).
	ts.cRecursionRemaining++
	if ts.aotRefused || !aotEntryGuards(ts, code.coAOT, args) {
		ts.cRecursionRemaining--
		ts.aotRefused = true
		return nativeCallRefused
	}
	frame.instrPtr = pc
	res := aotEnter(ts, fn, args)
	ts.cRecursionRemaining--
	if res.IsNULL() {
		// The driver unwinds from frame.instrPtr, this instruction.
		return nativeCallFail
	}
	if aotIsRefused(res) {
		ts.aotRefused = true
		return nativeCallRefused
	}
	regStore(regs, in.A, res)
	return nativeCallHit
}

// aotEnterGeneric is the entry of compiled code from the interpreter's
// generic CALL and CALL_FUNCTION_EX paths, at pc of frame: the same entry
// guards and C recursion count as CALL_PY_AOT's. fn's code is compiled and
// the call is a simple positional one. entered is false when an entry guard
// fails: nothing of the call happened, and the interpreter pushes its frame
// as before.
func aotEnterGeneric(ts *ThreadState, frame *_PyInterpreterFrame, pc int, fn *PyFunctionObject, args []Value) (res Value, entered bool) {
	code := fn.funcCode
	if ts.aotRefused {
		// The compiled code of the call's site has just refused it.
		ts.aotRefused = false
		aotNoteRefused(ts, code)
		return NULL, false
	}
	// The compiled count of the C recursion is one more than the
	// interpreter's (see the top of the file).
	ts.cRecursionRemaining++
	if !aotEntryGuards(ts, code.coAOT, args) {
		ts.cRecursionRemaining--
		aotNoteRefused(ts, code)
		return NULL, false
	}
	frame.instrPtr = pc
	res = aotEnter(ts, fn, args)
	ts.cRecursionRemaining--
	if aotIsRefused(res) {
		aotNoteRefused(ts, code)
		return NULL, false
	}
	return res, true
}

// aotVectorcall is the call of fn, whose code is compiled, from Go
// (_PyFunction_Vectorcall) with the positional arguments args. ok is false
// when an entry guard fails: the interpreter makes the call.
//
// The entry gets a copy of args, in the thread's buffer (aotArgs). It is called
// through a func value, which Go's escape analysis does not see into: args
// itself would escape, and with it the argument array of every Go caller of
// _PyFunction_Vectorcall (the []Value literals of the slot wrappers, of map, of
// sorted's key and so on), which would then be allocated on the heap whether the
// callee is compiled or not.
func aotVectorcall(ts *ThreadState, fn *PyFunctionObject, args []Value) (res Value, ok bool) {
	if len(args) != fn.funcCode.coArgcount {
		return NULL, false
	}
	if !aotEntryGuards(ts, fn.funcCode.coAOT, args) {
		aotNoteRefused(ts, fn.funcCode)
		return NULL, false
	}
	own := aotArgs(ts, len(args))
	copy(own, args)
	res = aotEnter(ts, fn, own)
	clear(own)
	if aotIsRefused(res) {
		aotNoteRefused(ts, fn.funcCode)
		return NULL, false
	}
	return res, true
}

// The API of the generated code (package aotrt). The functions are small, so
// that the wrappers of aotrt inline them.

// AOTFrame is the frame of a compiled function: the interpreter's frame.
type AOTFrame = _PyInterpreterFrame

// AOTPush pushes the frame of a call of fn, whose code is compiled, as the
// interpreter's inline call pushes it (_PyEvalFramePushAndInitSimple and the
// recursion count of the frame's entry), and makes it the current frame. The
// caller has checked the entry guards (aotEntryGuards, AOTCanCall) and writes
// the arguments to their registers.
func AOTPush(ts *ThreadState, fn *PyFunctionObject) *AOTFrame {
	code := fn.funcCode
	frame, fastFrame := _PyThreadState_PushFrameFast(ts, code.coFramesize)
	if !fastFrame {
		frame = _PyThreadState_PushFrame(ts, code.coFramesize)
	}
	_PyFrame_Initialize(ts, frame, fn, NULL, code, ts.currentFrame)
	for i := code.coArgcount; i < code.coNlocalsplus; i++ {
		frame.localsplus[i].O = nil
	}
	framestressPoisonFrame(frame)
	ts.currentFrame = frame
	ts.pyRecursionRemaining--
	return frame
}

// AOTPop pops frame, the current frame, as RETURN_VALUE at the instruction pc
// pops it. The caller has written the bound locals: a frame object of the
// frame takes them, and its line comes from pc.
func AOTPop(ts *ThreadState, frame *AOTFrame, pc int) {
	frame.instrPtr = pc
	_Py_LeaveRecursiveCallPy(ts)
	ts.currentFrame = frame.previous
	clear_thread_frame(ts, frame)
}

// AOTContinue runs frame, the current frame of compiled code, in the
// interpreter from the instruction pc to its end, and returns its result,
// or NULL with the exception set. The registers that the instruction and
// the rest of the code read are written. The interpreter pops the frame.
func AOTContinue(ts *ThreadState, frame *AOTFrame, pc int) Value {
	direct := aotLeft(ts, _PyFrame_GetCode(frame), 0, aotLeaveCost)
	res := aotContinue(ts, frame, pc)
	if direct {
		aotResumed(ts)
	}
	return res
}

// aotContinue is AOTContinue for a frame whose stop is counted or is none.
func aotContinue(ts *ThreadState, frame *AOTFrame, pc int) Value {
	frame.instrPtr = pc
	// _PyEval_EvalFrame links the frame and counts its recursion
	// again.
	ts.currentFrame = frame.previous
	_Py_LeaveRecursiveCallPy(ts)
	return _PyEval_EvalFrame(ts, frame, false)
}

// AOTContinueError is AOTContinue for the call at pc, whose callee returned
// NULL: the interpreter adds the frame's traceback entry and unwinds it, as
// at a call that failed. It returns NULL, or the result of a handler of the
// exception.
func AOTContinueError(ts *ThreadState, frame *AOTFrame, pc int) Value {
	frame.instrPtr = pc
	ts.currentFrame = frame.previous
	_Py_LeaveRecursiveCallPy(ts)
	// The throwflag branch of _PyEval_EvalFrameDefault reads and clears
	// the mark; the clear below is for its return before that branch.
	ts.aotThrow = true
	res := _PyEval_EvalFrameDefault(ts, frame, true, 0)
	ts.aotThrow = false
	return res
}

// AOTSetInt writes the int v to register i of frame.
func AOTSetInt(frame *AOTFrame, i int, v int64) {
	frame.localsplus[i] = Value{N: uint64(v), O: smallIntObject}
}

// AOTSetFloat writes the float v to register i of frame.
func AOTSetFloat(frame *AOTFrame, i int, v float64) {
	frame.localsplus[i] = Value{N: math.Float64bits(v), O: floatObject}
}

// AOTSetBool writes the bool v to register i of frame.
func AOTSetBool(frame *AOTFrame, i int, v bool) {
	if v {
		frame.localsplus[i] = Py_True
	} else {
		frame.localsplus[i] = Py_False
	}
}

// AOTSetValue writes v to register i of frame.
func AOTSetValue(frame *AOTFrame, i int, v Value) { frame.localsplus[i] = v }

// AOTSetRangeIter writes to register i of frame the iterator of a range of
// ints that GET_ITER makes, part way: its next item is start, then length-1
// more by step (range_iter's fast_range_iter).
func AOTSetRangeIter(frame *AOTFrame, i int, start, step, length int64) {
	frame.localsplus[i] = fast_range_iter(start, 0, step, length)
}

// AOTSetPC writes the index of the instruction that frame runs, before a
// call.
func AOTSetPC(frame *AOTFrame, pc int) { frame.instrPtr = pc }

// AOTCanCall reports whether compiled code may call compiled code now, as
// the interpreter's inline call would enter it: the Python recursion has
// room. Compiled code runs only while neither monitoring nor a step budget
// is on: it is entered only where they are off (aotEntryGuards), and it
// tests them where they can come on, after its pending work and after its
// calls of code that runs in the interpreter (AOTNoEntry), where it stops.
// So the call does not test them. The callee does pending work at its
// entry. The goroutine's stack has room as well (aotStackRoom).
func AOTCanCall(ts *ThreadState) bool {
	return ts.pyRecursionRemaining > 0 && aotStackRoom()
}

// aotMaxStack is the size of a goroutine's stack up to which the interpreter
// enters compiled code. The interpreter runs the calls of Python functions in
// one Go frame, and compiled code nests Go frames: its own, and those of the
// interpreter that goes on where it stops. Go ends the process when a stack
// gets too large (maxNativeStack), which a recursion limit set high enough
// would reach.
const aotMaxStack = 64 << 20

// aotStackRoom reports whether compiled code may run at the present depth of
// the goroutine's stack; where it may not, the interpreter makes the call.
func aotStackRoom() bool { return goroutine_stack_used() < aotMaxStack }

// AOTMonitoring reports whether monitoring is on: after a call returns,
// compiled code stops when a callee turned it on.
func AOTMonitoring(ts *ThreadState) bool { return ts.monitoringActive }

// AOTBreaker reports whether the eval breaker is set, which a frame's entry
// (RESUME) and a loop's back edge (JUMP_BACKWARD) check.
func AOTBreaker(ts *ThreadState) bool { return ts.evalBreaker() }

// AOTPending reports whether the check that ends the call of a C function
// (CALL's _CHECK_PERIODIC) has work to do.
func AOTPending(ts *ThreadState) bool { return pendingBreaker(ts) }

// The results of AOTDoPending, which say how compiled code goes on after
// pending work.
const (
	// AOTPendingGoOn: the compiled code goes on with the values it holds.
	AOTPendingGoOn = iota
	// AOTPendingRaised: the work raised; the frame unwinds from the check.
	AOTPendingRaised
	// AOTPendingLocals: the work wrote a local of the frame through a frame
	// object's f_locals.
	AOTPendingLocals
	// AOTPendingBreaker: the work turned monitoring or a step budget on.
	AOTPendingBreaker
)

// AOTDoPending does the pending work of the check at the instruction pc of
// frame, whose registers are written: at the frame's entry, at a back edge
// or after the call of a C function, as the interpreter does it there.
// There is no step budget (AOTNoEntry), so the interpreter's
// _Py_HandlePendingStep of the entry and the back edge is the
// _Py_HandlePending of the call. The work can run Python code (a signal
// handler, a finalizer, another thread while the GIL is dropped), which can
// write the frame's locals through a frame object's f_locals, a frame object
// that the work itself can make (the frame of a signal handler): that is
// AOTPendingLocals. Monitoring or a step budget that is on after the work
// (AOTNoEntry) is AOTPendingBreaker.
func AOTDoPending(ts *ThreadState, frame *AOTFrame, pc, _ int) int {
	frame.instrPtr = pc
	if _Py_HandlePending(ts) != 0 {
		return AOTPendingRaised
	}
	if aotLocalsWritten(frame) {
		return AOTPendingLocals
	}
	if AOTNoEntry(ts) {
		return AOTPendingBreaker
	}
	return AOTPendingGoOn
}

// aotLocalsWritten reports whether a register of frame was written through
// f_locals since the frame's compiled code began.
func aotLocalsWritten(frame *AOTFrame) bool {
	f := frame.frameObj
	return f != nil && f.fLocalsWritten
}

// AOTCallee returns the function v when it is a function whose code is
// compiled to f and in use, as a call of compiled code from compiled code needs;
// nil otherwise.
func AOTCallee(v Value, f *AOTFunc) *PyFunctionObject {
	if v.O == nil || v.O.ObType != &PyFunction_Type {
		return nil
	}
	fn := cast[PyFunctionObject](v.O)
	if fn.funcCode.coAOT != f || aotDirectOff(fn.funcCode) {
		return nil
	}
	return fn
}

// AOTLoadGlobal is the LOAD_GLOBAL at pc of frame of the name at nameIndex
// in co_names, through the instruction's own cache: the value, or ok false
// when the name could be found only by running the instruction (a dict that
// is not exact, a table with keys that are not str, a missing name). A
// missing cache entry is filled as the interpreter fills it.
func AOTLoadGlobal(ts *ThreadState, frame *AOTFrame, pc, nameIndex int) (Value, bool) {
	code := cast[PyCodeObject](frame.fExecutable)
	name := code.nameAt(nameIndex)
	c := cacheAt(code, pc)
	switch c.kind {
	case cacheGlobal:
		if cacheGlobalsIs(c, frame.fGlobals) {
			if value, ok := dictEntryCacheHit(frame.fGlobals, c.shapeOrBuiltins, cacheDictEntry(c), name); ok {
				return value, true
			}
		}
	case cacheBuiltin:
		if cacheGlobalsIs(c, frame.fGlobals) && cacheBuiltins(c) == frame.fBuiltins &&
			frame.fGlobals.maVersion == c.globalsVersion() && frame.fBuiltins.maVersion == c.builtinsVersion() {
			if value, ok := builtinEntryCacheHit(cacheDictEntry(c), name); ok {
				return value, true
			}
		}
	}
	return aotLoadGlobalMiss(ts, frame, code, c, pc, name)
}

// aotLoadGlobalMiss is AOTLoadGlobal when the cache does not hit: the
// lookups of _PyDict_LoadGlobal in exact dicts whose keys are all str,
// which run no Python code, and the cache entry of loadGlobalCacheMiss.
func aotLoadGlobalMiss(ts *ThreadState, frame *AOTFrame, code *PyCodeObject, c *inlineCache, pc int, name Value) (Value, bool) {
	globals, builtins := frame.fGlobals, frame.fBuiltins
	if globals == nil || builtins == nil || !PyAnyDict_CheckExact(globals.value()) ||
		!PyAnyDict_CheckExact(builtins.value()) || !DK_IS_UNICODE(globals.maKeys) {
		return NULL, false
	}
	if entry, ok := dictEntryForStr(ts, globals, name); ok {
		if PyLazyImport_CheckExact(entry.meValue) {
			// The interpreter's run of the instruction reifies it; no
			// cache is filled from a lazy value.
			return NULL, false
		}
		fillGlobalCache(c, globals, entry, name)
		syncSiteOp(code, pc)
		return entry.meValue, true
	}
	entry, ok := dictEntryForStr(ts, builtins, name)
	if !ok {
		return NULL, false
	}
	if PyLazyImport_CheckExact(entry.meValue) {
		return NULL, false
	}
	fillBuiltinCache(c, globals, builtins, entry, name)
	syncSiteOp(code, pc)
	return entry.meValue, true
}

// AOTLoadModuleAttr is the LOAD_ATTR or LOAD_METHOD at pc of frame of the
// name at nameIndex in co_names from module, when module is an exact module
// that has the name in its dict: the value, through the instruction's
// cache, which a miss fills as the interpreter fills it. ok is false
// otherwise: the instruction is to run.
func AOTLoadModuleAttr(ts *ThreadState, frame *AOTFrame, pc, nameIndex int, module Value) (Value, bool) {
	code := cast[PyCodeObject](frame.fExecutable)
	name := asStr(code.nameAt(nameIndex))
	c := cacheAt(code, pc)
	if c.kind == cacheModuleAttr {
		if value, ok := moduleAttrCacheHit(module, c, name); ok {
			return value, true
		}
	}
	return aotLoadModuleAttrMiss(ts, code, c, pc, name, module)
}

// aotLoadModuleAttrMiss is AOTLoadModuleAttr when the cache does not hit.
// The module type has no attribute of the name, so module_getattro finds
// the dict's value, and the lookup of the str key in a table of str keys
// runs no Python code.
func aotLoadModuleAttrMiss(ts *ThreadState, code *PyCodeObject, c *inlineCache, pc int, name *StrObject, module Value) (Value, bool) {
	if !PyModule_CheckExact(module) || asModule(module).mdDict == nil || !_PyType_Lookup(ts, &PyModule_Type, name).IsNULL() {
		return NULL, false
	}
	entry, ok := dictEntryForStr(ts, asModule(module).mdDict, name.value())
	if !ok {
		return NULL, false
	}
	value := entry.meValue
	if PyLazyImport_CheckExact(value) {
		// The interpreter's run of the instruction reifies it.
		return NULL, false
	}
	if (c.kind == cacheEmpty || c.kind == cacheModuleAttr) && fillModuleAttrCache(ts, module, name, c) {
		registerPythonFunctionCache(ts, code, pc)
		noteAttrCacheFill(c)
		syncSiteOp(code, pc)
	}
	return value, true
}

// AOTIsRange reports whether v is the builtin range.
func AOTIsRange(v Value) bool { return Is(v, typeValue(&PyRange_Type)) }

// AOTMath names a function of the math module that compiled code computes
// itself.
type AOTMath uint8

// The functions of the math module that compiled code computes.
const (
	AOTMathSqrt AOTMath = iota + 1
)

// AOTSqrt is math.sqrt(x) for compiled code, called where the CALL at pc of
// frame calls the builtin (AOTIsMath) with the float x: math_1 with
// libm_sqrt, without the boxing. It computes only what the interpreter's
// cache hit of that CALL (CALL_BUILTIN_O, callNativeRun) computes, which
// changes no state of the interpreter. ok is false otherwise: at a CALL that
// has not run or whose cache is of another kind, whose generic call counts
// the C recursion and raises at one less; at a C recursion count at which
// the hit fails (the count of compiled code is one more than the
// interpreter's); and where math_1 would raise. The interpreter then makes
// the call.
func AOTSqrt(ts *ThreadState, frame *AOTFrame, pc int, x float64) (float64, bool) {
	code := cast[PyCodeObject](frame.fExecutable)
	if code.code[pc].Op != bytecode.OpCallNative || cacheAt(code, pc).kind != cacheCallNativeBuiltinO || ts.cRecursionRemaining <= 1 {
		return 0, false
	}
	ts.errno = 0
	r := libm_sqrt(x)
	if math.IsNaN(r) && !math.IsNaN(x) || math.IsInf(r, 0) && isfinite(x) {
		return 0, false
	}
	return r, true
}

// AOTAsInt returns the int that v holds, and whether v holds one (an int
// held in a Value).
func AOTAsInt(v Value) (int64, bool) { return int64(v.N), v.O == &smallIntHeader }

// AOTAsFloat returns the float that v holds, and whether v is a float.
func AOTAsFloat(v Value) (float64, bool) { return math.Float64frombits(v.N), v.O == &floatHeader }

// AOTInt and AOTFloat are MakeInt and MakeFloat.
func AOTInt(i int64) Value     { return Value{N: uint64(i), O: &smallIntHeader} }
func AOTFloat(f float64) Value { return Value{N: math.Float64bits(f), O: &floatHeader} }

// AOTAsBool returns the bool that v is, and whether v is True or False.
func AOTAsBool(v Value) (bool, bool) {
	return v.O == Py_True.O, v.O == Py_True.O || v.O == Py_False.O
}

// The operations of generated code beyond those of the hand-written
// kernels: the frame's locals after a call, the builtins and the math
// functions where the interpreter's call would be its cache hit, and the
// cores of the float, int and range operations. Each calls the core that
// the interpreter's own operation calls.

// AOTLocal returns register i of frame, which compiled code reads after a
// call of compiled code, when a frame object of the frame exists: code
// that ran during the call may have written the frame's locals through its
// f_locals (PEP 667).
func AOTLocal(frame *AOTFrame, i int) Value { return frame.localsplus[i] }

// AOTHasFrameObject reports whether frame has a frame object. Without one,
// no f_locals proxy of the frame exists: nothing but the compiled code
// writes its locals.
func AOTHasFrameObject(frame *AOTFrame) bool { return frame.frameObj != nil }

// AOTSetRange writes to register i of frame the range of the ints start,
// stop and step (step not zero), as the call of range makes it
// (make_range_object).
func AOTSetRange(ts *ThreadState, frame *AOTFrame, i int, start, stop, step int64) {
	frame.localsplus[i] = valueOf(make_range_object(ts, &PyRange_Type, MakeInt(start), MakeInt(stop), MakeInt(step)))
}

// AOTRangeIterLength is the length of the int64 iterator that GET_ITER
// makes of the range of the ints start, stop and step (range_iter); ok is
// false where it makes a longrange_iterator.
func AOTRangeIterLength(start, stop, step int64) (int64, bool) {
	return range_iter_length(start, stop, step)
}

// AOTBuiltin names a builtin that compiled code calls.
type AOTBuiltin uint8

// The builtins that compiled code calls.
const (
	AOTBuiltinAbs AOTBuiltin = iota + 1
	AOTBuiltinBool
	AOTBuiltinFloat
	AOTBuiltinInt
	AOTBuiltinMax
	AOTBuiltinMin
	AOTBuiltinRange
	AOTBuiltinLen
	AOTBuiltinOrd
	AOTBuiltinChr
	AOTBuiltinIsinstance
	AOTBuiltinSuper
	AOTBuiltinStr
	AOTBuiltinRepr
	AOTBuiltinASCII
	AOTBuiltinBytes
	AOTBuiltinByteArray
	AOTBuiltinFormat
	AOTBuiltinDict
	AOTBuiltinEnumerate
	AOTBuiltinList
	AOTBuiltinReversed
	AOTBuiltinSet
	AOTBuiltinTuple
	AOTBuiltinDeque // collections.deque, which is none of the module builtins
	AOTBuiltinZip
	AOTBuiltinAll
	AOTBuiltinAny
	AOTBuiltinDivmod
	AOTBuiltinPow
	AOTBuiltinRound
	AOTBuiltinSorted
	AOTBuiltinSum
	AOTBuiltinID
)

// AOTIsBuiltin reports whether v is the builtin b: the type itself for int,
// float, bool, range and super, and the builtin function of the module builtins
// for the others.
func AOTIsBuiltin(v Value, b AOTBuiltin) bool {
	switch b {
	case AOTBuiltinBool:
		return Is(v, typeValue(&PyBool_Type))
	case AOTBuiltinFloat:
		return Is(v, typeValue(&PyFloat_Type))
	case AOTBuiltinInt:
		return Is(v, typeValue(&PyLong_Type))
	case AOTBuiltinRange:
		return Is(v, typeValue(&PyRange_Type))
	case AOTBuiltinSuper:
		return Is(v, typeValue(&PySuper_Type))
	case AOTBuiltinStr:
		return Is(v, typeValue(&PyUnicode_Type))
	case AOTBuiltinBytes:
		return Is(v, typeValue(&PyBytes_Type))
	case AOTBuiltinByteArray:
		return Is(v, typeValue(&PyByteArray_Type))
	case AOTBuiltinDeque:
		return Is(v, typeValue(&deque_type))
	case AOTBuiltinDict:
		return Is(v, typeValue(&PyDict_Type))
	case AOTBuiltinEnumerate:
		return Is(v, typeValue(&PyEnum_Type))
	case AOTBuiltinList:
		return Is(v, typeValue(&PyList_Type))
	case AOTBuiltinReversed:
		return Is(v, typeValue(&PyReversed_Type))
	case AOTBuiltinSet:
		return Is(v, typeValue(&PySet_Type))
	case AOTBuiltinTuple:
		return Is(v, typeValue(&PyTuple_Type))
	case AOTBuiltinZip:
		return Is(v, typeValue(&PyZip_Type))
	}
	if v.O == nil || v.O.ObType != &PyCFunction_Type {
		return false
	}
	ml := cast[PyCFunctionObject](v.O).mMl
	switch b {
	case AOTBuiltinAbs:
		meth, ok := ml.MlMeth.(methO)
		return ok && ml.MlFlags == METH_O && isFunc(meth, builtin_abs)
	case AOTBuiltinLen:
		meth, ok := ml.MlMeth.(methO)
		return ok && ml.MlFlags == METH_O && isFunc(meth, builtin_len)
	case AOTBuiltinOrd:
		meth, ok := ml.MlMeth.(methO)
		return ok && ml.MlFlags == METH_O && isFunc(meth, builtin_ord)
	case AOTBuiltinAll:
		meth, ok := ml.MlMeth.(methO)
		return ok && ml.MlFlags == METH_O && isFunc(meth, builtin_all)
	case AOTBuiltinAny:
		meth, ok := ml.MlMeth.(methO)
		return ok && ml.MlFlags == METH_O && isFunc(meth, builtin_any)
	case AOTBuiltinDivmod:
		meth, ok := ml.MlMeth.(methFastcall)
		return ok && ml.MlFlags == METH_FASTCALL && isFunc(meth, builtin_divmod)
	case AOTBuiltinIsinstance:
		meth, ok := ml.MlMeth.(methFastcall)
		return ok && ml.MlFlags == METH_FASTCALL && isFunc(meth, builtin_isinstance)
	case AOTBuiltinFormat:
		meth, ok := ml.MlMeth.(methFastcall)
		return ok && ml.MlFlags == METH_FASTCALL && isFunc(meth, builtin_format)
	case AOTBuiltinChr:
		meth, ok := ml.MlMeth.(methO)
		return ok && ml.MlFlags == METH_O && isFunc(meth, builtin_chr)
	case AOTBuiltinRepr:
		meth, ok := ml.MlMeth.(methO)
		return ok && ml.MlFlags == METH_O && isFunc(meth, builtin_repr)
	case AOTBuiltinASCII:
		meth, ok := ml.MlMeth.(methO)
		return ok && ml.MlFlags == METH_O && isFunc(meth, builtin_ascii)
	case AOTBuiltinID:
		meth, ok := ml.MlMeth.(methO)
		return ok && ml.MlFlags == METH_O && isFunc(meth, builtin_id)
	case AOTBuiltinMax, AOTBuiltinMin, AOTBuiltinPow, AOTBuiltinRound, AOTBuiltinSorted, AOTBuiltinSum:
		meth, ok := ml.MlMeth.(methFastcallKw)
		if !ok || ml.MlFlags != METH_FASTCALL|METH_KEYWORDS {
			return false
		}
		switch b {
		case AOTBuiltinMax:
			return isFunc(meth, builtin_max)
		case AOTBuiltinPow:
			return isFunc(meth, builtin_pow)
		case AOTBuiltinRound:
			return isFunc(meth, builtin_round)
		case AOTBuiltinSorted:
			return isFunc(meth, builtin_sorted)
		case AOTBuiltinSum:
			return isFunc(meth, builtin_sum)
		}
		return isFunc(meth, builtin_min)
	}
	return false
}

// The cache hits of the CALL of a builtin function. Where the instruction
// has not run, or its cache is of another kind, the interpreter makes the
// generic call, which counts the C recursion and raises at one less than
// the hit; compiled code stops there, and the interpreter makes the call,
// except at the first run of the instruction (aotFillNativeCall).

// AOTHitO reports whether the CALL at pc of frame is CALL_BUILTIN_O's cache
// hit (callNativeRun), which calls the function itself: its cache, and a C
// recursion count at which the hit does not fail (the count of compiled
// code is one more than the interpreter's).
func AOTHitO(ts *ThreadState, frame *AOTFrame, pc int) bool {
	return AOTCacheO(frame, pc) && AOTCallRoom(ts)
}

// AOTCacheO is the cache condition of AOTHitO alone: the CALL at pc of
// frame is CALL_BUILTIN_O (where it does not hold, generated code fills
// the cache of a CALL that has not run, AOTFillO, and stops with
// StopCallCache where the cache is still not the hit).
func AOTCacheO(frame *AOTFrame, pc int) bool {
	code := cast[PyCodeObject](frame.fExecutable)
	return code.code[pc].Op == bytecode.OpCallNative && cacheAt(code, pc).kind == cacheCallNativeBuiltinO
}

// AOTCallRoom is the recursion condition of AOTHitO alone: the call of a
// METH_O function by CALL_BUILTIN_O's hit, which counts the C recursion,
// does not raise RecursionError (the count of compiled code is one more
// than the interpreter's; generated code stops with StopCRecursion where
// it does not hold).
func AOTCallRoom(ts *ThreadState) bool { return ts.cRecursionRemaining > 1 }

// AOTHitFast is AOTHitO for CALL_BUILTIN_FAST, whose hit has no condition on
// the recursion.
func AOTHitFast(frame *AOTFrame, pc int) bool {
	code := cast[PyCodeObject](frame.fExecutable)
	return code.code[pc].Op == bytecode.OpCallNative && cacheAt(code, pc).kind == cacheCallNativeBuiltinFast
}

// AOTHitFastKw is AOTHitFast for CALL_BUILTIN_FAST_WITH_KEYWORDS (min, max).
func AOTHitFastKw(frame *AOTFrame, pc int) bool {
	code := cast[PyCodeObject](frame.fExecutable)
	return code.code[pc].Op == bytecode.OpCallNative && cacheAt(code, pc).kind == cacheCallNativeBuiltinFastKw
}

// AOTCompareRoom reports whether a comparison of the interpreter through
// PyObject_RichCompare, which counts the C recursion once and raises
// RecursionError at an interpreter count of 1, does not raise now: the
// comparisons of a bool or None, and that of min and max when it is not of two
// ints.
func AOTCompareRoom(ts *ThreadState) bool { return ts.cRecursionRemaining > 2 }

// AOTCompareOpRoom is AOTCompareRoom for COMPARE_OP of a and b: it compares two
// values of these types without PyObject_RichCompare (quietRichCompare).
func AOTCompareOpRoom(ts *ThreadState, a, b Value) bool {
	if AOTCompareRoom(ts) {
		return true
	}
	number := func(v Value) bool { return PyLong_CheckExact(v) || PyFloat_CheckExact(v) }
	return number(a) && number(b) || PyUnicode_CheckExact(a) && PyUnicode_CheckExact(b) ||
		PyList_CheckExact(a) && PyList_CheckExact(b) || PyTuple_CheckExact(a) && PyTuple_CheckExact(b)
}

// AOTMinMaxRoom is AOTCompareRoom for the comparison of min and max of a and b.
func AOTMinMaxRoom(ts *ThreadState, a, b Value) bool {
	return a.O == smallIntObject && b.O == smallIntObject || AOTCompareRoom(ts)
}

// aotEqualRoom is AOTCompareRoom for PyObject_RichCompareBool(a, b, Py_EQ).
func aotEqualRoom(ts *ThreadState, a, b Value) bool {
	return Is(a, b) || a.O == smallIntObject && b.O == smallIntObject || PyUnicode_CheckExact(a) && PyUnicode_CheckExact(b) || AOTCompareRoom(ts)
}

// The first run of the CALL of a builtin function. The driver's CALL whose
// cache is empty fills the cache (fillEmptyCallSite: for a builtin
// function, fillNativeCallCache, which classifies the call, rewrites the
// instruction to OpCallNative and proves the new guard on this call by a
// dry run) and then makes this one call on its generic path; the runs
// after it are the cache hit. Compiled code that meets the instruction
// with its cache empty fills it with the same code on the same registers,
// and then computes the call as it does at the hit (AOTMath1, ...). The
// generic call and the hit agree for the calls of compiled code (math
// functions of aotMathTable, abs, min and max, on ints, floats and bools):
//
//   - They call the same function on the same arguments (the driver's
//     METH_O and METH_FASTCALL paths call MlMeth, as callNativeRun does;
//     min and max go through PyObject_Vectorcall to cfunction_vectorcall,
//     whose callMethodDefClass calls MlMeth with no keywords, as
//     callNativeFast does). On an int, a float or a bool these run no
//     Python code, and their result does not depend on the C recursion
//     count; _Py_CheckFunctionResult, which the generic path always calls
//     and the hit for a NULL result or a set exception, changes a result
//     only in those cases.
//   - The generic call counts the C recursion (_Py_EnterRecursiveCallTstate)
//     n times, one inside the other: once in the driver or in
//     callMethodDefClass, once more in min and max of other
//     arguments than ints (PyObject_RichCompare) and in floor and ceil of an int or a bool (int.__floor__, a method
//     descriptor's call). It raises RecursionError where the interpreter's
//     count is n or less; the hit raises at a smaller count, or never.
//     Compiled code fills the cache only where AOTFillRoom(ts, n) holds,
//     and stops before the fill otherwise, so that the interpreter makes
//     the call, and raises, with the cache as it was. Where it holds, the
//     dry run's test of the count (CALL_BUILTIN_O's) and the hit's tests of
//     the room that follow in compiled code hold too.
//   - The check that ends the call (_CHECK_PERIODIC) is evalBreaker on the
//     generic path and pendingBreaker at the hit, as in compiled code
//     (AOTPending): they differ only where the bit of the step budget is
//     all that is set, which _Py_HandlePending passes over.
//   - The fill runs no Python code and reads nothing that compiled code
//     keeps apart from the interpreter's state: the callable, the NULL of
//     the self slot and the arguments, which compiled code writes to their
//     registers before it (the dry run reads the callable and the self slot
//     there), the interpreter's C recursion count (one less than compiled
//     code's), and the instruction and its cache. So it leaves the
//     instruction and the cache as the interpreter's first run of the
//     instruction leaves them, and the runs after it, compiled or
//     interpreted, are the hits that they would be.
//
// Where compiled code stops after the fill (a math domain error, an int
// past int64), the interpreter runs the instruction as the hit, as after a
// stop at any later run: with the room above, the hit's guards hold, and
// it calls the same function on the same arguments, which raises the
// same exception at the same instruction.

// AOTFillRoom reports whether the interpreter's first run of the CALL of a
// builtin function, whose generic call counts the C recursion n times, one
// inside the other, raises no RecursionError now: the interpreter's count,
// one less than compiled code's, is more than n. Generated code stops with
// StopCRecursion, before the fill, where it does not hold.
func AOTFillRoom(ts *ThreadState, n int) bool { return ts.cRecursionRemaining > n+1 }

// aotFillNativeCall fills the empty cache of the CALL at pc of frame as the
// interpreter's first run of the instruction fills it, for compiled code
// that calls a builtin function there whose cache hit is kind
// (cacheCallNativeBuiltinO, cacheCallNativeBuiltinFast or
// cacheCallNativeBuiltinFastKw), and has written the call's registers. It
// reports whether the cache now holds kind (with the instruction
// OpCallNative), where compiled code computes the call as at the hit. Where
// it reports false, the instruction and its cache are as they were, or as
// the failed fill of the interpreter's run of the instruction, which
// follows the stop, leaves them again. See the comment above.
func aotFillNativeCall(ts *ThreadState, frame *AOTFrame, pc int, kind uint8) bool {
	code := cast[PyCodeObject](frame.fExecutable)
	in := &code.code[pc]
	c := cacheAt(code, pc)
	// The test of the driver's CALL for fillEmptyCallSite. Compiled code
	// runs the code's own instructions, as the driver does but for an
	// instruction with events (opMonitoring), which it runs from the
	// generic array (runsGeneric); that one is not OpCall here.
	if in.Op != bytecode.OpCall || c.kind != cacheEmpty {
		return false
	}
	regs := frame.localsplus
	base := int(in.B)
	if !regs[base+1].IsNULL() {
		return false
	}
	callable := regs[base]
	args := regs[base+2 : base+2+int(in.C)]
	// fillEmptyCallSite of a callable that is neither len (of one
	// argument) nor a Python function is fillNativeCallCache, which fills
	// the cache with the kind of classifyNativeCall or, when its dry run
	// fails, leaves the instruction and the cache empty, and then a count
	// toward giving the site up. The kind is tested first, so that a call
	// of another kind stops with nothing changed; a fill that fails sets
	// only what the interpreter's failed fill sets again, and the count is
	// the interpreter's.
	if builtinLenCallable(callable) && len(args) == 1 || classifyNativeCall(callable, args) != kind {
		return false
	}
	// The dry run tests the interpreter's count of the C recursion.
	ts.cRecursionRemaining--
	filled := fillNativeCallCache(ts, frame, code, pc, regs, callable, args)
	ts.cRecursionRemaining++
	return filled && in.Op == bytecode.OpCallNative && c.kind == kind
}

// AOTFillO is aotFillNativeCall for a call whose hit is CALL_BUILTIN_O
// (abs): AOTCacheO holds where it reports true.
func AOTFillO(ts *ThreadState, frame *AOTFrame, pc int) bool {
	return aotFillNativeCall(ts, frame, pc, cacheCallNativeBuiltinO)
}

// AOTFillFastKw is aotFillNativeCall for a call whose hit is
// CALL_BUILTIN_FAST_WITH_KEYWORDS (min, max): AOTHitFastKw holds where it
// reports true.
func AOTFillFastKw(ts *ThreadState, frame *AOTFrame, pc int) bool {
	return aotFillNativeCall(ts, frame, pc, cacheCallNativeBuiltinFastKw)
}

// The call of len. Its cache hit is CALL_LEN (OpCallLen with the cache
// cacheCallLen of the len object that it calls), which takes the length of
// an exact list, tuple, str or dict itself: it counts no recursion and,
// unlike the hits of the other builtins, has no _CHECK_PERIODIC after it
// (bytecodes.c). The first run of the CALL, whose cache is empty, fills the
// cache (fillEmptyCallSite, whose first case is len of one argument:
// fillLenCallCache, which neither fails nor makes a dry run) and then makes
// the generic call of the builtin function, which counts the C recursion
// once (the driver's METH_O path), calls builtin_len, whose PyObject_Size of
// an exact list or tuple is the same length, and ends with CALL's
// _CHECK_PERIODIC. Compiled code fills the cache with the same code where
// AOTFillRoom(ts, 1) holds, as for abs (see aotFillNativeCall), computes
// the length as at the hit, and then does the pending work of that check.
// The frame sweep drops the cache of a CALL_LEN (python_sweep_thread_frames)
// and leaves the instruction; the interpreter's next run of it refills the
// cache and is the hit, and so is compiled code's (AOTRefillLen).

// AOTHitLen reports whether the CALL at pc of frame is CALL_LEN's cache hit
// for the callable len, a builtin function (AOTIsBuiltin of AOTBuiltinLen):
// the instruction is OpCallLen and its cache holds len. (Where it does not,
// generated code refills the cache that a sweep dropped, AOTRefillLen, fills
// the cache of a CALL that has not run, AOTFillLen, and stops with
// StopCallCache where the cache is still not the hit: of another kind.)
func AOTHitLen(frame *AOTFrame, pc int, callable Value) bool {
	code := cast[PyCodeObject](frame.fExecutable)
	c := cacheAt(code, pc)
	return code.code[pc].Op == bytecode.OpCallLen && c.kind == cacheCallLen && c.value.is(callable)
}

// AOTFillLen fills the empty cache of the CALL at pc of frame, whose
// registers compiled code has written (the callable, the NULL of the self
// slot, the one argument), as the interpreter's first run of the
// instruction fills it for len: the driver's test of the CALL for
// fillEmptyCallSite, and fillEmptyCallSite's case of len, fillLenCallCache.
// It reports whether AOTHitLen holds now; where it reports false, nothing
// changed.
func AOTFillLen(ts *ThreadState, frame *AOTFrame, pc int) bool {
	code := cast[PyCodeObject](frame.fExecutable)
	in := &code.code[pc]
	c := cacheAt(code, pc)
	// As in aotFillNativeCall: an instruction with events is not OpCall
	// here.
	if in.Op != bytecode.OpCall || c.kind != cacheEmpty || in.C != 1 {
		return false
	}
	regs := frame.localsplus
	base := int(in.B)
	if !regs[base+1].IsNULL() {
		return false
	}
	callable := regs[base]
	if !builtinLenCallable(callable) {
		return false
	}
	fillLenCallCache(ts, code, pc, callable, 1)
	return AOTHitLen(frame, pc, callable)
}

// AOTRefillLen refills the cache of the CALL_LEN at pc of frame that the
// frame sweep dropped, as the interpreter's run of the instruction refills
// it (the case of OpCallLen whose cache is empty): the call is len of one
// argument, and callable is len. The call is then the hit, which counts no
// recursion and makes no pending work. It reports whether AOTHitLen holds
// now; where it reports false, nothing changed.
func AOTRefillLen(ts *ThreadState, frame *AOTFrame, pc int, callable Value) bool {
	code := cast[PyCodeObject](frame.fExecutable)
	in := &code.code[pc]
	c := cacheAt(code, pc)
	if in.Op != bytecode.OpCallLen || c.kind != cacheEmpty || in.C != 1 || !builtinLenCallable(callable) {
		return false
	}
	fillLenCallCache(ts, code, pc, callable, 1)
	return AOTHitLen(frame, pc, callable)
}

// The lists and tuples of compiled code: exact lists and tuples (the entry
// guards, AOTAsList and AOTAsTuple check the type), whose items compiled
// code reads with the reads of the interpreter's fast paths of an exact
// list or tuple (GetItem's and StoreItem's of an int index, ForIter's of
// a list_iterator and a tuple_iterator, UnpackSequence's) and checks
// itself, and which it makes as BuildList and BuildTuple make them.

// AOTAsList returns v and whether v is an exact list.
func AOTAsList(v Value) (Value, bool) { return v, v.O != nil && v.O.ObType == &PyList_Type }

// AOTAsTuple returns v and whether v is an exact tuple.
func AOTAsTuple(v Value) (Value, bool) { return v, v.O != nil && v.O.ObType == &PyTuple_Type }

// AOTListLen is the length of the exact list v.
func AOTListLen(v Value) int64 { return int64(len(asList(v).ObItem)) }

// AOTTupleLen is the length of the exact tuple v.
func AOTTupleLen(v Value) int64 { return int64(len(asTuple(v).ObItem)) }

// AOTListItem is v[index] of the exact list v and an int, as GetItem's
// fast path reads it: the item, with the length added to a negative index;
// ok is false for an index still out of range, where the interpreter
// raises IndexError.
func AOTListItem(v Value, index int64) (Value, bool) {
	items := asList(v).ObItem
	i := int(index)
	if i < 0 {
		i += len(items)
	}
	if uint(i) < uint(len(items)) {
		return items[i], true
	}
	return NULL, false
}

// AOTTupleItem is AOTListItem for the exact tuple v.
func AOTTupleItem(v Value, index int64) (Value, bool) {
	items := asTuple(v).ObItem
	i := int(index)
	if i < 0 {
		i += len(items)
	}
	if uint(i) < uint(len(items)) {
		return items[i], true
	}
	return NULL, false
}

// AOTListSetItem is v[index] = x of the exact list v and an int, as
// StoreItem's fast path stores it; ok is false, and nothing is stored, for
// an index out of range, where the interpreter raises IndexError.
func AOTListSetItem(v Value, index int64, x Value) bool {
	items := asList(v).ObItem
	i := int(index)
	if i < 0 {
		i += len(items)
	}
	if uint(i) < uint(len(items)) {
		items[i] = x
		return true
	}
	return false
}

// AOTListItems and AOTTupleItems are the items of the exact list or tuple v,
// where generated code reads and stores them.
func AOTListItems(v Value) []Value  { return asList(v).ObItem }
func AOTTupleItems(v Value) []Value { return asTuple(v).ObItem }

// AOTListAt is item i of the exact list v, which has more than i items
// (UnpackSequence's fast path, after its test of the length).
func AOTListAt(v Value, i int) Value { return asList(v).ObItem[i] }

// AOTTupleAt is AOTListAt for the exact tuple v.
func AOTTupleAt(v Value, i int) Value { return asTuple(v).ObItem[i] }

// AOTListNext is ForIter's step of the list_iterator of the exact list v
// whose index is index (-1 once it is exhausted): the item at index, or ok
// false where the iterator is exhausted or index is not below the list's
// length now, where ForIter exhausts the iterator (index -1, no list) and
// jumps.
func AOTListNext(v Value, index int64) (Value, bool) {
	i := int(index)
	if i < 0 {
		return NULL, false
	}
	items := asList(v).ObItem
	if !valid_index(i, len(items)) {
		return NULL, false
	}
	return items[i], true
}

// AOTTupleNext is AOTListNext for the tuple_iterator of the exact tuple v.
func AOTTupleNext(v Value, index int64) (Value, bool) {
	i := int(index)
	items := asTuple(v).ObItem
	if i < 0 || i >= len(items) {
		return NULL, false
	}
	return items[i], true
}

// AOTSetListIter writes to register i of frame the list_iterator of the
// exact list seq whose next item is at index, as GetIter (list_iter) makes
// it and ForIter advances it; index -1 is the exhausted iterator, whose
// list ForIter has dropped.
func AOTSetListIter(frame *AOTFrame, i int, seq Value, index int64) {
	frame.localsplus[i] = AOTListIter(seq, index)
}

// AOTSetTupleIter is AOTSetListIter for the tuple_iterator of the exact
// tuple seq (tuple_iter). Its exhausted form, index -1, has no tuple and the
// index at which ForIter found it exhausted: the tuple's length.
func AOTSetTupleIter(frame *AOTFrame, i int, seq Value, index int64) {
	frame.localsplus[i] = AOTTupleIter(seq, index)
}

// AOTBuildList is BuildList of items (listFromRegs, which copies them).
func AOTBuildList(items ...Value) Value { return listFromRegs(items).value() }

// AOTBuildTuple is BuildTuple of items (tupleFromRegs, which copies them).
func AOTBuildTuple(items ...Value) Value { return tupleFromRegs(items).value() }

// AOTCompareFloatInt is the comparison op (Py_LT, ...) of the float x and
// the int i (float_richcompare, which the interpreter calls for an exact
// float and an exact int in either order, with the reflected op for i op
// x).
func AOTCompareFloatInt(ts *ThreadState, x float64, i int64, op int) bool {
	return Is(float_richcompare(ts, MakeFloat(x), MakeInt(i), op), Py_True)
}

// AOTFloatFloorDiv is x // y of two floats (float_floor_div without the
// boxing); ok is false for a zero y.
func AOTFloatFloorDiv(x, y float64) (float64, bool) {
	if y == 0 {
		return 0, false
	}
	q, _ := _float_div_mod(x, y)
	return q, true
}

// AOTFloatRem is x % y of two floats (float_rem without the boxing); ok is
// false for a zero y.
func AOTFloatRem(x, y float64) (float64, bool) {
	if y == 0 {
		return 0, false
	}
	return float_rem_value(x, y), true
}

// AOTFloatPow is x ** y of two floats (float_pow without the boxing); ok is
// false where float_pow raises or returns a complex.
func AOTFloatPow(x, y float64) (float64, bool) {
	r, end, _ := float_pow_value(x, y)
	return r, end == floatPowResult
}

// AOTPowInt is x ** y of two ints, y not negative (long_pow's int64 path);
// ok is false when the result does not fit in an int64.
func AOTPowInt(x, y int64) (int64, bool) { return powInt64(x, y) }

// AOTFloatToInt is int(x) of a float, the int of PyLong_FromDouble's cheap
// way out; ok is false otherwise (a NaN, an infinity, or an int that the
// interpreter makes through a big int).
func AOTFloatToInt(x float64) (int64, bool) { return longFromDoubleSmall(x) }

// The functions of the math module that compiled code computes, after
// AOTMathSqrt.
const (
	AOTMathAcos AOTMath = iota + AOTMathSqrt + 1
	AOTMathAcosh
	AOTMathAsin
	AOTMathAsinh
	AOTMathAtan
	AOTMathAtan2
	AOTMathAtanh
	AOTMathCbrt
	AOTMathCeil
	AOTMathCopysign
	AOTMathCos
	AOTMathCosh
	AOTMathErf
	AOTMathErfc
	AOTMathExp
	AOTMathExp2
	AOTMathExpm1
	AOTMathFabs
	AOTMathFloor
	AOTMathFmod
	AOTMathIsfinite
	AOTMathIsinf
	AOTMathIsnan
	AOTMathLog
	AOTMathLog10
	AOTMathLog1p
	AOTMathLog2
	AOTMathPow
	AOTMathSin
	AOTMathSinh
	AOTMathTan
	AOTMathTanh
	aotNumMath
)

// How the math module computes a function of aotMathTable.
const (
	aotMath1     = iota + 1 // math_1 with f1
	aotMath1a               // math_1a with f1
	aotMathLog1             // loghelper with f1
	aotMath2                // math_2 with f2
	aotMathFmod             // math_fmod_impl
	aotMathPow              // math_pow_impl
	aotMathFloor            // math_floor
	aotMathCeil             // math_ceil
	aotMathTest             // math_isfinite_impl, math_isinf_impl, math_isnan_impl
)

// aotMathFunc is a function of the math module: its method (o for METH_O,
// fast for METH_FASTCALL) and how it computes.
type aotMathFunc struct {
	flags int
	o     methO
	fast  methFastcall
	how   int
	f1    math_func
	f2    func(x, y float64) float64
	test  func(float64) bool
}

var aotMathTable [aotNumMath]aotMathFunc

func init() {
	o := func(m methO, how int, f1 math_func) aotMathFunc {
		return aotMathFunc{flags: METH_O, o: m, how: how, f1: f1}
	}
	fast := func(m methFastcall, how int) aotMathFunc {
		return aotMathFunc{flags: METH_FASTCALL, fast: m, how: how}
	}
	t := &aotMathTable
	t[AOTMathSqrt] = o(math_sqrt, aotMath1, math_func_of(libm_sqrt))
	t[AOTMathAcos] = o(math_acos, aotMath1, math_func_of(libm_acos))
	t[AOTMathAcosh] = o(math_acosh, aotMath1, math_func_of(libm_acosh))
	t[AOTMathAsin] = o(math_asin, aotMath1, math_func_of(libm_asin))
	t[AOTMathAsinh] = o(math_asinh, aotMath1, math_func_of(libm_asinh))
	t[AOTMathAtan] = o(math_atan, aotMath1, math_func_of(libm_atan))
	t[AOTMathAtan2] = fast(math_atan2, aotMath2)
	t[AOTMathAtan2].f2 = libm_atan2
	t[AOTMathAtanh] = o(math_atanh, aotMath1, math_func_of(libm_atanh))
	t[AOTMathCbrt] = o(math_cbrt, aotMath1, math_func_of(libm_cbrt))
	t[AOTMathCeil] = o(math_ceil, aotMathCeil, nil)
	t[AOTMathCopysign] = fast(math_copysign, aotMath2)
	t[AOTMathCopysign].f2 = math.Copysign
	t[AOTMathCos] = o(math_cos, aotMath1, math_cos_cached)
	t[AOTMathCosh] = o(math_cosh, aotMath1, math_func_of(libm_cosh))
	t[AOTMathErf] = o(math_erf, aotMath1a, math_func_of(libm_erf))
	t[AOTMathErfc] = o(math_erfc, aotMath1a, math_func_of(libm_erfc))
	t[AOTMathExp] = o(math_exp, aotMath1, math_func_of(libm_exp))
	t[AOTMathExp2] = o(math_exp2, aotMath1, math_func_of(libm_exp2))
	t[AOTMathExpm1] = o(math_expm1, aotMath1, math_func_of(libm_expm1))
	t[AOTMathFabs] = o(math_fabs, aotMath1, math_func_of(math.Abs))
	t[AOTMathFloor] = o(math_floor, aotMathFloor, nil)
	t[AOTMathFmod] = fast(math_fmod, aotMathFmod)
	t[AOTMathIsfinite] = o(math_isfinite, aotMathTest, nil)
	t[AOTMathIsfinite].test = isfinite
	t[AOTMathIsinf] = o(math_isinf, aotMathTest, nil)
	t[AOTMathIsinf].test = func(x float64) bool { return math.IsInf(x, 0) }
	t[AOTMathIsnan] = o(math_isnan, aotMathTest, nil)
	t[AOTMathIsnan].test = math.IsNaN
	t[AOTMathLog] = fast(math_log, aotMathLog1)
	t[AOTMathLog].f1 = m_log
	t[AOTMathLog10] = o(math_log10, aotMathLog1, m_log10)
	t[AOTMathLog1p] = o(math_log1p, aotMath1, math_func_of(m_log1p))
	t[AOTMathLog2] = o(math_log2, aotMathLog1, m_log2)
	t[AOTMathPow] = fast(math_pow, aotMathPow)
	t[AOTMathSin] = o(math_sin, aotMath1, math_sin_cached)
	t[AOTMathSinh] = o(math_sinh, aotMath1, math_func_of(libm_sinh))
	t[AOTMathTan] = o(math_tan, aotMath1, math_func_of(libm_tan))
	t[AOTMathTanh] = o(math_tanh, aotMath1, math_func_of(libm_tanh))
}

// AOTIsMath reports whether v is the builtin function m of the math module.
func AOTIsMath(v Value, m AOTMath) bool {
	if v.O == nil || v.O.ObType != &PyCFunction_Type || m == 0 || m >= aotNumMath {
		return false
	}
	ml := cast[PyCFunctionObject](v.O).mMl
	e := &aotMathTable[m]
	if ml.MlFlags != e.flags {
		return false
	}
	if e.flags == METH_O {
		meth, ok := ml.MlMeth.(methO)
		return ok && isFunc(meth, e.o)
	}
	meth, ok := ml.MlMeth.(methFastcall)
	return ok && isFunc(meth, e.fast)
}

// aotMathHit is AOTHitO or AOTHitFast for the CALL at pc of frame of the
// math function e.
func aotMathHit(ts *ThreadState, frame *AOTFrame, pc int, e *aotMathFunc) bool {
	if e.flags == METH_O {
		return AOTHitO(ts, frame, pc)
	}
	return AOTHitFast(frame, pc)
}

// AOTMathCache is the cache condition of the CALL at pc of frame of the
// math function m: CALL_BUILTIN_O for a METH_O function, CALL_BUILTIN_FAST
// for a METH_FASTCALL one (where it does not hold, generated code fills
// the cache of a CALL that has not run, AOTMathFill, and stops with
// StopCallCache where the cache is still not the hit).
func AOTMathCache(frame *AOTFrame, pc int, m AOTMath) bool {
	if m == 0 || m >= aotNumMath {
		return false
	}
	if aotMathTable[m].flags == METH_O {
		return AOTCacheO(frame, pc)
	}
	return AOTHitFast(frame, pc)
}

// AOTMathFill is aotFillNativeCall for a call of the math function m:
// AOTMathCache holds where it reports true.
func AOTMathFill(ts *ThreadState, frame *AOTFrame, pc int, m AOTMath) bool {
	if m == 0 || m >= aotNumMath {
		return false
	}
	if aotMathTable[m].flags == METH_O {
		return aotFillNativeCall(ts, frame, pc, cacheCallNativeBuiltinO)
	}
	return aotFillNativeCall(ts, frame, pc, cacheCallNativeBuiltinFast)
}

// AOTMathRoom is the recursion condition of the cache hit of a call of the
// math function m: AOTCallRoom for a METH_O function, whose hit counts the
// C recursion; true for a METH_FASTCALL one, whose hit counts nothing.
func AOTMathRoom(ts *ThreadState, m AOTMath) bool {
	if m == 0 || m >= aotNumMath {
		return false
	}
	return aotMathTable[m].flags != METH_O || AOTCallRoom(ts)
}

// AOTMath1 is m(x) for compiled code, of a math function of one float
// argument and a float result, called where the CALL at pc of frame calls
// it (AOTIsMath) with x, the double of its argument (PyFloat_AsDouble):
// the checks of math_1 or math_1a, or loghelper's of a float, on libm.go's
// function, without the boxing. ok is false where the call is not the cache
// hit (AOTHitO, AOTHitFast) and where the math module raises: the
// interpreter then makes the call.
func AOTMath1(ts *ThreadState, frame *AOTFrame, pc int, m AOTMath, x float64) (float64, bool) {
	if !aotMathHit(ts, frame, pc, &aotMathTable[m]) {
		return 0, false
	}
	return AOTFastMath1(ts, m, x)
}

// AOTMathLogInt is AOTMath1 for log, log2 and log10 of an int i (a bool as
// 0 or 1): loghelper's path of an int, which raises for one that is not
// positive and otherwise computes the function of its double.
func AOTMathLogInt(ts *ThreadState, frame *AOTFrame, pc int, m AOTMath, i int64) (float64, bool) {
	if !aotMathHit(ts, frame, pc, &aotMathTable[m]) {
		return 0, false
	}
	return AOTFastMathLogInt(ts, m, i)
}

// AOTMath2 is AOTMath1 for atan2, copysign, fmod and pow of the doubles x
// and y: math_2, math_fmod_impl and math_pow_impl.
func AOTMath2(ts *ThreadState, frame *AOTFrame, pc int, m AOTMath, x, y float64) (float64, bool) {
	if !aotMathHit(ts, frame, pc, &aotMathTable[m]) {
		return 0, false
	}
	return AOTFastMath2(ts, m, x, y)
}

// AOTMathTest is AOTMath1 for isfinite, isinf and isnan, which do not raise.
func AOTMathTest(ts *ThreadState, frame *AOTFrame, pc int, m AOTMath, x float64) (r, ok bool) {
	if !aotMathHit(ts, frame, pc, &aotMathTable[m]) {
		return false, false
	}
	return AOTFastMathTest(m, x)
}

// AOTMathToInt is AOTMath1 for floor and ceil of a float x: the int of
// PyLong_FromDouble's cheap way out of floor(x) or ceil(x); ok is false
// otherwise (a NaN, an infinity, or an int that the interpreter makes
// through a big int).
func AOTMathToInt(ts *ThreadState, frame *AOTFrame, pc int, m AOTMath, x float64) (int64, bool) {
	if !aotMathHit(ts, frame, pc, &aotMathTable[m]) {
		return 0, false
	}
	return AOTFastMathToInt(m, x)
}

// AOTMathOfInt reports whether compiled code may compute floor or ceil
// of an int or a bool, the int itself: the call is the cache hit, and the
// call of int.__floor__ or int.__ceil__ that math_floor and math_ceil make
// (_PyObject_MaybeCallSpecialNoArgs, whose method descriptor counts the C
// recursion) does not raise RecursionError.
func AOTMathOfInt(ts *ThreadState, frame *AOTFrame, pc int, m AOTMath) bool {
	e := &aotMathTable[m]
	return (e.how == aotMathFloor || e.how == aotMathCeil) && aotMathHit(ts, frame, pc, e) && AOTCompareRoom(ts)
}

// AOTInstrState describes the instruction at pc of the code of the function
// fn and its inline cache, for the tests of compiled code, which compare
// what a compiled run leaves there with what an interpreted one leaves: the
// instruction, and the cache's kind, counts, versions and index, with its
// references to objects as set or not (their addresses differ between the
// runs). ok is false when fn is not a function or pc is not an instruction
// of its code, and the cache is "none" when the code has not run.
func AOTInstrState(fn Value, pc int) (state string, ok bool) {
	if !Py_IS_TYPE(fn, &PyFunction_Type) {
		return "", false
	}
	code := asFunction(fn).funcCode
	if pc < 0 || pc >= len(code.code) {
		return "", false
	}
	in := code.code[pc]
	if in.Op.RunsNext() {
		// The interpreter takes such a form back at operands of other types,
		// which compiled code does not tell it.
		in.Op = in.Op.Base()
	}
	state = fmt.Sprintf("%s A=%d B=%d C=%d flags=%d", in.Op, in.A, in.B, in.C, in.Flags)
	if code.coInline == nil {
		return state + "; cache none", true
	}
	c := &inlineCache{kind: iterKind(&in)}
	if hasCache(monitoringBaseInstructions(code)[pc].Op.Base()) {
		c = cacheAt(code, pc)
	}
	kind := strconv.Itoa(int(c.kind))
	switch c.kind {
	case cacheEmpty:
		kind = "empty"
	case cacheCallNativeBuiltinO:
		kind = "CALL_BUILTIN_O"
	case cacheCallNativeBuiltinFast:
		kind = "CALL_BUILTIN_FAST"
	case cacheCallNativeBuiltinFastKw:
		kind = "CALL_BUILTIN_FAST_WITH_KEYWORDS"
	case cacheCallLen:
		kind = "CALL_LEN"
	}
	keep := "nil"
	if k := c.keep(); k != nil {
		keep = fmt.Sprintf("{%t %t %t}", k.owner != nil, k.entry != nil, k.value != nil)
	}
	version, auxVersion := uint64(c.version), uint64(c.auxVersion)
	if c.kind == cacheBuiltin {
		version, auxVersion = c.globalsVersion(), c.builtinsVersion()
	}
	return state + fmt.Sprintf("; cache kind=%s backoff=%d backoffShift=%d version=%d auxVersion=%d index=%d owner=%t shape=%t entry=%t value=%t keep=%s poly=%t",
		kind, c.backoff, c.backoffShift, version, auxVersion, c.index,
		c.owner != 0, c.shapeOrBuiltins != nil, c.entry != 0, c.value.o != 0 || c.value.n != 0, keep, c.polymorphic), true
}

// AOTCodeKey is the key of a code object among those of its module:
// co_qualname and co_firstlineno.
type AOTCodeKey struct {
	Qualname    string
	Firstlineno int
}

// AOTCodecs returns the codecs of the interpreter of ts, which holds the
// GIL, for the parser of orochi-compile: with them it reads a source whose
// coding cookie names an encoding other than UTF-8, latin-1 and ASCII.
func AOTCodecs(ts *ThreadState) tokenizer.Codecs {
	return newFrontEnd(ts)
}

// AOTModuleHashes compiles src, the source of the module file filename,
// with orochi's compiler, as the import system compiles a module's source,
// and returns AOTCodeHash of each code object of the module, its own
// (<module>) and those of its functions and classes at any depth, that the
// hash covers, by its key: what orochi-compile
// gives the generator (internal/aot.Generate), which does not import the
// VM. ts is the thread state of an initialized interpreter, which holds
// the GIL. The error is the exception of the compiler.
func AOTModuleHashes(ts *ThreadState, src []byte, filename string) (map[AOTCodeKey][32]byte, error) {
	co := Py_CompileStringExFlags(ts, src, filename, Py_file_input, nil, -1)
	if co.IsNULL() {
		err := fmt.Errorf("orochi: compiling %s: %s", filename, formatExceptionForPanic(ts))
		PyErr_Clear(ts)
		return nil, err
	}
	hashes := make(map[AOTCodeKey][32]byte)
	var walk func(code *PyCodeObject)
	walk = func(code *PyCodeObject) {
		for _, c := range code.coConsts.ObItem {
			if !PyCode_Check(c) {
				continue
			}
			fc := asCode(c)
			if hash, ok := AOTCodeHash(fc); ok {
				hashes[AOTCodeKey{fc.coQualname.goString(), int(fc.coFirstlineno)}] = hash
			}
			walk(fc)
		}
	}
	module := asCode(co)
	if hash, ok := AOTCodeHash(module); ok {
		hashes[AOTCodeKey{module.coQualname.goString(), int(module.coFirstlineno)}] = hash
	}
	walk(module)
	return hashes, nil
}
