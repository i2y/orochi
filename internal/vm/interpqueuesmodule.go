// The _interpqueues module: CPython 3.15.3's Modules/_interpqueuesmodule.c,
// the queues that pass objects between interpreters, which
// concurrent.interpreters._queues wraps.
//
// How this differs from C:
//   - The process-global state of the module (_globals) is the run's
//     (_PyRuntimeState.interpqueues): a run is CPython's process.
//   - There is no current thread state: the functions take the caller's
//     (ts); the low-level atexit callback (clear_interpreter) gets the
//     thread state that finalizes the interpreter.
//   - The locks (PyThread_type_lock, PyMutex) are sync.Mutex values,
//     which block as C's WAIT_LOCK does. A queue's count of waiters is
//     atomic: C changes it under the lock of the queues but
//     _queue_kill_and_wait reads it without that lock.
//   - What a queue drops is freed when no mutex is locked (xidataDropped).
//   - Memory: GLOBAL_MALLOC, PyMem_RawMalloc and their frees are Go
//     allocations, so the allocation failures (ERR_QUEUE_ALLOC,
//     ERR_QUEUES_ALLOC) do not happen.
//   - There is no m_free: a module never ends its part of the run's state
//     (_globals_fini runs only when module_exec fails), which lives as
//     long as the run, and clear_module_state does not run (an
//     interpreter's registry of XI types, which holds the queue type,
//     goes with the interpreter). The GC functions (module_traverse,
//     module_clear) disappear.
//   - C's module state, of m_size bytes, is a Go value that the exec
//     function sets (PyModule_SetState).
//   - The static names that each of the three modules of
//     _interpreters_common.h defines (module_state, get_module_state,
//     _get_current_module, module_exec, clear_interpreter,
//     _release_xid_data, ...) have the prefix interpqueues_ here.

package vm

import (
	"math"
	"sync"
	"sync/atomic"
)

const _interpqueues_MODULE_NAME_STR = "_interpqueues"

const (
	XID_IGNORE_EXC = 1
	XID_FREE       = 2
)

func interpqueues_release_xid_data(ts *ThreadState, data *_PyXIData_t, flags int) int {
	ignoreexc := flags & XID_IGNORE_EXC
	var exc Value
	if ignoreexc != 0 {
		exc = PyErr_GetRaisedException(ts)
	}
	var res int
	if flags&XID_FREE != 0 {
		res = _PyXIData_ReleaseAndRawFree(ts, data)
	} else {
		res = _PyXIData_Release(ts, data)
	}
	if res < 0 {
		/* The owning interpreter is already destroyed. */
		if ignoreexc != 0 {
			// XXX Emit a warning?
			PyErr_Clear(ts)
		}
	}
	if flags&XID_FREE != 0 {
		/* Either way, we free the data. */
	}
	if ignoreexc != 0 {
		PyErr_SetRaisedException(ts, exc)
	}
	return res
}

func interpqueues_get_current_module(ts *ThreadState) Value {
	name := PyUnicode_FromString(_interpqueues_MODULE_NAME_STR)
	mod := PyImport_GetModule(ts, name)
	if mod.IsNULL() {
		return NULL
	}
	return mod
}

type idarg_int64_converter_data struct {
	// input:
	label string // "" for C's NULL
	// output:
	id int64
}

func idarg_int64_converter(ts *ThreadState, arg Value, ptr any) int {
	var id int64
	data := ptr.(*idarg_int64_converter_data)

	label := data.label
	if label == "" {
		label = "ID"
	}

	if PyIndex_Check(arg) {
		var overflow int
		id, overflow = PyLong_AsLongLongAndOverflow(ts, arg)
		if id == -1 && PyErr_Occurred(ts) != nil {
			return 0
		} else if id == -1 && overflow == 1 {
			PyErr_Format(ts, PyExc_OverflowError,
				"max %s is %lld, got %R", label, int64(math.MaxInt64), arg)
			return 0
		} else if id < 0 {
			PyErr_Format(ts, PyExc_ValueError,
				"%s must be a non-negative int, got %R", label, arg)
			return 0
		}
	} else {
		PyErr_Format(ts, PyExc_TypeError,
			"%s must be an int, got %.100s",
			label, Py_TYPE(arg).TpName)
		return 0
	}
	data.id = id
	return 1
}

func ensure_highlevel_module_loaded(ts *ThreadState) int {
	highlevel := PyImport_ImportModule(ts, "concurrent.interpreters._queues")
	if highlevel.IsNULL() {
		return -1
	}
	return 0
}

/* module state *************************************************************/

type interpqueues_module_state struct {
	/* external types (added at runtime by interpreters module) */
	queue_type *TypeObject

	/* QueueError (and its subclasses) */
	QueueError         Value
	QueueNotFoundError Value
	QueueEmpty         Value
	QueueFull          Value
}

func interpqueues_get_module_state(ts *ThreadState, mod Value) *interpqueues_module_state {
	state, _ := PyModule_GetState(ts, mod).(*interpqueues_module_state)
	return state
}

/* error codes **************************************************************/

const (
	ERR_EXCEPTION_RAISED = -1
	// multi-queue errors
	ERR_QUEUES_ALLOC     = -11
	ERR_QUEUE_ALLOC      = -12
	ERR_NO_NEXT_QUEUE_ID = -13
	ERR_QUEUE_NOT_FOUND  = -14
	// single-queue errors
	ERR_QUEUE_EMPTY       = -21
	ERR_QUEUE_FULL        = -22
	ERR_QUEUE_NEVER_BOUND = -23
)

func resolve_module_errcode(ts *ThreadState, state *interpqueues_module_state, errcode int, qid int64,
	p_exctype, p_msgobj *Value) int {
	var exctype, msg Value
	switch errcode {
	case ERR_NO_NEXT_QUEUE_ID:
		exctype = state.QueueError
		msg = PyUnicode_FromString("ran out of queue IDs")
	case ERR_QUEUE_NOT_FOUND:
		exctype = state.QueueNotFoundError
		msg = PyUnicode_FromFormat(ts, "queue %lld not found", qid)
	case ERR_QUEUE_EMPTY:
		if ensure_external_exc_types(ts, state) < 0 {
			return -1
		}
		exctype = state.QueueEmpty
		msg = PyUnicode_FromFormat(ts, "queue %lld is empty", qid)
	case ERR_QUEUE_FULL:
		if ensure_external_exc_types(ts, state) < 0 {
			return -1
		}
		exctype = state.QueueFull
		msg = PyUnicode_FromFormat(ts, "queue %lld is full", qid)
	case ERR_QUEUE_NEVER_BOUND:
		exctype = state.QueueError
		msg = PyUnicode_FromFormat(ts, "queue %lld never bound", qid)
	default:
		PyErr_Format(ts, PyExc_ValueError,
			"unsupported error code %d", errcode)
		return -1
	}

	if msg.IsNULL() {
		return -1
	}
	*p_exctype = exctype
	*p_msgobj = msg
	return 0
}

