// Modules/_asynciomodule.c and Modules/clinic/_asynciomodule.c.h of
// CPython 3.15.3: the _asyncio module, translated function by function.
//
// orochi: how this differs from CPython:
//   - Reference counting, the free list of future iterators, critical
//     sections (orochi has a GIL), the deallocators and the GC traversal
//     and clearing functions disappear. Go's collector owns the objects.
//     finalize_asyncio.go finds the tasks that died pending and the
//     futures that died with an exception nobody retrieved, for which
//     CPython's deallocators call tp_finalize.
//   - CPython's llist_node of a task is a separate node here. The
//     per-thread list heads refer to nodes strongly. A node refers to its
//     task strongly until the first collection of Go's, and then weakly
//     (finalize_asyncio.go), where CPython's list holds borrowed
//     references. Nodes are reused per interpreter.
//   - The debug offsets of the free-threaded build and the stop-the-world
//     pauses are left out. The GIL serializes the task lists.

package vm

import (
	"unsafe"
	"weak"
)

/*[clinic input]
module _asyncio
[clinic start generated code]*/

type fut_state int32

const (
	STATE_PENDING fut_state = iota
	STATE_CANCELLED
	STATE_FINISHED
)

// FutureObj is an _asyncio.Future (CPython's FutureObj, with the managed
// dict and the managed weak references as fields of the Go struct).
type FutureObj struct {
	Object
	FutLoop           valueRef
	FutCallback0      valueRef
	FutContext0       valueRef
	FutCallbacks      valueRef
	FutException      valueRef
	FutExceptionTb    valueRef
	FutResult         valueRef
	FutSourceTb       valueRef
	FutCancelMsg      valueRef
	FutCancelledExc   valueRef
	FutAwaitedBy      valueRef
	FutState          fut_state
	FutIsTask         bool
	FutAwaitedByIsSet bool
	FutLogTb          bool
	FutBlocking       bool
	// FutRecord is the future's entry of finalizerState.futures, if it has
	// one (orochi's).
	FutRecord *futureRecord
	// FutOnCancel, if not nil, is called when the future is cancelled
	// (HostWork.Cancel, orochi's).
	FutOnCancel func()

	dict        *DictObject
	weakreflist *weakrefList
}

// TaskObj is an _asyncio.Task (CPython's TaskObj).
type TaskObj struct {
	FutureObj

	TaskMustCancel          bool
	TaskLogDestroyPending   bool
	TaskNumCancelsRequested int32
	TaskFutWaiter           valueRef
	TaskCoro                valueRef
	TaskName                Value
	TaskContext             valueRef

	// TaskNode is the registration node of the task (orochi: CPython
	// embeds the node itself; see the header).
	TaskNode *asyncioTaskNode
}

// castFuture returns the FutureObj op refers to.
func castFuture(op Value) *FutureObj { return cast[FutureObj](op.O) }

// castTask returns the TaskObj op refers to.
func castTask(op Value) *TaskObj { return cast[TaskObj](op.O) }

// taskAsFuture returns task as its FutureObj head.
func taskAsFuture(task *TaskObj) *FutureObj { return &task.FutureObj }

// futureiterobject is the iterator of a Future.
type futureiterobject struct {
	Object
	future *FutureObj
}

// TaskStepMethWrapper is the callable wrapper of Task's step.
type TaskStepMethWrapper struct {
	Object
	swTask *TaskObj
	swArg  Value
}

// asyncio_state is the state of the _asyncio module.
type asyncio_state struct {
	FutureIterType          *TypeObject
	TaskStepMethWrapperType *TypeObject
	FutureType              *TypeObject
	TaskType                *TypeObject

	asyncioMod    Value
	contextKwname *TupleObject

	nonAsyncioTasks      Value
	nonAsyncioEagerTasks Value
	iscoroutineTypecache Value

	asyncioGetEventLoopPolicy Value
	asyncioFutureReprFunc     Value
	asyncioCancelledError     Value
	asyncioInvalidStateError  Value
	asyncioTaskGetStackFunc   Value
	asyncioTaskPrintStackFunc Value
	asyncioTaskReprFunc       Value
	asyncioIscoroutineFunc    Value
	tracebackExtractStack     Value

	taskNameCounter uint64

	// callSoon is the event loop that callSoonStock saw last (orochi's).
	callSoon callSoonCache

	// orochi: the interned strings the hot paths use (CPython's _Py_IDs).
	idCallSoon              Value
	idContext               Value
	idGetDebug              Value
	idGetLoop               Value
	idLoop                  Value
	idCancel                Value
	idResult                Value
	idThrow                 Value
	idAddDoneCallback       Value
	idAsyncioFutureBlocking Value
	idIsRunning             Value
	idAdd                   Value
	idDiscard               Value
	idDone                  Value
	idMessage               Value
	idException             Value
	idFuture                Value
	idTask                  Value
	idSourceTraceback       Value
	idCallExceptionHandler  Value
	idPending               Value
	idCancelled             Value
	idFinished              Value
}

func Future_CheckExact(state *asyncio_state, obj Value) bool {
	return Py_IS_TYPE(obj, state.FutureType)
}

func Task_CheckExact(state *asyncio_state, obj Value) bool {
	return Py_IS_TYPE(obj, state.TaskType)
}

func Future_Check(state *asyncio_state, obj Value) bool {
	return Future_CheckExact(state, obj) || PyObject_TypeCheck(obj, state.FutureType)
}

func Task_Check(state *asyncio_state, obj Value) bool {
	return Task_CheckExact(state, obj) || PyObject_TypeCheck(obj, state.TaskType)
}

// TaskOrFuture_Check is CPython's macro of the same name: exact Future or
// Task first, then either subtype.
func TaskOrFuture_Check(state *asyncio_state, obj Value) bool {
	return Task_CheckExact(state, obj) || Future_CheckExact(state, obj) ||
		PyObject_TypeCheck(obj, state.FutureType) || PyObject_TypeCheck(obj, state.TaskType)
}

// get_asyncio_state returns the state of the _asyncio module mod.
func get_asyncio_state(ts *ThreadState, mod Value) *asyncio_state {
	state, _ := PyModule_GetState(ts, mod).(*asyncio_state)
	if state == nil {
		panic("orochi: _asyncio module has no state")
	}
	return state
}

// get_asyncio_state_by_cls returns the state of the module that defines
// cls (CPython's get_asyncio_state_by_cls).
func get_asyncio_state_by_cls(ts *ThreadState, cls *TypeObject) *asyncio_state {
	if cls.HtModule.isNULL() {
		panic("orochi: an _asyncio type has no module")
	}
	return get_asyncio_state(ts, cls.HtModule.value())
}

// asyncioModuleOfType returns the _asyncio module of the first superclass
// of tp that has one (CPython's PyType_GetModuleByDef). orochi compares the
// definition's name rather than the definition variable: a direct reference
// to that variable would make Go's package initialization graph cyclic.
func asyncioModuleOfType(tp *TypeObject) Value {
	if !tp.HtModule.isNULL() && PyModule_Check(tp.HtModule.value()) {
		if def := asModule(tp.HtModule.value()).mdDef; def != nil && def.MName == "_asyncio" {
			return tp.HtModule.value()
		}
	}
	if tp.TpMro == nil {
		return NULL
	}
	for i := 1; i < len(tp.TpMro.ObItem); i++ {
		superv := tp.TpMro.ObItem[i]
		if !PyType_Check(superv) {
			continue
		}
		super := asType(superv)
		if !super.HtModule.isNULL() && PyModule_Check(super.HtModule.value()) {
			if def := asModule(super.HtModule.value()).mdDef; def != nil && def.MName == "_asyncio" {
				return super.HtModule.value()
			}
		}
	}
	// The mro() of a metaclass has left the superclass out. An instance has the layout
	// of it, so tp_base leads there.
	if tp.TpBase != nil {
		return asyncioModuleOfType(tp.TpBase)
	}
	return NULL
}

// get_asyncio_state_by_def returns the module state of self's type
// (CPython's get_asyncio_state_by_def).
func get_asyncio_state_by_def(ts *ThreadState, self Value) *asyncio_state {
	mod := asyncioModuleOfType(Py_TYPE(self))
	if mod.IsNULL() {
		panic("orochi: no superclass of " + Py_TYPE(self).TpName + " is defined by _asyncio")
	}
	return get_asyncio_state(ts, mod)
}

/* ----- per-thread task lists (pycore_llist.h, over orochi's nodes) */

// asyncioTaskNode is a node of a per-thread task list. It refers to its task
// with young until a collection of Go's ends the task's youth, and then with
// task and report (finalize_asyncio.go), which do not keep the task alive.
type asyncioTaskNode struct {
	next   *asyncioTaskNode
	prev   *asyncioTaskNode
	young  *Object
	task   weak.Pointer[Object]
	report *taskReport
	// seq is the number of the task in the order of creation.
	seq uint64
}

// object returns the task of node, or nil when Go has collected it.
func (node *asyncioTaskNode) object() *Object {
	if node.young != nil {
		return node.young
	}
	return node.task.Value()
}

func asyncioLListInit(head *asyncioTaskNode) {
	head.next = head
	head.prev = head
}

func asyncioLListEmpty(head *asyncioTaskNode) bool { return head.next == head }

func asyncioLListInsertTail(head, node *asyncioTaskNode) {
	node.prev = head.prev
	node.next = head
	head.prev.next = node
	head.prev = node
}

func asyncioLListRemove(node *asyncioTaskNode) {
	prev := node.prev
	next := node.next
	prev.next = next
	next.prev = prev
	node.prev = nil
	node.next = nil
}

func asyncioLListConcat(head1, head2 *asyncioTaskNode) {
	if head2.next == nil {
		// orochi: a zero head is an empty one. Thread states and
		// interpreters initialize theirs, but be tolerant as init is.
		return
	}
	if !asyncioLListEmpty(head2) {
		head1.prev.next = head2.next
		head2.next.prev = head1.prev
		head1.prev = head2.prev
		head2.prev.next = head1
		asyncioLListInit(head2)
	}
}

// asyncioTaskNodeFor returns a node for obj from the interpreter's free
// list or a new allocation.
func asyncioTaskNodeFor(ts *ThreadState, obj *Object) *asyncioTaskNode {
	interp := ts.interp
	node := interp.asyncioTaskNodeFree
	if node != nil {
		interp.asyncioTaskNodeFree = node.next
		node.next = nil
		node.prev = nil
	} else {
		node = &asyncioTaskNode{}
	}
	node.young = obj
	fs := &interp.fin
	fs.nextSeq++
	node.seq = fs.nextSeq
	fs.armSentinel(ts)
	return node
}

// asyncioTaskNodeRelease returns node to the interpreter's free list.
func asyncioTaskNodeRelease(ts *ThreadState, node *asyncioTaskNode) {
	node.young = nil
	node.task = weak.Pointer[Object]{}
	node.report = nil
	node.prev = nil
	node.next = ts.interp.asyncioTaskNodeFree
	ts.interp.asyncioTaskNodeFree = node
}

/* ----- helpers of Future and Task */

func clear_task_coro(task *TaskObj) {
	task.TaskCoro = valueRef{} // Py_CLEAR
}

func set_task_coro(task *TaskObj, coro Value) {
	if coro.IsNULL() {
		panic("orochi: set_task_coro: NULL coroutine")
	}
	task.TaskCoro = valueRefOf(coro) // Py_XSETREF
}

func _is_coroutine(ts *ThreadState, state *asyncio_state, coro Value) int {
	res := PyObject_CallOneArg(ts, state.asyncioIscoroutineFunc, coro)
	if res.IsNULL() {
		return -1
	}
	isResTrue := PyObject_IsTrue(ts, res)
	if isResTrue <= 0 {
		return isResTrue
	}
	if PySet_GET_SIZE(state.iscoroutineTypecache) < 100 {
		if PySet_Add(ts, state.iscoroutineTypecache, typeValue(Py_TYPE(coro))) < 0 {
			return -1
		}
	}
	return 1
}

func is_coroutine(ts *ThreadState, state *asyncio_state, coro Value) int {
	if PyCoro_CheckExact(coro) {
		return 1
	}
	hasIt := PySet_Contains(ts, state.iscoroutineTypecache, typeValue(Py_TYPE(coro)))
	if hasIt == 0 {
		return _is_coroutine(ts, state, coro)
	}
	return hasIt
}

// get_future_loop is asyncio.futures._get_loop.
func get_future_loop(ts *ThreadState, state *asyncio_state, fut Value) Value {
	if Future_CheckExact(state, fut) || Task_CheckExact(state, fut) {
		return castFuture(fut).FutLoop.value()
	}
	var getloop Value
	if PyObject_GetOptionalAttr(ts, fut, state.idGetLoop, &getloop) < 0 {
		return NULL
	}
	if !getloop.IsNULL() {
		return PyObject_CallNoArgs(ts, getloop)
	}
	return PyObject_GetAttr(ts, fut, state.idLoop)
}

// get_event_loop returns the running loop, or the policy's loop.
func get_event_loop(ts *ThreadState, state *asyncio_state) Value {
	if !ts.asyncioRunningLoop.IsNULL() {
		return ts.asyncioRunningLoop
	}
	policy := PyObject_CallNoArgs(ts, state.asyncioGetEventLoopPolicy)
	if policy.IsNULL() {
		return NULL
	}
	return PyObject_CallMethodNoArgs(ts, policy, _Py_ID.get_event_loop.value())
}

// call_soon calls loop.call_soon(func, [arg,] context=ctx), or without
// the keyword when ctx is NULL.
func call_soon(ts *ThreadState, state *asyncio_state, loop, function, arg, ctx Value) int {
	if callSoonStock(ts, state, loop, function, arg, ctx) {
		return 0
	}
	var handle Value
	if ctx.IsNULL() {
		stack := []Value{loop, function, arg}
		handle = PyObject_VectorcallMethod(ts, state.idCallSoon, stack, nil)
	} else {
		stack := make([]Value, 0, 4)
		stack = append(stack, loop, function)
		if !arg.IsNULL() {
			stack = append(stack, arg)
		}
		stack = append(stack, ctx)
		handle = PyObject_VectorcallMethod(ts, state.idCallSoon, stack, state.contextKwname)
	}
	if handle.IsNULL() {
		return -1
	}
	return 0
}

func future_is_alive(fut *FutureObj) bool { return !fut.FutLoop.isNULL() }

func future_ensure_alive(ts *ThreadState, fut *FutureObj) int {
	if !future_is_alive(fut) {
		PyErr_SetString(ts, PyExc_RuntimeError, "Future object is not initialized.")
		return -1
	}
	return 0
}

// ensure_future_alive_value is the test of the macro ENSURE_FUTURE_ALIVE:
// false, with an exception set, when fut is not initialized.
func ensure_future_alive_value(ts *ThreadState, fut *FutureObj) bool {
	return future_ensure_alive(ts, fut) == 0
}

func register_task(ts *ThreadState, task *TaskObj) {
	if task.TaskNode != nil {
		return
	}
	node := asyncioTaskNodeFor(ts, valueOf(task).O)
	asyncioLListInsertTail(&ts.asyncioTasksHead, node)
	task.TaskNode = node
}

// track_unscheduled_task tracks task, which is pending and never runs, for
// the message of its finalizer (finalize_asyncio.go), without registering it.
func track_unscheduled_task(ts *ThreadState, task *TaskObj) {
	if task.TaskNode != nil {
		return
	}
	head := &ts.interp.fin.unscheduled
	if head.next == nil {
		asyncioLListInit(head)
	}
	node := asyncioTaskNodeFor(ts, valueOf(task).O)
	asyncioLListInsertTail(head, node)
	task.TaskNode = node
}

func unregister_task_safe(ts *ThreadState, task *TaskObj) {
	node := task.TaskNode
	if node == nil {
		return
	}
	asyncioLListRemove(node)
	task.TaskNode = nil
	asyncioTaskNodeRelease(ts, node)
}

func unregister_task(ts *ThreadState, task *TaskObj) {
	// orochi: the GIL serializes the list; there is no free-threaded
	// stop-the-world case.
	unregister_task_safe(ts, task)
}

