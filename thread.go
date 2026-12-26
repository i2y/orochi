package orochi

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync/atomic"

	"github.com/i2y/orochi/internal/vm"
)

// Thread is one goroutine's use of an interpreter. It is valid only inside
// the Run or host-function call that passed it. Using it after that Run or
// call has returned, after the interpreter is closed, or while it does not
// hold the GIL panics. Using it from another goroutine while its owner runs
// is a data race that is not detected, as with a CPython PyThreadState used
// from another C thread. Every operation that can run Python code is a
// method of Thread, so the GIL and goroutine scope are explicit.
type Thread struct {
	interp *Interpreter
	ts     *vm.ThreadState
	// bindParent is the binding of the instance whose class function
	// received this Thread (callbackThread), nil for every other Thread: a
	// Bind with the Thread binds the new instance to that instance.
	bindParent *binding
	// rest is nil for nearly every Thread: each call of a host function makes one,
	// whose size is a good part of the time of the call.
	rest *threadRest

	active atomic.Bool
	// detached is set while the function of Detach runs.
	detached atomic.Bool
	// items counts the items of containers that the current ToGo, or the
	// current argument of a host function, has converted (checkItem).
	items uint32
}

type threadRest struct {
	// parent is the Thread of the Run that was active on this goroutine
	// when this Thread's Run began. That is possible only while the
	// parent's thread state is detached (see Interpreter.enterRun).
	parent *Thread
	// keepGreenlets is set in a call of runMain that leaves the greenlets that
	// wait when it is interrupted, as they are not of its code.
	keepGreenlets bool
	// goValues says that an object without a Go value is an error for ToGo with
	// a destination of type any, not an Object: the function of AsyncFuncOf
	// could not use it.
	goValues bool
	// loop is the number of the event loop of the call that the start of a
	// coroutine function begins, and onCancel is the start's: the HostWork.Cancel
	// of the work.
	loop     int64
	onCancel func() (passed func())
	// class is the *Class[T] whose New the Thread is for, or nil (ClassOf).
	class any
	// buffers are the Buffers of the Thread that are not released.
	buffers []*Buffer
}

// more returns the rest of t to be changed.
func (t *Thread) more() *threadRest {
	if t.rest == nil {
		t.rest = new(threadRest)
	}
	return t.rest
}

func (t *Thread) check() {
	if t == nil || t.interp == nil || t.ts == nil || !t.active.Load() {
		panic("orochi: use of Thread outside its Run or host-function call (an AsyncWork has no Thread: what it needs is taken out of the arguments before it runs)")
	}
	if t.interp.closedAtomic.Load() {
		panic("orochi: Thread used after its interpreter was closed")
	}
	if !vm.PyThreadState_IsAttached(t.ts) {
		if t.detached.Load() {
			panic("orochi: Thread used inside the function of Thread.Detach, which runs without the GIL; use it after Detach returns")
		}
		// The host can have recovered the panic that ends the interpreter.
		vm.PyThreadState_HostUse(t.ts)
		panic("orochi: Thread used while it does not hold the GIL (for example, inside the function of Thread.Detach)")
	}
}

// enter begins the call of a function of the host with t, which is new, and leave ends it,
// also when the function panics.
func (t *Thread) enter() {
	t.active.Store(true)
	vm.PyThreadState_EnterHost(t.ts)
}

func (t *Thread) leave() {
	t.endBuffers()
	t.active.Store(false)
	vm.PyThreadState_LeaveHost(t.ts)
}

// begins is called by the methods that can run Python code, and its result is for passes.
func (t *Thread) begins() (own bool) { return vm.PyThreadState_HostCalls(t.ts) }

// passes is deferred by these methods, for a panic that goes through them to the code of
// the host, which may recover it: what the panic leaves in the thread state is ended
// there, and a mistake of orochi's ends the interpreter.
func (t *Thread) passes(own bool) {
	if r := recover(); own || r != nil {
		t.passed(own, r)
	}
}

func (t *Thread) passed(own bool, r any) {
	if own {
		defer vm.PyThreadState_HostCalled(t.ts)
	}
	if r != nil {
		vm.PyThreadState_PanicPasses(t.ts, r)
	}
}

// Context returns the context of the Run that t belongs to: the ctx given
// to Run, for the Thread of a Run and for the Thread of a host function
// that the Run's Python code calls, and context.Background() for the Thread
// of a host function that a thread started by Python code calls. Go code
// that blocks or computes for long in a host function, which a cancelled
// Run cannot interrupt, can watch it.
func (t *Thread) Context() context.Context {
	t.check()
	return vm.PyThreadState_Context(t.ts)
}