/* QueueError ***************************************************************/

func add_exctype(ts *ThreadState, mod Value, p_state_field *Value,
	qualname string, doc cstring, base Value) int {
	exctype := PyErr_NewExceptionWithDoc(ts, qualname, doc, base, nil)
	if exctype.IsNULL() {
		return -1
	}
	if PyModule_AddType(ts, mod, asType(exctype)) < 0 {
		return -1
	}
	*p_state_field = exctype
	return 0
}

func add_QueueError(ts *ThreadState, mod Value) int {
	state := interpqueues_get_module_state(ts, mod)

	const PREFIX = "concurrent.interpreters."
	if add_exctype(ts, mod, &state.QueueError, PREFIX+"QueueError",
		cstr("Indicates that a queue-related error happened."),
		typeValue(PyExc_RuntimeError)) < 0 {
		return -1
	}
	if add_exctype(ts, mod, &state.QueueNotFoundError, PREFIX+"QueueNotFoundError",
		cstring{}, state.QueueError) < 0 {
		return -1
	}
	// QueueEmpty and QueueFull are set by set_external_exc_types().
	state.QueueEmpty = NULL
	state.QueueFull = NULL

	return 0
}

func set_external_exc_types(state *interpqueues_module_state, emptyerror, fullerror Value) int {
	if !state.QueueEmpty.IsNULL() {
		state.QueueEmpty = NULL
		state.QueueFull = NULL
	}
	state.QueueEmpty = emptyerror
	state.QueueFull = fullerror
	return 0
}

func ensure_external_exc_types(ts *ThreadState, state *interpqueues_module_state) int {
	if !state.QueueEmpty.IsNULL() {
		return 0
	}

	// Force the module to be loaded, to register the type.
	if ensure_highlevel_module_loaded(ts) < 0 {
		return -1
	}
	if state.QueueEmpty.IsNULL() {
		// orochi: C calls the NULL when something else than the module is
		// in its place.
		PyErr_SetString(ts, PyExc_SystemError, "the exceptions of the queues are not registered")
		return -1
	}
	return 0
}

// xidataDropped is the data that items of queues or channels had, for release
// once every mutex is unlocked. Its release can free another queue, which locks
// the mutex of the queues. orochi: C frees it with the mutexes locked, and then
// waits for itself for good.
type xidataDropped []*_PyXIData_t

// take takes the data out of an item that has it at p.
func (d *xidataDropped) take(p **_PyXIData_t) {
	if *p != nil {
		*d = append(*d, *p)
		*p = nil
	}
}

// release frees the data. rt is the run, and ts may be nil, as in
// interpchannels_release_xid_data.
func (d xidataDropped) release(ts *ThreadState, rt *_PyRuntimeState) {
	for i, data := range d {
		d[i] = nil
		interpchannels_release_xid_data(ts, rt, data, XID_IGNORE_EXC|XID_FREE)
	}
}

func handle_queue_error(ts *ThreadState, err int, mod Value, qid int64) int {
	if err == 0 {
		return 0
	}

	switch err {
	case ERR_QUEUE_ALLOC, ERR_QUEUES_ALLOC:
		PyErr_NoMemory(ts)
	case -1:
		return -1
	default:
		state := interpqueues_get_module_state(ts, mod)
		var exctype, msg Value
		if resolve_module_errcode(ts, state, err, qid, &exctype, &msg) < 0 {
			return -1
		}
		exc := PyObject_CallOneArg(ts, exctype, msg)
		if exc.IsNULL() {
			return -1
		}
		PyErr_SetObject(ts, asType(exctype), exc)
	}
	return 1
}

/* the basic queue **********************************************************/

type _queueitem struct {
	/* The interpreter that added the item to the queue.
	   The actual bound interpid is found in item->data.
	   This is necessary because item->data might be NULL,
	   meaning the interpreter has been destroyed. */
	interpid  int64
	data      *_PyXIData_t
	unboundop unboundop_t
	next      *_queueitem
}

func _queueitem_init(ts *ThreadState, item *_queueitem,
	interpid int64, data *_PyXIData_t, unboundop unboundop_t) {
	if interpid < 0 {
		interpid = _get_interpid(ts, data)
	}
	*item = _queueitem{
		interpid:  interpid,
		data:      data,
		unboundop: unboundop,
	}
}

func _queueitem_clear_data(ts *ThreadState, item *_queueitem) {
	if item.data == nil {
		return
	}
	// It was allocated in queue_put().
	interpqueues_release_xid_data(ts, item.data, XID_IGNORE_EXC|XID_FREE)
	item.data = nil
}

func _queueitem_clear(ts *ThreadState, item *_queueitem) {
	item.next = nil
	_queueitem_clear_data(ts, item)
}

func _queueitem_new(ts *ThreadState, interpid int64, data *_PyXIData_t, unboundop int) *_queueitem {
	item := &_queueitem{}
	_queueitem_init(ts, item, interpid, data, unboundop)
	return item
}

func _queueitem_free(ts *ThreadState, item *_queueitem) {
	_queueitem_clear(ts, item)
}

func _queueitem_free_all(ts *ThreadState, item *_queueitem) {
	for item != nil {
		last := item
		item = item.next
		_queueitem_free(ts, last)
	}
}

func _queueitem_popped(ts *ThreadState, item *_queueitem,
	p_data **_PyXIData_t, p_unboundop *unboundop_t) {
	*p_data = item.data
	*p_unboundop = item.unboundop
	// We clear them here, so they won't be released in _queueitem_clear().
	item.data = nil
	_queueitem_free(ts, item)
}

func _queueitem_clear_interpreter(item *_queueitem, dropped *xidataDropped) int {
	if item.data == nil {
		// Its interpreter was already cleared (or it was never bound).
		// For UNBOUND_REMOVE it should have been freed at that time.
		return 0
	}

	switch item.unboundop {
	case UNBOUND_REMOVE:
		// The caller must free/clear it.
		return 1
	case UNBOUND_ERROR, UNBOUND_REPLACE:
		// We won't need the cross-interpreter data later
		// so we completely throw it away.
		dropped.take(&item.data)
		return 0
	default:
		Py_FatalError("not reachable")
		return -1
	}
}