func future_schedule_callbacks(ts *ThreadState, state *asyncio_state, fut *FutureObj) int {
	if fut.FutState == STATE_PENDING {
		panic("orochi: future_schedule_callbacks of a pending future")
	}

	if Task_Check(state, valueOf(fut)) {
		unregister_task(ts, castTask(valueOf(fut)))
	}

	if !fut.FutCallback0.isNULL() {
		callback0 := fut.FutCallback0.value()
		fut.FutCallback0 = valueRef{}
		context0 := fut.FutContext0.value()
		fut.FutContext0 = valueRef{}

		ret := call_soon(ts, state, fut.FutLoop.value(), callback0, valueOf(fut), context0)
		if ret != 0 {
			fut.FutCallbacks = valueRef{}
			return ret
		}
	}

	if fut.FutCallbacks.isNULL() {
		return 0
	}

	callbacks := fut.FutCallbacks.value()
	fut.FutCallbacks = valueRef{}
	items := asList(callbacks).ObItem
	for _, cbTup := range items {
		tup := asTuple(cbTup)
		cb := tup.ObItem[0]
		ctx := tup.ObItem[1]
		if call_soon(ts, state, fut.FutLoop.value(), cb, valueOf(fut), ctx) != 0 {
			return -1
		}
	}
	return 0
}

func future_init(ts *ThreadState, fut *FutureObj, loop Value) int {
	if !fut.FutLoop.isNULL() {
		PyErr_Format(ts, PyExc_RuntimeError, "%T object is already initialized", valueOf(fut))
		return -1
	}

	fut.FutLoop = valueRef{}
	fut.FutCallback0 = valueRef{}
	fut.FutContext0 = valueRef{}
	fut.FutCallbacks = valueRef{}
	fut.FutResult = valueRef{}
	fut.FutException = valueRef{}
	fut.FutExceptionTb = valueRef{}
	fut.FutSourceTb = valueRef{}
	fut.FutCancelMsg = valueRef{}
	fut.FutCancelledExc = valueRef{}
	fut.FutAwaitedBy = valueRef{}

	fut.FutState = STATE_PENDING
	fut.FutLogTb = false
	fut.FutBlocking = false
	fut.FutAwaitedByIsSet = false
	fut.FutIsTask = false

	state := get_asyncio_state_by_def(ts, valueOf(fut))
	if Is(loop, Py_None) {
		loop = get_event_loop(ts, state)
		if loop.IsNULL() {
			return -1
		}
	}
	fut.FutLoop = valueRefOf(loop)

	res := PyObject_CallMethodNoArgs(ts, fut.FutLoop.value(), state.idGetDebug)
	if res.IsNULL() {
		return -1
	}
	isTrue := PyObject_IsTrue(ts, res)
	if isTrue < 0 {
		return -1
	}
	if isTrue != 0 && !_Py_IsInterpreterFinalizing(ts.interp) {
		fut.FutSourceTb = valueRefOf(PyObject_CallNoArgs(ts, state.tracebackExtractStack))
		if fut.FutSourceTb.isNULL() {
			return -1
		}
	}
	return 0
}

func future_awaited_by_add(ts *ThreadState, state *asyncio_state, fut *FutureObj, thing Value) int {
	if fut.FutAwaitedBy.isNULL() {
		fut.FutAwaitedBy = valueRefOf(thing)
		return 0
	}
	if fut.FutAwaitedByIsSet {
		return PySet_Add(ts, fut.FutAwaitedBy.value(), thing)
	}
	set := PySet_New(ts, NULL)
	if set.IsNULL() {
		return -1
	}
	if PySet_Add(ts, set, thing) < 0 {
		return -1
	}
	if PySet_Add(ts, set, fut.FutAwaitedBy.value()) < 0 {
		return -1
	}
	fut.FutAwaitedBy = valueRefOf(set)
	fut.FutAwaitedByIsSet = true
	return 0
}

func future_awaited_by_discard(ts *ThreadState, state *asyncio_state, fut *FutureObj, thing Value) int {
	if fut.FutAwaitedBy.isNULL() {
		return 0
	}
	if Is(fut.FutAwaitedBy.value(), thing) {
		fut.FutAwaitedBy = valueRef{}
		return 0
	}
	if fut.FutAwaitedByIsSet {
		if PySet_Discard(ts, fut.FutAwaitedBy.value(), thing) < 0 {
			return -1
		}
	}
	return 0
}

func future_set_result(ts *ThreadState, state *asyncio_state, fut *FutureObj, res Value) Value {
	if future_ensure_alive(ts, fut) < 0 {
		return NULL
	}
	if fut.FutState != STATE_PENDING {
		PyErr_SetString(ts, asType(state.asyncioInvalidStateError), "invalid state")
		return NULL
	}
	fut.FutResult = valueRefOf(res)
	fut.FutState = STATE_FINISHED
	if future_schedule_callbacks(ts, state, fut) == -1 {
		return NULL
	}
	return Py_None
}

func future_set_exception(ts *ThreadState, state *asyncio_state, fut *FutureObj, exc Value) Value {
	var excVal Value
	if fut.FutState != STATE_PENDING {
		PyErr_SetString(ts, asType(state.asyncioInvalidStateError), "invalid state")
		return NULL
	}
	if PyExceptionClass_Check(exc) {
		excVal = PyObject_CallNoArgs(ts, exc)
		if excVal.IsNULL() {
			return NULL
		}
		if fut.FutState != STATE_PENDING {
			PyErr_SetString(ts, asType(state.asyncioInvalidStateError), "invalid state")
			return NULL
		}
	} else {
		excVal = exc
	}
	if !PyExceptionInstance_Check(excVal) {
		PyErr_SetString(ts, PyExc_TypeError, "invalid exception object")
		return NULL
	}
	if PyErr_GivenExceptionMatches(ts, excVal, typeValue(PyExc_StopIteration)) {
		msg := "StopIteration interacts badly with generators and cannot be raised into a Future"
		message := PyUnicode_FromString(msg)
		err := PyObject_CallOneArg(ts, typeValue(PyExc_RuntimeError), message)
		if err.IsNULL() {
			return NULL
		}
		PyException_SetCause(err, excVal)
		PyException_SetContext(err, excVal)
		excVal = err
	}

	fut.FutException = valueRefOf(excVal)
	fut.FutExceptionTb = valueRefOf(PyException_GetTraceback(excVal))
	fut.FutState = STATE_FINISHED

	if future_schedule_callbacks(ts, state, fut) == -1 {
		return NULL
	}
	futureExceptionSet(ts, fut)
	return Py_None
}

func create_cancelled_error(ts *ThreadState, state *asyncio_state, fut *FutureObj) Value {
	if !fut.FutCancelledExc.isNULL() {
		exc := fut.FutCancelledExc.value()
		fut.FutCancelledExc = valueRef{}
		return exc
	}
	msg := fut.FutCancelMsg.value()
	if msg.IsNULL() || Is(msg, Py_None) {
		return PyObject_CallNoArgs(ts, state.asyncioCancelledError)
	}
	return PyObject_CallOneArg(ts, state.asyncioCancelledError, msg)
}

func future_set_cancelled_error(ts *ThreadState, state *asyncio_state, fut *FutureObj) {
	exc := create_cancelled_error(ts, state, fut)
	if exc.IsNULL() {
		return
	}
	PyErr_SetObject(ts, asType(state.asyncioCancelledError), exc)
}

// future_get_result returns 0 with the result, 1 with the exception in
// result, or -1 with an exception set.
func future_get_result(ts *ThreadState, state *asyncio_state, fut *FutureObj, result *Value) int {
	if fut.FutState == STATE_CANCELLED {
		future_set_cancelled_error(ts, state, fut)
		return -1
	}
	if fut.FutState != STATE_FINISHED {
		PyErr_SetString(ts, asType(state.asyncioInvalidStateError), "Result is not set.")
		return -1
	}
	futureExceptionRetrieved(ts, fut)
	if !fut.FutException.isNULL() {
		tb := fut.FutExceptionTb.value()
		if tb.IsNULL() {
			tb = Py_None
		}
		if PyException_SetTraceback(ts, fut.FutException.value(), tb) < 0 {
			return -1
		}
		*result = fut.FutException.value()
		fut.FutExceptionTb = valueRef{}
		return 1
	}
	*result = fut.FutResult.value()
	return 0
}

func future_add_done_callback(ts *ThreadState, state *asyncio_state, fut *FutureObj, arg, ctx Value) Value {
	if !future_is_alive(fut) {
		PyErr_SetString(ts, PyExc_RuntimeError, "uninitialized Future object")
		return NULL
	}
	if fut.FutState != STATE_PENDING {
		if call_soon(ts, state, fut.FutLoop.value(), arg, valueOf(fut), ctx) != 0 {
			return NULL
		}
	} else {
		if fut.FutCallbacks.isNULL() && fut.FutCallback0.isNULL() {
			fut.FutCallback0 = valueRefOf(arg)
			fut.FutContext0 = valueRefOf(ctx)
		} else {
			tup := PyTuple_Pack(arg, ctx)
			if !fut.FutCallbacks.isNULL() {
				if PyList_Append(ts, fut.FutCallbacks.value(), tup) < 0 {
					return NULL
				}
			} else {
				fut.FutCallbacks = valueRefOf(PyList_New(1).value())
				PyList_SET_ITEM(asList(fut.FutCallbacks.value()), 0, tup)
			}
		}
	}
	return Py_None
}

func future_cancel(ts *ThreadState, state *asyncio_state, fut *FutureObj, msg Value) Value {
	futureExceptionRetrieved(ts, fut)
	if fut.FutState != STATE_PENDING {
		return Py_False
	}
	fut.FutState = STATE_CANCELLED
	fut.FutCancelMsg = valueRefOf(msg)
	if f := fut.FutOnCancel; f != nil { // orochi: hostasync.go
		fut.FutOnCancel = nil
		f()
	}
	if future_schedule_callbacks(ts, state, fut) == -1 {
		return NULL
	}
	return Py_True
}

/* ----- Future */

const _asyncio_Future___init____doc__ = "Future(*, loop=None)\n" +
	"--\n" +
	"\n" +
	"This class is *almost* compatible with concurrent.futures.Future.\n" +
	"\n" +
	"    Differences:\n" +
	"\n" +
	"    - result() and exception() do not take a timeout argument and\n" +
	"      raise an exception when the future isn't done yet.\n" +
	"\n" +
	"    - Callbacks registered with add_done_callback() are always called\n" +
	"      via the event loop's call_soon_threadsafe().\n" +
	"\n" +
	"    - This class is not compatible with the wait() and as_completed()\n" +
	"      methods in the concurrent.futures package."

var _asyncio_Future___init___parser = _PyArg_Parser{
	keywords: []string{"loop"},
	fname:    "Future",
}

func _asyncio_Future___init___impl(ts *ThreadState, self *FutureObj, loop Value) int {
	return future_init(ts, self, loop)
}

func futureInitArgs(ts *ThreadState, self Value, args []Value, nargs int, kwargs *DictObject, kwnames *TupleObject) int {
	var argsbuf [1]Value
	loop := Py_None

	fastargs := _PyArg_UnpackKeywords(ts, args, nargs, kwargs, kwnames, &_asyncio_Future___init___parser,
		/*minpos*/ 0 /*maxpos*/, 0 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		return -1
	}
	noptargs := nargs
	if kwargs != nil {
		noptargs += PyDict_GET_SIZE(kwargs)
	} else if kwnames != nil {
		noptargs += len(kwnames.ObItem)
	}
	if noptargs != 0 && !fastargs[0].IsNULL() {
		loop = fastargs[0]
	}
	return _asyncio_Future___init___impl(ts, castFuture(self), loop)
}

func _asyncio_Future___init__(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) int {
	return futureInitArgs(ts, self, args.ObItem, len(args.ObItem), kwargs, nil)
}

// asyncioFutureVectorcall is Future's tp_vectorcall. It is the same
// allocation and init as type_call, without first packing the vectorcall
// arguments into a tuple and a dict. A subclass that overrides __new__ or
// __init__ takes the ordinary path.
func asyncioFutureVectorcall(ts *ThreadState, callable Value, args []Value, kwnames *TupleObject) Value {
	t := asType(callable)
	if !isFunc(t.TpNew, PyType_GenericNew) || !isFunc(t.TpInit, _asyncio_Future___init__) {
		return callTupleDict(ts, type_call, callable, args, kwnames)
	}
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	obj := PyType_GenericAlloc(ts, t, 0)
	if obj.IsNULL() {
		return NULL
	}
	if futureInitArgs(ts, obj, args, nargs, nil, kwnames) < 0 {
		return NULL
	}
	return obj
}

const _asyncio_Future_result__doc__ = "result($self, /)\n" +
	"--\n" +
	"\n" +
	"Return the result this future represents.\n" +
	"\n" +
	"If the future has been cancelled, raises CancelledError.  If the\n" +
	"future's result isn't yet available, raises InvalidStateError.  If\n" +
	"the future is done and has an exception set, this exception is\n" +
	"raised."

func _asyncio_Future_result_impl(ts *ThreadState, self *FutureObj) Value {
	state := get_asyncio_state_by_def(ts, valueOf(self))
	if !future_is_alive(self) {
		PyErr_SetString(ts, asType(state.asyncioInvalidStateError), "Future object is not initialized.")
		return NULL
	}
	var result Value
	res := future_get_result(ts, state, self, &result)
	if res == -1 {
		return NULL
	}
	if res == 0 {
		return result
	}
	PyErr_SetObject(ts, Py_TYPE(result), result)
	return NULL
}

func _asyncio_Future_result(ts *ThreadState, self Value) Value {
	return _asyncio_Future_result_impl(ts, castFuture(self))
}

const _asyncio_Future_exception__doc__ = "exception($self, /)\n" +
	"--\n" +
	"\n" +
	"Return the exception that was set on this future.\n" +
	"\n" +
	"The exception (or None if no exception was set) is returned only if\n" +
	"the future is done.  If the future has been cancelled, raises\n" +
	"CancelledError.  If the future isn't done yet, raises\n" +
	"InvalidStateError."

func _asyncio_Future_exception_impl(ts *ThreadState, self *FutureObj, cls *TypeObject) Value {
	state := get_asyncio_state_by_cls(ts, cls)
	if !future_is_alive(self) {
		PyErr_SetString(ts, asType(state.asyncioInvalidStateError), "Future object is not initialized.")
		return NULL
	}
	if self.FutState == STATE_CANCELLED {
		future_set_cancelled_error(ts, state, self)
		return NULL
	}
	if self.FutState != STATE_FINISHED {
		PyErr_SetString(ts, asType(state.asyncioInvalidStateError), "Exception is not set.")
		return NULL
	}
	if !self.FutException.isNULL() {
		futureExceptionRetrieved(ts, self)
		return self.FutException.value()
	}
	return Py_None
}

func _asyncio_Future_exception(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	if builtinNargs(args, kwnames) != 0 || (kwnames != nil && len(kwnames.ObItem) != 0) {
		PyErr_SetString(ts, PyExc_TypeError, "exception() takes no arguments")
		return NULL
	}
	return _asyncio_Future_exception_impl(ts, castFuture(self), cls)
}

const _asyncio_Future_set_result__doc__ = "set_result($self, result, /)\n" +
	"--\n" +
	"\n" +
	"Mark the future done and set its result.\n" +
	"\n" +
	"If the future is already done when this method is called, raises\n" +
	"InvalidStateError."

var _asyncio_Future_set_result_parser = _PyArg_Parser{keywords: []string{""}, fname: "set_result"}

func _asyncio_Future_set_result_impl(ts *ThreadState, self *FutureObj, cls *TypeObject, result Value) Value {
	state := get_asyncio_state_by_cls(ts, cls)
	if !ensure_future_alive_value(ts, self) {
		return NULL
	}
	return future_set_result(ts, state, self, result)
}

func _asyncio_Future_set_result(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	var argsbuf [1]Value
	nargs := builtinNargs(args, kwnames)
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_asyncio_Future_set_result_parser,
		1, 1, 0, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	return _asyncio_Future_set_result_impl(ts, castFuture(self), cls, args[0])
}

const _asyncio_Future_set_exception__doc__ = "set_exception($self, exception, /)\n" +
	"--\n" +
	"\n" +
	"Mark the future done and set an exception.\n" +
	"\n" +
	"If the future is already done when this method is called, raises\n" +
	"InvalidStateError."

var _asyncio_Future_set_exception_parser = _PyArg_Parser{keywords: []string{""}, fname: "set_exception"}

