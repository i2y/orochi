// The coroutine functions of the program that embeds the interpreter: async
// Python code awaits a function whose work runs on a goroutine of its own,
// without the GIL, while the event loop runs other tasks (the root package's
// AsyncFunc). orochi's own.
//
// What Python code sees is a function that `async def` made, in the frozen
// module orochi._async: asyncio, inspect and the tracebacks take it for one of
// the program's. It awaits a hostCall. The first step of that calls the host
// (HostFunctionDef.Begin), which takes what the work needs out of the arguments,
// starts the goroutine of the work, and waits for a future of the running loop.
// When the work has returned, the future gets a result, and the next step makes
// the result of the call (HostWork.Finish) or raises its exception. When the
// coroutine leaves the wait in another way, cancelled or closed, the context of
// the work is done, and what the work returns is dropped.
//
// # Ports
//
// The goroutine of a work touches no Python object and takes no GIL. It tells
// the event loop of its call that the work has returned, through the port of
// the loop. A port has two halves:
//
//   - hostBell is the half of the goroutines, which refers to no Python object:
//     the works that run, those that have returned, and the way to ring the
//     loop. That is a pipe, whose read end the loop watches (add_reader), or
//     a function of the owner of the loop, one whose selector waits in Go
//     (internal/web/asgi). A bell that rang does not ring again until the loop
//     has taken what there is.
//   - hostPort is the half of the loop, a Python object: the calls that wait,
//     which nothing else keeps alive. drain() takes from the bell the works
//     that have returned, and sets the futures of their calls.
//
// The loop holds its port (its selector has drain() as a callback), and nobody
// else does: the interpreter has only weak pointers to the loop and to the port
// (hostPortEntry). So a loop that the program has closed and drops goes with its
// port, the calls and their tasks, whatever the works do. (One that it has not
// closed stays until the interpreter ends, as an event loop is a cycle with a
// __del__: finalize.go.) An event loop tells nobody that it was closed. The bell
// is closed, with its pipe, when
//   - Go collects the port (a cleanup, which gets the bell),
//   - a port is made for another loop, and this one is closed or gone
//     (sweep), so that a program that calls asyncio.run() all the time does not
//     depend on Go's collector for its descriptors,
//   - the owner of the loop closes it, or
//   - the interpreter ends (hostasync_fini).
//
// Closing a bell cancels the contexts of its works, also of those that have
// returned and whose results the loop has not come to. It does not wait for them:
// what they return later is dropped.
//
// # Panics
//
// A panic of a work whose call waits goes on in the next step of the coroutine,
// out of the goroutine that runs the event loop, as the panic of a function that
// Python code calls does (HostPanic, panic_origin). When nobody waits, it is
// not recovered, and goes on in the goroutine of the work. A panic that was recovered for a
// call that then went away without it goes on in a goroutine of its own
// (hostBell.panics): no panic is lost.

package vm

import (
	"context"
	"fmt"
	"runtime"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"weak"
)

// HostFunctionDef describes a coroutine function whose work is the host's
// (PyHostFunction_New).
type HostFunctionDef struct {
	Name     string // __name__
	Qualname string // __qualname__
	Module   string // __module__
	Doc      string // __doc__
	// Params, if not nil, are the declared parameters. args then has a value for
	// each of them, after that of Self, the name of the first parameter of a
	// method, if it is not "".
	Params *HostParams
	Self   string
	// Begin is called at the first step of a call, in the thread of the event
	// loop, with the GIL. It returns the work, or false with an exception set.
	// loop is the number of the event loop, which no other loop of the process
	// has. kwargs is nil or a dict, which belongs to the call.
	Begin func(ts *ThreadState, loop int64, args *TupleObject, kwargs *DictObject) (HostWork, bool)
}

// HostWork is the work of one call. The two functions share what Run leaves for
// Finish; the goroutine of the work keeps Run only, so Run should not refer to
// the interpreter or to an object of it: a work that goes on after the end of
// the interpreter keeps what it refers to.
type HostWork struct {
	// Run does the work, on a goroutine of its own, without the GIL. ctx is
	// done when nobody waits for the result any more.
	Run func(ctx context.Context)
	// Finish makes the result of the call, or returns NULL with an exception
	// set. It is called once at most, after Run has returned, in the thread of
	// the event loop, with the GIL. lingers says that the result can still need
	// ctx, which otherwise is done now.
	Finish func(ts *ThreadState) (result Value, lingers bool)
	// Cancel, if not nil, is called once when nobody will wait for the result any
	// more, before ctx is done: as soon as the program cancels the future of the
	// call, which is before the event loop comes to the coroutine, or else when
	// the coroutine leaves the wait. The function that it returns, if not nil, is
	// called when the loop has gone through the callbacks that were ready, such as
	// the ends of the other calls that the program cancelled with this one, or at
	// once when the loop cannot be told. The caller of the two can hold the GIL:
	// they do not block, and use no Python object.
	Cancel func() (passed func())
}