/* the queue */

type _queuedefaults struct {
	fallback  xidata_fallback_t
	unboundop int
}

type _queue struct {
	// num_waiters is protected by global lock. orochi: atomic (see the
	// header).
	num_waiters atomic.Int64
	mutex       sync.Mutex
	alive       int
	items       struct {
		maxsize int
		count   int
		first   *_queueitem
		last    *_queueitem
	}
	defaults _queuedefaults
}

func _queue_init(queue *_queue, maxsize int, defaults _queuedefaults) int {
	*queue = _queue{
		alive:    1,
		defaults: defaults,
	}
	queue.items.maxsize = maxsize
	return 0
}

func _queue_clear(ts *ThreadState, queue *_queue) {
	_queueitem_free_all(ts, queue.items.first)
	*queue = _queue{}
}

func _queue_kill_and_wait(queue *_queue) {
	// Mark it as dead.
	queue.mutex.Lock()
	queue.alive = 0
	queue.mutex.Unlock()

	// Wait for all waiters to fail.
	for queue.num_waiters.Load() > 0 {
		queue.mutex.Lock()
		queue.mutex.Unlock()
	}
}

func _queue_mark_waiter(queue *_queue, parent_mutex *sync.Mutex) {
	if parent_mutex != nil {
		parent_mutex.Lock()
		queue.num_waiters.Add(1)
		parent_mutex.Unlock()
	} else {
		// The caller must be holding the parent lock already.
		queue.num_waiters.Add(1)
	}
}

func _queue_unmark_waiter(queue *_queue, parent_mutex *sync.Mutex) {
	if parent_mutex != nil {
		parent_mutex.Lock()
		queue.num_waiters.Add(-1)
		parent_mutex.Unlock()
	} else {
		// The caller must be holding the parent lock already.
		queue.num_waiters.Add(-1)
	}
}

// with_queue calls f, which works with queue, and takes back the mark of a waiter that
// _queues_lookup has made, in a deferred call: _queue_kill_and_wait waits for all marks.
func with_queue(queues *_queues, queue *_queue, f func() int) int {
	defer _queue_unmark_waiter(queue, queues.mutex)
	return f()
}

// _queue_lock locks queue. The caller unlocks it in a deferred call, as a thread that
// waits for it has the GIL of its interpreter.
func _queue_lock(queue *_queue) int {
	// The queue must be marked as a waiter already.
	queue.mutex.Lock()
	if queue.alive == 0 {
		queue.mutex.Unlock()
		return ERR_QUEUE_NOT_FOUND
	}
	return 0
}

func _queue_unlock(queue *_queue) {
	queue.mutex.Unlock()
}

func _queue_add(ts *ThreadState, queue *_queue, interpid int64, data *_PyXIData_t, unboundop int) int {
	err := _queue_lock(queue)
	if err < 0 {
		return err
	}
	defer _queue_unlock(queue)

	maxsize := queue.items.maxsize
	if maxsize <= 0 {
		maxsize = maxSsize // PY_SSIZE_T_MAX
	}
	if queue.items.count >= maxsize {
		return ERR_QUEUE_FULL
	}

	item := _queueitem_new(ts, interpid, data, unboundop)

	queue.items.count += 1
	if queue.items.first == nil {
		queue.items.first = item
	} else {
		queue.items.last.next = item
	}
	queue.items.last = item
	return 0
}

func _queue_next(ts *ThreadState, queue *_queue, p_data **_PyXIData_t, p_unboundop *int) int {
	err := _queue_lock(queue)
	if err < 0 {
		return err
	}
	defer _queue_unlock(queue)

	item := queue.items.first
	if item == nil {
		return ERR_QUEUE_EMPTY
	}
	queue.items.first = item.next
	if queue.items.last == item {
		queue.items.last = nil
	}
	queue.items.count -= 1

	_queueitem_popped(ts, item, p_data, p_unboundop)
	return 0
}

func _queue_get_maxsize(queue *_queue, p_maxsize *int) int {
	err := _queue_lock(queue)
	if err < 0 {
		return err
	}
	defer _queue_unlock(queue)

	*p_maxsize = queue.items.maxsize
	return 0
}

func _queue_is_full(queue *_queue, p_is_full *int) int {
	err := _queue_lock(queue)
	if err < 0 {
		return err
	}
	defer _queue_unlock(queue)

	*p_is_full = 0
	if queue.items.maxsize > 0 && queue.items.count == queue.items.maxsize {
		*p_is_full = 1
	}
	return 0
}

func _queue_get_count(queue *_queue, p_count *int) int {
	err := _queue_lock(queue)
	if err < 0 {
		return err
	}
	defer _queue_unlock(queue)

	*p_count = queue.items.count
	return 0
}

func _queue_clear_interpreter(queue *_queue, interpid int64, dropped *xidataDropped) {
	err := _queue_lock(queue)
	if err == ERR_QUEUE_NOT_FOUND {
		// The queue is already destroyed, so there's nothing to clear.
		return
	}
	defer _queue_unlock(queue)

	var prev *_queueitem
	next := queue.items.first
	for next != nil {
		item := next
		next = item.next
		remove := 0
		if item.interpid == interpid {
			remove = _queueitem_clear_interpreter(item, dropped)
		}
		if remove != 0 {
			dropped.take(&item.data)
			item.next = nil
			if prev == nil {
				queue.items.first = next
			} else {
				prev.next = next
			}
			queue.items.count -= 1
			// orochi: C leaves last at the item that it frees.
			if queue.items.last == item {
				queue.items.last = prev
			}
		} else {
			prev = item
		}
	}
}

/* external queue references ************************************************/

type _queueref struct {
	next     *_queueref
	qid      int64
	refcount int
	queue    *_queue
}

func _queuerefs_find(first *_queueref, qid int64, pprev **_queueref) *_queueref {
	var prev *_queueref
	ref := first
	for ref != nil {
		if ref.qid == qid {
			break
		}
		prev = ref
		ref = ref.next
	}
	if pprev != nil {
		*pprev = prev
	}
	return ref
}

func _queuerefs_clear(ts *ThreadState, head *_queueref) {
	next := head
	for next != nil {
		ref := next
		next = ref.next

		queue := ref.queue

		_queue_kill_and_wait(queue)
		_queue_free(ts, queue)
	}
}

/* a collection of queues ***************************************************/

type _queues struct {
	mutex   *sync.Mutex
	head    *_queueref
	count   int64
	next_id int64
}

func _queues_init(queues *_queues, mutex *sync.Mutex) {
	*queues = _queues{
		mutex:   mutex,
		head:    nil,
		count:   0,
		next_id: 1,
	}
}