// SetMaxSteps sets the steps that the Python code of t's Run may still take
// to n, from the steps it has taken (Steps): when the code takes more, the
// Run is cancelled as when its ctx is done, and Run returns an error that
// wraps ErrMaxSteps (see Options.MaxSteps). 0 removes the budget, which
// Options.MaxSteps sets at the start of each Run. A budget that ran out
// cannot be renewed: the Run stays cancelled, as with a ctx that is done.
// It panics if n is negative. On the Thread of a host function that the
// Run's code calls in a subinterpreter that it made (concurrent.interpreters),
// it sets the budget of the Run, whose steps in the subinterpreter count
// against it. On the Thread of a host function that a thread started by
// Python code calls, which belongs to no Run, it does nothing: those
// threads take no steps.
func (t *Thread) SetMaxSteps(n int64) {
	t.check()
	if n < 0 {
		panic("orochi: Thread.SetMaxSteps with a negative budget")
	}
	vm.PyThreadState_SetMaxSteps(t.ts, n, ErrMaxSteps)
}

// Steps returns the steps that the Python code of t's Run has taken so far
// while the Run had a budget (Options.MaxSteps, SetMaxSteps). The steps are
// counted only then, so that a Run without a budget pays nothing for them:
// a Run that never had one has taken 0. The steps of finalizers and of the
// callbacks of weak references, which run when Go's collector finds their
// objects, are counted apart, against a budget of the same size, and are
// not in it (see docs/go-api.md, "Cancellation and budgets"). It returns 0
// on the Thread of a host function that a thread started by Python code
// calls.
func (t *Thread) Steps() int64 {
	t.check()
	return vm.PyThreadState_Steps(t.ts)
}

// Detach calls fn with the thread detached from the interpreter, and
// attaches it again when fn returns. With a GIL, detaching releases it, so
// the interpreter's other Python threads and Runs proceed while fn blocks.
// It is for Go code that blocks or computes for long and needs no Python:
// a read from a socket, a wait on a channel or a lock, a call into a
// library. It is the counterpart of Py_BEGIN_ALLOW_THREADS and
// Py_END_ALLOW_THREADS (PyEval_SaveThread and PyEval_RestoreThread) and of
// Python::detach in PyO3. The contract is stated as detaching, not as
// releasing the GIL, so that it stays true if orochi later runs threads
// without a GIL: free-threaded CPython keeps the same functions and
// detaches the thread state there too.
//
// While fn runs, nothing of the interpreter may be used: not t, not any
// other Thread of the interpreter, not Args, and not the contents of an
// Object (the Python threads that now run may change it). IsNone and Is,
// which read no interpreter state, are allowed. Copy what fn needs out of
// Python objects before Detach (Bytes, String, Int, ToGo) and make Python
// objects of its results after. Using t inside fn panics with a message that
// names Detach, from the check that every Thread operation makes; it is a
// panic, not memory corruption. Use from another goroutine remains the
// undetected data race that Thread documents.
//
// fn may call Interpreter.Run on its goroutine: the goroutine holds no GIL
// there, so the Run takes it, as a callback into PyGILState_Ensure does,
// with a thread state and Thread of its own; t stays detached until Detach
// returns. Detach cannot be nested on one Thread: t.Detach inside fn
// panics. The Thread of a Run that fn started may Detach itself.
//
// If fn panics, or calls runtime.Goexit, Detach attaches the thread again
// before it leaves, so a recover in the Run callback or the host function
// finds the Thread usable, and Run releases the GIL as it does when fn
// returns an error.
//
// Detach does not look at what happened meanwhile. The signals, asynchronous
// exceptions and pending calls that arrived are acted on at the thread's
// next eval breaker check, as after PyEval_RestoreThread: when the host
// function returns to the Python code that called it, or when the Run
// callback next runs Python code. A KeyboardInterrupt or other asynchronous
// exception surfaces from that Python call or statement, not from Detach.
// Python signal handlers run only in the main thread, which a Run's thread is
// not. Run's ctx does not interrupt fn: make fn watch its own context or
// channel.
func (t *Thread) Detach(fn func()) {
	if t != nil && t.detached.Load() {
		panic("orochi: Thread.Detach called inside the function of Thread.Detach; the thread is already detached")
	}
	t.check()
	if fn == nil {
		panic("orochi: Detach function is nil")
	}
	ts := t.ts
	t.detached.Store(true)
	vm.PyThreadState_HostRelease(ts)
	returned := false
	defer func() {
		t.detached.Store(false)
		vm.PyThreadState_HostAcquire(ts, !returned)
	}()
	fn()
	returned = true
}

func (t *Thread) wrap(v vm.Value) Object {
	if v.IsNULL() {
		return Object{}
	}
	return Object{value: v, owner: t.interp}
}

func (t *Thread) checkObject(obj Object) error {
	if !obj.valid() {
		return validObjectError()
	}
	if obj.owner != nil && obj.owner != t.interp {
		return ownershipError(obj)
	}
	return nil
}

func (t *Thread) checkObjects(objs []Object) error {
	for _, obj := range objs {
		if err := t.checkObject(obj); err != nil {
			return err
		}
	}
	return nil
}