// HostPanic is the value with which a panic of a work goes on in the goroutine
// that runs the event loop. The report of Go shows the stack of that goroutine,
// so the stack of the panic is part of the message.
type HostPanic struct {
	// Value is what the work panicked with.
	Value any
	// Stack is the stack of its goroutine, as debug.Stack formats it.
	Stack []byte
}

func (p *HostPanic) Error() string {
	return fmt.Sprintf("%v\n\nin the work of an asynchronous host function, on the stack:\n%s", p.Value, p.Stack)
}

// Unwrap returns Value if it is an error.
func (p *HostPanic) Unwrap() error {
	err, _ := p.Value.(error)
	return err
}

/* ----- the goroutine of a work */

// hostRun is the work of a call as its goroutine and its bell know it.
type hostRun struct {
	ctx  *hostContext
	bell *hostBell
	// prev and next link the works of the bell (hostBell.runs).
	prev, next *hostRun
	// slot is the index of the call in hostPort.calls.
	slot int

	// The bell's mu guards the fields below. cancel is HostWork.Cancel until it is
	// called. returned is set when the work has returned, and dropped when nobody
	// waits for that.
	cancel            func() (passed func())
	returned, dropped bool
	// panicked is the panic that the call goes on with, and exited says that
	// the work ended its goroutine (runtime.Goexit).
	panicked *HostPanic
	exited   bool
}

// main is the goroutine of the work.
func (r *hostRun) main(run func(ctx context.Context)) {
	returned := false
	defer func() {
		if !returned {
			// Otherwise the panic goes on here.
			if mistake := panicked_in_orochi(); mistake || r.bell.waits(r) {
				v := recover()
				switch {
				case v != nil && mistake:
					run_guard_panicked(r.bell.home.runtime.Value(), v, false)
					r.exited = true
				case v != nil:
					r.panicked = &HostPanic{Value: v, Stack: debug.Stack()}
				default:
					r.exited = true
				}
			}
		}
		var p *HostPanic
		r.bell.home.guard(func() { p = r.bell.end(r) })
		if p != nil {
			panic(p)
		}
	}()
	run(r.ctx)
	returned = true
}

/* ----- the bell of a port */

// hostBell is the half of a port that the goroutines of the works use.
type hostBell struct {
	// home identifies the interpreter of the port, and number the loop.
	home   *hostHome
	number int64
	// ring tells the loop, with mu held, and reports whether it could.
	ring func() bool

	mu sync.Mutex
	// runs is the list of the works that have not returned and of those that
	// have, but whose calls have not gone on yet (its head): the context of each
	// is to be done when the bell is closed.
	runs hostRun
	// ended are the works that have returned since the loop last looked, and
	// spare is the memory of the list that it took then.
	ended, spare []*hostRun
	// panics are the works whose panic no call has gone on with yet.
	panics []*hostRun
	// passes are called when the loop has passed (HostWork.Cancel).
	passes []hostPass
	// rung says that the loop has been told of ended: a byte is in the pipe.
	rung bool
	// broken says that the loop could not be told: the pipe is not ours any
	// more, as the program that embeds the interpreter closed it.
	broken bool
	closed bool
	pipe   hostPipe // the zero hostPipe for the port of an owner
}

// hostHome stands for an interpreter in the bells of its ports and in the
// contexts of its works, which must not refer to it.
type hostHome struct {
	// ctx is done when the interpreter ends.
	ctx context.Context
	end context.CancelFunc
	// runtime is the run of the interpreter, which a mistake of orochi's on the
	// goroutine of a work, in a clean-up or when a context ends, ends.
	runtime weak.Pointer[_PyRuntimeState]
}

// guard calls f as run_guard does for the run of the interpreter.
func (h *hostHome) guard(f func()) { run_guard_shared(f, h.runtime.Value) }

// hostPass is a function that HostWork.Cancel returned.
type hostPass struct {
	passed func()
	// late says that the loop had been told before: it can have drain() among the
	// callbacks that are ready, ahead of those that the function waits for, so that
	// only the next drain() counts.
	late bool
}

var hostBells atomic.Int64 // how many there have been

func newHostBell(home *hostHome) *hostBell {
	b := &hostBell{home: home, number: hostBells.Add(1)}
	b.runs.prev, b.runs.next = &b.runs, &b.runs
	return b
}

// begin adds r, a work that starts now. When the bell is closed, the context of
// r is done.
func (b *hostBell) begin(r *hostRun) {
	with_lock(&b.mu, func() {
		r.dropped = b.closed
		if !b.closed {
			r.prev, r.next = b.runs.prev, &b.runs
			r.prev.next, b.runs.prev = r, r
		}
	})
	if r.dropped {
		b.cancelled(r)
		r.ctx.cancel(context.Canceled)
	}
}

// waits reports whether somebody waits for r, which has not returned.
func (b *hostBell) waits(r *hostRun) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return !r.dropped && !b.closed
}