// _queues_fini takes the queues out and returns them, for _queuerefs_clear once
// no mutex is locked.
func _queues_fini(queues *_queues) *_queueref {
	queues.mutex.Lock()
	defer queues.mutex.Unlock()

	head := queues.head
	queues.head = nil
	queues.count = 0
	return head
}

func _queues_next_id(queues *_queues) int64 { // needs lock
	qid := queues.next_id
	if qid < 0 {
		/* overflow */
		return ERR_NO_NEXT_QUEUE_ID
	}
	queues.next_id += 1
	return qid
}

func _queues_lookup(queues *_queues, qid int64, res **_queue) int {
	queues.mutex.Lock()
	defer queues.mutex.Unlock()

	ref := _queuerefs_find(queues.head, qid, nil)
	if ref == nil {
		return ERR_QUEUE_NOT_FOUND
	}
	queue := ref.queue
	_queue_mark_waiter(queue, nil)
	// The caller must unmark it.

	*res = queue
	return 0
}

func _queues_add(queues *_queues, queue *_queue) int64 {
	qid := int64(-1)
	queues.mutex.Lock()
	defer queues.mutex.Unlock()

	// Create a new ref.
	_qid := _queues_next_id(queues)
	if _qid >= 0 {
		ref := &_queueref{
			qid:   _qid,
			queue: queue,
		}

		// Add it to the list.
		// We assume that the queue is a new one (not already in the list).
		ref.next = queues.head
		queues.head = ref
		queues.count += 1

		qid = _qid
	}
	return qid
}

func _queues_remove_ref(queues *_queues, ref, prev *_queueref, p_queue **_queue) {
	if ref == queues.head {
		queues.head = ref.next
	} else {
		prev.next = ref.next
	}
	ref.next = nil
	queues.count -= 1

	*p_queue = ref.queue
	ref.queue = nil
}

func _queues_remove(queues *_queues, qid int64, p_queue **_queue) int {
	queues.mutex.Lock()
	defer queues.mutex.Unlock()

	var prev *_queueref
	ref := _queuerefs_find(queues.head, qid, &prev)
	if ref == nil {
		return ERR_QUEUE_NOT_FOUND
	}

	_queues_remove_ref(queues, ref, prev, p_queue)
	return 0
}

func _queues_incref(queues *_queues, qid int64) int {
	// XXX Track interpreter IDs?
	res := -1
	queues.mutex.Lock()
	defer queues.mutex.Unlock()

	ref := _queuerefs_find(queues.head, qid, nil)
	if ref == nil {
		res = ERR_QUEUE_NOT_FOUND
	} else {
		ref.refcount += 1
		res = 0
	}
	return res
}

func _queues_decref(ts *ThreadState, queues *_queues, qid int64) int {
	queue, res := _queues_decref_lock_held(queues, qid)

	// Destroy if no longer used.
	if queue != nil {
		_queue_kill_and_wait(queue)
		_queue_free(ts, queue)
	}
	return res
}

// _queues_decref_lock_held is the part of _queues_decref under the mutex, which it
// takes. It returns the queue when it is no longer used.
func _queues_decref_lock_held(queues *_queues, qid int64) (queue *_queue, res int) {
	queues.mutex.Lock()
	defer queues.mutex.Unlock()

	var prev *_queueref
	ref := _queuerefs_find(queues.head, qid, &prev)
	if ref == nil {
		return nil, ERR_QUEUE_NOT_FOUND
	}
	if ref.refcount == 0 {
		return nil, ERR_QUEUE_NEVER_BOUND
	}
	ref.refcount -= 1
	if ref.refcount == 0 {
		_queues_remove_ref(queues, ref, prev, &queue)
	}
	return queue, 0
}

type queue_id_and_info struct {
	id       int64
	defaults _queuedefaults
}

func _queues_list_all(queues *_queues, p_count *int64) []queue_id_and_info {
	queues.mutex.Lock()
	ids := make([]queue_id_and_info, queues.count)
	ref := queues.head
	for i := int64(0); ref != nil; ref, i = ref.next, i+1 {
		ids[i].id = ref.qid
		ids[i].defaults = ref.queue.defaults
	}
	*p_count = queues.count

	queues.mutex.Unlock()
	return ids
}

func _queues_clear_interpreter(ts *ThreadState, queues *_queues, interpid int64) {
	var dropped xidataDropped
	with_lock(queues.mutex, func() {
		for ref := queues.head; ref != nil; ref = ref.next {
			_queue_clear_interpreter(ref.queue, interpid, &dropped)
		}
	})
	dropped.release(ts, ts.interp.runtime)
}

/* "high"-level queue-related functions *************************************/

// orochi: a queue can hold the last reference to another queue, that one to the
// next, and so on. What _queue_clear drops waits in dyingQueues for the first
// call.
func _queue_free(ts *ThreadState, queue *_queue) {
	ts.dyingQueues = append(ts.dyingQueues, queue)
	if len(ts.dyingQueues) > 1 {
		return
	}
	defer func() { ts.dyingQueues = nil }()
	for i := 0; i < len(ts.dyingQueues); i++ {
		_queue_clear(ts, ts.dyingQueues[i])
		ts.dyingQueues[i] = nil
	}
}

// Create a new queue.
func queue_create(ts *ThreadState, queues *_queues, maxsize int, defaults _queuedefaults) int64 {
	queue := &_queue{}
	err := _queue_init(queue, maxsize, defaults)
	if err < 0 {
		return int64(err)
	}
	qid := _queues_add(queues, queue)
	if qid < 0 {
		queue.alive = 0
		_queue_clear(ts, queue)
	}
	return qid
}

// Completely destroy the queue.
func queue_destroy(ts *ThreadState, queues *_queues, qid int64) int {
	var queue *_queue
	err := _queues_remove(queues, qid, &queue)
	if err < 0 {
		return err
	}
	_queue_kill_and_wait(queue)
	_queue_free(ts, queue)
	return 0
}