func unwrapObjects(objs []Object) []vm.Value {
	values := make([]vm.Value, len(objs))
	for i, obj := range objs {
		values[i] = obj.value
	}
	return values
}

func makeException(ts *vm.ThreadState, owner *Interpreter) error {
	exc := vm.PyErr_GetRaisedException(ts)
	if exc.IsNULL() {
		return fmt.Errorf("orochi: Python operation failed without setting an exception")
	}
	e := describeException(ts, owner, exc)
	vm.PyErr_Clear(ts)
	return e
}

func describeException(ts *vm.ThreadState, owner *Interpreter, exc vm.Value) *Exception {
	obj := Object{value: exc, owner: owner}
	e := &Exception{Object: obj}
	typ := vm.Py_TYPE(exc)
	e.Type = typ.TpName
	if qual := vm.PyType_GetQualName(ts, typ); !qual.IsNULL() {
		if s, ok := vm.PyUnicode_AsGoString(qual); ok && s != "" {
			e.Type = s
		}
	}
	if str := vm.PyObject_Str(ts, exc); !str.IsNULL() {
		if s, ok := vm.PyUnicode_AsGoString(str); ok {
			e.Message = s
		}
	} else {
		vm.PyErr_Clear(ts)
		e.Message = "<exception str() failed>"
	}
	return e
}

func isSystemExitInstance(ts *vm.ThreadState, owner *Interpreter, exc vm.Value) bool {
	if owner == nil || owner.systemExit.IsNULL() {
		return false
	}
	res := vm.PyObject_IsInstance(ts, exc, owner.systemExit)
	if res < 0 {
		vm.PyErr_Clear(ts)
		return false
	}
	return res != 0
}

// formatSystemExitAsCommand returns what the python command prints for the
// SystemExit exc, or ok false when the interrupt of the Run stopped the
// Python code that makes it.
func formatSystemExitAsCommand(ts *vm.ThreadState, exc vm.Value) (text string, ok bool) {
	code := vm.PyObject_GetAttrString(ts, exc, "code")
	if code.IsNULL() {
		// The command prints the exception when its code attribute cannot
		// be read.
		vm.PyErr_Clear(ts)
		return formatException(ts, exc)
	}
	if vm.PyLong_Check(code) || vm.Is(code, vm.Py_None) {
		return "", true
	}
	textv := vm.PyObject_Str(ts, code)
	if textv.IsNULL() {
		vm.PyErr_Clear(ts)
		return "", !vm.PyThreadState_CancelPending(ts)
	}
	text, isStr := vm.PyUnicode_AsGoString(textv)
	if !isStr {
		return "", true
	}
	return text + "\n", true
}

// systemExitText is formatSystemExitAsCommand with the traceback that is
// made without Python code when the interrupt stops it. message is
// str(exc).
func systemExitText(ts *vm.ThreadState, exc vm.Value, message string) string {
	if text, ok := formatSystemExitAsCommand(ts, exc); ok {
		return text
	}
	return vm.PyErr_FormatExceptionNoCode(ts, exc, message)
}

// captureExceptionTraceback returns the traceback of exc, whose str() is
// message: formatException's, or when the interrupt of the Run of ts stops
// the Python code that makes it, one that is made without Python code.
func captureExceptionTraceback(ts *vm.ThreadState, exc vm.Value, message string) string {
	if text, ok := formatException(ts, exc); ok {
		return text
	}
	return vm.PyErr_FormatExceptionNoCode(ts, exc, message)
}

// formatException returns the traceback of exc, or ok false when the
// interrupt of the Run of ts stops the Python code that makes it.
func formatException(ts *vm.ThreadState, exc vm.Value) (text string, ok bool) {
	if vm.PyThreadState_CancelPending(ts) {
		return "", false
	}
	// The traceback module formats exactly as the command's exception
	// printer does, but format_exception returns the lines instead of
	// writing them to the process-wide sys.stderr.
	formatException := vm.PyImport_ImportModuleAttrString(ts, "traceback", "format_exception")
	if !formatException.IsNULL() && vm.PyCallable_Check(formatException) {
		lines := vm.PyObject_CallOneArg(ts, formatException, exc)
		if !lines.IsNULL() {
			joined := vm.PyUnicode_Join(ts, vm.PyUnicode_FromString(""), lines)
			if !joined.IsNULL() {
				if text, ok := vm.PyUnicode_AsGoString(joined); ok {
					return text, true
				}
			}
		}
	}
	vm.PyErr_Clear(ts)
	if vm.PyThreadState_CancelPending(ts) {
		return "", false
	}

	// Without the standard library, use the same C-style fallback as the
	// command, captured in a private StringIO rather than sys.stderr.
	text = formatExceptionFallback(ts, exc)
	vm.PyErr_Clear(ts)
	return text, !vm.PyThreadState_CancelPending(ts)
}