func _asyncio_Future_set_exception_impl(ts *ThreadState, self *FutureObj, cls *TypeObject, exception Value) Value {
	state := get_asyncio_state_by_cls(ts, cls)
	if !ensure_future_alive_value(ts, self) {
		return NULL
	}
	return future_set_exception(ts, state, self, exception)
}

func _asyncio_Future_set_exception(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	var argsbuf [1]Value
	nargs := builtinNargs(args, kwnames)
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_asyncio_Future_set_exception_parser,
		1, 1, 0, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	return _asyncio_Future_set_exception_impl(ts, castFuture(self), cls, args[0])
}

const _asyncio_Future_add_done_callback__doc__ = "add_done_callback($self, fn, /, *, context=<unrepresentable>)\n" +
	"--\n" +
	"\n" +
	"Add a callback to be run when the future becomes done.\n" +
	"\n" +
	"The callback is called with a single argument - the future object.\n" +
	"If the future is already done when this is called, the callback is\n" +
	"scheduled with call_soon."

var _asyncio_Future_add_done_callback_parser = _PyArg_Parser{keywords: []string{"", "context"}, fname: "add_done_callback"}

func _asyncio_Future_add_done_callback_impl(ts *ThreadState, self *FutureObj, cls *TypeObject, fn, context Value) Value {
	state := get_asyncio_state_by_cls(ts, cls)
	if context.IsNULL() {
		context = PyContext_CopyCurrent(ts)
		if context.IsNULL() {
			return NULL
		}
	}
	return future_add_done_callback(ts, state, self, fn, context)
}

func _asyncio_Future_add_done_callback(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	var argsbuf [2]Value
	nargs := builtinNargs(args, kwnames)
	context := NULL
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_asyncio_Future_add_done_callback_parser,
		1, 1, 0, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	if len(args) > 1 {
		context = args[1]
	}
	return _asyncio_Future_add_done_callback_impl(ts, castFuture(self), cls, args[0], context)
}

const _asyncio_Future_remove_done_callback__doc__ = "remove_done_callback($self, fn, /)\n" +
	"--\n" +
	"\n" +
	"Remove all instances of a callback from the \"call when done\" list.\n" +
	"\n" +
	"Returns the number of callbacks removed."

var _asyncio_Future_remove_done_callback_parser = _PyArg_Parser{keywords: []string{""}, fname: "remove_done_callback"}

func _asyncio_Future_remove_done_callback_impl(ts *ThreadState, self *FutureObj, cls *TypeObject, fn Value) Value {
	if !ensure_future_alive_value(ts, self) {
		return NULL
	}
	clearedCallback0 := 0
	if !self.FutCallback0.isNULL() {
		cmp := PyObject_RichCompareBool(ts, self.FutCallback0.value(), fn, Py_EQ)
		if cmp == -1 {
			return NULL
		}
		if cmp == 1 {
			self.FutCallback0 = valueRef{}
			self.FutContext0 = valueRef{}
			clearedCallback0 = 1
		}
	}
	if self.FutCallbacks.isNULL() {
		return PyLong_FromSsize_t(clearedCallback0)
	}

	len0 := PyList_GET_SIZE(asList(self.FutCallbacks.value()))
	if len0 == 0 {
		self.FutCallbacks = valueRef{}
		return PyLong_FromSsize_t(clearedCallback0)
	}
	if len0 == 1 {
		cbTup := PyList_GET_ITEM(asList(self.FutCallbacks.value()), 0)
		cmp := PyObject_RichCompareBool(ts, asTuple(cbTup).ObItem[0], fn, Py_EQ)
		if cmp == -1 {
			return NULL
		}
		if cmp == 1 {
			self.FutCallbacks = valueRef{}
			return PyLong_FromSsize_t(1 + clearedCallback0)
		}
		return PyLong_FromSsize_t(clearedCallback0)
	}

	newlist := PyList_New(len0)
	j := 0
	for i := 0; !self.FutCallbacks.isNULL() && i < PyList_GET_SIZE(asList(self.FutCallbacks.value())); i++ {
		item := PyList_GET_ITEM(asList(self.FutCallbacks.value()), i)
		ret := PyObject_RichCompareBool(ts, asTuple(item).ObItem[0], fn, Py_EQ)
		if ret == 0 {
			if j < len0 {
				PyList_SET_ITEM(newlist, j, item)
				j++
				continue
			}
			ret = PyList_Append(ts, newlist.value(), item)
		}
		if ret < 0 {
			return NULL
		}
	}

	if j == 0 || self.FutCallbacks.isNULL() {
		self.FutCallbacks = valueRef{}
		return PyLong_FromSsize_t(len0 + clearedCallback0)
	}
	if j < len0 {
		newlist.ObItem = newlist.ObItem[:j] // Py_SET_SIZE(newlist, j)
	}
	j = PyList_GET_SIZE(newlist)
	length := PyList_GET_SIZE(asList(self.FutCallbacks.value()))
	if j != length {
		if PyList_SetSlice(ts, self.FutCallbacks.value(), 0, length, newlist.value()) < 0 {
			return NULL
		}
	}
	return PyLong_FromSsize_t(length - j + clearedCallback0)
}

func _asyncio_Future_remove_done_callback(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	var argsbuf [1]Value
	nargs := builtinNargs(args, kwnames)
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_asyncio_Future_remove_done_callback_parser,
		1, 1, 0, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	return _asyncio_Future_remove_done_callback_impl(ts, castFuture(self), cls, args[0])
}

const _asyncio_Future_cancel__doc__ = "cancel($self, /, msg=None)\n" +
	"--\n" +
	"\n" +
	"Cancel the future and schedule callbacks.\n" +
	"\n" +
	"If the future is already done or cancelled, return False.\n" +
	"Otherwise, change the future's state to cancelled, schedule the\n" +
	"callbacks and return True."

var _asyncio_Future_cancel_parser = _PyArg_Parser{keywords: []string{"msg"}, fname: "cancel"}

func _asyncio_Future_cancel_impl(ts *ThreadState, self *FutureObj, cls *TypeObject, msg Value) Value {
	state := get_asyncio_state_by_cls(ts, cls)
	if !ensure_future_alive_value(ts, self) {
		return NULL
	}
	return future_cancel(ts, state, self, msg)
}

func asyncio_unpack_optional_one(ts *ThreadState, parser *_PyArg_Parser, args []Value, kwnames *TupleObject, maxpos int) ([]Value, bool) {
	var argsbuf [1]Value
	nargs := builtinNargs(args, kwnames)
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, parser,
		0, maxpos, 0, false, argsbuf[:])
	if args == nil {
		return nil, false
	}
	return args, true
}

func _asyncio_Future_cancel(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	msg := Py_None
	args, ok := asyncio_unpack_optional_one(ts, &_asyncio_Future_cancel_parser, args, kwnames, 1)
	if !ok {
		return NULL
	}
	if len(args) != 0 && !args[0].IsNULL() {
		msg = args[0]
	}
	return _asyncio_Future_cancel_impl(ts, castFuture(self), cls, msg)
}

const _asyncio_Future_cancelled__doc__ = "cancelled($self, /)\n" +
	"--\n" +
	"\n" +
	"Return True if the future was cancelled."

func _asyncio_Future_cancelled_impl(self *FutureObj) Value {
	if future_is_alive(self) && self.FutState == STATE_CANCELLED {
		return Py_True
	}
	return Py_False
}

func _asyncio_Future_cancelled(ts *ThreadState, self Value) Value {
	return _asyncio_Future_cancelled_impl(castFuture(self))
}

const _asyncio_Future_done__doc__ = "done($self, /)\n" +
	"--\n" +
	"\n" +
	"Return True if the future is done.\n" +
	"\n" +
	"Done means either that a result / exception are available, or that\n" +
	"the future was cancelled."

func _asyncio_Future_done_impl(self *FutureObj) Value {
	if !future_is_alive(self) || self.FutState == STATE_PENDING {
		return Py_False
	}
	return Py_True
}

func _asyncio_Future_done(ts *ThreadState, self Value) Value {
	return _asyncio_Future_done_impl(castFuture(self))
}

const _asyncio_Future_get_loop__doc__ = "get_loop($self, /)\n" +
	"--\n" +
	"\n" +
	"Return the event loop the Future is bound to."

func _asyncio_Future_get_loop_impl(ts *ThreadState, self *FutureObj, cls *TypeObject) Value {
	if !ensure_future_alive_value(ts, self) {
		return NULL
	}
	return self.FutLoop.value()
}

func _asyncio_Future_get_loop(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	if builtinNargs(args, kwnames) != 0 || (kwnames != nil && len(kwnames.ObItem) != 0) {
		PyErr_SetString(ts, PyExc_TypeError, "get_loop() takes no arguments")
		return NULL
	}
	return _asyncio_Future_get_loop_impl(ts, castFuture(self), cls)
}

func _asyncio_Future__asyncio_awaited_by_get_impl(ts *ThreadState, self *FutureObj) Value {
	if self.FutAwaitedBy.isNULL() {
		return Py_None
	}
	if self.FutAwaitedByIsSet {
		return PyFrozenSet_New(ts, self.FutAwaitedBy.value())
	}
	set := PyFrozenSet_New(ts, NULL)
	if set.IsNULL() {
		return NULL
	}
	if PySet_Add(ts, set, self.FutAwaitedBy.value()) < 0 {
		return NULL
	}
	return set
}

func _asyncio_Future__asyncio_awaited_by_get(ts *ThreadState, obj Value, closure any) Value {
	return _asyncio_Future__asyncio_awaited_by_get_impl(ts, castFuture(obj))
}

func _asyncio_Future__asyncio_future_blocking_get_impl(self *FutureObj) Value {
	if future_is_alive(self) && self.FutBlocking {
		return Py_True
	}
	return Py_False
}

func _asyncio_Future__asyncio_future_blocking_get(ts *ThreadState, obj Value, closure any) Value {
	return _asyncio_Future__asyncio_future_blocking_get_impl(castFuture(obj))
}

func _asyncio_Future__asyncio_future_blocking_set_impl(ts *ThreadState, self *FutureObj, value Value) int {
	if value.IsNULL() {
		PyErr_Format(ts, PyExc_AttributeError,
			"attribute '_asyncio_future_blocking' of '%.100s' objects cannot be deleted",
			Py_TYPE(valueOf(self)).TpName)
		return -1
	}
	if future_ensure_alive(ts, self) < 0 {
		return -1
	}
	isTrue := PyObject_IsTrue(ts, value)
	if isTrue < 0 {
		return -1
	}
	self.FutBlocking = isTrue != 0
	return 0
}

func _asyncio_Future__asyncio_future_blocking_set(ts *ThreadState, obj, value Value, closure any) int {
	return _asyncio_Future__asyncio_future_blocking_set_impl(ts, castFuture(obj), value)
}

func _asyncio_Future__log_traceback_get_impl(ts *ThreadState, self *FutureObj) Value {
	state := get_asyncio_state_by_def(ts, valueOf(self))
	if !ensure_future_alive_value(ts, self) {
		return NULL
	}
	_ = state
	if self.FutLogTb {
		return Py_True
	}
	return Py_False
}

func _asyncio_Future__log_traceback_get(ts *ThreadState, obj Value, closure any) Value {
	return _asyncio_Future__log_traceback_get_impl(ts, castFuture(obj))
}

func _asyncio_Future__log_traceback_set_impl(ts *ThreadState, self *FutureObj, value Value) int {
	if value.IsNULL() {
		PyErr_Format(ts, PyExc_AttributeError,
			"attribute '_log_traceback' of '%.100s' objects cannot be deleted",
			Py_TYPE(valueOf(self)).TpName)
		return -1
	}
	isTrue := PyObject_IsTrue(ts, value)
	if isTrue < 0 {
		return -1
	}
	if isTrue != 0 {
		PyErr_SetString(ts, PyExc_ValueError, "_log_traceback can only be set to False")
		return -1
	}
	futureExceptionRetrieved(ts, self)
	return 0
}

func _asyncio_Future__log_traceback_set(ts *ThreadState, obj, value Value, closure any) int {
	return _asyncio_Future__log_traceback_set_impl(ts, castFuture(obj), value)
}

func _asyncio_Future__loop_get_impl(self *FutureObj) Value {
	if !future_is_alive(self) {
		return Py_None
	}
	return self.FutLoop.value()
}

func _asyncio_Future__loop_get(ts *ThreadState, obj Value, closure any) Value {
	return _asyncio_Future__loop_get_impl(castFuture(obj))
}

func _asyncio_Future__callbacks_get_impl(ts *ThreadState, self *FutureObj) Value {
	state := get_asyncio_state_by_def(ts, valueOf(self))
	if !ensure_future_alive_value(ts, self) {
		return NULL
	}
	_ = state
	length := 0
	if !self.FutCallback0.isNULL() {
		length++
	}
	if !self.FutCallbacks.isNULL() {
		length += PyList_GET_SIZE(asList(self.FutCallbacks.value()))
	}
	if length == 0 {
		return Py_None
	}
	callbacks := PyList_New(length)
	i := 0
	if !self.FutCallback0.isNULL() {
		tup0 := PyTuple_Pack(self.FutCallback0.value(), self.FutContext0.value())
		PyList_SET_ITEM(callbacks, i, tup0)
		i++
	}
	if !self.FutCallbacks.isNULL() {
		for j := 0; j < PyList_GET_SIZE(asList(self.FutCallbacks.value())); j++ {
			PyList_SET_ITEM(callbacks, i, PyList_GET_ITEM(asList(self.FutCallbacks.value()), j))
			i++
		}
	}
	return callbacks.value()
}

func _asyncio_Future__callbacks_get(ts *ThreadState, obj Value, closure any) Value {
	return _asyncio_Future__callbacks_get_impl(ts, castFuture(obj))
}

func _asyncio_Future__result_get_impl(ts *ThreadState, self *FutureObj) Value {
	state := get_asyncio_state_by_def(ts, valueOf(self))
	if !ensure_future_alive_value(ts, self) {
		return NULL
	}
	_ = state
	if self.FutResult.isNULL() {
		return Py_None
	}
	return self.FutResult.value()
}

func _asyncio_Future__result_get(ts *ThreadState, obj Value, closure any) Value {
	return _asyncio_Future__result_get_impl(ts, castFuture(obj))
}

func _asyncio_Future__exception_get_impl(ts *ThreadState, self *FutureObj) Value {
	state := get_asyncio_state_by_def(ts, valueOf(self))
	if !ensure_future_alive_value(ts, self) {
		return NULL
	}
	_ = state
	if self.FutException.isNULL() {
		return Py_None
	}
	return self.FutException.value()
}

func _asyncio_Future__exception_get(ts *ThreadState, obj Value, closure any) Value {
	return _asyncio_Future__exception_get_impl(ts, castFuture(obj))
}

func _asyncio_Future__source_traceback_get_impl(self *FutureObj) Value {
	if !future_is_alive(self) || self.FutSourceTb.isNULL() {
		return Py_None
	}
	return self.FutSourceTb.value()
}

func _asyncio_Future__source_traceback_get(ts *ThreadState, obj Value, closure any) Value {
	return _asyncio_Future__source_traceback_get_impl(castFuture(obj))
}

func _asyncio_Future__cancel_message_get_impl(self *FutureObj) Value {
	if self.FutCancelMsg.isNULL() {
		return Py_None
	}
	return self.FutCancelMsg.value()
}

func _asyncio_Future__cancel_message_get(ts *ThreadState, obj Value, closure any) Value {
	return _asyncio_Future__cancel_message_get_impl(castFuture(obj))
}

func _asyncio_Future__cancel_message_set_impl(self *FutureObj, value Value) int {
	if value.IsNULL() {
		return -1
	}
	return 0
}

func _asyncio_Future__cancel_message_set(ts *ThreadState, obj, value Value, closure any) int {
	self := castFuture(obj)
	if value.IsNULL() {
		PyErr_Format(ts, PyExc_AttributeError,
			"attribute '_cancel_message' of '%.100s' objects cannot be deleted",
			Py_TYPE(obj).TpName)
		return -1
	}
	self.FutCancelMsg = valueRefOf(value)
	return 0
}

func _asyncio_Future__state_get_impl(ts *ThreadState, self *FutureObj) Value {
	state := get_asyncio_state_by_def(ts, valueOf(self))
	if !ensure_future_alive_value(ts, self) {
		return NULL
	}
	switch self.FutState {
	case STATE_PENDING:
		return state.idPending
	case STATE_CANCELLED:
		return state.idCancelled
	case STATE_FINISHED:
		return state.idFinished
	default:
		panic("orochi: bad future state")
	}
}