// end is called when the work r has returned: it tells the loop. It returns the
// panic of r when nobody waits for r any more.
func (b *hostBell) end(r *hostRun) *HostPanic {
	b.mu.Lock()
	defer b.mu.Unlock()
	r.returned = true
	if r.dropped || b.closed {
		b.unlink(r)
		return r.panicked
	}
	b.ended = append(b.ended, r)
	if r.panicked != nil {
		b.panics = append(b.panics, r)
	}
	b.tell()
	return nil
}

// unlink takes r out of runs. The caller holds mu.
func (b *hostBell) unlink(r *hostRun) {
	if r.next != nil {
		r.prev.next, r.next.prev = r.next, r.prev
		r.prev, r.next = nil, nil
	}
}

// tell rings the loop unless it has been told. The caller holds mu.
func (b *hostBell) tell() {
	if !b.rung {
		b.rung = b.ring()
		b.broken = !b.rung
	}
}

// take returns the works that have returned since the last take.
func (b *hostBell) take() []*hostRun {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.rung {
		b.rung = false
		b.pipe.hear()
	}
	ended := b.ended
	b.ended, b.spare = b.spare, nil
	return ended
}

// putBack gives back the works of ended from index from on, which the loop did
// not come to, so that it is told of them again, and the memory of the list.
func (b *hostBell) putBack(ended []*hostRun, from int) {
	left := append([]*hostRun(nil), ended[from:]...)
	clear(ended)
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(left) != 0 && !b.closed {
		b.ended = append(left, b.ended...)
		b.tell()
	} else if cap(ended) <= hostSpareMax {
		b.spare = ended[:0]
	}
}

// cancelled calls the Cancel of r, unless it has been called.
func (b *hostBell) cancelled(r *hostRun) {
	var cancel func() func()
	with_lock(&b.mu, func() { cancel, r.cancel = r.cancel, nil })
	if cancel == nil {
		return
	}
	if passed := cancel(); passed != nil {
		b.pass(passed)
	}
}

// pass calls passed when the loop has gone through the callbacks that are ready.
func (b *hostBell) pass(passed func()) {
	waits := false
	with_lock(&b.mu, func() {
		if b.closed {
			return
		}
		late := b.rung
		if b.tell(); b.rung {
			b.passes = append(b.passes, hostPass{passed, late})
			waits = true
		}
	})
	if !waits {
		passed()
	}
}

// passed calls the functions of passes, for drain, which comes after the
// callbacks that were ready when the loop was told. The bell has been heard.
func (b *hostBell) passed() {
	for _, passed := range b.duePasses() {
		passed()
	}
}

// duePasses takes the functions that passed calls off passes.
func (b *hostBell) duePasses() (due []func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	left := b.passes[:0]
	for _, p := range b.passes {
		if p.late {
			left = append(left, hostPass{passed: p.passed})
		} else {
			due = append(due, p.passed)
		}
	}
	clear(b.passes[len(left):])
	b.passes = left
	if len(left) != 0 {
		if b.tell(); !b.rung {
			for _, p := range left {
				due = append(due, p.passed)
			}
			b.passes = nil
		}
	}
	return due
}

// hostSpareMax is the length of the lists whose memory a port keeps when they are
// empty.
const hostSpareMax = 1024

// drop is called when nobody waits for r any more. It cancels the context of r.
func (b *hostBell) drop(r *hostRun) {
	b.cancelled(r)
	var p *HostPanic
	with_lock(&b.mu, func() {
		r.dropped = true
		if r.returned {
			b.unlink(r)
		}
		p = b.takePanic(r)
	})
	r.ctx.cancel(context.Canceled)
	if p != nil {
		go panic(p)
	}
}

// takePanic returns the panic of r if there is one that nobody has gone on with,
// and leaves it to the caller. The caller holds mu.
func (b *hostBell) takePanic(r *hostRun) *HostPanic {
	for i, x := range b.panics {
		if x == r {
			b.panics = append(b.panics[:i], b.panics[i+1:]...)
			return r.panicked
		}
	}
	return nil
}

// close ends the port: it cancels the contexts of the works whose calls have no
// result, and closes the pipe.
func (b *hostBell) close() {
	var ctxs []*hostContext
	var cancels []func() func()
	var panics []*hostRun
	var passes []hostPass
	with_lock(&b.mu, func() {
		if b.closed {
			return
		}
		b.closed = true
		for r := b.runs.next; r != &b.runs; {
			next := r.next
			ctxs = append(ctxs, r.ctx)
			if r.cancel != nil {
				cancels = append(cancels, r.cancel)
				r.cancel = nil
			}
			r.prev, r.next = nil, nil
			r = next
		}
		b.runs.prev, b.runs.next = nil, nil
		panics, passes = b.panics, b.passes
		b.ended, b.spare, b.panics, b.passes, b.ring = nil, nil, nil, nil, nil
		b.pipe.close(b)
	})
	for _, cancel := range cancels {
		if passed := cancel(); passed != nil {
			passes = append(passes, hostPass{passed: passed})
		}
	}
	for _, ctx := range ctxs {
		ctx.cancel(context.Canceled)
	}
	for _, p := range passes {
		p.passed()
	}
	for _, r := range panics {
		go panic(r.panicked)
	}
}