// formatExceptionFallback returns the traceback that the command prints
// when it has no traceback module, or "".
func formatExceptionFallback(ts *vm.ThreadState, exc vm.Value) string {
	ioModule := vm.PyImport_ImportModule(ts, "_io")
	if ioModule.IsNULL() {
		return ""
	}
	stringIOType := vm.PyObject_GetAttrString(ts, ioModule, "StringIO")
	if stringIOType.IsNULL() {
		return ""
	}
	file := vm.PyObject_CallNoArgs(ts, stringIOType)
	if file.IsNULL() {
		return ""
	}
	vm.PyErr_DisplayExceptionToFile(ts, file, exc)
	getvalue := vm.PyObject_GetAttrString(ts, file, "getvalue")
	if getvalue.IsNULL() {
		return ""
	}
	textv := vm.PyObject_CallNoArgs(ts, getvalue)
	if textv.IsNULL() {
		return ""
	}
	text, _ := vm.PyUnicode_AsGoString(textv)
	return text
}

// Traceback returns e's formatted traceback, formatting and caching it if
// necessary. It must be called inside the Run whose thread owns e. It
// returns an empty string for a nil or foreign exception, when formatting
// fails, and for SystemExit codes the command prints nothing for. The
// formatting runs Python code: when the end of the Run's ctx or of its step
// budget interrupts it, the traceback is a plainer one, made without Python
// code, and the Run formats e again when it returns it.
func (t *Thread) Traceback(e *Exception) string {
	t.check()
	defer t.passes(t.begins())
	if e == nil || !e.Object.valid() ||
		(e.Object.owner != nil && e.Object.owner != t.interp) ||
		!vm.PyExceptionInstance_Check(e.Object.value) {
		return ""
	}
	if !e.tracebackFormatted {
		exc := e.Object.value
		var (
			text string
			ok   bool
		)
		if isSystemExitInstance(t.ts, t.interp, exc) {
			text, ok = formatSystemExitAsCommand(t.ts, exc)
		} else {
			text, ok = formatException(t.ts, exc)
		}
		if !ok {
			text = vm.PyErr_FormatExceptionNoCode(t.ts, exc, e.Message)
		}
		e.Traceback = text
		e.tracebackFormatted = ok
	}
	return e.Traceback
}

// formatExceptionTracebacks formats every unformatted Exception in the error
// chain of a Run whose function has returned, all of them under the bounds
// of the Run and its allowance (epilogueTime). The depth bound only stops
// cyclic chains; ordinary chains are much shorter.
func formatExceptionTracebacks(t *Thread, err error) {
	formatExceptionTracebacksAt(t, err, 0)
	vm.PyThreadState_HostReturn(t.ts) // Unwrap of err is the host's
}

func formatExceptionTracebacksAt(t *Thread, err error, depth int) {
	if err == nil || depth >= 128 {
		return
	}
	if e, ok := err.(*Exception); ok && e != nil && !e.tracebackFormatted &&
		(e.Object.owner == nil || e.Object.owner == t.interp) {
		vm.PyThreadState_StartEpilogue(t.ts, t.interp.epilogueTime, epilogueSteps)
		t.Traceback(e)
		// Python code does not run any more for an exception whose
		// formatting was interrupted.
		e.tracebackFormatted = true
	}
	if many, ok := err.(interface{ Unwrap() []error }); ok {
		for _, child := range many.Unwrap() {
			formatExceptionTracebacksAt(t, child, depth+1)
		}
		return
	}
	if one, ok := err.(interface{ Unwrap() error }); ok {
		formatExceptionTracebacksAt(t, one.Unwrap(), depth+1)
	}
}

func (t *Thread) pyError() error {
	vm.PyThreadState_PanicGoesOn(t.ts)
	return makeException(t.ts, t.interp)
}

func (t *Thread) setException(typeObject vm.Value, msg string) {
	arg := vm.PyUnicode_FromString(msg)
	exc := vm.PyObject_CallOneArg(t.ts, typeObject, arg)
	if exc.IsNULL() {
		return
	}
	vm.PyErr_SetObject(t.ts, vm.Py_TYPE(exc), exc)
}

// Main returns the interpreter's __main__ module. The module always
// exists: when Python code has removed or replaced its sys.modules entry,
// Main makes a fresh module, as PyImport_AddModule does.
func (t *Thread) Main() Object {
	t.check()
	defer t.passes(t.begins())
	m := vm.PyImport_AddModuleRef(t.ts, "__main__")
	if m.IsNULL() {
		panic("orochi: interpreter has no usable sys.modules")
	}
	return t.wrap(m)
}

func (t *Thread) mainDict() (vm.Value, error) {
	main := t.Main()
	dict := vm.PyModule_GetDict(t.ts, main.value)
	if dict.IsNULL() {
		return vm.NULL, t.pyError()
	}
	return dict, nil
}