func _asyncio_Future__state_get(ts *ThreadState, obj Value, closure any) Value {
	return _asyncio_Future__state_get_impl(ts, castFuture(obj))
}

func FutureObj_repr(ts *ThreadState, op Value) Value {
	fut := castFuture(op)
	state := get_asyncio_state_by_def(ts, op)
	if !ensure_future_alive_value(ts, fut) {
		return NULL
	}
	return PyObject_CallOneArg(ts, state.asyncioFutureReprFunc, op)
}

const _asyncio_Future__make_cancelled_error__doc__ = "_make_cancelled_error($self, /)\n" +
	"--\n" +
	"\n" +
	"Create the CancelledError to raise if the Future is cancelled.\n" +
	"\n" +
	"This should only be called once when handling a cancellation since\n" +
	"it erases the context exception value."

func _asyncio_Future__make_cancelled_error_impl(ts *ThreadState, self *FutureObj) Value {
	state := get_asyncio_state_by_def(ts, valueOf(self))
	return create_cancelled_error(ts, state, self)
}

func _asyncio_Future__make_cancelled_error(ts *ThreadState, self Value) Value {
	return _asyncio_Future__make_cancelled_error_impl(ts, castFuture(self))
}

// FutureObj_finalize is Future's tp_finalize. orochi: finalize_asyncio.go
// says when it runs.
func FutureObj_finalize(ts *ThreadState, op Value) {
	future_report_exception(ts, castFuture(op), _PyType_Name(Py_TYPE(op)))
}

// future_report_exception is the body of FutureObj_finalize, for a future
// whose message names the type typeName.
func future_report_exception(ts *ThreadState, fut *FutureObj, typeName string) {
	if !fut.FutLogTb {
		return
	}
	op := valueOf(fut)
	fut.FutLogTb = false

	exc := PyErr_GetRaisedException(ts)
	context := PyDict_New()
	if context.IsNULL() {
		goto finally
	}
	{
		message := PyUnicode_FromFormat(ts, "%s exception was never retrieved", typeName)
		if message.IsNULL() {
			goto finally
		}
		state := get_asyncio_state_by_def(ts, op)
		if PyDict_SetItem(ts, context, state.idMessage, message) < 0 ||
			PyDict_SetItem(ts, context, state.idException, fut.FutException.value()) < 0 ||
			PyDict_SetItem(ts, context, state.idFuture, op) < 0 {
			goto finally
		}
		if !fut.FutSourceTb.isNULL() {
			if PyDict_SetItem(ts, context, state.idSourceTraceback, fut.FutSourceTb.value()) < 0 {
				goto finally
			}
		}
		function := PyObject_GetAttr(ts, fut.FutLoop.value(), state.idCallExceptionHandler)
		if !function.IsNULL() {
			res := PyObject_CallOneArg(ts, function, context)
			if res.IsNULL() {
				PyErr_FormatUnraisable(ts, "Exception ignored while calling asyncio function %R", function)
			}
		}
	}

finally:
	PyErr_SetRaisedException(ts, exc)
}

var futureTypeMethods = []PyMethodDef{
	{MlName: "result", MlMeth: methNoargs(_asyncio_Future_result), MlFlags: METH_NOARGS, MlDoc: _asyncio_Future_result__doc__},
	{MlName: "exception", MlMeth: methMethod(_asyncio_Future_exception), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _asyncio_Future_exception__doc__},
	{MlName: "set_result", MlMeth: methMethod(_asyncio_Future_set_result), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _asyncio_Future_set_result__doc__},
	{MlName: "set_exception", MlMeth: methMethod(_asyncio_Future_set_exception), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _asyncio_Future_set_exception__doc__},
	{MlName: "add_done_callback", MlMeth: methMethod(_asyncio_Future_add_done_callback), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _asyncio_Future_add_done_callback__doc__},
	{MlName: "remove_done_callback", MlMeth: methMethod(_asyncio_Future_remove_done_callback), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _asyncio_Future_remove_done_callback__doc__},
	{MlName: "cancel", MlMeth: methMethod(_asyncio_Future_cancel), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _asyncio_Future_cancel__doc__},
	{MlName: "cancelled", MlMeth: methNoargs(_asyncio_Future_cancelled), MlFlags: METH_NOARGS, MlDoc: _asyncio_Future_cancelled__doc__},
	{MlName: "done", MlMeth: methNoargs(_asyncio_Future_done), MlFlags: METH_NOARGS, MlDoc: _asyncio_Future_done__doc__},
	{MlName: "get_loop", MlMeth: methMethod(_asyncio_Future_get_loop), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _asyncio_Future_get_loop__doc__},
	{MlName: "_make_cancelled_error", MlMeth: methNoargs(_asyncio_Future__make_cancelled_error), MlFlags: METH_NOARGS, MlDoc: _asyncio_Future__make_cancelled_error__doc__},
	{MlName: "__class_getitem__", MlMeth: methO(Py_GenericAlias), MlFlags: METH_O | METH_CLASS, MlDoc: "Futures are generic over the type of their results"},
}

var futureTypeGetset = []PyGetSetDef{
	{Name: "_state", Get: _asyncio_Future__state_get},
	{Name: "_asyncio_future_blocking", Get: _asyncio_Future__asyncio_future_blocking_get, Set: _asyncio_Future__asyncio_future_blocking_set},
	{Name: "_loop", Get: _asyncio_Future__loop_get},
	{Name: "_callbacks", Get: _asyncio_Future__callbacks_get},
	{Name: "_result", Get: _asyncio_Future__result_get},
	{Name: "_exception", Get: _asyncio_Future__exception_get},
	{Name: "_log_traceback", Get: _asyncio_Future__log_traceback_get, Set: _asyncio_Future__log_traceback_set},
	{Name: "_source_traceback", Get: _asyncio_Future__source_traceback_get},
	{Name: "_cancel_message", Get: _asyncio_Future__cancel_message_get, Set: _asyncio_Future__cancel_message_set},
	{Name: "_asyncio_awaited_by", Get: _asyncio_Future__asyncio_awaited_by_get},
}

/*********************** Future Iterator **************************/

func FutureIter_am_send_lock_held(ts *ThreadState, it *futureiterobject, result *Value) PySendResult {
	fut := it.future
	*result = NULL
	if fut == nil {
		// close() and throw() clear the iterator's future: 3.15 ends the
		// iteration.
		PyErr_SetNone(ts, PyExc_StopIteration)
		return PYGEN_ERROR
	}
	if fut.FutState == STATE_PENDING {
		if !fut.FutBlocking {
			fut.FutBlocking = true
			*result = valueOf(fut)
			return PYGEN_NEXT
		}
		PyErr_SetString(ts, PyExc_RuntimeError, "await wasn't used with future")
		return PYGEN_ERROR
	}
	res := _asyncio_Future_result_impl(ts, fut)
	if !res.IsNULL() {
		*result = res
		return PYGEN_RETURN
	}
	return PYGEN_ERROR
}

func FutureIter_am_send(ts *ThreadState, op, arg Value, result *Value) PySendResult {
	it := cast[futureiterobject](op.O)
	return FutureIter_am_send_lock_held(ts, it, result)
}

func FutureIter_iternext(ts *ThreadState, it Value) Value {
	var result Value
	switch FutureIter_am_send(ts, it, Py_None, &result) {
	case PYGEN_RETURN:
		_PyGen_SetStopIterationValue(ts, result)
		return NULL
	case PYGEN_NEXT:
		return result
	case PYGEN_ERROR:
		return NULL
	default:
		panic("orochi: bad PySendResult")
	}
}

func FutureIter_send(ts *ThreadState, self, unused Value) Value {
	return FutureIter_iternext(ts, self)
}

func FutureIter_throw(ts *ThreadState, op Value, args []Value) Value {
	self := cast[futureiterobject](op.O)
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "throw", nargs, 1, 3) {
		return NULL
	}
	if nargs > 1 {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning,
			"the (type, exc, tb) signature of throw() is deprecated, use the single-arg signature instead.",
			1) < 0 {
			return NULL
		}
	}

	typ := args[0]
	val := NULL
	tb := NULL
	if nargs == 3 {
		val = args[1]
		tb = args[2]
	} else if nargs == 2 {
		val = args[1]
	}
	if Is(val, Py_None) {
		val = NULL
	}
	if Is(tb, Py_None) {
		tb = NULL
	} else if !tb.IsNULL() && !PyTraceBack_Check(tb) {
		PyErr_SetString(ts, PyExc_TypeError, "throw() third argument must be a traceback")
		return NULL
	}

	if PyExceptionClass_Check(typ) {
		PyErr_NormalizeException(ts, &typ, &val, &tb)
	} else if PyExceptionInstance_Check(typ) {
		if !val.IsNULL() {
			PyErr_SetString(ts, PyExc_TypeError, "instance exception may not have a separate value")
			return NULL
		}
		val = typ
		typ = typeValue(Py_TYPE(typ))
		if tb.IsNULL() {
			tb = PyException_GetTraceback(val)
		}
	} else {
		PyErr_SetString(ts, PyExc_TypeError,
			"exceptions must be classes deriving BaseException or instances of such a class")
		return NULL
	}

	self.future = nil
	PyErr_Restore(ts, typ, val, tb)
	return NULL
}

func FutureIter_clear(it *futureiterobject) int {
	it.future = nil
	return 0
}

func FutureIter_close(ts *ThreadState, self Value) Value {
	FutureIter_clear(cast[futureiterobject](self.O))
	return Py_None
}

var futureIterMethods = []PyMethodDef{
	{MlName: "send", MlMeth: methO(FutureIter_send), MlFlags: METH_O},
	{MlName: "throw", MlMeth: methFastcall(FutureIter_throw), MlFlags: METH_FASTCALL},
	{MlName: "close", MlMeth: methNoargs(FutureIter_close), MlFlags: METH_NOARGS},
}

func future_new_iter(ts *ThreadState, fut Value) Value {
	state := get_asyncio_state_by_def(ts, fut)
	if !ensure_future_alive_value(ts, castFuture(fut)) {
		return NULL
	}
	itv := PyType_GenericAlloc(ts, state.FutureIterType, 0)
	if itv.IsNULL() {
		return NULL
	}
	it := cast[futureiterobject](itv.O)
	it.future = castFuture(fut)
	return itv
}

/*********************** Task **************************/

/* ----- Task._step wrapper */

func TaskStepMethWrapper_clear(o *TaskStepMethWrapper) int {
	o.swTask = nil
	o.swArg = NULL
	return 0
}

func TaskStepMethWrapper_call(ts *ThreadState, callable Value, args []Value, kwnames *TupleObject) Value {
	if kwnames != nil && len(kwnames.ObItem) != 0 {
		PyErr_SetString(ts, PyExc_TypeError, "function takes no keyword arguments")
		return NULL
	}
	if builtinNargs(args, kwnames) != 0 {
		PyErr_SetString(ts, PyExc_TypeError, "function takes no positional arguments")
		return NULL
	}
	o := cast[TaskStepMethWrapper](callable.O)
	state := get_asyncio_state_by_def(ts, callable)
	return task_step(ts, state, o.swTask, o.swArg)
}

func TaskStepMethWrapper_get___self__(ts *ThreadState, op Value, closure any) Value {
	o := cast[TaskStepMethWrapper](op.O)
	if o.swTask != nil {
		return valueOf(o.swTask)
	}
	return Py_None
}

var taskStepMethWrapperGetset = []PyGetSetDef{
	{Name: "__self__", Get: TaskStepMethWrapper_get___self__},
}

func TaskStepMethWrapper_new(ts *ThreadState, task *TaskObj, arg Value) Value {
	state := get_asyncio_state_by_def(ts, valueOf(task))
	ov := PyType_GenericAlloc(ts, state.TaskStepMethWrapperType, 0)
	if ov.IsNULL() {
		return NULL
	}
	o := cast[TaskStepMethWrapper](ov.O)
	o.swTask = task
	o.swArg = arg
	return ov
}

/* ----- Task */

const _asyncio_Task___init____doc__ = "Task(coro, *, loop=None, name=None, context=None, eager_start=False)\n" +
	"--\n" +
	"\n" +
	"A coroutine wrapped in a Future."

var _asyncio_Task___init___parser = _PyArg_Parser{
	keywords: []string{"coro", "loop", "name", "context", "eager_start"},
	fname:    "Task",
}

func _asyncio_Task___init___impl(ts *ThreadState, self *TaskObj, coro, loop, name, context Value, eagerStart int) int {
	if future_init(ts, taskAsFuture(self), loop) != 0 {
		return -1
	}
	self.FutIsTask = true

	state := get_asyncio_state_by_def(ts, valueOf(self))
	isCoro := is_coroutine(ts, state, coro)
	if isCoro == -1 {
		return -1
	}
	if isCoro == 0 {
		self.TaskLogDestroyPending = false
		PyErr_Format(ts, PyExc_TypeError, "a coroutine was expected, got %R", coro)
		return -1
	}

	if Is(context, Py_None) {
		self.TaskContext = valueRefOf(PyContext_CopyCurrent(ts))
		if self.TaskContext.isNULL() {
			return -1
		}
	} else if !PyContext_CheckExact(context) {
		// gh-157301: the passed value must be a contextvars.Context
		self.TaskLogDestroyPending = false
		PyErr_Format(ts, PyExc_TypeError,
			"a contextvars.Context was expected, got %T",
			context)
		return -1
	} else {
		self.TaskContext = valueRefOf(context)
	}

	self.TaskFutWaiter = valueRef{}
	self.TaskMustCancel = false
	self.TaskLogDestroyPending = true
	self.TaskNumCancelsRequested = 0
	set_task_coro(self, coro)

	if Is(name, Py_None) {
		state.taskNameCounter++
		name = PyLong_FromUnsignedLongLong(state.taskNameCounter)
	} else if !PyUnicode_CheckExact(name) {
		name = PyObject_Str(ts, name)
		if name.IsNULL() {
			return -1
		}
	}
	self.TaskName = name

	if eagerStart != 0 {
		// gh-154695: loop may be None here, future_init() resolved it into FutLoop.
		res := PyObject_CallMethodNoArgs(ts, self.FutLoop.value(), state.idIsRunning)
		if res.IsNULL() {
			return -1
		}
		isLoopRunning := Is(res, Py_True)
		if isLoopRunning {
			if task_eager_start(ts, state, self) != 0 {
				return -1
			}
			return 0
		}
	}

	if task_call_step_soon(ts, state, self, NULL) != 0 {
		// orochi: the task is pending, which its deallocator reports, but not when
		// the interrupt of the Run came in this call: the report would be in the
		// output of later code, and that code knows nothing of the task.
		if Is(ts.currentException, ts.cancelExc) {
			self.TaskLogDestroyPending = false
		} else {
			track_unscheduled_task(ts, self)
		}
		return -1
	}
	register_task(ts, self)
	return 0
}

func taskInitArgs(ts *ThreadState, self Value, args []Value, nargs int, kwargs *DictObject, kwnames *TupleObject) int {
	var argsbuf [5]Value
	loop := Py_None
	name := Py_None
	context := Py_None
	eagerStart := 0

	fastargs := _PyArg_UnpackKeywords(ts, args, nargs, kwargs, kwnames, &_asyncio_Task___init___parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		return -1
	}
	if len(fastargs) > 1 && !fastargs[1].IsNULL() {
		loop = fastargs[1]
	}
	if len(fastargs) > 2 && !fastargs[2].IsNULL() {
		name = fastargs[2]
	}
	if len(fastargs) > 3 && !fastargs[3].IsNULL() {
		context = fastargs[3]
	}
	if len(fastargs) > 4 && !fastargs[4].IsNULL() {
		eagerStart = PyObject_IsTrue(ts, fastargs[4])
		if eagerStart < 0 {
			return -1
		}
	}
	return _asyncio_Task___init___impl(ts, castTask(self), fastargs[0], loop, name, context, eagerStart)
}

func _asyncio_Task___init__(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) int {
	return taskInitArgs(ts, self, args.ObItem, len(args.ObItem), kwargs, nil)
}