// Push an object onto the queue.
func queue_put(tstate *ThreadState, queues *_queues, qid int64, obj Value, unboundop unboundop_t,
	fallback xidata_fallback_t) int {
	// Look up the queue.
	// orochi: twice, as channel_send does with a channel: the object is
	// converted without the mark of a waiter. The conversion can run Python
	// code, and C hangs when that destroys the queue, or another thread
	// does so meanwhile: queue_destroy waits for the waiters with the GIL.
	var queue *_queue
	err := _queues_lookup(queues, qid, &queue)
	if err != 0 {
		return err
	}
	_queue_unmark_waiter(queue, queues.mutex)

	// Convert the object to cross-interpreter data.
	xidata := _PyXIData_New()
	if _PyObject_GetXIData(tstate, obj, fallback, xidata) != 0 {
		return -1
	}
	err = _queues_lookup(queues, qid, &queue)
	if err != 0 {
		interpqueues_release_xid_data(tstate, xidata, 0)
		return err
	}

	// Add the data to the queue.
	interpid := int64(-1) // _queueitem_init() will set it.
	res := with_queue(queues, queue, func() int {
		return _queue_add(tstate, queue, interpid, xidata, unboundop)
	})
	if res != 0 {
		// We may chain an exception here:
		interpqueues_release_xid_data(tstate, xidata, 0)
		return res
	}

	return 0
}

// Pop the next object off the queue.  Fail if empty.
// XXX Support a "wait" mutex?
func queue_get(ts *ThreadState, queues *_queues, qid int64,
	res *Value, p_unboundop *int) int {
	*res = NULL

	// Look up the queue.
	var queue *_queue
	err := _queues_lookup(queues, qid, &queue)
	if err != 0 {
		return err
	}
	// Past this point we are responsible for releasing the mutex.

	// Pop off the next item from the queue.
	var data *_PyXIData_t
	err = with_queue(queues, queue, func() int {
		return _queue_next(ts, queue, &data, p_unboundop)
	})
	if err != 0 {
		return err
	} else if data == nil {
		return 0
	}

	// Convert the data back to an object.
	obj := _PyXIData_NewObject(ts, data)
	if obj.IsNULL() {
		// It was allocated in queue_put(), so we free it.
		interpqueues_release_xid_data(ts, data, XID_IGNORE_EXC|XID_FREE)
		return -1
	}
	// It was allocated in queue_put(), so we free it.
	release_res := interpqueues_release_xid_data(ts, data, XID_FREE)
	if release_res < 0 {
		// The source interpreter has been destroyed already.
		return -1
	}

	*res = obj
	return 0
}

func queue_get_defaults(queues *_queues, qid int64, p_defaults *_queuedefaults) int {
	var queue *_queue
	err := _queues_lookup(queues, qid, &queue)
	if err != 0 {
		return err
	}
	*p_defaults = queue.defaults
	_queue_unmark_waiter(queue, queues.mutex)
	return 0
}

func queue_get_maxsize(queues *_queues, qid int64, p_maxsize *int) int {
	var queue *_queue
	err := _queues_lookup(queues, qid, &queue)
	if err < 0 {
		return err
	}
	return with_queue(queues, queue, func() int { return _queue_get_maxsize(queue, p_maxsize) })
}

func queue_is_full(queues *_queues, qid int64, p_is_full *int) int {
	var queue *_queue
	err := _queues_lookup(queues, qid, &queue)
	if err < 0 {
		return err
	}
	return with_queue(queues, queue, func() int { return _queue_is_full(queue, p_is_full) })
}

func queue_get_count(queues *_queues, qid int64, p_count *int) int {
	var queue *_queue
	err := _queues_lookup(queues, qid, &queue)
	if err < 0 {
		return err
	}
	return with_queue(queues, queue, func() int { return _queue_get_count(queue, p_count) })
}

/* external Queue objects ***************************************************/

func set_external_queue_type(ts *ThreadState, state *interpqueues_module_state, queue_type *TypeObject) int {
	// Clear the old value if the .py module was reloaded.
	if state.queue_type != nil {
		clear_xid_class(ts, state.queue_type)
		state.queue_type = nil
	}

	// Add and register the new type.
	if ensure_xid_class(ts, queue_type, GETDATA(_queueobj_shared)) < 0 {
		return -1
	}
	state.queue_type = queue_type

	return 0
}

func get_external_queue_type(ts *ThreadState, module Value) *TypeObject {
	var state *interpqueues_module_state
	if PyModule_Check(module) {
		state = interpqueues_get_module_state(ts, module)
	}
	if state == nil {
		// orochi: C takes the state of whatever sys.modules has under the
		// name.
		PyErr_SetString(ts, PyExc_SystemError, "sys.modules['_interpqueues'] is not the _interpqueues module")
		return nil
	}

	cls := state.queue_type
	if cls == nil {
		// Force the module to be loaded, to register the type.
		if ensure_highlevel_module_loaded(ts) < 0 {
			return nil
		}
		cls = state.queue_type
		if cls == nil {
			// orochi: C calls the NULL.
			PyErr_SetString(ts, PyExc_SystemError, "the type of the queues is not registered")
		}
	}
	return cls
}

// XXX Use a new __xid__ protocol instead?

type _queueid_xid struct {
	qid int64
}

func _queueid_xid_new(ts *ThreadState, qid int64) *_queueid_xid {
	queues := _get_global_queues(ts)
	if _queues_incref(queues, qid) < 0 {
		return nil
	}

	data := &_queueid_xid{}
	data.qid = qid
	return data
}

func _queueid_xid_free(ts *ThreadState, data any) {
	qid := data.(*_queueid_xid).qid
	queues := _get_global_queues(ts)
	res := _queues_decref(ts, queues, qid)
	if res == ERR_QUEUE_NOT_FOUND {
		// Already destroyed.
		// XXX Warn?
	}
}

func _queueobj_from_xid(ts *ThreadState, data *_PyXIData_t) Value {
	qid := data.data.(*_queueid_xid).qid
	qidobj := PyLong_FromLongLong(qid)

	mod := interpqueues_get_current_module(ts)
	if mod.IsNULL() {
		mod = PyImport_ImportModule(ts, _interpqueues_MODULE_NAME_STR)
		if mod.IsNULL() {
			return NULL
		}
	}

	cls := get_external_queue_type(ts, mod)
	if cls == nil {
		return NULL
	}
	return PyObject_CallOneArg(ts, typeValue(cls), qidobj)
}

func _queueobj_shared(tstate *ThreadState, queueobj Value, data *_PyXIData_t) int {
	qidobj := PyObject_GetAttrString(tstate, queueobj, "_id")
	if qidobj.IsNULL() {
		return -1
	}
	converted := idarg_int64_converter_data{
		label: "queue ID",
	}
	res := idarg_int64_converter(tstate, qidobj, &converted)
	if res == 0 {
		return -1
	}

	raw := _queueid_xid_new(tstate, converted.id)
	if raw == nil {
		return -1
	}
	_PyXIData_Init(data, tstate.interp, raw, NULL, _queueobj_from_xid)
	data.free = _queueid_xid_free // _PyXIData_SET_FREE
	return 0
}