// Exec runs src as Python statements in __main__.
func (t *Thread) Exec(src string) error {
	t.check()
	defer t.passes(t.begins())
	globals, err := t.mainDict()
	if err != nil {
		return err
	}
	if vm.PyRun_StringFlags(t.ts, []byte(src), vm.Py_file_input, globals, globals, nil).IsNULL() {
		return t.pyError()
	}
	return nil
}

// Eval evaluates the Python expression expr in __main__ and returns its value.
func (t *Thread) Eval(expr string) (Object, error) {
	t.check()
	defer t.passes(t.begins())
	globals, err := t.mainDict()
	if err != nil {
		return Object{}, err
	}
	result := vm.PyRun_StringFlags(t.ts, []byte(expr), vm.Py_eval_input, globals, globals, nil)
	if result.IsNULL() {
		return Object{}, t.pyError()
	}
	return t.wrap(result), nil
}

// Compile compiles src as Python's compile does. mode is "exec", "eval" or
// "single"; filename is the name tracebacks and SyntaxError objects show.
func (t *Thread) Compile(src, filename, mode string) (Object, error) {
	t.check()
	defer t.passes(t.begins())
	var start int
	switch mode {
	case "exec":
		start = vm.Py_file_input
	case "eval":
		start = vm.Py_eval_input
	case "single":
		start = vm.Py_single_input
	default:
		return Object{}, fmt.Errorf("orochi: invalid compile mode %q", mode)
	}
	code := vm.Py_CompileStringExFlags(t.ts, []byte(src), filename, start, nil, -1)
	if code.IsNULL() {
		return Object{}, t.pyError()
	}
	return t.wrap(code), nil
}

// Import imports the module name as the import statement does and returns it.
func (t *Thread) Import(name string) (Object, error) {
	t.check()
	defer t.passes(t.begins())
	m := vm.PyImport_ImportModule(t.ts, name)
	if m.IsNULL() {
		return Object{}, t.pyError()
	}
	return t.wrap(m), nil
}

// Attr returns obj.name, following Python's attribute lookup.
func (t *Thread) Attr(obj Object, name string) (Object, error) {
	t.check()
	defer t.passes(t.begins())
	if err := t.checkObject(obj); err != nil {
		return Object{}, err
	}
	v := vm.PyObject_GetAttrString(t.ts, obj.value, name)
	if v.IsNULL() {
		return Object{}, t.pyError()
	}
	return t.wrap(v), nil
}

// SetAttr sets obj.name to value, as Python attribute assignment does.
func (t *Thread) SetAttr(obj Object, name string, value Object) error {
	t.check()
	defer t.passes(t.begins())
	if err := t.checkObject(obj); err != nil {
		return err
	}
	if err := t.checkObject(value); err != nil {
		return err
	}
	if vm.PyObject_SetAttrString(t.ts, obj.value, name, value.value) < 0 {
		return t.pyError()
	}
	return nil
}

// DelAttr deletes obj.name, as Python attribute deletion does.
func (t *Thread) DelAttr(obj Object, name string) error {
	t.check()
	defer t.passes(t.begins())
	if err := t.checkObject(obj); err != nil {
		return err
	}
	if vm.PyObject_DelAttr(t.ts, obj.value, vm.PyUnicode_FromString(name)) < 0 {
		return t.pyError()
	}
	return nil
}

// HasAttr reports whether obj.name exists. It returns an error when the
// lookup itself raises one, except for the AttributeError that means the
// attribute is absent.
func (t *Thread) HasAttr(obj Object, name string) (bool, error) {
	t.check()
	defer t.passes(t.begins())
	if err := t.checkObject(obj); err != nil {
		return false, err
	}
	var v vm.Value
	res := vm.PyObject_GetOptionalAttrString(t.ts, obj.value, name, &v)
	if res < 0 {
		return false, t.pyError()
	}
	return res > 0, nil
}

// Call calls fn with positional arguments.
func (t *Thread) Call(fn Object, args ...Object) (Object, error) {
	t.check()
	defer t.passes(t.begins())
	if err := t.checkObject(fn); err != nil {
		return Object{}, err
	}
	if err := t.checkObjects(args); err != nil {
		return Object{}, err
	}
	result := vm.PyObject_Vectorcall(t.ts, fn.value, unwrapObjects(args), nil)
	if result.IsNULL() {
		return Object{}, t.pyError()
	}
	return t.wrap(result), nil
}