// asyncioTaskVectorcall is Task's tp_vectorcall, with the same fallback
// rule as asyncioFutureVectorcall.
func asyncioTaskVectorcall(ts *ThreadState, callable Value, args []Value, kwnames *TupleObject) Value {
	t := asType(callable)
	if !isFunc(t.TpNew, PyType_GenericNew) || !isFunc(t.TpInit, _asyncio_Task___init__) {
		return callTupleDict(ts, type_call, callable, args, kwnames)
	}
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	obj := PyType_GenericAlloc(ts, t, 0)
	if obj.IsNULL() {
		return NULL
	}
	if taskInitArgs(ts, obj, args, nargs, nil, kwnames) < 0 {
		return NULL
	}
	return obj
}

func _asyncio_Task__log_destroy_pending_get_impl(self *TaskObj) Value {
	if self.TaskLogDestroyPending {
		return Py_True
	}
	return Py_False
}

func _asyncio_Task__log_destroy_pending_get(ts *ThreadState, obj Value, closure any) Value {
	return _asyncio_Task__log_destroy_pending_get_impl(castTask(obj))
}

func _asyncio_Task__log_destroy_pending_set_impl(ts *ThreadState, self *TaskObj, value Value) int {
	if value.IsNULL() {
		PyErr_Format(ts, PyExc_AttributeError,
			"attribute '_log_destroy_pending' of '%.100s' objects cannot be deleted",
			Py_TYPE(valueOf(self)).TpName)
		return -1
	}
	isTrue := PyObject_IsTrue(ts, value)
	if isTrue < 0 {
		return -1
	}
	self.TaskLogDestroyPending = isTrue != 0
	task_touch(self)
	return 0
}

func _asyncio_Task__log_destroy_pending_set(ts *ThreadState, obj, value Value, closure any) int {
	return _asyncio_Task__log_destroy_pending_set_impl(ts, castTask(obj), value)
}

func _asyncio_Task__must_cancel_get_impl(self *TaskObj) Value {
	if self.TaskMustCancel {
		return Py_True
	}
	return Py_False
}

func _asyncio_Task__must_cancel_get(ts *ThreadState, obj Value, closure any) Value {
	return _asyncio_Task__must_cancel_get_impl(castTask(obj))
}

func _asyncio_Task__coro_get_impl(self *TaskObj) Value {
	if !self.TaskCoro.isNULL() {
		return self.TaskCoro.value()
	}
	return Py_None
}

func _asyncio_Task__coro_get(ts *ThreadState, obj Value, closure any) Value {
	return _asyncio_Task__coro_get_impl(castTask(obj))
}

func _asyncio_Task__fut_waiter_get_impl(self *TaskObj) Value {
	if !self.TaskFutWaiter.isNULL() {
		return self.TaskFutWaiter.value()
	}
	return Py_None
}

func _asyncio_Task__fut_waiter_get(ts *ThreadState, obj Value, closure any) Value {
	return _asyncio_Task__fut_waiter_get_impl(castTask(obj))
}

func TaskObj_repr(ts *ThreadState, task Value) Value {
	state := get_asyncio_state_by_def(ts, task)
	return PyObject_CallOneArg(ts, state.asyncioTaskReprFunc, task)
}

const _asyncio_Task__make_cancelled_error__doc__ = "_make_cancelled_error($self, /)\n" +
	"--\n" +
	"\n" +
	"Create the CancelledError to raise if the Task is cancelled.\n" +
	"\n" +
	"This should only be called once when handling a cancellation since\n" +
	"it erases the context exception value."

func _asyncio_Task__make_cancelled_error_impl(ts *ThreadState, self *TaskObj) Value {
	return _asyncio_Future__make_cancelled_error_impl(ts, taskAsFuture(self))
}

func _asyncio_Task__make_cancelled_error(ts *ThreadState, self Value) Value {
	return _asyncio_Task__make_cancelled_error_impl(ts, castTask(self))
}

const _asyncio_Task_cancel__doc__ = "cancel($self, /, msg=None)\n" +
	"--\n" +
	"\n" +
	"Request that this task cancel itself.\n" +
	"\n" +
	"This arranges for a CancelledError to be thrown into the\n" +
	"wrapped coroutine on the next cycle through the event loop.\n" +
	"The coroutine then has a chance to clean up or even deny\n" +
	"the request using try/except/finally.\n" +
	"\n" +
	"Unlike Future.cancel, this does not guarantee that the\n" +
	"task will be cancelled: the exception might be caught and\n" +
	"acted upon, delaying cancellation of the task or preventing\n" +
	"cancellation completely.  The task may also return a value or\n" +
	"raise a different exception.\n" +
	"\n" +
	"Immediately after this method is called, Task.cancelled() will\n" +
	"not return True (unless the task was already cancelled).  A\n" +
	"task will be marked as cancelled when the wrapped coroutine\n" +
	"terminates with a CancelledError exception (even if cancel()\n" +
	"was not called).\n" +
	"\n" +
	"This also increases the task's count of cancellation requests."

var _asyncio_Task_cancel_parser = _PyArg_Parser{keywords: []string{"msg"}, fname: "cancel"}

func _asyncio_Task_cancel_impl(ts *ThreadState, self *TaskObj, msg Value) Value {
	futureExceptionRetrieved(ts, taskAsFuture(self))
	if self.FutState != STATE_PENDING {
		return Py_False
	}
	self.TaskNumCancelsRequested++
	task_touch(self)
	if !self.TaskFutWaiter.isNULL() {
		res := PyObject_CallMethodOneArg(ts, self.TaskFutWaiter.value(), _Py_ID.cancel.value(), msg)
		if res.IsNULL() {
			return NULL
		}
		isTrue := PyObject_IsTrue(ts, res)
		if isTrue < 0 {
			return NULL
		}
		if isTrue != 0 {
			return Py_True
		}
	}
	self.TaskMustCancel = true
	self.FutCancelMsg = valueRefOf(msg)
	return Py_True
}

func _asyncio_Task_cancel(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	msg := Py_None
	args, ok := asyncio_unpack_optional_one(ts, &_asyncio_Task_cancel_parser, args, kwnames, 1)
	if !ok {
		return NULL
	}
	if len(args) != 0 && !args[0].IsNULL() {
		msg = args[0]
	}
	return _asyncio_Task_cancel_impl(ts, castTask(self), msg)
}

const _asyncio_Task_cancelling__doc__ = "cancelling($self, /)\n" +
	"--\n" +
	"\n" +
	"Return the count of the task's cancellation requests.\n" +
	"\n" +
	"This count is incremented when .cancel() is called\n" +
	"and may be decremented using .uncancel()."

func _asyncio_Task_cancelling_impl(self *TaskObj) Value {
	return PyLong_FromLong(int64(self.TaskNumCancelsRequested))
}

func _asyncio_Task_cancelling(ts *ThreadState, self Value) Value {
	return _asyncio_Task_cancelling_impl(castTask(self))
}

const _asyncio_Task_uncancel__doc__ = "uncancel($self, /)\n" +
	"--\n" +
	"\n" +
	"Decrement the task's count of cancellation requests.\n" +
	"\n" +
	"This should be used by tasks that catch CancelledError\n" +
	"and wish to continue indefinitely until they are cancelled again.\n" +
	"\n" +
	"Returns the remaining number of cancellation requests."

func _asyncio_Task_uncancel_impl(self *TaskObj) Value {
	if self.TaskNumCancelsRequested > 0 {
		self.TaskNumCancelsRequested--
		task_touch(self)
		if self.TaskNumCancelsRequested == 0 {
			self.TaskMustCancel = false
		}
	}
	return PyLong_FromLong(int64(self.TaskNumCancelsRequested))
}

func _asyncio_Task_uncancel(ts *ThreadState, self Value) Value {
	return _asyncio_Task_uncancel_impl(castTask(self))
}

const _asyncio_Task_get_stack__doc__ = "get_stack($self, /, *, limit=None)\n" +
	"--\n" +
	"\n" +
	"Return the list of stack frames for this task's coroutine.\n" +
	"\n" +
	"If the coroutine is not done, this returns the stack where it is\n" +
	"suspended.  If the coroutine has completed successfully or was\n" +
	"cancelled, this returns an empty list.  If the coroutine was\n" +
	"terminated by an exception, this returns the list of traceback\n" +
	"frames.\n" +
	"\n" +
	"The frames are always ordered from oldest to newest.\n" +
	"\n" +
	"The optional limit gives the maximum number of frames to\n" +
	"return; by default all available frames are returned.  Its\n" +
	"meaning differs depending on whether a stack or a traceback is\n" +
	"returned: the newest frames of a stack are returned, but the\n" +
	"oldest frames of a traceback are returned.  (This matches the\n" +
	"behavior of the traceback module.)\n" +
	"\n" +
	"For reasons beyond our control, only one stack frame is\n" +
	"returned for a suspended coroutine."

var _asyncio_Task_get_stack_parser = _PyArg_Parser{keywords: []string{"limit"}, fname: "get_stack"}

func _asyncio_Task_get_stack_impl(ts *ThreadState, self *TaskObj, cls *TypeObject, limit Value) Value {
	state := get_asyncio_state_by_cls(ts, cls)
	stack := []Value{valueOf(self), limit}
	return PyObject_Vectorcall(ts, state.asyncioTaskGetStackFunc, stack, nil)
}

func _asyncio_Task_get_stack(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	limit := Py_None
	args, ok := asyncio_unpack_optional_one(ts, &_asyncio_Task_get_stack_parser, args, kwnames, 0)
	if !ok {
		return NULL
	}
	if len(args) != 0 && !args[0].IsNULL() {
		limit = args[0]
	}
	return _asyncio_Task_get_stack_impl(ts, castTask(self), cls, limit)
}

const _asyncio_Task_print_stack__doc__ = "print_stack($self, /, *, limit=None, file=None)\n" +
	"--\n" +
	"\n" +
	"Print the stack or traceback for this task's coroutine.\n" +
	"\n" +
	"This produces output similar to that of the traceback module,\n" +
	"for the frames retrieved by get_stack().  The limit argument\n" +
	"is passed to get_stack().  The file argument is an I/O stream\n" +
	"to which the output is written; by default output is written\n" +
	"to sys.stderr."

var _asyncio_Task_print_stack_parser = _PyArg_Parser{keywords: []string{"limit", "file"}, fname: "print_stack"}

func _asyncio_Task_print_stack_impl(ts *ThreadState, self *TaskObj, cls *TypeObject, limit, file Value) Value {
	state := get_asyncio_state_by_cls(ts, cls)
	stack := []Value{valueOf(self), limit, file}
	return PyObject_Vectorcall(ts, state.asyncioTaskPrintStackFunc, stack, nil)
}

func _asyncio_Task_print_stack(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	var argsbuf [2]Value
	nargs := builtinNargs(args, kwnames)
	limit := Py_None
	file := Py_None
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_asyncio_Task_print_stack_parser,
		0, 0, 0, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	if len(args) > 0 && !args[0].IsNULL() {
		limit = args[0]
	}
	if len(args) > 1 && !args[1].IsNULL() {
		file = args[1]
	}
	return _asyncio_Task_print_stack_impl(ts, castTask(self), cls, limit, file)
}

const _asyncio_Task_set_result__doc__ = "set_result($self, result, /)\n--\n\n"

func _asyncio_Task_set_result_impl(ts *ThreadState, self *TaskObj, result Value) Value {
	PyErr_SetString(ts, PyExc_RuntimeError, "Task does not support set_result operation")
	return NULL
}

func _asyncio_Task_set_result(ts *ThreadState, self, result Value) Value {
	return _asyncio_Task_set_result_impl(ts, castTask(self), result)
}

const _asyncio_Task_set_exception__doc__ = "set_exception($self, exception, /)\n--\n\n"

func _asyncio_Task_set_exception_impl(ts *ThreadState, self *TaskObj, exception Value) Value {
	PyErr_SetString(ts, PyExc_RuntimeError, "Task does not support set_exception operation")
	return NULL
}

func _asyncio_Task_set_exception(ts *ThreadState, self, exception Value) Value {
	return _asyncio_Task_set_exception_impl(ts, castTask(self), exception)
}

const _asyncio_Task_get_coro__doc__ = "get_coro($self, /)\n--\n\n"

func _asyncio_Task_get_coro_impl(self *TaskObj) Value {
	if !self.TaskCoro.isNULL() {
		return self.TaskCoro.value()
	}
	return Py_None
}

func _asyncio_Task_get_coro(ts *ThreadState, self Value) Value {
	return _asyncio_Task_get_coro_impl(castTask(self))
}

const _asyncio_Task_get_context__doc__ = "get_context($self, /)\n--\n\n"

func _asyncio_Task_get_context_impl(self *TaskObj) Value {
	if self.TaskContext.isNULL() {
		// orochi: CPython cannot return a NULL reference here. An
		// uninitialized task has no meaningful context; None is the safe
		// boundary, as get_coro's NULL is.
		return Py_None
	}
	return self.TaskContext.value()
}

func _asyncio_Task_get_context(ts *ThreadState, self Value) Value {
	return _asyncio_Task_get_context_impl(castTask(self))
}

const _asyncio_Task_get_name__doc__ = "get_name($self, /)\n--\n\n"

func _asyncio_Task_get_name_impl(ts *ThreadState, self *TaskObj) Value {
	if !self.TaskName.IsNULL() {
		if PyLong_CheckExact(self.TaskName) {
			name := PyUnicode_FromFormat(ts, "Task-%S", self.TaskName)
			if name.IsNULL() {
				return NULL
			}
			self.TaskName = name
		}
		return self.TaskName
	}
	return Py_None
}

func _asyncio_Task_get_name(ts *ThreadState, self Value) Value {
	return _asyncio_Task_get_name_impl(ts, castTask(self))
}

const _asyncio_Task_set_name__doc__ = "set_name($self, value, /)\n--\n\n"

func _asyncio_Task_set_name_impl(ts *ThreadState, self *TaskObj, value Value) Value {
	if !PyUnicode_CheckExact(value) {
		value = PyObject_Str(ts, value)
		if value.IsNULL() {
			return NULL
		}
	}
	self.TaskName = value
	task_touch(self)
	return Py_None
}

func _asyncio_Task_set_name(ts *ThreadState, self, value Value) Value {
	return _asyncio_Task_set_name_impl(ts, castTask(self), value)
}

// TaskObj_finalize is Task's tp_finalize. orochi: finalize_asyncio.go says
// when it runs.
func TaskObj_finalize(ts *ThreadState, op Value) {
	task := castTask(op)
	if task.FutState == STATE_PENDING && task.TaskLogDestroyPending {
		exc := PyErr_GetRaisedException(ts)
		context := PyDict_New()
		if !context.IsNULL() {
			message := PyUnicode_FromString("Task was destroyed but it is pending!")
			if !message.IsNULL() {
				state := get_asyncio_state_by_def(ts, op)
				if PyDict_SetItem(ts, context, state.idMessage, message) >= 0 &&
					PyDict_SetItem(ts, context, state.idTask, op) >= 0 {
					if task.FutSourceTb.isNULL() || PyDict_SetItem(ts, context, state.idSourceTraceback, task.FutSourceTb.value()) >= 0 {
						function := PyObject_GetAttr(ts, task.FutLoop.value(), state.idCallExceptionHandler)
						if !function.IsNULL() {
							res := PyObject_CallOneArg(ts, function, context)
							if res.IsNULL() {
								PyErr_FormatUnraisable(ts, "Exception ignored while calling asyncio function %R", function)
							}
						}
					}
				}
			}
		}
		PyErr_SetRaisedException(ts, exc)
	}
	FutureObj_finalize(ts, op)
}

/* ----- Task._wakeup implementation and step machinery */

// TaskWakeupDef is the bound method object of task._wakeup. MlMeth is
// assigned in init: writing it here would make Go's initialization
// dependency graph cyclic (the step machinery refers to this definition).
var TaskWakeupDef = PyMethodDef{
	MlName:  "task_wakeup",
	MlFlags: METH_O,
}

func task_call_step_soon(ts *ThreadState, state *asyncio_state, task *TaskObj, arg Value) int {
	cb := TaskStepMethWrapper_new(ts, task, arg)
	if cb.IsNULL() {
		return -1
	}

	// Beware: an evil call_soon could alter task_context
	// (CPython gh-126080).
	taskContext := task.TaskContext.value()
	return call_soon(ts, state, task.FutLoop.value(), cb, NULL, taskContext)
}