/* ----- the port of an event loop */

// hostPort is the half of the port of an event loop that the loop uses, with
// the GIL.
type hostPort struct {
	Object
	loop Value
	bell *hostBell
	// calls are the calls that wait for their works, by hostRun.slot, and free
	// the slots that no call has.
	calls []*hostCall
	free  []int
	// listens says that the loop watches the pipe, or is the owner's.
	listens bool
}

// hostAsync is what an interpreter keeps for the coroutine functions of the
// host (Interpreter.hostAsync), nil until it has one.
type hostAsync struct {
	home *hostHome
	// function is function() of orochi._async.
	function Value
	// The names of the methods of an event loop and of a future.
	idCreateFuture, idAddReader, idIsClosed, idDone, idSetResult Value
	// ports are the ports of the loops, and last is the one that was used last.
	ports map[weak.Pointer[Object]]*hostPortEntry
	last  *hostPortEntry
	// sweeping says that a thread is in sweep.
	sweeping bool
	// ended is set at the end of the interpreter: no work starts any more.
	ended bool
}

// hostPortEntry is a port as the interpreter knows it.
type hostPortEntry struct {
	loop  weak.Pointer[Object]
	port  weak.Pointer[hostPort]
	bell  *hostBell
	owned bool // the port is that of an owner, who closes it
}

// hostasync_state returns the hostAsync of the interpreter of ts.
func hostasync_state(ts *ThreadState) *hostAsync {
	if ha := ts.interp.hostAsync; ha != nil {
		return ha
	}
	ha := &hostAsync{home: &hostHome{runtime: weak.Make(ts.interp.runtime)}, ports: make(map[weak.Pointer[Object]]*hostPortEntry)}
	ha.home.ctx, ha.home.end = context.WithCancel(context.Background())
	for _, n := range [...]struct {
		name string
		id   *Value
	}{
		{"create_future", &ha.idCreateFuture}, {"add_reader", &ha.idAddReader}, {"is_closed", &ha.idIsClosed},
		{"done", &ha.idDone}, {"set_result", &ha.idSetResult},
	} {
		*n.id = PyUnicode_InternFromString(ts, n.name).value()
	}
	ts.interp.hostAsync = ha
	return ha
}

// factory returns function() of the frozen module orochi._async, whose code it
// runs in a namespace of its own: the program does not find the module in
// sys.modules, unless it imports it itself.
func (ha *hostAsync) factory(ts *ThreadState) Value {
	if !ha.function.IsNULL() {
		return ha.function
	}
	const module = "orochi._async"
	name := PyUnicode_FromString(module)
	var info frozen_info
	if status := find_frozen(ts, name, &info); status != FROZEN_OKAY {
		set_frozen_error(ts, status, name)
		return NULL
	}
	code := unmarshal_frozen_code(ts, ts.interp, &info)
	if code.IsNULL() {
		return NULL
	}
	globals := PyDict_New()
	if PyDict_SetItemString(ts, globals, "__name__", name) < 0 ||
		PyDict_SetItemString(ts, globals, "__builtins__", ts.interp.builtins.value()) < 0 ||
		PyEval_EvalCode(ts, code, asDict(globals), globals).IsNULL() {
		return NULL
	}
	function := PyDict_GetItemWithError(ts, globals, PyUnicode_FromString("function"))
	if function.IsNULL() {
		if PyErr_Occurred(ts) == nil {
			PyErr_SetString(ts, PyExc_SystemError, "orochi._async has no function()")
		}
		return NULL
	}
	ha.function = function
	return function
}

// PyHostFunction_New returns a new coroutine function that def describes, or
// NULL with an exception set.
func PyHostFunction_New(ts *ThreadState, def *HostFunctionDef) Value {
	newCall := PyCFunction_NewEx(&PyMethodDef{
		MlName:  "new",
		MlFlags: METH_FASTCALL,
		MlMeth: methFastcall(func(ts *ThreadState, self Value, args []Value) Value {
			if len(args) != 2 || !PyTuple_Check(args[0]) || !PyDict_Check(args[1]) {
				PyErr_SetString(ts, PyExc_TypeError, "new() takes a tuple and a dict")
				return NULL
			}
			return valueOf(&hostCall{Object: Object{ObType: &hostCall_Type}, def: def, args: asTuple(args[0]), kwargs: asDict(args[1])})
		}),
	}, NULL, NULL)
	if def.Params != nil {
		return def.Params.coroutineFunction(ts, def, newCall)
	}
	factory := hostasync_state(ts).factory(ts)
	if factory.IsNULL() {
		return NULL
	}
	return PyObject_Vectorcall(ts, factory, []Value{
		newCall, PyUnicode_FromString(def.Name), PyUnicode_FromString(def.Qualname),
		PyUnicode_FromString(def.Module), PyUnicode_FromString(def.Doc),
	}, nil)
}