// CallKw calls fn with positional args and keyword arguments kwargs. Go
// maps do not record keyword order, so kwargs are passed in sorted-name
// order. Duplicate names are impossible, as in a Python call.
func (t *Thread) CallKw(fn Object, args []Object, kwargs map[string]Object) (Object, error) {
	t.check()
	defer t.passes(t.begins())
	if err := t.checkObject(fn); err != nil {
		return Object{}, err
	}
	if err := t.checkObjects(args); err != nil {
		return Object{}, err
	}
	keys := make([]string, 0, len(kwargs))
	for name, value := range kwargs {
		if err := t.checkObject(value); err != nil {
			return Object{}, err
		}
		keys = append(keys, name)
	}
	sort.Strings(keys)
	stack := make([]vm.Value, 0, len(args)+len(keys))
	for _, arg := range args {
		stack = append(stack, arg.value)
	}
	var kwnames *vm.TupleObject
	if len(keys) != 0 {
		kwnames = vm.PyTuple_New(len(keys))
		for i, name := range keys {
			vm.PyTuple_SET_ITEM(kwnames, i, vm.PyUnicode_FromString(name))
			stack = append(stack, kwargs[name].value)
		}
	}
	result := vm.PyObject_Vectorcall(t.ts, fn.value, stack, kwnames)
	if result.IsNULL() {
		return Object{}, t.pyError()
	}
	return t.wrap(result), nil
}

// CallMethod calls obj.name with positional arguments.
func (t *Thread) CallMethod(obj Object, name string, args ...Object) (Object, error) {
	method, err := t.Attr(obj, name)
	if err != nil {
		return Object{}, err
	}
	return t.Call(method, args...)
}

// Item returns obj[key].
func (t *Thread) Item(obj, key Object) (Object, error) {
	t.check()
	defer t.passes(t.begins())
	if err := t.checkObject(obj); err != nil {
		return Object{}, err
	}
	if err := t.checkObject(key); err != nil {
		return Object{}, err
	}
	v := vm.PyObject_GetItem(t.ts, obj.value, key.value)
	if v.IsNULL() {
		return Object{}, t.pyError()
	}
	return t.wrap(v), nil
}

// SetItem sets obj[key] to value.
func (t *Thread) SetItem(obj, key, value Object) error {
	t.check()
	defer t.passes(t.begins())
	for _, x := range []Object{obj, key, value} {
		if err := t.checkObject(x); err != nil {
			return err
		}
	}
	if vm.PyObject_SetItem(t.ts, obj.value, key.value, value.value) < 0 {
		return t.pyError()
	}
	return nil
}

// DelItem deletes obj[key].
func (t *Thread) DelItem(obj, key Object) error {
	t.check()
	defer t.passes(t.begins())
	if err := t.checkObject(obj); err != nil {
		return err
	}
	if err := t.checkObject(key); err != nil {
		return err
	}
	if vm.PyObject_DelItem(t.ts, obj.value, key.value) < 0 {
		return t.pyError()
	}
	return nil
}

// Len returns len(obj).
func (t *Thread) Len(obj Object) (int, error) {
	t.check()
	if err := t.checkObject(obj); err != nil {
		return 0, err
	}
	if !vm.PyObject_IsPlain(obj.value) {
		defer t.passes(t.begins())
	}
	n := vm.PyObject_Length(t.ts, obj.value)
	if n < 0 {
		return 0, t.pyError()
	}
	return n, nil
}

// Contains reports whether key is in obj, Python's "key in obj".
func (t *Thread) Contains(obj, key Object) (bool, error) {
	t.check()
	defer t.passes(t.begins())
	if err := t.checkObject(obj); err != nil {
		return false, err
	}
	if err := t.checkObject(key); err != nil {
		return false, err
	}
	res := vm.PySequence_Contains(t.ts, obj.value, key.value)
	if res < 0 {
		return false, t.pyError()
	}
	return res != 0, nil
}

// Iter iterates obj, calling fn for each item in iteration order. Iteration
// stops when fn returns an error, which Iter returns unchanged.
func (t *Thread) Iter(obj Object, fn func(Object) error) error {
	t.check()
	defer t.passes(t.begins())
	if fn == nil {
		return fmt.Errorf("orochi: nil iteration function")
	}
	if err := t.checkObject(obj); err != nil {
		return err
	}
	iter := vm.PyObject_GetIter(t.ts, obj.value)
	if iter.IsNULL() {
		return t.pyError()
	}
	for {
		var item vm.Value
		switch vm.PyIter_NextItem(t.ts, iter, &item) {
		case 1:
			err := fn(t.wrap(item))
			vm.PyThreadState_HostReturn(t.ts)
			if err != nil {
				return err
			}
		case 0:
			return nil
		default:
			return t.pyError()
		}
	}
}

// Repr returns repr(obj).
func (t *Thread) Repr(obj Object) (string, error) {
	t.check()
	defer t.passes(t.begins())
	if err := t.checkObject(obj); err != nil {
		return "", err
	}
	v := vm.PyObject_Repr(t.ts, obj.value)
	if v.IsNULL() {
		return "", t.pyError()
	}
	s, _ := vm.PyUnicode_AsGoString(v)
	return s, nil
}