func task_set_error_soon(ts *ThreadState, state *asyncio_state, task *TaskObj, et Value, format string, args ...any) Value {
	msg := PyUnicode_FromFormat(ts, format, args...)
	if msg.IsNULL() {
		return NULL
	}
	e := PyObject_CallOneArg(ts, et, msg)
	if e.IsNULL() {
		return NULL
	}
	if task_call_step_soon(ts, state, task, e) == -1 {
		return NULL
	}
	return Py_None
}

func gen_status_from_result(ts *ThreadState, result *Value) PySendResult {
	if !(*result).IsNULL() {
		return PYGEN_NEXT
	}
	if _PyGen_FetchStopIterationValue(ts, result) == 0 {
		return PYGEN_RETURN
	}
	return PYGEN_ERROR
}

func task_step_impl(ts *ThreadState, state *asyncio_state, task *TaskObj, exc Value) Value {
	clearExc := false
	var result Value

	if task.FutState != STATE_PENDING {
		excForFormat := exc
		if excForFormat.IsNULL() {
			excForFormat = Py_None
		}
		PyErr_Format(ts, asType(state.asyncioInvalidStateError),
			"__step(): already done: %R %R", valueOf(task), excForFormat)
		return NULL
	}

	if task.TaskMustCancel {
		if exc.IsNULL() || !PyErr_GivenExceptionMatches(ts, exc, state.asyncioCancelledError) {
			// exc was not a CancelledError.
			exc = create_cancelled_error(ts, state, taskAsFuture(task))
			if exc.IsNULL() {
				return NULL
			}
			clearExc = true
		}
		task.TaskMustCancel = false
	}

	task.TaskFutWaiter = valueRef{} // Py_CLEAR
	task_touch(task)

	coro := task.TaskCoro.value()
	if coro.IsNULL() {
		PyErr_SetString(ts, PyExc_RuntimeError, "uninitialized Task object")
		return NULL
	}

	genStatus := PYGEN_ERROR
	if exc.IsNULL() {
		genStatus = PyIter_Send(ts, coro, Py_None, &result)
	} else {
		result = PyObject_CallMethodOneArg(ts, coro, state.idThrow, exc)
		genStatus = gen_status_from_result(ts, &result)
	}
	_ = clearExc // orochi: references are the collector's.

	if genStatus == PYGEN_RETURN || genStatus == PYGEN_ERROR {
		if !result.IsNULL() {
			// The error is StopIteration: the underlying coroutine has
			// resolved.
			var tmp Value
			if task.TaskMustCancel {
				// The task is cancelled right before coro stops.
				task.TaskMustCancel = false
				tmp = future_cancel(ts, state, taskAsFuture(task), task.FutCancelMsg.value())
			} else {
				tmp = future_set_result(ts, state, taskAsFuture(task), result)
			}
			if tmp.IsNULL() {
				return NULL
			}
			return Py_None
		}

		if PyErr_ExceptionMatches(ts, asType(state.asyncioCancelledError)) {
			// CancelledError.
			exc := PyErr_GetRaisedException(ts)
			if exc.IsNULL() {
				panic("orochi: CancelledError matched, but no exception is raised")
			}
			fut := taskAsFuture(task)
			fut.FutCancelledExc = valueRefOf(exc)
			return future_cancel(ts, state, fut, NULL)
		}

		// Some other exception; pop it and call Task.set_exception().
		exc := PyErr_GetRaisedException(ts)
		if exc.IsNULL() {
			panic("orochi: task step failed without an exception")
		}
		o := future_set_exception(ts, state, taskAsFuture(task), exc)
		if o.IsNULL() {
			return NULL
		}
		if PyErr_GivenExceptionMatches(ts, exc, typeValue(PyExc_KeyboardInterrupt)) ||
			PyErr_GivenExceptionMatches(ts, exc, typeValue(PyExc_SystemExit)) {
			// Re-raise a KeyboardInterrupt or a SystemExit.
			task_reraise(ts, task, exc)
			return NULL
		}
		return Py_None
	}

	return task_step_handle_result_impl(ts, state, task, result)
}

// task_reraise raises exc, which ended task, out of the event loop. orochi: when it
// is the interrupt of the Run, the error of the Run tells of it, and the task writes
// no "exception was never retrieved" when it is collected, at any time later.
func task_reraise(ts *ThreadState, task *TaskObj, exc Value) {
	if Is(exc, ts.cancelExc) {
		futureExceptionRetrieved(ts, taskAsFuture(task))
	}
	PyErr_SetRaisedException(ts, exc)
}

func task_step_handle_result_impl(ts *ThreadState, state *asyncio_state, task *TaskObj, result Value) Value {
	if Is(result, valueOf(task)) {
		// A task that wants to await on itself.
		return task_set_error_soon(ts, state, task, typeValue(PyExc_RuntimeError),
			"Task cannot await on itself: %R", valueOf(task))
	}

	// Check whether result is an exact Future or Task.
	if Future_CheckExact(state, result) || Task_CheckExact(state, result) {
		fut := castFuture(result)

		// Check whether result is attached to a different loop.
		if !Is(fut.FutLoop.value(), task.FutLoop.value()) {
			return task_set_error_soon(ts, state, task, typeValue(PyExc_RuntimeError),
				"Task %R got Future %R attached to a different loop", valueOf(task), result)
		}

		if !fut.FutBlocking {
			return task_set_error_soon(ts, state, task, typeValue(PyExc_RuntimeError),
				"yield was used instead of yield from in task %R with %R", valueOf(task), result)
		}
		if future_awaited_by_add(ts, state, fut, valueOf(task)) != 0 {
			return NULL
		}
		fut.FutBlocking = false

		// result.add_done_callback(task._wakeup).
		wrapper := PyCFunction_NewEx(&TaskWakeupDef, valueOf(task), NULL)
		if wrapper.IsNULL() {
			return NULL
		}
		tmp := future_add_done_callback(ts, state, fut, wrapper, task.TaskContext.value())
		if tmp.IsNULL() {
			return NULL
		}

		// task._fut_waiter = result.
		task.TaskFutWaiter = valueRefOf(result)

		if task.TaskMustCancel {
			r := PyObject_CallMethodOneArg(ts, result, state.idCancel, task.FutCancelMsg.value())
			if r.IsNULL() {
				return NULL
			}
			isTrue := PyObject_IsTrue(ts, r)
			if isTrue < 0 {
				return NULL
			}
			if isTrue != 0 {
				task.TaskMustCancel = false
			}
		}
		return Py_None
	}

	// Bare yield relinquishes control for one event-loop iteration.
	if Is(result, Py_None) {
		if task_call_step_soon(ts, state, task, NULL) != 0 {
			return NULL
		}
		return result
	}

	// Check whether result is a Future-compatible object.
	var o Value
	if PyObject_GetOptionalAttr(ts, result, state.idAsyncioFutureBlocking, &o) < 0 {
		return NULL
	}
	if !o.IsNULL() && !Is(o, Py_None) {
		blocking := PyObject_IsTrue(ts, o)
		if blocking < 0 {
			return NULL
		}

		// Check whether result is attached to a different loop.
		oloop := get_future_loop(ts, state, result)
		if oloop.IsNULL() {
			return NULL
		}
		if !Is(oloop, task.FutLoop.value()) {
			return task_set_error_soon(ts, state, task, typeValue(PyExc_RuntimeError),
				"Task %R got Future %R attached to a different loop", valueOf(task), result)
		}

		if blocking == 0 {
			return task_set_error_soon(ts, state, task, typeValue(PyExc_RuntimeError),
				"yield was used instead of yield from in task %R with %R", valueOf(task), result)
		}

		if TaskOrFuture_Check(state, result) {
			if future_awaited_by_add(ts, state, castFuture(result), valueOf(task)) != 0 {
				return NULL
			}
		}

		// result._asyncio_future_blocking = False.
		if PyObject_SetAttr(ts, result, state.idAsyncioFutureBlocking, Py_False) == -1 {
			return NULL
		}

		wrapper := PyCFunction_NewEx(&TaskWakeupDef, valueOf(task), NULL)
		if wrapper.IsNULL() {
			return NULL
		}

		// result.add_done_callback(task._wakeup, context=task_context).
		addCB := PyObject_GetAttr(ts, result, state.idAddDoneCallback)
		if addCB.IsNULL() {
			return NULL
		}
		stack := []Value{wrapper, task.TaskContext.value()}
		tmp := PyObject_Vectorcall(ts, addCB, stack, state.contextKwname)
		if tmp.IsNULL() {
			return NULL
		}

		// task._fut_waiter = result.
		task.TaskFutWaiter = valueRefOf(result)

		if task.TaskMustCancel {
			r := PyObject_CallMethodOneArg(ts, result, state.idCancel, task.FutCancelMsg.value())
			if r.IsNULL() {
				return NULL
			}
			isTrue := PyObject_IsTrue(ts, r)
			if isTrue < 0 {
				return NULL
			}
			if isTrue != 0 {
				task.TaskMustCancel = false
			}
		}
		return Py_None
	}

	// Check whether result is a generator.
	res := PyObject_IsInstance(ts, result, typeValue(&PyGen_Type))
	if res < 0 {
		return NULL
	}
	if res != 0 {
		return task_set_error_soon(ts, state, task, typeValue(PyExc_RuntimeError),
			"yield was used instead of yield from for generator in task %R with %R", valueOf(task), result)
	}

	// The result is none of the above.
	return task_set_error_soon(ts, state, task, typeValue(PyExc_RuntimeError),
		"Task got bad yield: %R", result)
}

func task_step(ts *ThreadState, state *asyncio_state, task *TaskObj, exc Value) Value {
	if enter_task(ts, task.FutLoop.value(), valueOf(task)) < 0 {
		return NULL
	}

	res := task_step_impl(ts, state, task, exc)
	if res.IsNULL() {
		exc := PyErr_GetRaisedException(ts)
		leave_task(ts, task.FutLoop.value(), valueOf(task))
		_PyErr_ChainExceptions1(ts, exc)
		return NULL
	}
	if leave_task(ts, task.FutLoop.value(), valueOf(task)) < 0 {
		return NULL
	}
	return res
}

func task_eager_start(ts *ThreadState, state *asyncio_state, task *TaskObj) int {
	prevtask := swap_current_task(ts, task.FutLoop.value(), valueOf(task))
	if prevtask.IsNULL() {
		return -1
	}
	// Register the task into the linked list of tasks. If it completes
	// eagerly, future_schedule_callbacks unregisters it.
	register_task(ts, task)

	if PyContext_Enter(ts, task.TaskContext.value()) == -1 {
		// gh-157301: a failed enter must not leave the task current and registered
		task.TaskLogDestroyPending = false
		swap_current_task(ts, task.FutLoop.value(), prevtask)
		unregister_task(ts, task)
		return -1
	}

	retval := 0
	stepres := task_step_impl(ts, state, task, NULL)
	if stepres.IsNULL() {
		exc := PyErr_GetRaisedException(ts)
		_PyErr_ChainExceptions1(ts, exc)
		retval = -1
	}

	curtask := swap_current_task(ts, task.FutLoop.value(), prevtask)
	if curtask.IsNULL() {
		retval = -1
	}

	if PyContext_Exit(ts, task.TaskContext.value()) == -1 {
		retval = -1
	}

	if task.FutState != STATE_PENDING {
		// This helps performance on pyperformance benchmarks.
		clear_task_coro(task)
	}
	return retval
}

func task_wakeup_lock_held(ts *ThreadState, task *TaskObj, o Value) Value {
	state := get_asyncio_state_by_def(ts, valueOf(task))

	if TaskOrFuture_Check(state, o) {
		if future_awaited_by_discard(ts, state, castFuture(o), valueOf(task)) != 0 {
			return NULL
		}
	}

	if Future_CheckExact(state, o) || Task_CheckExact(state, o) {
		var futResult Value
		res := future_get_result(ts, state, castFuture(o), &futResult)
		switch res {
		case -1:
			// exception raised
		case 0:
			return task_step(ts, state, task, NULL)
		default:
			return task_step(ts, state, task, futResult)
		}
	} else {
		futResult := PyObject_CallMethodNoArgs(ts, o, state.idResult)
		if !futResult.IsNULL() {
			return task_step(ts, state, task, NULL)
		}
		// exception raised
	}

	exc := PyErr_GetRaisedException(ts)
	if exc.IsNULL() {
		panic("orochi: task wakeup failed without an exception")
	}
	return task_step(ts, state, task, exc)
}

func task_wakeup(ts *ThreadState, op, arg Value) Value {
	task := castTask(op)
	return task_wakeup_lock_held(ts, task, arg)
}

/* ----- current-task helpers */

// PyThreadState_AsyncioTask returns the task that runs in the event loop of the
// thread of ts, or NULL: asyncio.current_task() without its checks.
func PyThreadState_AsyncioTask(ts *ThreadState) Value { return ts.asyncioRunningTask }

func enter_task(ts *ThreadState, loop, task Value) int {
	if !Is(ts.asyncioRunningLoop, loop) {
		PyErr_Format(ts, PyExc_RuntimeError, "loop %R is not the running loop", loop)
		return -1
	}
	if !ts.asyncioRunningTask.IsNULL() {
		PyErr_Format(ts, PyExc_RuntimeError,
			"Cannot enter into task %R while another task %R is being executed.",
			task, ts.asyncioRunningTask)
		return -1
	}
	ts.asyncioRunningTask = task
	return 0
}

func leave_task(ts *ThreadState, loop, task Value) int {
	if !Is(ts.asyncioRunningLoop, loop) {
		PyErr_Format(ts, PyExc_RuntimeError, "loop %R is not the running loop", loop)
		return -1
	}
	if !Is(ts.asyncioRunningTask, task) {
		running := ts.asyncioRunningTask
		if running.IsNULL() {
			running = Py_None
		}
		PyErr_Format(ts, PyExc_RuntimeError,
			"Invalid attempt to leave task %R while task %R is entered.",
			task, running)
		return -1
	}
	ts.asyncioRunningTask = NULL
	return 0
}

func swap_current_task(ts *ThreadState, loop, task Value) Value {
	if !Is(ts.asyncioRunningLoop, loop) {
		PyErr_Format(ts, PyExc_RuntimeError, "loop %R is not the running loop", loop)
		return NULL
	}
	prevTask := ts.asyncioRunningTask
	if !Is(task, Py_None) {
		ts.asyncioRunningTask = task
	} else {
		ts.asyncioRunningTask = NULL
	}
	if prevTask.IsNULL() {
		return Py_None
	}
	return prevTask
}

/* ----- the four type specs */

var taskTypeMethods = []PyMethodDef{
	{MlName: "result", MlMeth: methNoargs(_asyncio_Future_result), MlFlags: METH_NOARGS, MlDoc: _asyncio_Future_result__doc__},
	{MlName: "exception", MlMeth: methMethod(_asyncio_Future_exception), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _asyncio_Future_exception__doc__},
	{MlName: "add_done_callback", MlMeth: methMethod(_asyncio_Future_add_done_callback), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _asyncio_Future_add_done_callback__doc__},
	{MlName: "remove_done_callback", MlMeth: methMethod(_asyncio_Future_remove_done_callback), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _asyncio_Future_remove_done_callback__doc__},
	{MlName: "cancelled", MlMeth: methNoargs(_asyncio_Future_cancelled), MlFlags: METH_NOARGS, MlDoc: _asyncio_Future_cancelled__doc__},
	{MlName: "done", MlMeth: methNoargs(_asyncio_Future_done), MlFlags: METH_NOARGS, MlDoc: _asyncio_Future_done__doc__},
	{MlName: "set_result", MlMeth: methO(_asyncio_Task_set_result), MlFlags: METH_O, MlDoc: _asyncio_Task_set_result__doc__},
	{MlName: "set_exception", MlMeth: methO(_asyncio_Task_set_exception), MlFlags: METH_O, MlDoc: _asyncio_Task_set_exception__doc__},
	{MlName: "cancel", MlMeth: methFastcallKw(_asyncio_Task_cancel), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _asyncio_Task_cancel__doc__},
	{MlName: "cancelling", MlMeth: methNoargs(_asyncio_Task_cancelling), MlFlags: METH_NOARGS, MlDoc: _asyncio_Task_cancelling__doc__},
	{MlName: "uncancel", MlMeth: methNoargs(_asyncio_Task_uncancel), MlFlags: METH_NOARGS, MlDoc: _asyncio_Task_uncancel__doc__},
	{MlName: "get_stack", MlMeth: methMethod(_asyncio_Task_get_stack), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _asyncio_Task_get_stack__doc__},
	{MlName: "print_stack", MlMeth: methMethod(_asyncio_Task_print_stack), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _asyncio_Task_print_stack__doc__},
	{MlName: "_make_cancelled_error", MlMeth: methNoargs(_asyncio_Task__make_cancelled_error), MlFlags: METH_NOARGS, MlDoc: _asyncio_Task__make_cancelled_error__doc__},
	{MlName: "get_name", MlMeth: methNoargs(_asyncio_Task_get_name), MlFlags: METH_NOARGS, MlDoc: _asyncio_Task_get_name__doc__},
	{MlName: "set_name", MlMeth: methO(_asyncio_Task_set_name), MlFlags: METH_O, MlDoc: _asyncio_Task_set_name__doc__},
	{MlName: "get_coro", MlMeth: methNoargs(_asyncio_Task_get_coro), MlFlags: METH_NOARGS, MlDoc: _asyncio_Task_get_coro__doc__},
	{MlName: "get_context", MlMeth: methNoargs(_asyncio_Task_get_context), MlFlags: METH_NOARGS, MlDoc: _asyncio_Task_get_context__doc__},
	{MlName: "__class_getitem__", MlMeth: methO(Py_GenericAlias), MlFlags: METH_O | METH_CLASS, MlDoc: "Tasks are generic over the return type of their wrapped coroutines"},
}