/* module level code ********************************************************/

/* globals is the process-global state for the module.  It holds all
   the data that we need to share between interpreters, so it cannot
   hold PyObject values. */
// interpqueues_globals is that state of a run (_PyRuntimeState.interpqueues).
type interpqueues_globals struct {
	mutex        sync.Mutex
	module_count int
	queues       _queues
}

func interpqueues_globals_init(g *interpqueues_globals) int {
	g.mutex.Lock()
	defer g.mutex.Unlock()
	g.module_count++
	if g.module_count == 1 {
		// Called for the first time.
		mutex := &sync.Mutex{}
		_queues_init(&g.queues, mutex)
	}
	return 0
}

func interpqueues_globals_fini(ts *ThreadState, g *interpqueues_globals) {
	var head *_queueref
	with_lock(&g.mutex, func() {
		g.module_count--
		if g.module_count == 0 {
			head = _queues_fini(&g.queues)
		}
	})
	_queuerefs_clear(ts, head)
}

// _get_global_queues returns the queues of the run of ts.
func _get_global_queues(ts *ThreadState) *_queues {
	return &ts.interp.runtime.interpqueues.queues
}

func interpqueues_clear_interpreter(ts *ThreadState, data any) {
	interp := data.(*Interpreter)
	g := &interp.runtime.interpqueues
	// orochi: C reads the count without the lock.
	g.mutex.Lock()
	module_count := g.module_count
	g.mutex.Unlock()
	if module_count == 0 {
		return
	}
	interpid := PyInterpreterState_GetID(ts, interp)
	_queues_clear_interpreter(ts, &g.queues, interpid)
}

type qidarg_converter_data = idarg_int64_converter_data

func qidarg_converter(ts *ThreadState, arg Value, ptr any) int {
	data := ptr.(*qidarg_converter_data)
	if data.label == "" {
		data.label = "queue ID"
	}
	return idarg_int64_converter(ts, arg, ptr)
}

var _interpqueues_create_parser = &_PyArg_Parser{keywords: []string{"maxsize", "unboundop", "fallback"}, fname: "create"}

func queuesmod_create(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	// orochi: the parsing of the clinic wrapper of create
	// (METH_FASTCALL|METH_KEYWORDS), of the arguments that the tuple and
	// the dict bring. The reads of the entries of the unpacked arguments
	// are guarded by the count of the passed optional arguments, as in the
	// clinic wrapper.
	var maxsize int
	unboundarg := -1
	fallbackarg := -1

	argsbuf := make([]Value, 3)
	nkwargs := 0
	if kwds != nil {
		nkwargs = PyDict_GET_SIZE(kwds)
	}
	unpacked := _PyArg_UnpackKeywords(ts, args.ObItem, len(args.ObItem), kwds, nil,
		_interpqueues_create_parser, 1, 3, 0, false, argsbuf)
	if unpacked == nil {
		return NULL
	}
	noptargs := len(args.ObItem) + nkwargs - 1
	{
		iobj := _PyNumber_Index(ts, unpacked[0])
		ival := -1
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		maxsize = ival
	}
	if noptargs != 0 {
		if !unpacked[1].IsNULL() {
			unboundarg = PyLong_AsInt(ts, unpacked[1])
			if unboundarg == -1 && PyErr_Occurred(ts) != nil {
				return NULL
			}
			noptargs--
		}
		if noptargs != 0 {
			fallbackarg = PyLong_AsInt(ts, unpacked[2])
			if fallbackarg == -1 && PyErr_Occurred(ts) != nil {
				return NULL
			}
		}
	}
	var defaults _queuedefaults
	if resolve_unboundop(ts, unboundarg, UNBOUND_REPLACE,
		&defaults.unboundop) < 0 {
		return NULL
	}
	if resolve_fallback(ts, fallbackarg, _PyXIDATA_FULL_FALLBACK,
		&defaults.fallback) < 0 {
		return NULL
	}

	queues := _get_global_queues(ts)
	qid := queue_create(ts, queues, maxsize, defaults)
	if qid < 0 {
		handle_queue_error(ts, int(qid), self, qid)
		return NULL
	}

	return PyLong_FromLongLong(qid)
}

const queuesmod_create_doc = "create($module, /, maxsize, unboundop=-1, fallback=-1)\n" +
	"--\n" +
	"\n" +
	"Create a new cross-interpreter queue and return its unique generated ID.\n" +
	"\n" +
	"It is a new reference as though bind() had been called on the queue.\n" +
	"The caller is responsible for calling destroy() for the new queue\n" +
	"before the runtime is finalized."

// queuesmod_qid_arg is the parsing of the clinic wrappers whose only
// argument is a qid.
func queuesmod_qid_arg(ts *ThreadState, args *TupleObject, kwds *DictObject, parser *_PyArg_Parser) (int64, bool) {
	var argsbuf [1]Value
	unpacked := _PyArg_UnpackKeywords(ts, args.ObItem, len(args.ObItem), kwds, nil,
		parser, 1, 1, 0, false, argsbuf[:])
	if unpacked == nil {
		return 0, false
	}
	var qidarg qidarg_converter_data
	if qidarg_converter(ts, unpacked[0], &qidarg) == 0 {
		return 0, false
	}
	return qidarg.id, true
}

var (
	_interpqueues_destroy_parser            = &_PyArg_Parser{keywords: []string{"qid"}, fname: "destroy"}
	_interpqueues_get_parser                = &_PyArg_Parser{keywords: []string{"qid"}, fname: "get"}
	_interpqueues_bind_parser               = &_PyArg_Parser{keywords: []string{"qid"}, fname: "bind"}
	_interpqueues_release_parser            = &_PyArg_Parser{keywords: []string{"qid"}, fname: "release"}
	_interpqueues_get_maxsize_parser        = &_PyArg_Parser{keywords: []string{"qid"}, fname: "get_maxsize"}
	_interpqueues_get_queue_defaults_parser = &_PyArg_Parser{keywords: []string{"qid"}, fname: "get_queue_defaults"}
	_interpqueues_is_full_parser            = &_PyArg_Parser{keywords: []string{"qid"}, fname: "is_full"}
	_interpqueues_get_count_parser          = &_PyArg_Parser{keywords: []string{"qid"}, fname: "get_count"}
)

func queuesmod_destroy(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	qid, ok := queuesmod_qid_arg(ts, args, kwds, _interpqueues_destroy_parser)
	if !ok {
		return NULL
	}

	err := queue_destroy(ts, _get_global_queues(ts), qid)
	if handle_queue_error(ts, err, self, qid) != 0 {
		return NULL
	}
	return Py_None
}