// Str returns str(obj).
func (t *Thread) Str(obj Object) (string, error) {
	t.check()
	if err := t.checkObject(obj); err != nil {
		return "", err
	}
	if !vm.PyUnicode_CheckExact(obj.value) {
		defer t.passes(t.begins())
	}
	v := vm.PyObject_Str(t.ts, obj.value)
	if v.IsNULL() {
		return "", t.pyError()
	}
	s, _ := vm.PyUnicode_AsGoString(v)
	return s, nil
}

// Truth returns bool(obj).
func (t *Thread) Truth(obj Object) (bool, error) {
	t.check()
	if err := t.checkObject(obj); err != nil {
		return false, err
	}
	if !vm.PyObject_IsPlain(obj.value) {
		defer t.passes(t.begins())
	}
	res := vm.PyObject_IsTrue(t.ts, obj.value)
	if res < 0 {
		return false, t.pyError()
	}
	return res != 0, nil
}

// Compare returns the object produced by Python's rich comparison a op b.
// Use Truth on it when a boolean is needed: Python comparisons may return
// objects that are not bools.
func (t *Thread) Compare(a Object, op CompareOp, b Object) (Object, error) {
	t.check()
	defer t.passes(t.begins())
	if !op.valid() {
		return Object{}, fmt.Errorf("orochi: invalid comparison operation %d", int(op))
	}
	if err := t.checkObject(a); err != nil {
		return Object{}, err
	}
	if err := t.checkObject(b); err != nil {
		return Object{}, err
	}
	result := vm.PyObject_RichCompare(t.ts, a.value, b.value, int(op))
	if result.IsNULL() {
		return Object{}, t.pyError()
	}
	return t.wrap(result), nil
}

// IsInstance reports isinstance(obj, cls). cls may be a type or a tuple of
// types, as in Python.
func (t *Thread) IsInstance(obj, cls Object) (bool, error) {
	t.check()
	defer t.passes(t.begins())
	if err := t.checkObject(obj); err != nil {
		return false, err
	}
	if err := t.checkObject(cls); err != nil {
		return false, err
	}
	res := vm.PyObject_IsInstance(t.ts, obj.value, cls.value)
	if res < 0 {
		return false, t.pyError()
	}
	return res != 0, nil
}

// Type returns type(obj).
func (t *Thread) Type(obj Object) (Object, error) {
	t.check()
	defer t.passes(t.begins())
	if err := t.checkObject(obj); err != nil {
		return Object{}, err
	}
	typ := vm.PyObject_Type(t.ts, obj.value)
	if typ.IsNULL() {
		return Object{}, t.pyError()
	}
	return t.wrap(typ), nil
}

// Raise constructs the exception excType(msg) for a host function to
// return as its error. excType must be an exception class of this
// interpreter; RuntimeError is a convenient choice when no more specific
// class applies. The traceback is attached when the exception is raised and
// leaves the API, not when Raise constructs it.
func (t *Thread) Raise(excType Object, msg string) error {
	t.check()
	defer t.passes(t.begins())
	if err := t.checkObject(excType); err != nil {
		return err
	}
	if !vm.PyExceptionClass_Check(excType.value) {
		return fmt.Errorf("orochi: Raise requires an exception class")
	}
	exc := vm.PyObject_CallOneArg(t.ts, excType.value, vm.PyUnicode_FromString(msg))
	if exc.IsNULL() {
		return t.pyError()
	}
	return describeException(t.ts, t.interp, exc)
}

func (t *Thread) runFile(path string) error {
	t.check()
	defer t.passes(t.begins())
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	globals, err := t.mainDict()
	if err != nil {
		return err
	}
	filename := commandLineFilename(path)
	restore, err := t.setFileCommandLine(path)
	if err != nil {
		return err
	}
	defer restore()
	setFileName, err := t.setMainFileMetadata(globals, filename)
	if err != nil {
		return err
	}
	if setFileName {
		defer popMainFileMetadata(t.ts, globals)
	}
	result := vm.PyRun_FileExFlags(t.ts, f, filename, vm.Py_file_input, globals, globals, false, nil)
	flushIOKeepingException(t.ts)
	if result.IsNULL() {
		return t.pyError()
	}
	return nil
}

// commandLineFilename makes a relative file name absolute for code object
// file names and __file__, as the python command does. It deliberately
// preserves ./ and ../ elements after the current directory: CPython does
// not clean them out of traceback file names.
func commandLineFilename(path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	wd, err := os.Getwd()
	if err != nil {
		return path
	}
	return wd + string(os.PathSeparator) + path
}

func (t *Thread) setMainFileMetadata(globals vm.Value, filename string) (bool, error) {
	hasFile := vm.PyDict_ContainsString(t.ts, globals, "__file__")
	if hasFile < 0 {
		return false, t.pyError()
	}
	setFileName := false
	if hasFile == 0 {
		if vm.PyDict_SetItemString(t.ts, globals, "__file__", vm.PyUnicode_FromString(filename)) < 0 {
			return false, t.pyError()
		}
		if vm.PyDict_SetItemString(t.ts, globals, "__cached__", vm.Py_None) < 0 {
			return false, t.pyError()
		}
		setFileName = true
	}
	if err := t.setMainLoader(globals, filename); err != nil {
		if setFileName {
			popMainFileMetadata(t.ts, globals)
		}
		return false, err
	}
	return setFileName, nil
}