// HostPort is the port of an event loop whose owner tells the loop itself that
// works have returned.
type HostPort struct{ port *hostPort }

// PyHostPort_New makes the port of loop for its owner. ring is called on the
// goroutine of a work, without the GIL, or in a thread that has it, when the owner
// is to call Drain, soon and in the thread of the loop (for a HostWork.Cancel after
// the callbacks that are ready); it must not block, and it is not called again
// before Drain. The owner keeps the HostPort as long as it keeps the loop, and
// closes it.
func PyHostPort_New(ts *ThreadState, loop Value, ring func()) *HostPort {
	ha := hostasync_state(ts)
	bell := newHostBell(ha.home)
	bell.ring = func() bool { ring(); return true }
	port := &hostPort{Object: Object{ObType: &hostPort_Type}, loop: loop, bell: bell, listens: true}
	ha.add(port, true)
	return &HostPort{port}
}

// Drain sets the futures of the calls whose works have returned. It returns
// false with an exception set.
func (p *HostPort) Drain(ts *ThreadState) bool { return p.port.drain(ts) == 0 }

// Close ends the port: it cancels the contexts of the works that run.
func (p *HostPort) Close() { p.port.bell.close() }

// add adds the port to the interpreter's.
func (ha *hostAsync) add(port *hostPort, owned bool) *hostPortEntry {
	e := &hostPortEntry{loop: weak.Make(port.loop.O), port: weak.Make(port), bell: port.bell, owned: owned}
	if old := ha.ports[e.loop]; old != nil {
		old.bell.close()
	}
	if ha.ended {
		e.bell.close()
	}
	ha.ports[e.loop] = e
	ha.last = e
	return e
}

// portOf returns the port of loop, the running loop of ts, which it makes when
// the loop has none. It returns nil with an exception set.
func (ha *hostAsync) portOf(ts *ThreadState, loop Value) *hostPort {
	if Py_TYPE(loop).TpFlags&Py_TPFLAGS_HEAPTYPE == 0 {
		// An int, None and the like (_set_running_loop takes anything): no
		// object of the heap that a weak pointer could point to.
		PyErr_Format(ts, PyExc_TypeError, "the running event loop is a '%T' object", loop)
		return nil
	}
	e := ha.last
	if e == nil || e.loop.Value() != loop.O {
		e = ha.ports[weak.Make(loop.O)]
	}
	if e != nil {
		if port := e.port.Value(); port != nil {
			broken, closed := port.bell.state()
			if closed {
				PyErr_SetString(ts, PyExc_RuntimeError, "Event loop is closed")
				return nil
			}
			if (!port.listens || broken) && !port.listen(ts, ha) {
				return nil
			}
			ha.last = e
			return port
		}
	}
	if !ha.sweep(ts) {
		return nil
	}
	port := &hostPort{Object: Object{ObType: &hostPort_Type}, loop: loop, bell: newHostBell(ha.home)}
	port.bell.ring = port.bell.pipe.ring
	runtime.AddCleanup(port, func(b *hostBell) { b.home.guard(b.close) }, port.bell)
	ha.add(port, false)
	if !port.listen(ts, ha) {
		return nil
	}
	return port
}

// sweep closes the ports of the loops that are closed or gone. It returns false
// with an exception set that is not one of the is_closed() of a loop.
func (ha *hostAsync) sweep(ts *ThreadState) bool {
	if ha.sweeping {
		return true // the is_closed() of a loop awaits a function of the host
	}
	ha.sweeping = true
	defer func() { ha.sweeping = false }()
	entries := make([]*hostPortEntry, 0, len(ha.ports))
	for _, e := range ha.ports {
		entries = append(entries, e)
	}
	for _, e := range entries {
		loop := e.loop.Value()
		if _, closed := e.bell.state(); !closed && loop != nil && e.port.Value() != nil {
			if e.owned {
				continue
			}
			closed := PyObject_CallMethodNoArgs(ts, objectValue(loop), ha.idIsClosed)
			if closed.IsNULL() {
				if !PyErr_ExceptionMatches(ts, PyExc_Exception) {
					return false
				}
				PyErr_Clear(ts)
				continue
			}
			if !Is(closed, Py_True) {
				continue
			}
		}
		e.bell.close()
		if ha.ports[e.loop] == e {
			delete(ha.ports, e.loop)
		}
		if ha.last == e {
			ha.last = nil
		}
	}
	return true
}