var taskTypeGetset = []PyGetSetDef{
	{Name: "_log_destroy_pending", Get: _asyncio_Task__log_destroy_pending_get, Set: _asyncio_Task__log_destroy_pending_set},
	{Name: "_must_cancel", Get: _asyncio_Task__must_cancel_get},
	{Name: "_coro", Get: _asyncio_Task__coro_get},
	{Name: "_fut_waiter", Get: _asyncio_Task__fut_waiter_get},
}

var futureTypeSpec = PyType_Spec{
	name:      "_asyncio.Future",
	basicsize: 112, // sizeof(FutureObj)
	flags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASETYPE |
		Py_TPFLAGS_IMMUTABLETYPE | Py_TPFLAGS_MANAGED_DICT |
		Py_TPFLAGS_MANAGED_WEAKREF,
	slots: func(t *TypeObject) {
		t.TpRepr = FutureObj_repr
		t.TpDoc = _asyncio_Future___init____doc__
		t.TpIter = future_new_iter
		t.TpMethods = futureTypeMethods
		t.TpGetset = futureTypeGetset
		t.TpInit = _asyncio_Future___init__
		t.TpNew = PyType_GenericNew
		t.TpFinalize = FutureObj_finalize
		t.TpVectorcall = asyncioFutureVectorcall
		t.OwnSlots().AmAwait = future_new_iter
	},
	layout: layoutOfWeak(unsafe.Offsetof(FutureObj{}.dict),
		func(o *FutureObj) **weakrefList { return &o.weakreflist }),
}

var taskTypeSpec = PyType_Spec{
	name:      "_asyncio.Task",
	basicsize: 168, // sizeof(TaskObj)
	flags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASETYPE |
		Py_TPFLAGS_IMMUTABLETYPE | Py_TPFLAGS_MANAGED_DICT |
		Py_TPFLAGS_MANAGED_WEAKREF,
	slots: func(t *TypeObject) {
		t.TpRepr = TaskObj_repr
		t.TpDoc = _asyncio_Task___init____doc__
		t.TpIter = future_new_iter
		t.TpMethods = taskTypeMethods
		t.TpGetset = taskTypeGetset
		t.TpInit = _asyncio_Task___init__
		t.TpNew = PyType_GenericNew
		t.TpFinalize = TaskObj_finalize
		t.TpVectorcall = asyncioTaskVectorcall
		t.OwnSlots().AmAwait = future_new_iter
	},
	layout: layoutOfWeak(unsafe.Offsetof(TaskObj{}.dict),
		func(o *TaskObj) **weakrefList { return &o.weakreflist }),
}

var futureIterTypeSpec = PyType_Spec{
	name:      "_asyncio.FutureIter",
	basicsize: 24, // sizeof(futureiterobject)
	flags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_IMMUTABLETYPE,
	slots: func(t *TypeObject) {
		t.TpGetattro = PyObject_GenericGetAttr
		t.TpIter = PyObject_SelfIter
		t.TpIternext = FutureIter_iternext
		t.TpMethods = futureIterMethods
		t.OwnSlots().AmSend = FutureIter_am_send
	},
	layout: layoutOf[futureiterobject](0),
}

var taskStepMethWrapperTypeSpec = PyType_Spec{
	name:      "_asyncio.TaskStepMethWrapper",
	basicsize: 32, // sizeof(TaskStepMethWrapper)
	flags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_IMMUTABLETYPE,
	slots: func(t *TypeObject) {
		t.TpGetset = taskStepMethWrapperGetset
		t.TpCall = TaskStepMethWrapper_call
		t.TpGetattro = PyObject_GenericGetAttr
	},
	layout: layoutOf[TaskStepMethWrapper](0),
}

/*********************** module functions **************************/

func asyncioUnpackKeywords(ts *ThreadState, parser *_PyArg_Parser, args []Value, kwnames *TupleObject,
	minpos, maxpos, minkw, nparams int) []Value {
	buf := make([]Value, nparams)
	nargs := builtinNargs(args, kwnames)
	return _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, parser,
		minpos, maxpos, minkw, false, buf)
}

const _asyncio__get_running_loop__doc__ = "_get_running_loop($module, /)\n" +
	"--\n" +
	"\n" +
	"Return the running event loop or None.\n" +
	"\n" +
	"This is a low-level function intended to be used by event loops.\n" +
	"This function is thread-specific."

func _asyncio__get_running_loop_impl(ts *ThreadState) Value {
	loop := ts.asyncioRunningLoop
	if loop.IsNULL() {
		return Py_None
	}
	return loop
}

func _asyncio__get_running_loop(ts *ThreadState, module Value) Value {
	return _asyncio__get_running_loop_impl(ts)
}

const _asyncio__set_running_loop__doc__ = "_set_running_loop($module, loop, /)\n" +
	"--\n" +
	"\n" +
	"Set the running event loop.\n" +
	"\n" +
	"This is a low-level function intended to be used by event loops.\n" +
	"This function is thread-specific."

func _asyncio__set_running_loop(ts *ThreadState, module, loop Value) Value {
	if Is(loop, Py_None) {
		loop = NULL
	}
	ts.asyncioRunningLoop = loop
	return Py_None
}

const _asyncio_get_event_loop__doc__ = "get_event_loop($module, /)\n" +
	"--\n" +
	"\n" +
	"Return an asyncio event loop.\n" +
	"\n" +
	"When called from a coroutine or a callback (e.g. scheduled with\n" +
	"call_soon or similar API), this function will always return the\n" +
	"running event loop.\n" +
	"\n" +
	"If there is no running event loop set, the function will return\n" +
	"the result of `get_event_loop_policy().get_event_loop()` call."

func _asyncio_get_event_loop_impl(ts *ThreadState, module Value) Value {
	state := get_asyncio_state(ts, module)
	return get_event_loop(ts, state)
}

func _asyncio_get_event_loop(ts *ThreadState, module Value) Value {
	return _asyncio_get_event_loop_impl(ts, module)
}

const _asyncio_get_running_loop__doc__ = "get_running_loop($module, /)\n" +
	"--\n" +
	"\n" +
	"Return the running event loop.  Raise a RuntimeError if there is none.\n" +
	"\n" +
	"This function is thread-specific."

func _asyncio_get_running_loop_impl(ts *ThreadState) Value {
	loop := ts.asyncioRunningLoop
	if loop.IsNULL() {
		PyErr_SetString(ts, PyExc_RuntimeError, "no running event loop")
		return NULL
	}
	return loop
}

func _asyncio_get_running_loop(ts *ThreadState, module Value) Value {
	return _asyncio_get_running_loop_impl(ts)
}

func asyncioModuleTaskArg(ts *ThreadState, parser *_PyArg_Parser, args []Value, kwnames *TupleObject) (Value, bool) {
	unpacked := asyncioUnpackKeywords(ts, parser, args, kwnames, 1, 1, 0, 1)
	if unpacked == nil {
		return NULL, false
	}
	return unpacked[0], true
}

var (
	_asyncio_register_task_parser         = _PyArg_Parser{keywords: []string{"task"}, fname: "_register_task"}
	_asyncio_register_eager_task_parser   = _PyArg_Parser{keywords: []string{"task"}, fname: "_register_eager_task"}
	_asyncio_unregister_task_parser       = _PyArg_Parser{keywords: []string{"task"}, fname: "_unregister_task"}
	_asyncio_unregister_eager_task_parser = _PyArg_Parser{keywords: []string{"task"}, fname: "_unregister_eager_task"}
)

const _asyncio__register_task__doc__ = "_register_task($module, /, task)\n" +
	"--\n" +
	"\n" +
	"Register a new task in asyncio as executed by loop.\n" +
	"\n" +
	"Returns None."

func _asyncio__register_task_impl(ts *ThreadState, module, task Value) Value {
	state := get_asyncio_state(ts, module)
	if Task_Check(state, task) {
		register_task(ts, castTask(task))
		return Py_None
	}
	res := PyObject_CallMethodOneArg(ts, state.nonAsyncioTasks, state.idAdd, task)
	if res.IsNULL() {
		return NULL
	}
	return Py_None
}

func _asyncio__register_task(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	task, ok := asyncioModuleTaskArg(ts, &_asyncio_register_task_parser, args, kwnames)
	if !ok {
		return NULL
	}
	return _asyncio__register_task_impl(ts, module, task)
}

const _asyncio__register_eager_task__doc__ = "_register_eager_task($module, /, task)\n" +
	"--\n" +
	"\n" +
	"Register a new task in asyncio as executed by loop.\n" +
	"\n" +
	"Returns None."

func _asyncio__register_eager_task_impl(ts *ThreadState, module, task Value) Value {
	state := get_asyncio_state(ts, module)
	if Task_Check(state, task) {
		register_task(ts, castTask(task))
		return Py_None
	}
	if PySet_Add(ts, state.nonAsyncioEagerTasks, task) < 0 {
		return NULL
	}
	return Py_None
}

func _asyncio__register_eager_task(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	task, ok := asyncioModuleTaskArg(ts, &_asyncio_register_eager_task_parser, args, kwnames)
	if !ok {
		return NULL
	}
	return _asyncio__register_eager_task_impl(ts, module, task)
}

const _asyncio__unregister_task__doc__ = "_unregister_task($module, /, task)\n" +
	"--\n" +
	"\n" +
	"Unregister a task.\n" +
	"\n" +
	"Returns None."

func _asyncio__unregister_task_impl(ts *ThreadState, module, task Value) Value {
	state := get_asyncio_state(ts, module)
	if Task_Check(state, task) {
		unregister_task(ts, castTask(task))
		return Py_None
	}
	res := PyObject_CallMethodOneArg(ts, state.nonAsyncioTasks, state.idDiscard, task)
	if res.IsNULL() {
		return NULL
	}
	return Py_None
}

func _asyncio__unregister_task(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	task, ok := asyncioModuleTaskArg(ts, &_asyncio_unregister_task_parser, args, kwnames)
	if !ok {
		return NULL
	}
	return _asyncio__unregister_task_impl(ts, module, task)
}

const _asyncio__unregister_eager_task__doc__ = "_unregister_eager_task($module, /, task)\n" +
	"--\n" +
	"\n" +
	"Unregister a task.\n" +
	"\n" +
	"Returns None."

func _asyncio__unregister_eager_task_impl(ts *ThreadState, module, task Value) Value {
	state := get_asyncio_state(ts, module)
	if Task_Check(state, task) {
		unregister_task(ts, castTask(task))
		return Py_None
	}
	if PySet_Discard(ts, state.nonAsyncioEagerTasks, task) < 0 {
		return NULL
	}
	return Py_None
}

func _asyncio__unregister_eager_task(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	task, ok := asyncioModuleTaskArg(ts, &_asyncio_unregister_eager_task_parser, args, kwnames)
	if !ok {
		return NULL
	}
	return _asyncio__unregister_eager_task_impl(ts, module, task)
}

func asyncioModuleLoopTaskArgs(ts *ThreadState, parser *_PyArg_Parser, args []Value, kwnames *TupleObject) (Value, Value, bool) {
	unpacked := asyncioUnpackKeywords(ts, parser, args, kwnames, 2, 2, 0, 2)
	if unpacked == nil {
		return NULL, NULL, false
	}
	return unpacked[0], unpacked[1], true
}

var (
	_asyncio_enter_task_parser        = _PyArg_Parser{keywords: []string{"loop", "task"}, fname: "_enter_task"}
	_asyncio_leave_task_parser        = _PyArg_Parser{keywords: []string{"loop", "task"}, fname: "_leave_task"}
	_asyncio_swap_current_task_parser = _PyArg_Parser{keywords: []string{"loop", "task"}, fname: "_swap_current_task"}
)

const _asyncio__enter_task__doc__ = "_enter_task($module, /, loop, task)\n" +
	"--\n" +
	"\n" +
	"Enter into task execution or resume suspended task.\n" +
	"\n" +
	"Task belongs to loop.\n" +
	"\n" +
	"Returns None."

func _asyncio__enter_task_impl(ts *ThreadState, loop, task Value) Value {
	if enter_task(ts, loop, task) < 0 {
		return NULL
	}
	return Py_None
}

func _asyncio__enter_task(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	loop, task, ok := asyncioModuleLoopTaskArgs(ts, &_asyncio_enter_task_parser, args, kwnames)
	if !ok {
		return NULL
	}
	return _asyncio__enter_task_impl(ts, loop, task)
}

const _asyncio__leave_task__doc__ = "_leave_task($module, /, loop, task)\n" +
	"--\n" +
	"\n" +
	"Leave task execution or suspend a task.\n" +
	"\n" +
	"Task belongs to loop.\n" +
	"\n" +
	"Returns None."

func _asyncio__leave_task_impl(ts *ThreadState, loop, task Value) Value {
	if leave_task(ts, loop, task) < 0 {
		return NULL
	}
	return Py_None
}

func _asyncio__leave_task(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	loop, task, ok := asyncioModuleLoopTaskArgs(ts, &_asyncio_leave_task_parser, args, kwnames)
	if !ok {
		return NULL
	}
	return _asyncio__leave_task_impl(ts, loop, task)
}

const _asyncio__swap_current_task__doc__ = "_swap_current_task($module, /, loop, task)\n" +
	"--\n" +
	"\n" +
	"Temporarily swap in the supplied task and return the original one (or None).\n" +
	"\n" +
	"This is intended for use during eager coroutine execution."

func _asyncio__swap_current_task_impl(ts *ThreadState, loop, task Value) Value {
	return swap_current_task(ts, loop, task)
}

func _asyncio__swap_current_task(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	loop, task, ok := asyncioModuleLoopTaskArgs(ts, &_asyncio_swap_current_task_parser, args, kwnames)
	if !ok {
		return NULL
	}
	return _asyncio__swap_current_task_impl(ts, loop, task)
}

func asyncioModuleOptionalLoopArg(ts *ThreadState, parser *_PyArg_Parser, args []Value, kwnames *TupleObject) (Value, bool) {
	unpacked := asyncioUnpackKeywords(ts, parser, args, kwnames, 0, 1, 0, 1)
	if unpacked == nil {
		return NULL, false
	}
	loop := Py_None
	if len(unpacked) != 0 && !unpacked[0].IsNULL() {
		loop = unpacked[0]
	}
	return loop, true
}

var (
	_asyncio_current_task_parser = _PyArg_Parser{keywords: []string{"loop"}, fname: "current_task"}
	_asyncio_all_tasks_parser    = _PyArg_Parser{keywords: []string{"loop"}, fname: "all_tasks"}
)

const _asyncio_current_task__doc__ = "current_task($module, /, loop=None)\n" +
	"--\n" +
	"\n" +
	"Return a currently executed task."

