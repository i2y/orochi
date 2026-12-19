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
//     no pending work, no monitoring, no step budget (ts.entryBreaker), at
//     entry and at each call of compiled code; a loop stops at its back edge
//     when the eval breaker is set.
//   - The C recursion count of compiled code is one more than the
//     interpreter's at the same point, so that a continuation, whose
//     _PyEval_EvalFrameDefault counts one, runs at the interpreter's count:
//     CALL_PY_AOT counts one back around the compiled call, and a call from
//     Go (_PyFunction_Vectorcall) does not count the frame that the
//     interpreter would.

import (
	"crypto/sha256"
	"encoding/binary"
	"math"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/i2y/orochi/internal/bytecode"
)

// AOTArg is the representation that a parameter of a compiled function
// needs, from its annotation: the entry guards check it at each call.
type AOTArg uint8

// The representations of the parameters of compiled functions.
const (
	AOTArgInt   AOTArg = iota + 1 // an int held in a Value (not a bool, an int subclass or an int past int64)
	AOTArgFloat                   // an exact float
	AOTArgBool                    // True or False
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
	// Args are the representations of the positional parameters.
	Args []AOTArg
	// Entry runs the function on args, whose representations are Args, in
	// a frame that it pushes, and returns its result, or NULL with the
	// exception set.
	Entry func(ts *ThreadState, fn *PyFunctionObject, args []Value) Value
}

// aotKey is the part of a code object's key that the registry is indexed by.
type aotKey struct {
	qualname    string
	firstlineno int
}

// aotRegistry holds the registered compiled functions. n is their number,
// which _PyCode_New reads before it looks a code object up.
var aotRegistry struct {
	n     atomic.Int32
	mu    sync.RWMutex
	funcs map[aotKey][]*AOTFunc
}

// AOTRegister registers the compiled function f, for the code objects made
// from then on.
func AOTRegister(f *AOTFunc) {
	if f == nil || f.Entry == nil || f.Path == "" || f.Qualname == "" {
		panic("orochi: AOTRegister of an incomplete AOTFunc")
	}
	for _, a := range f.Args {
		if a < AOTArgInt || a > AOTArgBool {
			panic("orochi: AOTRegister of an AOTFunc with an unknown AOTArg")
		}
	}
	key := aotKey{f.Qualname, f.Firstlineno}
	aotRegistry.mu.Lock()
	if aotRegistry.funcs == nil {
		aotRegistry.funcs = make(map[aotKey][]*AOTFunc)
	}
	aotRegistry.funcs[key] = append(aotRegistry.funcs[key], f)
	aotRegistry.mu.Unlock()
	aotRegistry.n.Add(1)
}