// listen makes the loop watch the pipe of the port, a new one when there is none
// or the program that embeds the interpreter closed it. It returns false with an
// exception set.
func (port *hostPort) listen(ts *ThreadState, ha *hostAsync) bool {
	fd, errno := port.bell.openPipe()
	if fd < 0 {
		if errno == 0 {
			PyErr_SetString(ts, PyExc_NotImplementedError, "this event loop cannot await functions of the host program: it has no pipe to watch")
		} else {
			PyErr_SetFromErrno(ts, PyExc_OSError, errno)
		}
		return false
	}
	port.listens = false
	drain := PyCFunction_NewEx(&hostPort_drainDef, valueOf(port), NULL)
	if PyObject_VectorcallMethod(ts, ha.idAddReader, []Value{port.loop, PyLong_FromLong(int64(fd)), drain}, nil).IsNULL() {
		return false
	}
	port.listens = true
	port.bell.again()
	return true
}

func (b *hostBell) state() (broken, closed bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.broken, b.closed
}

// again tells the loop, which has a new pipe, of the works that it does not know
// of.
func (b *hostBell) again() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.broken = false
	if (len(b.ended) != 0 || len(b.passes) != 0) && !b.closed {
		b.tell()
	}
}

// enter gives call a slot.
func (port *hostPort) enter(call *hostCall) int {
	if n := len(port.free); n != 0 {
		slot := port.free[n-1]
		port.free = port.free[:n-1]
		port.calls[slot] = call
		return slot
	}
	port.calls = append(port.calls, call)
	return len(port.calls) - 1
}

// drain sets the futures of the calls whose works have returned. It returns 0,
// or -1 with the exception of an interrupt set. The calls that it has not come
// to then stay, and the loop is told again: no task loses its wakeup.
func (port *hostPort) drain(ts *ThreadState) int {
	if !Is(ts.asyncioRunningLoop, port.loop) {
		PyErr_SetString(ts, PyExc_RuntimeError, "drain() is the event loop's, in its thread")
		return -1
	}
	// The bell counts as heard from here on, also when an interrupt is due: the
	// event with which the owner of a loop was told is gone once it calls this.
	ended := port.bell.take()
	port.bell.passed()
	for i, r := range ended {
		if ts.entryBreaker() && PyErr_CheckSignals(ts) != 0 {
			port.bell.putBack(ended, i)
			return -1
		}
		if r.slot >= len(port.calls) {
			continue
		}
		call := port.calls[r.slot]
		if call == nil || call.run != r {
			continue
		}
		if call.wake(ts) < 0 {
			if !PyErr_ExceptionMatches(ts, PyExc_Exception) {
				port.bell.putBack(ended, i)
				return -1
			}
			// The future of an event loop other than asyncio's refuses the
			// result: the other calls do not suffer from it.
			PyErr_FormatUnraisable(ts, "Exception ignored in the wakeup of host function %s", call.def.Name)
		}
		call.leave()
	}
	port.bell.putBack(ended, len(ended))
	return 0
}

// hostPort_drain is the callback of the event loop.
func hostPort_drain(ts *ThreadState, self Value) Value {
	if cast[hostPort](self.O).drain(ts) < 0 {
		return NULL
	}
	return Py_None
}

/* ----- a call */

// hostCall is a call of a coroutine function of the host, the awaitable that its
// coroutine awaits.
//
// It is an iterator of Go's, and the coroutine has no `finally`, for speed, and
// because an object of a cycle that has something to do when it dies is never
// freed (finalize.go): a task that waits for a dropped event loop, and the loop,
// would stay.
type hostCall struct {
	Object
	def    *HostFunctionDef
	state  hostCallState
	args   *TupleObject // until the first step
	kwargs *DictObject
	port   *hostPort // while the loop is to be told of the end of the work
	fut    Value     // the future of the loop that is done when the work has returned
	iter   Value     // the iterator of its __await__
	run    *hostRun
	finish func(ts *ThreadState) (Value, bool) // that of the HostWork
}

type hostCallState uint8

const (
	hostCallNew     hostCallState = iota
	hostCallRunning               // in one of its methods
	hostCallWaiting
	hostCallEnded
)

// enter begins a method of the call, which ends with leave. It returns false
// with an exception set when another one runs, as Python code that this one
// calls can reach the call.
func (call *hostCall) enter(ts *ThreadState) (before hostCallState, ok bool) {
	if call.state == hostCallRunning {
		PyErr_Format(ts, PyExc_RuntimeError, "the call of host function %s is already executing", call.def.Name)
		return 0, false
	}
	before, call.state = call.state, hostCallRunning
	return before, true
}