const queuesmod_destroy_doc = "destroy($module, /, qid)\n" +
	"--\n" +
	"\n" +
	"Clear and destroy the queue.\n" +
	"\n" +
	"Afterward attempts to use the queue will behave as though it never\n" +
	"existed."

func queuesmod_list_all(ts *ThreadState, self Value) Value {
	var count int64
	qids := _queues_list_all(_get_global_queues(ts), &count)
	ids := PyList_New(int(count))
	for i := int64(0); i < count; i++ {
		cur := &qids[i]
		item := PyTuple_Pack(PyLong_FromLongLong(cur.id),
			PyLong_FromLong(int64(cur.defaults.unboundop)),
			PyLong_FromLong(int64(cur.defaults.fallback)))
		PyList_SET_ITEM(ids, int(i), item)
	}
	return ids.value()
}

const queuesmod_list_all_doc = "list_all($module, /)\n" +
	"--\n" +
	"\n" +
	"Return the list of ID triples for all queues.\n" +
	"\n" +
	"Each ID triple consists of (ID, default unbound op, default fallback)."

var _interpqueues_put_parser = &_PyArg_Parser{keywords: []string{"qid", "obj", "unboundop", "fallback"}, fname: "put"}

func queuesmod_put(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	// orochi: the parsing of the clinic wrapper of put, as in create.
	var qid int64
	var obj Value
	unboundarg := -1
	fallbackarg := -1

	argsbuf := make([]Value, 4)
	nkwargs := 0
	if kwds != nil {
		nkwargs = PyDict_GET_SIZE(kwds)
	}
	unpacked := _PyArg_UnpackKeywords(ts, args.ObItem, len(args.ObItem), kwds, nil,
		_interpqueues_put_parser, 2, 4, 0, false, argsbuf)
	if unpacked == nil {
		return NULL
	}
	noptargs := len(args.ObItem) + nkwargs - 2
	var qidarg qidarg_converter_data
	if qidarg_converter(ts, unpacked[0], &qidarg) == 0 {
		return NULL
	}
	qid = qidarg.id
	obj = unpacked[1]
	if noptargs != 0 {
		if !unpacked[2].IsNULL() {
			unboundarg = PyLong_AsInt(ts, unpacked[2])
			if unboundarg == -1 && PyErr_Occurred(ts) != nil {
				return NULL
			}
			noptargs--
		}
		if noptargs != 0 {
			fallbackarg = PyLong_AsInt(ts, unpacked[3])
			if fallbackarg == -1 && PyErr_Occurred(ts) != nil {
				return NULL
			}
		}
	}
	defaults := _queuedefaults{-1, -1}
	if unboundarg < 0 || fallbackarg < 0 {
		err := queue_get_defaults(_get_global_queues(ts), qid, &defaults)
		if handle_queue_error(ts, err, self, qid) != 0 {
			return NULL
		}
	}
	var unboundop unboundop_t
	if resolve_unboundop(ts, unboundarg, defaults.unboundop, &unboundop) < 0 {
		return NULL
	}
	var fallback xidata_fallback_t
	if resolve_fallback(ts, fallbackarg, defaults.fallback, &fallback) < 0 {
		return NULL
	}

	/* Queue up the object. */
	err := queue_put(ts, _get_global_queues(ts), qid, obj, unboundop, fallback)
	// This is the only place that raises QueueFull.
	if handle_queue_error(ts, err, self, qid) != 0 {
		return NULL
	}

	return Py_None
}

const queuesmod_put_doc = "put($module, /, qid, obj, unboundop=-1, fallback=-1)\n" +
	"--\n" +
	"\n" +
	"Add the object's data to the queue."

func queuesmod_get(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	qid, ok := queuesmod_qid_arg(ts, args, kwds, _interpqueues_get_parser)
	if !ok {
		return NULL
	}

	var obj Value
	unboundop := 0
	err := queue_get(ts, _get_global_queues(ts), qid, &obj, &unboundop)
	// This is the only place that raises QueueEmpty.
	if handle_queue_error(ts, err, self, qid) != 0 {
		return NULL
	}

	if obj.IsNULL() {
		return PyTuple_Pack(Py_None, PyLong_FromLong(int64(unboundop)))
	}
	return PyTuple_Pack(obj, Py_None)
}

const queuesmod_get_doc = "get($module, /, qid)\n" +
	"--\n" +
	"\n" +
	"Return the (object, unbound op) from the front of the queue.\n" +
	"\n" +
	"If there is nothing to receive then raise QueueEmpty."

func queuesmod_bind(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	qid, ok := queuesmod_qid_arg(ts, args, kwds, _interpqueues_bind_parser)
	if !ok {
		return NULL
	}

	// XXX Check module state if bound already.

	err := _queues_incref(_get_global_queues(ts), qid)
	if handle_queue_error(ts, err, self, qid) != 0 {
		return NULL
	}

	// XXX Update module state.

	return Py_None
}

const queuesmod_bind_doc = "bind($module, /, qid)\n" +
	"--\n" +
	"\n" +
	"Take a reference to the identified queue.\n" +
	"\n" +
	"The queue is not destroyed until there are no references left."

func queuesmod_release(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	// Note that only the current interpreter is affected.
	qid, ok := queuesmod_qid_arg(ts, args, kwds, _interpqueues_release_parser)
	if !ok {
		return NULL
	}

	// XXX Check module state if bound already.
	// XXX Update module state.

	err := _queues_decref(ts, _get_global_queues(ts), qid)
	if handle_queue_error(ts, err, self, qid) != 0 {
		return NULL
	}

	return Py_None
}

const queuesmod_release_doc = "release($module, /, qid)\n" +
	"--\n" +
	"\n" +
	"Release a reference to the queue.\n" +
	"\n" +
	"The queue is destroyed once there are no references left."

func queuesmod_get_maxsize(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	qid, ok := queuesmod_qid_arg(ts, args, kwds, _interpqueues_get_maxsize_parser)
	if !ok {
		return NULL
	}

	maxsize := -1
	err := queue_get_maxsize(_get_global_queues(ts), qid, &maxsize)
	if handle_queue_error(ts, err, self, qid) != 0 {
		return NULL
	}
	return PyLong_FromLongLong(int64(maxsize))
}

const queuesmod_get_maxsize_doc = "get_maxsize($module, /, qid)\n" +
	"--\n" +
	"\n" +
	"Return the maximum number of items in the queue."