func (t *Thread) setMainLoader(globals vm.Value, filename string) error {
	external := vm.PyImport_ImportModule(t.ts, "_frozen_importlib_external")
	if external.IsNULL() {
		return t.pyError()
	}
	loaderType := vm.PyObject_GetAttrString(t.ts, external, "SourceFileLoader")
	if loaderType.IsNULL() {
		return t.pyError()
	}
	loader := vm.PyObject_CallFunctionObjArgs(t.ts, loaderType,
		vm.PyUnicode_FromString("__main__"), vm.PyUnicode_FromString(filename))
	if loader.IsNULL() {
		return t.pyError()
	}
	if vm.PyDict_SetItemString(t.ts, globals, "__loader__", loader) < 0 {
		return t.pyError()
	}
	return nil
}

func popMainFileMetadata(ts *vm.ThreadState, globals vm.Value) {
	if vm.PyDict_PopString(ts, globals, "__file__", nil) < 0 {
		vm.PyErr_Clear(ts)
	}
	if vm.PyDict_PopString(ts, globals, "__cached__", nil) < 0 {
		vm.PyErr_Clear(ts)
	}
}

// flushIOKeepingException flushes sys.stderr and sys.stdout as the python
// command does after running a file, without replacing the exception that
// ended the file.
func flushIOKeepingException(ts *vm.ThreadState) {
	exc := vm.PyErr_GetRaisedException(ts)
	for _, name := range []string{"stderr", "stdout"} {
		file := vm.PySys_GetObject(ts, name)
		if file.IsNULL() {
			vm.PyErr_Clear(ts)
			continue
		}
		if vm.PyFile_Flush(ts, file) < 0 {
			vm.PyErr_Clear(ts)
		}
	}
	if !exc.IsNULL() {
		vm.PyErr_SetRaisedException(ts, exc)
	}
}

func (t *Thread) setFileCommandLine(path string) (func(), error) {
	oldArgv := vm.PySys_GetObject(t.ts, "argv")
	oldPath := vm.PySys_GetObject(t.ts, "path")
	if oldArgv.IsNULL() || oldPath.IsNULL() {
		return nil, t.pyError()
	}
	argvItems := []vm.Value{vm.PyUnicode_FromString(path)}
	if n := vm.PyList_Size(t.ts, oldArgv); n > 1 {
		for j := 1; j < n; j++ {
			argvItems = append(argvItems, vm.PyList_GetItem(t.ts, oldArgv, j))
		}
	}
	newArgv := vm.PyList_Pack(argvItems...)
	if vm.PySys_SetObject(t.ts, "argv", newArgv) < 0 {
		return nil, t.pyError()
	}
	dir := filepath.Dir(path)
	if dir == "" {
		dir = "."
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	pathItems := []vm.Value{vm.PyUnicode_FromString(dir)}
	if n := vm.PyList_Size(t.ts, oldPath); n > 0 {
		for j := 0; j < n; j++ {
			pathItems = append(pathItems, vm.PyList_GetItem(t.ts, oldPath, j))
		}
	}
	if vm.PySys_SetObject(t.ts, "path", vm.PyList_Pack(pathItems...)) < 0 {
		_ = vm.PySys_SetObject(t.ts, "argv", oldArgv)
		return nil, t.pyError()
	}
	return func() {
		_ = vm.PySys_SetObject(t.ts, "argv", oldArgv)
		_ = vm.PySys_SetObject(t.ts, "path", oldPath)
	}, nil
}

func (t *Thread) runModule(name string, args []string) error {
	t.check()
	runpy, err := t.Import("runpy")
	if err != nil {
		return err
	}
	runModule, err := t.Attr(runpy, "_run_module_as_main")
	if err != nil {
		return err
	}
	oldArgv := vm.PySys_GetObject(t.ts, "argv")
	if oldArgv.IsNULL() {
		return t.pyError()
	}
	argvItems := make([]vm.Value, 0, len(args)+1)
	argvItems = append(argvItems, vm.PyUnicode_FromString(name))
	for _, arg := range args {
		argvItems = append(argvItems, vm.PyUnicode_FromString(arg))
	}
	if vm.PySys_SetObject(t.ts, "argv", vm.PyList_Pack(argvItems...)) < 0 {
		return t.pyError()
	}
	defer vm.PySys_SetObject(t.ts, "argv", oldArgv)

	result := vm.PyObject_Vectorcall(t.ts, runModule.value, []vm.Value{
		vm.PyUnicode_FromString(name), vm.Py_True,
	}, nil)
	flushIOKeepingException(t.ts)
	if result.IsNULL() {
		return t.pyError()
	}
	return nil
}