// hostCall_send is a step of the coroutine. The first starts the work.
func hostCall_send(ts *ThreadState, self, arg Value, result *Value) PySendResult {
	call := cast[hostCall](self.O)
	*result = NULL
	before, ok := call.enter(ts)
	if !ok {
		return PYGEN_ERROR
	}
	switch before {
	case hostCallNew:
		if !call.begin(ts) {
			call.end()
			return PYGEN_ERROR
		}
	case hostCallEnded:
		call.end()
		PyErr_Format(ts, PyExc_RuntimeError, "cannot reuse an awaited call of host function %s", call.def.Name)
		return PYGEN_ERROR
	}
	switch PyIter_Send(ts, call.iter, arg, result) {
	case PYGEN_NEXT:
		call.state = hostCallWaiting
		return PYGEN_NEXT
	case PYGEN_RETURN:
		if *result = call.result(ts); !result.IsNULL() {
			return PYGEN_RETURN
		}
	}
	call.end()
	return PYGEN_ERROR
}

// begin starts the work. It returns false with an exception set.
func (call *hostCall) begin(ts *ThreadState) bool {
	args, kwargs := call.args, call.kwargs
	call.args, call.kwargs = nil, nil
	loop := ts.asyncioRunningLoop
	if loop.IsNULL() {
		PyErr_SetString(ts, PyExc_RuntimeError, "no running event loop")
		return false
	}
	ha := hostasync_state(ts)
	if ha.ended || _Py_IsInterpreterFinalizing(ts.interp) {
		PyErr_Format(ts, PyExc_RuntimeError, "can't start the work of host function %s at interpreter shutdown", call.def.Name)
		return false
	}
	// What can fail comes before Begin: the work that that returns is run.
	port := ha.portOf(ts, loop)
	if port == nil {
		return false
	}
	fut := PyObject_CallMethodNoArgs(ts, loop, ha.idCreateFuture)
	if fut.IsNULL() {
		return false
	}
	iter := _PyCoro_GetAwaitableIter(ts, fut)
	if iter.IsNULL() {
		return false
	}
	work, ok := call.def.Begin(ts, port.bell.number, args, kwargs)
	if !ok {
		return false
	}
	run := &hostRun{ctx: newHostContext(PyThreadState_Context(ts), ha.home), bell: port.bell, cancel: work.Cancel}
	if work.Cancel != nil {
		if _, f := asyncio_future(ts, fut); f != nil {
			bell := port.bell
			f.FutOnCancel = func() { bell.cancelled(run) }
		}
	}
	call.port, call.fut, call.iter, call.run, call.finish = port, fut, iter, run, work.Finish
	run.slot = port.enter(call)
	port.bell.begin(run)
	ts.hostWorkStarted = true
	go run.main(work.Run)
	return true
}

// wake sets the future of the call, whose work has returned. It returns -1 with
// an exception set.
func (call *hostCall) wake(ts *ThreadState) int {
	fut := call.fut
	if state, f := asyncio_future(ts, fut); f != nil {
		if f.FutState != STATE_PENDING || !future_set_result(ts, state, f, Py_None).IsNULL() {
			return 0
		}
		return -1
	}
	ha := ts.interp.hostAsync
	done := PyObject_CallMethodNoArgs(ts, fut, ha.idDone)
	if done.IsNULL() {
		return -1
	}
	if is := PyObject_IsTrue(ts, done); is != 0 {
		return min(is, 0)
	}
	if PyObject_CallMethodOneArg(ts, fut, ha.idSetResult, Py_None).IsNULL() {
		return -1
	}
	return 0
}

// asyncio_future returns fut if it is a Future of _asyncio, and the state of that
// module, or nil.
func asyncio_future(ts *ThreadState, fut Value) (*asyncio_state, *FutureObj) {
	if tp := Py_TYPE(fut); !tp.HtModule.isNULL() && PyModule_Check(tp.HtModule.value()) {
		if def := asModule(tp.HtModule.value()).mdDef; def != nil && def.MName == "_asyncio" {
			if state := get_asyncio_state(ts, tp.HtModule.value()); Future_CheckExact(state, fut) {
				return state, castFuture(fut)
			}
		}
	}
	return nil, nil
}

// result ends the call, whose future is done, and returns its result, or NULL
// with an exception set.
func (call *hostCall) result(ts *ThreadState) Value {
	run := call.run
	var returned, exited bool
	var panicked *HostPanic
	with_lock(&run.bell.mu, func() {
		returned, exited = run.returned, run.exited
		if returned {
			panicked = run.bell.takePanic(run)
			run.bell.unlink(run)
		}
	})
	if !returned {
		PyErr_Format(ts, PyExc_RuntimeError, "the future of host function %s is done, but not the work", call.def.Name)
		return NULL
	}
	finish := call.finish
	call.finish = nil
	call.end()
	lingers := false
	defer func() {
		if !lingers {
			run.ctx.cancel(context.Canceled)
		}
	}()
	if panicked != nil {
		panic(panicked)
	}
	if exited {
		PyErr_Format(ts, PyExc_RuntimeError, "the work of host function %s ended its goroutine (runtime.Goexit)", call.def.Name)
		return NULL
	}
	var result Value
	result, lingers = finish(ts)
	return result
}