func queuesmod_get_queue_defaults(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	qid, ok := queuesmod_qid_arg(ts, args, kwds, _interpqueues_get_queue_defaults_parser)
	if !ok {
		return NULL
	}

	var defaults _queuedefaults
	err := queue_get_defaults(_get_global_queues(ts), qid, &defaults)
	if handle_queue_error(ts, err, self, qid) != 0 {
		return NULL
	}

	return PyTuple_Pack(PyLong_FromLong(int64(defaults.unboundop)),
		PyLong_FromLong(int64(defaults.fallback)))
}

const queuesmod_get_queue_defaults_doc = "get_queue_defaults($module, /, qid)\n" +
	"--\n" +
	"\n" +
	"Return the queue's default values, set when it was created."

func queuesmod_is_full(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	qid, ok := queuesmod_qid_arg(ts, args, kwds, _interpqueues_is_full_parser)
	if !ok {
		return NULL
	}

	is_full := 0
	err := queue_is_full(_get_global_queues(ts), qid, &is_full)
	if handle_queue_error(ts, err, self, qid) != 0 {
		return NULL
	}
	if is_full != 0 {
		return Py_True
	}
	return Py_False
}

const queuesmod_is_full_doc = "is_full($module, /, qid)\n" +
	"--\n" +
	"\n" +
	"Return true if the queue has a maxsize and has reached it."

func queuesmod_get_count(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	qid, ok := queuesmod_qid_arg(ts, args, kwds, _interpqueues_get_count_parser)
	if !ok {
		return NULL
	}

	count := -1
	err := queue_get_count(_get_global_queues(ts), qid, &count)
	if handle_queue_error(ts, err, self, qid) != 0 {
		return NULL
	}
	return PyLong_FromSsize_t(count)
}

const queuesmod_get_count_doc = "get_count($module, /, qid)\n" +
	"--\n" +
	"\n" +
	"Return the number of items in the queue."

const queuesmod__register_heap_types_doc = "_register_heap_types($module, /, queuetype, emptyerror, fullerror)\n" +
	"--\n" +
	"\n" +
	"Return the number of items in the queue."

var _interpqueues__register_heap_types_parser = &_PyArg_Parser{keywords: []string{"queuetype", "emptyerror", "fullerror"}, fname: "_register_heap_types"}

func queuesmod__register_heap_types(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	// orochi: the parsing of the clinic wrapper of _register_heap_types,
	// as in create.
	argsbuf := make([]Value, 3)
	unpacked := _PyArg_UnpackKeywords(ts, args.ObItem, len(args.ObItem), kwds, nil,
		_interpqueues__register_heap_types_parser, 3, 3, 0, false, argsbuf)
	if unpacked == nil {
		return NULL
	}
	if !PyObject_TypeCheck(unpacked[0], &PyType_Type) {
		_PyArg_BadArgument(ts, "_register_heap_types", "argument 'queuetype'", PyType_Type.TpName, unpacked[0])
		return NULL
	}
	queuetype := unpacked[0]
	emptyerror := unpacked[1]
	fullerror := unpacked[2]
	if !PyExceptionClass_Check(emptyerror) {
		PyErr_SetString(ts, PyExc_TypeError,
			"expected an exception type for 'emptyerror'")
		return NULL
	}
	if !PyExceptionClass_Check(fullerror) {
		PyErr_SetString(ts, PyExc_TypeError,
			"expected an exception type for 'fullerror'")
		return NULL
	}

	state := interpqueues_get_module_state(ts, self)

	if set_external_queue_type(ts, state, asType(queuetype)) < 0 {
		return NULL
	}
	if set_external_exc_types(state, emptyerror, fullerror) < 0 {
		return NULL
	}

	return Py_None
}

var interpqueues_module_functions = []PyMethodDef{
	{MlName: "create", MlMeth: methVarargsKw(queuesmod_create),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: queuesmod_create_doc},
	{MlName: "destroy", MlMeth: methVarargsKw(queuesmod_destroy),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: queuesmod_destroy_doc},
	{MlName: "list_all", MlMeth: methNoargs(queuesmod_list_all),
		MlFlags: METH_NOARGS, MlDoc: queuesmod_list_all_doc},
	{MlName: "put", MlMeth: methVarargsKw(queuesmod_put),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: queuesmod_put_doc},
	{MlName: "get", MlMeth: methVarargsKw(queuesmod_get),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: queuesmod_get_doc},
	{MlName: "bind", MlMeth: methVarargsKw(queuesmod_bind),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: queuesmod_bind_doc},
	{MlName: "release", MlMeth: methVarargsKw(queuesmod_release),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: queuesmod_release_doc},
	{MlName: "get_maxsize", MlMeth: methVarargsKw(queuesmod_get_maxsize),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: queuesmod_get_maxsize_doc},
	{MlName: "get_queue_defaults", MlMeth: methVarargsKw(queuesmod_get_queue_defaults),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: queuesmod_get_queue_defaults_doc},
	{MlName: "is_full", MlMeth: methVarargsKw(queuesmod_is_full),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: queuesmod_is_full_doc},
	{MlName: "get_count", MlMeth: methVarargsKw(queuesmod_get_count),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: queuesmod_get_count_doc},
	{MlName: "_register_heap_types", MlMeth: methVarargsKw(queuesmod__register_heap_types),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: queuesmod__register_heap_types_doc},
}

/* initialization function */

const interpqueues_module_doc = "This module provides primitive operations to manage Python interpreters.\n" +
	"The 'interpreters' module provides a more convenient interface."

func interpqueues_module_exec(ts *ThreadState, mod Value) int {
	PyModule_SetState(mod, &interpqueues_module_state{})

	g := &ts.interp.runtime.interpqueues
	err := interpqueues_globals_init(g)
	if handle_queue_error(ts, err, mod, -1) != 0 {
		return -1
	}

	/* Add exception types */
	if add_QueueError(ts, mod) < 0 {
		interpqueues_globals_fini(ts, g)
		return -1
	}

	/* Make sure queues drop objects owned by this interpreter. */
	interp := _get_current_interp(ts)
	PyUnstable_AtExit(ts, interp, interpqueues_clear_interpreter, interp)

	return 0
}

var interpqueues_moduledef = PyModuleDef{
	MName:    _interpqueues_MODULE_NAME_STR,
	MDoc:     interpqueues_module_doc,
	MMethods: interpqueues_module_functions,
	MExec:    interpqueues_module_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__interpqueues makes the _interpqueues module.
func PyInit__interpqueues(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &interpqueues_moduledef)
}

func init() {
	PyImport_AppendInittab(_interpqueues_MODULE_NAME_STR, PyInit__interpqueues)
}