// aotBind binds co to its compiled function, if one is registered: one of
// its key whose hash is co's. _PyCode_New calls it once the registry is not
// empty.
func aotBind(co *PyCodeObject) {
	if !co.coSimpleCall || co.coQualname == nil || co.coFilename == nil {
		return
	}
	key := aotKey{co.coQualname.goString(), co.coFirstlineno}
	aotRegistry.mu.RLock()
	funcs := aotRegistry.funcs[key]
	aotRegistry.mu.RUnlock()
	if len(funcs) == 0 {
		return
	}
	filename := co.coFilename.goString()
	if os.PathSeparator != '/' {
		filename = strings.ReplaceAll(filename, string(os.PathSeparator), "/")
	}
	var hash [32]byte
	hashed := false
	for _, f := range funcs {
		if len(f.Args) != co.coArgcount || filename != f.Path && !strings.HasSuffix(filename, "/"+f.Path) {
			continue
		}
		if !hashed {
			h, ok := AOTCodeHash(co)
			if !ok {
				return
			}
			hash, hashed = h, true
		}
		if hash == f.Hash {
			co.coAOT = f
			return
		}
	}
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
	w.int(int64(co.coStacksize))
	w.int(int64(co.coFlags))
	w.int(int64(co.coFirstlineno))
	w.string(PyBytes_AS_STRING(marshal_code_bytes(co)))
	w.string(PyBytes_AS_STRING(marshal_exceptiontable(co)))
	if !w.object(co.coConsts.value(), depth+1) || !w.object(co.coNames.value(), depth+1) ||
		!w.object(co.coLocalsplusnames.value(), depth+1) {
		return false
	}
	w.bytes(co.coLocalspluskinds)
	w.str(co.coName)
	w.str(co.coQualname)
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
			var iw aotHashWriter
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

// aotEntryGuards reports whether compiled code may run the call of f with
// args, a call whose frame the interpreter would push now: no pending work,
// monitoring or step budget, room in both recursion counts, and arguments of
// the representations of f's parameters. The C count is the compiled one:
// a call from Go has the interpreter's, whose _PyEval_EvalFrameDefault
// would count one and raise at zero, and CALL_PY_AOT has counted one back.
func aotEntryGuards(ts *ThreadState, f *AOTFunc, args []Value) bool {
	if ts.entryBreaker() || ts.pyRecursionRemaining <= 0 || ts.cRecursionRemaining <= 1 || len(args) != len(f.Args) {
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
	ownerCode.coCaches[pc].kind = cacheCallPyAOT
	ownerCode.code[pc].Op = bytecode.OpCallNative
}

// aotCallSite is CALL_PY_AOT, the case cacheCallPyAOT of callNativeFast for
// the OpCallNative in at pc: the guard of the cache (the cached function,
// its code and the number of arguments) and, when exec is set, the entry
// guards and the compiled call. A call whose entry guards fail is
// nativeCallRefused: the interpreter makes it, and the site keeps its cache.
func aotCallSite(ts *ThreadState, frame *_PyInterpreterFrame, in *bytecode.Instr, c *inlineCache, pc int, regs []Value, args0, total int32, exec bool) int {
	callable := regLoad(regs, in.B)
	if !Py_IS_TYPE(callable, &PyFunction_Type) || !c.value.is(callable) {
		return nativeCallMiss
	}
	fn := asFunction(callable)
	code := fn.funcCode
	if !c.entry.is(unsafe.Pointer(code)) || int(total) != code.coArgcount || code.coAOT == nil {
		return nativeCallMiss
	}
	if !exec {
		return nativeCallHit
	}
	args := regs[args0 : args0+total : args0+total]
	// The compiled count of the C recursion is one more than the
	// interpreter's (see the top of the file).
	ts.cRecursionRemaining++
	if !aotEntryGuards(ts, code.coAOT, args) {
		ts.cRecursionRemaining--
		return nativeCallRefused
	}
	frame.instrPtr = pc
	res := code.coAOT.Entry(ts, fn, args)
	ts.cRecursionRemaining--
	if res.IsNULL() {
		// The driver unwinds from frame.instrPtr, this instruction.
		return nativeCallFail
	}
	regStore(regs, in.A, res)
	return nativeCallHit
}

// aotVectorcall is the call of fn, whose code is compiled, from Go
// (_PyFunction_Vectorcall) with the positional arguments args. ok is false
// when an entry guard fails: the interpreter makes the call.
func aotVectorcall(ts *ThreadState, fn *PyFunctionObject, args []Value) (res Value, ok bool) {
	f := fn.funcCode.coAOT
	if len(args) != fn.funcCode.coArgcount || !aotEntryGuards(ts, f, args) {
		return NULL, false
	}
	return f.Entry(ts, fn, args), true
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
	frame.instrPtr = pc
	// _PyEval_EvalFrameDefault links the frame and counts its recursion
	// again.
	ts.currentFrame = frame.previous
	_Py_LeaveRecursiveCallPy(ts)
	return _PyEval_EvalFrameDefault(ts, frame, false)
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
	res := _PyEval_EvalFrameDefault(ts, frame, true)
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
// room, and no pending work, monitoring or step budget needs the entry of
// the interpreter.
func AOTCanCall(ts *ThreadState) bool {
	return ts.pyRecursionRemaining > 0 && !ts.entryBreaker()
}

// AOTMonitoring reports whether monitoring is on: after a call returns,
// compiled code stops when a callee turned it on.
func AOTMonitoring(ts *ThreadState) bool { return ts.monitoringActive }

// AOTBreaker reports whether the eval breaker is set, which a loop's back
// edge (JUMP_BACKWARD) checks.
func AOTBreaker(ts *ThreadState) bool { return ts.evalBreaker() }

// AOTPending reports whether the check that ends the call of a C function
// (CALL's _CHECK_PERIODIC) has work to do.
func AOTPending(ts *ThreadState) bool { return pendingBreaker(ts) }

// AOTHandlePending does that work for the call at pc of frame, whose
// registers are written, as the interpreter does it after the call
// returned. It reports false when it raised.
func AOTHandlePending(ts *ThreadState, frame *AOTFrame, pc int) bool {
	frame.instrPtr = pc
	return _Py_HandlePending(ts) == 0
}

// AOTCallee returns the function v when it is a function whose code is
// compiled to f, as a call of compiled code from compiled code needs; nil
// otherwise.
func AOTCallee(v Value, f *AOTFunc) *PyFunctionObject {
	if v.O == nil || v.O.ObType != &PyFunction_Type {
		return nil
	}
	fn := cast[PyFunctionObject](v.O)
	if fn.funcCode.coAOT != f {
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
	code := asCode(frame.fExecutable)
	name := code.coNames.ObItem[nameIndex]
	c := &code.coCaches[pc]
	switch c.kind {
	case cacheGlobal:
		if cacheGlobalsIs(c, frame.fGlobals) {
			if value, ok := dictEntryCacheHit(frame.fGlobals, c.shapeOrBuiltins, cacheDictEntry(c), name); ok {
				return value, true
			}
		}
	case cacheBuiltin:
		if cacheGlobalsIs(c, frame.fGlobals) && cacheBuiltins(c) == frame.fBuiltins &&
			frame.fGlobals.maVersion == c.version && frame.fBuiltins.maVersion == c.auxVersion {
			if value, ok := builtinEntryCacheHit(cacheDictEntry(c), name); ok {
				return value, true
			}
		}
	}
	return aotLoadGlobalMiss(ts, frame, c, name)
}

// aotLoadGlobalMiss is AOTLoadGlobal when the cache does not hit: the
// lookups of _PyDict_LoadGlobal in exact dicts whose keys are all str,
// which run no Python code, and the cache entry of loadGlobalCacheMiss.
func aotLoadGlobalMiss(ts *ThreadState, frame *AOTFrame, c *inlineCache, name Value) (Value, bool) {
	globals, builtins := frame.fGlobals, frame.fBuiltins
	if globals == nil || builtins == nil || !Py_IS_TYPE(globals.value(), &PyDict_Type) ||
		!Py_IS_TYPE(builtins.value(), &PyDict_Type) || !DK_IS_UNICODE(globals.maKeys) {
		return NULL, false
	}
	if entry, ok := dictEntryForStr(ts, globals, name); ok {
		c.publishStrong(unsafe.Pointer(globals), unsafe.Pointer(entry), NULL)
		c.shapeOrBuiltins = unsafe.Pointer(globals.maKeys)
		c.version = 0
		c.auxVersion = 0
		c.index = 0
		c.kind = cacheGlobal
		return entry.meValue, true
	}
	entry, ok := dictEntryForStr(ts, builtins, name)
	if !ok {
		return NULL, false
	}
	c.publishStrong(unsafe.Pointer(globals), unsafe.Pointer(entry), NULL)
	c.shapeOrBuiltins = unsafe.Pointer(builtins)
	c.version = globals.maVersion
	c.auxVersion = builtins.maVersion
	c.index = 0
	c.kind = cacheBuiltin
	return entry.meValue, true
}

// AOTLoadModuleAttr is the LOAD_ATTR or LOAD_METHOD at pc of frame of the
// name at nameIndex in co_names from module, when module is an exact module
// that has the name in its dict: the value, through the instruction's
// cache, which a miss fills as the interpreter fills it. ok is false
// otherwise: the instruction is to run.
func AOTLoadModuleAttr(ts *ThreadState, frame *AOTFrame, pc, nameIndex int, module Value) (Value, bool) {
	code := asCode(frame.fExecutable)
	name := asStr(code.coNames.ObItem[nameIndex])
	c := &code.coCaches[pc]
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
	if (c.kind == cacheEmpty || c.kind == cacheModuleAttr) && fillModuleAttrCache(ts, module, name, c) {
		registerPythonFunctionCache(ts, code, pc)
		noteAttrCacheFill(c)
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

// AOTIsMath reports whether v is the builtin function m of the math module.
func AOTIsMath(v Value, m AOTMath) bool {
	if v.O == nil || v.O.ObType != &PyCFunction_Type {
		return false
	}
	cf := cast[PyCFunctionObject](v.O)
	switch m {
	case AOTMathSqrt:
		meth, ok := cf.mMl.MlMeth.(methO)
		return ok && cf.mMl.MlFlags == METH_O && isFunc(meth, math_sqrt)
	}
	return false
}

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
	code := asCode(frame.fExecutable)
	if code.code[pc].Op != bytecode.OpCallNative || code.coCaches[pc].kind != cacheCallNativeBuiltinO || ts.cRecursionRemaining <= 1 {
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
func AOTAsInt(v Value) (int64, bool) { return int64(v.N), v.O == smallIntObject }

// AOTAsFloat returns the float that v holds, and whether v is a float.
func AOTAsFloat(v Value) (float64, bool) { return math.Float64frombits(v.N), v.O == floatObject }

// AOTAsBool returns the bool that v is, and whether v is True or False.
func AOTAsBool(v Value) (bool, bool) {
	return v.O == Py_True.O, v.O == Py_True.O || v.O == Py_False.O
}