// leave takes the call out of the port.
func (call *hostCall) leave() {
	if port := call.port; port != nil {
		if slot := call.run.slot; port.calls[slot] == call {
			port.calls[slot] = nil
			port.free = append(port.free, slot)
			if len(port.free) == len(port.calls) && len(port.calls) > hostSpareMax {
				port.calls, port.free = nil, nil
			}
		}
		call.port = nil
	}
}

// end ends the call. If its work has not given it a result, nobody waits for the
// work any more.
func (call *hostCall) end() {
	call.state = hostCallEnded
	call.leave()
	call.args, call.kwargs, call.fut, call.iter = nil, nil, NULL, NULL
	if call.finish != nil {
		call.finish = nil
		call.run.bell.drop(call.run)
	}
}

func hostCall_iternext(ts *ThreadState, self Value) Value {
	var result Value
	if hostCall_send(ts, self, Py_None, &result) == PYGEN_RETURN {
		_PyGen_SetStopIterationValue(ts, result)
		return NULL
	}
	return result
}

// hostCall_send_method is send(value).
func hostCall_send_method(ts *ThreadState, self, arg Value) Value {
	var result Value
	if hostCall_send(ts, self, arg, &result) == PYGEN_RETURN {
		_PyGen_SetStopIterationValue(ts, result)
		return NULL
	}
	return result
}

// hostCall_throw is throw(type[, value[, traceback]]): the iterator of the future
// gets the exception, which the one of asyncio raises.
func hostCall_throw(ts *ThreadState, self Value, args []Value) Value {
	call := cast[hostCall](self.O)
	if !_PyArg_CheckPositional(ts, "throw", len(args), 1, 3) {
		return NULL
	}
	before, ok := call.enter(ts)
	if !ok {
		return NULL
	}
	throw := NULL
	if before == hostCallWaiting && PyObject_GetOptionalAttr(ts, call.iter, _Py_ID.throw.value(), &throw) < 0 {
		call.end()
		return NULL
	}
	if throw.IsNULL() {
		call.end()
		args = append(args[:len(args):len(args)], NULL, NULL)
		gen_set_exception(ts, args[0], args[1], args[2])
		return NULL
	}
	result := PyObject_Vectorcall(ts, throw, args, nil)
	if !result.IsNULL() {
		call.state = hostCallWaiting // it caught the exception, and waits on
		return result
	}
	if PyErr_ExceptionMatches(ts, PyExc_StopIteration) {
		// It caught the exception, and is done.
		PyErr_Clear(ts)
		if result = call.result(ts); !result.IsNULL() {
			_PyGen_SetStopIterationValue(ts, result)
			return NULL
		}
	}
	call.end()
	return NULL
}

// hostCall_close is close().
func hostCall_close(ts *ThreadState, self Value) Value {
	call := cast[hostCall](self.O)
	before, ok := call.enter(ts)
	if !ok {
		return NULL
	}
	iter := call.iter
	call.end()
	if before == hostCallWaiting && gen_close_iter(ts, iter) < 0 {
		return NULL
	}
	return Py_None
}

// hostasync_fini ends the ports of interp: the contexts of the works that run
// are done, and none starts any more. It runs no Python code.
func hostasync_fini(interp *Interpreter) {
	ha := interp.hostAsync
	if ha == nil {
		return
	}
	ha.ended = true
	for _, e := range ha.ports {
		e.bell.close()
	}
	clear(ha.ports)
	ha.last = nil
	ha.home.end()
}

var (
	hostCall_Type, hostPort_Type TypeObject
	hostPort_drainDef            PyMethodDef
)

var hostCall_slots = TypeSlots{
	PyAsyncMethods: PyAsyncMethods{
		AmAwait: PyObject_SelfIter,
		AmSend:  hostCall_send,
	},
}

func init() {
	const flags = Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_DISALLOW_INSTANTIATION
	hostCall_Type = TypeObject{
		TpName:      "orochi._async.Call",
		TpBasicsize: 128,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     flags,
		TpIter:      PyObject_SelfIter,
		TpIternext:  hostCall_iternext,
		TypeSlots:   &hostCall_slots,
		TpMethods: []PyMethodDef{
			{MlName: "send", MlMeth: methO(hostCall_send_method), MlFlags: METH_O},
			{MlName: "throw", MlMeth: methFastcall(hostCall_throw), MlFlags: METH_FASTCALL},
			{MlName: "close", MlMeth: methNoargs(hostCall_close), MlFlags: METH_NOARGS},
		},
		layout: layoutOf[hostCall](0),
	}
	hostPort_Type = TypeObject{
		TpName:      "orochi._async.Port",
		TpBasicsize: 64,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     flags,
		layout:      layoutOf[hostPort](0),
	}
	hostPort_drainDef = PyMethodDef{MlName: "drain", MlMeth: methNoargs(hostPort_drain), MlFlags: METH_NOARGS}
	registerStaticType(&hostCall_Type)
	registerStaticType(&hostPort_Type)
}