func _asyncio_current_task_impl(ts *ThreadState, loop Value) Value {
	if Is(loop, Py_None) {
		loop = _asyncio_get_running_loop_impl(ts)
		if loop.IsNULL() {
			return NULL
		}
	}

	// Fast path for the current running loop of the current thread.
	if Is(ts.asyncioRunningLoop, loop) {
		if !ts.asyncioRunningTask.IsNULL() {
			return ts.asyncioRunningTask
		}
		return Py_None
	}

	// orochi: the GIL is the serialization of the per-thread states;
	// CPython's stop-the-world pause is the free-threaded build's. The list of
	// the thread states has its own lock, as a Run adds one without the GIL.
	ret := Py_None
	HEAD_LOCK(ts.interp)
	defer HEAD_UNLOCK(ts.interp)
	for p := ts.interp.threads.head; p != nil; p = p.next {
		if Is(p.asyncioRunningLoop, loop) {
			if !p.asyncioRunningTask.IsNULL() {
				ret = p.asyncioRunningTask
			}
			break
		}
	}
	return ret
}

func _asyncio_current_task(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	loop, ok := asyncioModuleOptionalLoopArg(ts, &_asyncio_current_task_parser, args, kwnames)
	if !ok {
		return NULL
	}
	return _asyncio_current_task_impl(ts, loop)
}

func add_one_task(ts *ThreadState, state *asyncio_state, tasks, task, loop Value) int {
	if Task_CheckExact(state, task) {
		native := castTask(task)
		if native.FutState == STATE_PENDING && Is(native.FutLoop.value(), loop) {
			if PySet_Add(ts, tasks, task) < 0 {
				return -1
			}
		}
		return 0
	}

	done := PyObject_CallMethodNoArgs(ts, task, state.idDone)
	if done.IsNULL() {
		return -1
	}
	if Is(done, Py_True) {
		return 0
	}
	taskLoop := get_future_loop(ts, state, task)
	if taskLoop.IsNULL() {
		return -1
	}
	if Is(taskLoop, loop) {
		if PySet_Add(ts, tasks, task) < 0 {
			return -1
		}
	}
	return 0
}

func add_tasks_llist(ts *ThreadState, head *asyncioTaskNode, tasks *ListObject) int {
	if head.next == nil {
		return 0
	}
	for node := head.next; node != head; node = node.next {
		obj := node.object()
		if obj == nil {
			// Its death has not been reported yet (queueDeadReports).
			continue
		}
		if PyList_Append(ts, tasks.value(), objectValue(obj)) < 0 {
			return -1
		}
	}
	return 0
}

func add_tasks_interp(ts *ThreadState, interp *Interpreter, tasks *ListObject) int {
	if add_tasks_llist(ts, &interp.asyncioTasksHead, tasks) < 0 {
		return -1
	}
	// orochi: a Run adds its thread state without the GIL, so the list is read
	// under its lock, which the allocations below must not hold: a collection
	// takes it.
	var threads []*ThreadState
	with_head_lock(interp, func() {
		for p := interp.threads.head; p != nil; p = p.next {
			threads = append(threads, p)
		}
	})
	for _, p := range threads {
		if add_tasks_llist(ts, &p.asyncioTasksHead, tasks) < 0 {
			return -1
		}
	}
	return 0
}

const _asyncio_all_tasks__doc__ = "all_tasks($module, /, loop=None)\n" +
	"--\n" +
	"\n" +
	"Return a set of all tasks for the loop."

func _asyncio_all_tasks_impl(ts *ThreadState, module, loop Value) Value {
	state := get_asyncio_state(ts, module)
	if Is(loop, Py_None) {
		loop = _asyncio_get_running_loop_impl(ts)
		if loop.IsNULL() {
			return NULL
		}
	}

	// First add eager and non-native tasks, so that a task graduating
	// from eager to non-eager is not missed. Filter the list below.
	tasksList := PyList_New(0)
	tasks := tasksList.value()
	if PyList_Extend(ts, tasks, state.nonAsyncioEagerTasks) < 0 {
		return NULL
	}
	if PyList_Extend(ts, tasks, state.nonAsyncioTasks) < 0 {
		return NULL
	}

	if Is(ts.asyncioRunningLoop, loop) {
		// Fast path for the current running loop of the current thread.
		if add_tasks_llist(ts, &ts.asyncioTasksHead, tasksList) < 0 {
			return NULL
		}
	} else {
		// Slow path for a loop running in another thread. orochi: the GIL
		// serializes the lists; there is no stop-the-world pause.
		if add_tasks_interp(ts, ts.interp, tasksList) < 0 {
			return NULL
		}
	}

	res := PySet_New(ts, NULL)
	if res.IsNULL() {
		return NULL
	}
	for i := 0; i < PyList_GET_SIZE(tasksList); i++ {
		task := PyList_GET_ITEM(tasksList, i)
		if add_one_task(ts, state, res, task, loop) < 0 {
			return NULL
		}
	}
	return res
}

func _asyncio_all_tasks(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	loop, ok := asyncioModuleOptionalLoopArg(ts, &_asyncio_all_tasks_parser, args, kwnames)
	if !ok {
		return NULL
	}
	return _asyncio_all_tasks_impl(ts, module, loop)
}

const _asyncio_future_add_to_awaited_by__doc__ = "future_add_to_awaited_by($module, fut, waiter, /)\n" +
	"--\n" +
	"\n" +
	"Record that `fut` is awaited on by `waiter`."

func _asyncio_future_add_to_awaited_by_impl(ts *ThreadState, module, fut, waiter Value) Value {
	state := get_asyncio_state(ts, module)
	if TaskOrFuture_Check(state, fut) && TaskOrFuture_Check(state, waiter) {
		if future_awaited_by_add(ts, state, castFuture(fut), waiter) != 0 {
			return NULL
		}
	}
	return Py_None
}

func _asyncio_future_add_to_awaited_by(ts *ThreadState, module Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "future_add_to_awaited_by", len(args), 2, 2) {
		return NULL
	}
	return _asyncio_future_add_to_awaited_by_impl(ts, module, args[0], args[1])
}

const _asyncio_future_discard_from_awaited_by__doc__ = "future_discard_from_awaited_by($module, fut, waiter, /)\n--\n\n"

func _asyncio_future_discard_from_awaited_by_impl(ts *ThreadState, module, fut, waiter Value) Value {
	state := get_asyncio_state(ts, module)
	if TaskOrFuture_Check(state, fut) && TaskOrFuture_Check(state, waiter) {
		if future_awaited_by_discard(ts, state, castFuture(fut), waiter) != 0 {
			return NULL
		}
	}
	return Py_None
}

func _asyncio_future_discard_from_awaited_by(ts *ThreadState, module Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "future_discard_from_awaited_by", len(args), 2, 2) {
		return NULL
	}
	return _asyncio_future_discard_from_awaited_by_impl(ts, module, args[0], args[1])
}

/*********************** module state and registration **************************/

var asyncioMethods = []PyMethodDef{
	{MlName: "current_task", MlMeth: methFastcallKw(_asyncio_current_task), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _asyncio_current_task__doc__},
	{MlName: "get_event_loop", MlMeth: methNoargs(_asyncio_get_event_loop), MlFlags: METH_NOARGS, MlDoc: _asyncio_get_event_loop__doc__},
	{MlName: "get_running_loop", MlMeth: methNoargs(_asyncio_get_running_loop), MlFlags: METH_NOARGS, MlDoc: _asyncio_get_running_loop__doc__},
	{MlName: "_get_running_loop", MlMeth: methNoargs(_asyncio__get_running_loop), MlFlags: METH_NOARGS, MlDoc: _asyncio__get_running_loop__doc__},
	{MlName: "_set_running_loop", MlMeth: methO(_asyncio__set_running_loop), MlFlags: METH_O, MlDoc: _asyncio__set_running_loop__doc__},
	{MlName: "_register_task", MlMeth: methFastcallKw(_asyncio__register_task), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _asyncio__register_task__doc__},
	{MlName: "_register_eager_task", MlMeth: methFastcallKw(_asyncio__register_eager_task), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _asyncio__register_eager_task__doc__},
	{MlName: "_unregister_task", MlMeth: methFastcallKw(_asyncio__unregister_task), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _asyncio__unregister_task__doc__},
	{MlName: "_unregister_eager_task", MlMeth: methFastcallKw(_asyncio__unregister_eager_task), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _asyncio__unregister_eager_task__doc__},
	{MlName: "_enter_task", MlMeth: methFastcallKw(_asyncio__enter_task), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _asyncio__enter_task__doc__},
	{MlName: "_leave_task", MlMeth: methFastcallKw(_asyncio__leave_task), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _asyncio__leave_task__doc__},
	{MlName: "_swap_current_task", MlMeth: methFastcallKw(_asyncio__swap_current_task), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _asyncio__swap_current_task__doc__},
	{MlName: "all_tasks", MlMeth: methFastcallKw(_asyncio_all_tasks), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _asyncio_all_tasks__doc__},
	{MlName: "future_add_to_awaited_by", MlMeth: methFastcall(_asyncio_future_add_to_awaited_by), MlFlags: METH_FASTCALL, MlDoc: _asyncio_future_add_to_awaited_by__doc__},
	{MlName: "future_discard_from_awaited_by", MlMeth: methFastcall(_asyncio_future_discard_from_awaited_by), MlFlags: METH_FASTCALL, MlDoc: _asyncio_future_discard_from_awaited_by__doc__},
	{MlName: "_clear_caches", MlMeth: methNoargs(_asyncio__clear_caches), MlFlags: METH_NOARGS, MlDoc: _asyncio__clear_caches__doc__},
}

const _asyncio__clear_caches__doc__ = "_clear_caches($module, /)\n--\n\n" +
	"Clear internal caches. Used for internal tests."

func _asyncio__clear_caches(ts *ThreadState, module Value) Value {
	state := get_asyncio_state(ts, module)
	if PySet_Clear(ts, state.iscoroutineTypecache) < 0 {
		return NULL
	}
	return Py_None
}

func asyncioInitIDs(ts *ThreadState, state *asyncio_state) {
	state.idCallSoon = _Py_ID.call_soon.value()
	state.idContext = _Py_ID.context.value()
	state.idGetDebug = _Py_ID.get_debug.value()
	state.idGetLoop = _Py_ID.get_loop.value()
	state.idLoop = _Py_ID._loop.value()
	state.idCancel = _Py_ID.cancel.value()
	state.idResult = _Py_ID.result.value()
	state.idThrow = _Py_ID.throw.value()
	state.idAddDoneCallback = _Py_ID.add_done_callback.value()
	state.idAsyncioFutureBlocking = _Py_ID._asyncio_future_blocking.value()
	state.idIsRunning = _Py_ID.is_running.value()
	state.idAdd = _Py_ID.add.value()
	state.idDiscard = _Py_ID.discard.value()
	state.idDone = _Py_ID.done.value()
	state.idMessage = _Py_ID.message.value()
	state.idException = _Py_ID.exception.value()
	state.idFuture = _Py_ID.future.value()
	state.idTask = _Py_ID.task.value()
	state.idSourceTraceback = _Py_ID.source_traceback.value()
	state.idCallExceptionHandler = _Py_ID.call_exception_handler.value()
	state.idPending = _Py_ID.PENDING.value()
	state.idCancelled = _Py_ID.CANCELLED.value()
	state.idFinished = _Py_ID.FINISHED.value()
}

func asyncioModuleGetAttr(ts *ThreadState, module Value, name string, out *Value) int {
	v := PyObject_GetAttrString(ts, module, name)
	if v.IsNULL() {
		return -1
	}
	*out = v
	return 0
}

// asyncio_module_init is module_init of _asynciomodule.c.
func asyncio_module_init(ts *ThreadState, state *asyncio_state) int {
	state.asyncioMod = PyImport_ImportModule(ts, "asyncio")
	if state.asyncioMod.IsNULL() {
		return -1
	}

	state.iscoroutineTypecache = PySet_New(ts, NULL)
	if state.iscoroutineTypecache.IsNULL() {
		return -1
	}

	context := PyUnicode_FromString("context")
	state.contextKwname = asTuple(PyTuple_Pack(context))
	if state.contextKwname == nil {
		return -1
	}

	module := PyImport_ImportModule(ts, "asyncio.events")
	if module.IsNULL() {
		return -1
	}
	if asyncioModuleGetAttr(ts, module, "_get_event_loop_policy", &state.asyncioGetEventLoopPolicy) < 0 {
		return -1
	}

	module = PyImport_ImportModule(ts, "asyncio.base_futures")
	if module.IsNULL() {
		return -1
	}
	if asyncioModuleGetAttr(ts, module, "_future_repr", &state.asyncioFutureReprFunc) < 0 {
		return -1
	}

	module = PyImport_ImportModule(ts, "asyncio.exceptions")
	if module.IsNULL() {
		return -1
	}
	if asyncioModuleGetAttr(ts, module, "InvalidStateError", &state.asyncioInvalidStateError) < 0 {
		return -1
	}
	if asyncioModuleGetAttr(ts, module, "CancelledError", &state.asyncioCancelledError) < 0 {
		return -1
	}

	module = PyImport_ImportModule(ts, "asyncio.base_tasks")
	if module.IsNULL() {
		return -1
	}
	if asyncioModuleGetAttr(ts, module, "_task_repr", &state.asyncioTaskReprFunc) < 0 {
		return -1
	}
	if asyncioModuleGetAttr(ts, module, "_task_get_stack", &state.asyncioTaskGetStackFunc) < 0 {
		return -1
	}
	if asyncioModuleGetAttr(ts, module, "_task_print_stack", &state.asyncioTaskPrintStackFunc) < 0 {
		return -1
	}

	module = PyImport_ImportModule(ts, "asyncio.coroutines")
	if module.IsNULL() {
		return -1
	}
	if asyncioModuleGetAttr(ts, module, "iscoroutine", &state.asyncioIscoroutineFunc) < 0 {
		return -1
	}

	module = PyImport_ImportModule(ts, "traceback")
	if module.IsNULL() {
		return -1
	}
	if asyncioModuleGetAttr(ts, module, "extract_stack", &state.tracebackExtractStack) < 0 {
		return -1
	}

	module = PyImport_ImportModule(ts, "weakref")
	if module.IsNULL() {
		return -1
	}
	var weakSet Value
	if asyncioModuleGetAttr(ts, module, "WeakSet", &weakSet) < 0 {
		return -1
	}
	state.nonAsyncioTasks = PyObject_CallNoArgs(ts, weakSet)
	if state.nonAsyncioTasks.IsNULL() {
		return -1
	}

	state.nonAsyncioEagerTasks = PySet_New(ts, NULL)
	if state.nonAsyncioEagerTasks.IsNULL() {
		return -1
	}
	return 0
}

// asyncioModuleExec is the Py_mod_exec slot of _asyncio.
func asyncioModuleExec(ts *ThreadState, mod Value) int {
	state := &asyncio_state{}
	PyModule_SetState(mod, state)
	asyncioInitIDs(ts, state)

	state.TaskStepMethWrapperType = PyType_FromModuleAndSpec(ts, mod, &taskStepMethWrapperTypeSpec, nil)
	if state.TaskStepMethWrapperType == nil {
		return -1
	}
	state.FutureIterType = PyType_FromModuleAndSpec(ts, mod, &futureIterTypeSpec, nil)
	if state.FutureIterType == nil {
		return -1
	}
	state.FutureType = PyType_FromModuleAndSpec(ts, mod, &futureTypeSpec, nil)
	if state.FutureType == nil {
		return -1
	}
	state.TaskType = PyType_FromModuleAndSpec(ts, mod, &taskTypeSpec, state.FutureType)
	if state.TaskType == nil {
		return -1
	}

	if PyModule_AddType(ts, mod, state.FutureType) < 0 {
		return -1
	}
	if PyModule_AddType(ts, mod, state.TaskType) < 0 {
		return -1
	}
	// Must be done after the types are added, to tolerate the circular
	// dependency with asyncio's Python modules.
	if asyncio_module_init(ts, state) < 0 {
		return -1
	}
	return 0
}

const asyncioModuleDoc = "Accelerator module for asyncio"

// _asynciomodule is the definition of the _asyncio module.
var _asynciomodule = PyModuleDef{
	MName:    "_asyncio",
	MDoc:     asyncioModuleDoc,
	MMethods: asyncioMethods,
	MExec:    asyncioModuleExec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__asyncio makes the _asyncio module.
func PyInit__asyncio(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &_asynciomodule)
}

func init() {
	TaskWakeupDef.MlMeth = methO(task_wakeup)
	PyImport_AppendInittab("_asyncio", PyInit__asyncio)
}
