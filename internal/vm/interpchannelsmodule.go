// The _interpchannels module: Modules/_interpchannelsmodule.c of CPython
// 3.15.3, the channels that pass objects between interpreters.
//
// orochi: how this differs from C:
//   - The process-global state of the module (_globals) is the run's
//     (_PyRuntimeState.interpchannels): a run is CPython's process.
//   - There is no current thread state: the functions take the caller's
//     (ts); the low-level atexit callback (clear_interpreter) gets the
//     thread state that finalizes the interpreter.
//   - channelid_dealloc runs as a Go cleanup (runtime.AddCleanup) once
//     Go's collector finds a ChannelID unreachable, so a channel without
//     an ID object goes later than in C. It has no thread state (ts is
//     nil in the functions that it calls).
//   - channel_send converts the object before it takes the locks. C holds
//     the lock of the channels meanwhile, though the conversion may run
//     Python code (that of pickle) and switch to another thread, which
//     then waits for that lock with the GIL held.
//   - The locks that only protect data (PyThread_type_lock, PyMutex) are
//     sync.Mutex values, which block as C's WAIT_LOCK does. The lock that
//     a sender waits for is a PyMutex, waited for as C's
//     PyThread_acquire_lock_timed_with_retries does.
//   - Memory: GLOBAL_MALLOC, PyMem_NEW and their frees are Go allocations.
//     The ID of an item is its address in C, and its pointer here.
//   - There is no m_free: a module never ends its part of the run's state
//     (_globals_fini runs only when module_exec fails), which lives as long
//     as the run. The GC functions (module_traverse, module_clear)
//     disappear, with the clearing of the module state.
//   - The static names that each of the three modules of
//     _interpreters_common.h defines have the prefix interpchannels_ here.

package vm

import (
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"
	"weak"
)

const _interpchannels_MODULE_NAME_STR = "_interpchannels"

// interpchannels_release_xid_data is _release_xid_data. rt is the run,
// and ts may be nil (see the header).
func interpchannels_release_xid_data(ts *ThreadState, rt *_PyRuntimeState, data *_PyXIData_t, flags int) int {
	if ts != nil {
		return interpqueues_release_xid_data(ts, data, flags)
	}
	if (data.data == nil || data.free == nil) && data.obj.IsNULL() {
		// Nothing to release!
		return 0
	}
	var interp *Interpreter
	with_head_lock(rt, func() {
		interp = interp_look_up_id(nil, rt, data.interpid)
	})
	if interp == nil {
		/* The owning interpreter is already destroyed. */
		return -1
	}
	return _Py_CallInInterpreterAndRawFree(nil, interp, _call_clear_xidata, data)
}

func interpchannels_get_current_module(ts *ThreadState) Value {
	return PyImport_GetModule(ts, PyUnicode_FromString(_interpchannels_MODULE_NAME_STR))
}

func interpchannels_add_new_exception(ts *ThreadState, mod Value, name string, base Value) Value {
	exctype := PyErr_NewException(ts, _interpchannels_MODULE_NAME_STR+"."+name, base, nil)
	if exctype.IsNULL() {
		return NULL
	}
	if PyModule_AddType(ts, mod, asType(exctype)) < 0 {
		return NULL
	}
	return exctype
}

func wait_for_lock(ts *ThreadState, mutex *PyMutex, timeout PyTime_t) int {
	// PyThread_acquire_lock_timed_with_retries
	res := _PyMutex_LockTimed(ts, mutex, timeout, _PY_LOCK_HANDLE_SIGNALS|_PY_LOCK_DETACH)
	if res == PY_LOCK_INTR {
		/* KeyboardInterrupt, etc. */
		return -1
	} else if res == PY_LOCK_FAILURE {
		PyErr_SetString(ts, PyExc_TimeoutError, "timed out")
		return -1
	}
	PyMutex_Unlock(mutex)
	return 0
}

func interpchannels_ensure_highlevel_module_loaded(ts *ThreadState) int {
	highlevel := PyImport_ImportModule(ts, "concurrent.interpreters._channels")
	if highlevel.IsNULL() {
		PyErr_Clear(ts)
		highlevel = PyImport_ImportModule(ts, "test.support.channels")
		if highlevel.IsNULL() {
			return -1
		}
	}
	return 0
}

/* module state *************************************************************/

type interpchannels_module_state struct {
	/* Added at runtime by interpreters module. */
	send_channel_type *TypeObject
	recv_channel_type *TypeObject

	/* heap types */
	ChannelInfoType *TypeObject
	ChannelIDType   *TypeObject

	/* exceptions */
	ChannelError         Value
	ChannelNotFoundError Value
	ChannelClosedError   Value
	ChannelEmptyError    Value
	ChannelNotEmptyError Value
}

func interpchannels_get_module_state(ts *ThreadState, mod Value) *interpchannels_module_state {
	state, _ := PyModule_GetState(ts, mod).(*interpchannels_module_state)
	return state
}

// interpchannels_imported_module returns the module, imported if need be.
// orochi: C takes the state of whatever sys.modules has under the name;
// something else than the module raises SystemError here.
func interpchannels_imported_module(ts *ThreadState) (Value, *interpchannels_module_state) {
	mod := PyImport_ImportModule(ts, _interpchannels_MODULE_NAME_STR)
	if mod.IsNULL() {
		return NULL, nil
	}
	if PyModule_Check(mod) {
		if state := interpchannels_get_module_state(ts, mod); state != nil {
			return mod, state
		}
	}
	if PyErr_Occurred(ts) == nil {
		PyErr_SetString(ts, PyExc_SystemError, "sys.modules['_interpchannels'] is not the _interpchannels module")
	}
	return NULL, nil
}

func interpchannels_get_current_module_state(ts *ThreadState) *interpchannels_module_state {
	_, state := interpchannels_imported_module(ts)
	return state
}

func interpchannels_clear_xid_types(ts *ThreadState, state *interpchannels_module_state) {
	/* external types */
	if state.send_channel_type != nil {
		clear_xid_class(ts, state.send_channel_type)
		state.send_channel_type = nil
	}
	if state.recv_channel_type != nil {
		clear_xid_class(ts, state.recv_channel_type)
		state.recv_channel_type = nil
	}

	/* heap types */
	if state.ChannelIDType != nil {
		clear_xid_class(ts, state.ChannelIDType)
		state.ChannelIDType = nil
	}
}

/* channel-specific code ****************************************************/

const (
	CHANNEL_SEND = 1
	CHANNEL_BOTH = 0
	CHANNEL_RECV = -1
)

/* channel errors */

const (
	ERR_CHANNEL_NOT_FOUND      = -2
	ERR_CHANNEL_CLOSED         = -3
	ERR_CHANNEL_INTERP_CLOSED  = -4
	ERR_CHANNEL_EMPTY          = -5
	ERR_CHANNEL_NOT_EMPTY      = -6
	ERR_CHANNEL_MUTEX_INIT     = -7 // currently unused
	ERR_CHANNELS_MUTEX_INIT    = -8
	ERR_NO_NEXT_CHANNEL_ID     = -9
	ERR_CHANNEL_CLOSED_WAITING = -10
)

func interpchannels_exceptions_init(ts *ThreadState, mod Value) int {
	state := interpchannels_get_module_state(ts, mod)

	add := func(field *Value, name string, base Value) bool {
		*field = interpchannels_add_new_exception(ts, mod, name, base)
		return !field.IsNULL()
	}

	// A channel-related operation failed.
	if !add(&state.ChannelError, "ChannelError", typeValue(PyExc_RuntimeError)) ||
		// An operation tried to use a channel that doesn't exist.
		!add(&state.ChannelNotFoundError, "ChannelNotFoundError", state.ChannelError) ||
		// An operation tried to use a closed channel.
		!add(&state.ChannelClosedError, "ChannelClosedError", state.ChannelError) ||
		// An operation tried to pop from an empty channel.
		!add(&state.ChannelEmptyError, "ChannelEmptyError", state.ChannelError) ||
		// An operation tried to close a non-empty channel.
		!add(&state.ChannelNotEmptyError, "ChannelNotEmptyError", state.ChannelError) {
		return -1
	}
	return 0
}

func handle_channel_error(ts *ThreadState, err int, mod Value, cid int64) int {
	if err == 0 {
		return 0
	}
	state := interpchannels_get_module_state(ts, mod)
	switch err {
	case ERR_CHANNEL_NOT_FOUND:
		PyErr_Format(ts, asType(state.ChannelNotFoundError),
			"channel %lld not found", cid)
	case ERR_CHANNEL_CLOSED:
		PyErr_Format(ts, asType(state.ChannelClosedError),
			"channel %lld is closed", cid)
	case ERR_CHANNEL_CLOSED_WAITING:
		PyErr_Format(ts, asType(state.ChannelClosedError),
			"channel %lld has closed", cid)
	case ERR_CHANNEL_INTERP_CLOSED:
		PyErr_Format(ts, asType(state.ChannelClosedError),
			"channel %lld is already closed", cid)
	case ERR_CHANNEL_EMPTY:
		PyErr_Format(ts, asType(state.ChannelEmptyError),
			"channel %lld is empty", cid)
	case ERR_CHANNEL_NOT_EMPTY:
		PyErr_Format(ts, asType(state.ChannelNotEmptyError),
			"channel %lld may not be closed "+
				"if not empty (try force=True)",
			cid)
	case ERR_CHANNELS_MUTEX_INIT:
		PyErr_SetString(ts, asType(state.ChannelError),
			"can't initialize mutex for channel management")
	case ERR_NO_NEXT_CHANNEL_ID:
		PyErr_SetString(ts, asType(state.ChannelError),
			"failed to get a channel ID")
	}
	return 1
}

/* the channel queue */

type _channelitem_id_t = *_channelitem

const (
	WAITING_NO_STATUS = 0
	WAITING_ACQUIRED  = 1
	WAITING_RELEASING = 2
	WAITING_RELEASED  = 3
)

type _waiting_t struct {
	mutex PyMutex
	// status is atomic: the threads of the sender and the receiver use it
	// without a common lock.
	status   atomic.Int32
	received int
	itemid   _channelitem_id_t
}

func _waiting_get_itemid(waiting *_waiting_t) _channelitem_id_t {
	return waiting.itemid
}

func _waiting_acquire(waiting *_waiting_t) {
	_PyMutex_LockTimed(nil, &waiting.mutex, 0, _Py_LOCK_DONT_DETACH) // NOWAIT_LOCK
	waiting.status.Store(WAITING_ACQUIRED)
}

func _waiting_release(waiting *_waiting_t, received int) {
	waiting.status.Store(WAITING_RELEASING)
	if waiting.received != received {
		waiting.received = received
	}
	waiting.status.Store(WAITING_RELEASED)
	PyMutex_Unlock(&waiting.mutex)
}

func _waiting_finish_releasing(waiting *_waiting_t) {
	for waiting.status.Load() == WAITING_RELEASING {
		runtime.Gosched()
	}
}

type _channelitem struct {
	/* The interpreter that added the item to the queue.
	   The actual bound interpid is found in item->data.
	   This is necessary because item->data might be NULL,
	   meaning the interpreter has been destroyed. */
	interpid  int64
	data      *_PyXIData_t
	waiting   *_waiting_t
	unboundop unboundop_t
	next      *_channelitem
}

func _channelitem_ID(item *_channelitem) _channelitem_id_t {
	return item
}

func _channelitem_init(ts *ThreadState, item *_channelitem,
	interpid int64, data *_PyXIData_t,
	waiting *_waiting_t, unboundop unboundop_t) {
	if interpid < 0 {
		interpid = _get_interpid(ts, data)
	}
	*item = _channelitem{
		interpid:  interpid,
		data:      data,
		waiting:   waiting,
		unboundop: unboundop,
	}
	if waiting != nil {
		waiting.itemid = _channelitem_ID(item)
	}
}

func _channelitem_clear_data(ts *ThreadState, rt *_PyRuntimeState, item *_channelitem, removed bool) {
	if item.data != nil {
		// It was allocated in channel_send().
		interpchannels_release_xid_data(ts, rt, item.data, XID_IGNORE_EXC|XID_FREE)
		item.data = nil
	}

	if item.waiting != nil && removed {
		if item.waiting.status.Load() == WAITING_ACQUIRED {
			_waiting_release(item.waiting, 0)
		}
		item.waiting = nil
	}
}

func _channelitem_clear(ts *ThreadState, rt *_PyRuntimeState, item *_channelitem) {
	item.next = nil
	_channelitem_clear_data(ts, rt, item, true)
}

func _channelitem_new(ts *ThreadState, interpid int64, data *_PyXIData_t,
	waiting *_waiting_t, unboundop unboundop_t) *_channelitem {
	item := &_channelitem{}
	_channelitem_init(ts, item, interpid, data, waiting, unboundop)
	return item
}

func _channelitem_free(ts *ThreadState, rt *_PyRuntimeState, item *_channelitem) {
	_channelitem_clear(ts, rt, item)
}

func _channelitem_free_all(ts *ThreadState, rt *_PyRuntimeState, item *_channelitem) {
	for item != nil {
		last := item
		item = item.next
		_channelitem_free(ts, rt, last)
	}
}

func _channelitem_popped(ts *ThreadState, item *_channelitem,
	p_data **_PyXIData_t, p_waiting **_waiting_t,
	p_unboundop *unboundop_t) {
	*p_data = item.data
	*p_waiting = item.waiting
	*p_unboundop = item.unboundop
	// We clear them here, so they won't be released in _channelitem_clear().
	item.data = nil
	item.waiting = nil
	_channelitem_free(ts, ts.interp.runtime, item)
}

func _channelitem_clear_interpreter(ts *ThreadState, item *_channelitem) bool {
	if item.data == nil {
		// Its interpreter was already cleared (or it was never bound).
		// For UNBOUND_REMOVE it should have been freed at that time.
		return false
	}

	switch item.unboundop {
	case UNBOUND_REMOVE:
		// The caller must free/clear it.
		return true
	case UNBOUND_ERROR, UNBOUND_REPLACE:
		// We won't need the cross-interpreter data later
		// so we completely throw it away.
		_channelitem_clear_data(ts, ts.interp.runtime, item, false)
		return false
	default:
		Py_FatalError("not reachable")
		return false
	}
}

type _channelqueue struct {
	count int64
	first *_channelitem
	last  *_channelitem
}

func _channelqueue_new() *_channelqueue {
	return &_channelqueue{}
}

func _channelqueue_clear(ts *ThreadState, rt *_PyRuntimeState, queue *_channelqueue) {
	_channelitem_free_all(ts, rt, queue.first)
	queue.count = 0
	queue.first = nil
	queue.last = nil
}

func _channelqueue_free(ts *ThreadState, rt *_PyRuntimeState, queue *_channelqueue) {
	_channelqueue_clear(ts, rt, queue)
}

func _channelqueue_put(ts *ThreadState, queue *_channelqueue,
	interpid int64, data *_PyXIData_t,
	waiting *_waiting_t, unboundop unboundop_t) int {
	item := _channelitem_new(ts, interpid, data, waiting, unboundop)

	queue.count += 1
	if queue.first == nil {
		queue.first = item
	} else {
		queue.last.next = item
	}
	queue.last = item

	if waiting != nil {
		_waiting_acquire(waiting)
	}

	return 0
}

func _channelqueue_get(ts *ThreadState, queue *_channelqueue,
	p_data **_PyXIData_t, p_waiting **_waiting_t,
	p_unboundop *unboundop_t) int {
	item := queue.first
	if item == nil {
		return ERR_CHANNEL_EMPTY
	}
	queue.first = item.next
	if queue.last == item {
		queue.last = nil
	}
	queue.count -= 1

	_channelitem_popped(ts, item, p_data, p_waiting, p_unboundop)
	return 0
}

func _channelqueue_find(queue *_channelqueue, itemid _channelitem_id_t,
	p_item, p_prev **_channelitem) bool {
	var prev, item *_channelitem
	if queue.first != nil {
		if _channelitem_ID(queue.first) == itemid {
			item = queue.first
		} else {
			prev = queue.first
			for prev.next != nil {
				if _channelitem_ID(prev.next) == itemid {
					item = prev.next
					break
				}
				prev = prev.next
			}
			if item == nil {
				prev = nil
			}
		}
	}
	*p_item = item
	*p_prev = prev
	return item != nil
}

func _channelqueue_remove(ts *ThreadState, queue *_channelqueue, itemid _channelitem_id_t,
	p_data **_PyXIData_t, p_waiting **_waiting_t) {
	var prev, item *_channelitem
	found := _channelqueue_find(queue, itemid, &item, &prev)
	if !found {
		return
	}

	if prev == nil {
		queue.first = item.next
	} else {
		prev.next = item.next
	}
	item.next = nil

	if queue.last == item {
		queue.last = prev
	}
	queue.count -= 1

	var unboundop unboundop_t
	_channelitem_popped(ts, item, p_data, p_waiting, &unboundop)
}

func _channelqueue_clear_interpreter(ts *ThreadState, queue *_channelqueue, interpid int64) {
	var prev *_channelitem
	next := queue.first
	for next != nil {
		item := next
		next = item.next
		remove := false
		if item.interpid == interpid {
			remove = _channelitem_clear_interpreter(ts, item)
		}
		if remove {
			_channelitem_free(ts, ts.interp.runtime, item)
			if prev == nil {
				queue.first = next
			} else {
				prev.next = next
			}
			queue.count -= 1
		} else {
			prev = item
		}
	}
	// orochi: C leaves queue->last at an item that it has freed.
	queue.last = prev
}

/* channel-interpreter associations */

type _channelend struct {
	next     *_channelend
	interpid int64
	open     bool
}

func _channelend_new(interpid int64) *_channelend {
	return &_channelend{
		interpid: interpid,
		open:     true,
	}
}

func _channelend_find(first *_channelend, interpid int64, pprev **_channelend) *_channelend {
	var prev *_channelend
	end := first
	for end != nil {
		if end.interpid == interpid {
			break
		}
		prev = end
		end = end.next
	}
	if pprev != nil {
		*pprev = prev
	}
	return end
}

type _channelends struct {
	// Note that the list entries are never removed for interpreter
	// for which the channel is closed.  This should not be a problem in
	// practice.  Also, a channel isn't automatically closed when an
	// interpreter is destroyed.
	numsendopen int64
	numrecvopen int64
	send        *_channelend
	recv        *_channelend
}

func _channelends_new() *_channelends {
	return &_channelends{}
}

func _channelends_clear(ends *_channelends) {
	ends.send = nil
	ends.numsendopen = 0

	ends.recv = nil
	ends.numrecvopen = 0
}

func _channelends_free(ends *_channelends) {
	_channelends_clear(ends)
}

func _channelends_add(ends *_channelends, prev *_channelend, interpid int64,
	send bool) *_channelend {
	end := _channelend_new(interpid)

	if prev == nil {
		if send {
			ends.send = end
		} else {
			ends.recv = end
		}
	} else {
		prev.next = end
	}
	if send {
		ends.numsendopen += 1
	} else {
		ends.numrecvopen += 1
	}
	return end
}

func _channelends_associate(ends *_channelends, interpid int64, send bool) int {
	var prev *_channelend
	first := ends.recv
	if send {
		first = ends.send
	}
	end := _channelend_find(first, interpid, &prev)
	if end != nil {
		if !end.open {
			return ERR_CHANNEL_CLOSED
		}
		// already associated
		return 0
	}
	_channelends_add(ends, prev, interpid, send)
	return 0
}

func _channelends_is_open(ends *_channelends) bool {
	if ends.numsendopen != 0 || ends.numrecvopen != 0 {
		// At least one interpreter is still associated with the channel
		// (and hasn't been released).
		return true
	}
	// XXX This is wrong if an end can ever be removed.
	if ends.send == nil && ends.recv == nil {
		// The channel has never had any interpreters associated with it.
		return true
	}
	return false
}

func _channelends_release_end(ends *_channelends, end *_channelend, send bool) {
	end.open = false
	if send {
		ends.numsendopen -= 1
	} else {
		ends.numrecvopen -= 1
	}
}

func _channelends_release_interpreter(ends *_channelends, interpid int64, which int) int {
	var prev, end *_channelend
	if which >= 0 { // send/both
		end = _channelend_find(ends.send, interpid, &prev)
		if end == nil {
			// never associated so add it
			end = _channelends_add(ends, prev, interpid, true)
		}
		_channelends_release_end(ends, end, true)
	}
	if which <= 0 { // recv/both
		end = _channelend_find(ends.recv, interpid, &prev)
		if end == nil {
			// never associated so add it
			end = _channelends_add(ends, prev, interpid, false)
		}
		_channelends_release_end(ends, end, false)
	}
	return 0
}

func _channelends_release_all(ends *_channelends, which int, force bool) {
	// XXX Handle the ends.
	// XXX Handle force is True.

	// Ensure all the "send"-associated interpreters are closed.
	for end := ends.send; end != nil; end = end.next {
		_channelends_release_end(ends, end, true)
	}

	// Ensure all the "recv"-associated interpreters are closed.
	for end := ends.recv; end != nil; end = end.next {
		_channelends_release_end(ends, end, false)
	}
}

func _channelends_clear_interpreter(ends *_channelends, interpid int64) {
	// XXX Actually remove the entries?
	end := _channelend_find(ends.send, interpid, nil)
	if end != nil {
		_channelends_release_end(ends, end, true)
	}
	end = _channelend_find(ends.recv, interpid, nil)
	if end != nil {
		_channelends_release_end(ends, end, false)
	}
}

/* each channel's state */

type _channeldefaults struct {
	unboundop unboundop_t
	fallback  xidata_fallback_t
}

type _channel_state struct {
	mutex    sync.Mutex
	queue    *_channelqueue
	ends     *_channelends
	defaults _channeldefaults
	open     bool
	closing  *_channel_closing
}

func _channel_new(defaults _channeldefaults) *_channel_state {
	return &_channel_state{
		queue:    _channelqueue_new(),
		ends:     _channelends_new(),
		defaults: defaults,
		open:     true,
	}
}

func _channel_free(ts *ThreadState, rt *_PyRuntimeState, chan_ *_channel_state) {
	_channel_clear_closing(chan_)
	chan_.mutex.Lock()
	_channelqueue_free(ts, rt, chan_.queue)
	_channelends_free(chan_.ends)
	chan_.mutex.Unlock()
}

func _channel_add(ts *ThreadState, chan_ *_channel_state, interpid int64,
	data *_PyXIData_t, waiting *_waiting_t, unboundop unboundop_t) int {
	chan_.mutex.Lock()
	defer chan_.mutex.Unlock()

	if !chan_.open {
		return ERR_CHANNEL_CLOSED
	}
	if _channelends_associate(chan_.ends, interpid, true) != 0 {
		return ERR_CHANNEL_INTERP_CLOSED
	}

	return _channelqueue_put(ts, chan_.queue, interpid, data, waiting, unboundop)
	// Any errors past this point must cause a _waiting_release() call.
}

func _channel_next(ts *ThreadState, chan_ *_channel_state, interpid int64,
	p_data **_PyXIData_t, p_waiting **_waiting_t, p_unboundop *unboundop_t) int {
	err := 0
	chan_.mutex.Lock()

	if !chan_.open {
		err = ERR_CHANNEL_CLOSED
	} else if _channelends_associate(chan_.ends, interpid, false) != 0 {
		err = ERR_CHANNEL_INTERP_CLOSED
	} else {
		empty := _channelqueue_get(ts, chan_.queue, p_data, p_waiting, p_unboundop)
		if empty != 0 {
			if chan_.closing != nil {
				chan_.open = false
			}
			err = ERR_CHANNEL_EMPTY
		}
	}

	chan_.mutex.Unlock()
	if chan_.queue.count == 0 {
		_channel_finish_closing(ts, chan_)
	}
	return err
}

func _channel_remove(ts *ThreadState, chan_ *_channel_state, itemid _channelitem_id_t) {
	var data *_PyXIData_t
	var waiting *_waiting_t

	chan_.mutex.Lock()
	_channelqueue_remove(ts, chan_.queue, itemid, &data, &waiting)
	chan_.mutex.Unlock()

	// orochi: C releases the NULL data of an item that is gone.
	if data != nil {
		interpchannels_release_xid_data(ts, ts.interp.runtime, data, XID_IGNORE_EXC|XID_FREE)
	}
	if waiting != nil {
		_waiting_release(waiting, 0)
	}

	if chan_.queue.count == 0 {
		_channel_finish_closing(ts, chan_)
	}
}

func _channel_release_interpreter(chan_ *_channel_state, interpid int64, end int) int {
	chan_.mutex.Lock()
	defer chan_.mutex.Unlock()

	if !chan_.open {
		return ERR_CHANNEL_CLOSED
	}

	if _channelends_release_interpreter(chan_.ends, interpid, end) != 0 {
		return -1
	}
	chan_.open = _channelends_is_open(chan_.ends)
	// XXX Clear the queue if not empty?
	// XXX Activate the "closing" mechanism?

	return 0
}

func _channel_release_all(chan_ *_channel_state, end int, force bool) int {
	chan_.mutex.Lock()
	defer chan_.mutex.Unlock()

	if !chan_.open {
		return ERR_CHANNEL_CLOSED
	}

	if !force && chan_.queue.count > 0 {
		return ERR_CHANNEL_NOT_EMPTY
	}
	// XXX Clear the queue?

	chan_.open = false

	// We *could* also just leave these in place, since we've marked
	// the channel as closed already.
	_channelends_release_all(chan_.ends, end, force)

	return 0
}

func _channel_clear_interpreter(ts *ThreadState, chan_ *_channel_state, interpid int64) {
	chan_.mutex.Lock()

	_channelqueue_clear_interpreter(ts, chan_.queue, interpid)
	_channelends_clear_interpreter(chan_.ends, interpid)
	chan_.open = _channelends_is_open(chan_.ends)

	chan_.mutex.Unlock()
}

/* the set of channels */

type _channelref struct {
	cid   int64
	chan_ *_channel_state
	next  *_channelref
	// The number of ChannelID objects referring to this channel.
	objcount int
}

func _channelref_new(cid int64, chan_ *_channel_state) *_channelref {
	return &_channelref{cid: cid, chan_: chan_}
}

func _channelref_free(ref *_channelref) {
	if ref.chan_ != nil {
		_channel_clear_closing(ref.chan_)
	}
}

func _channelref_find(first *_channelref, cid int64, pprev **_channelref) *_channelref {
	var prev *_channelref
	ref := first
	for ref != nil {
		if ref.cid == cid {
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

type _channels struct {
	mutex   sync.Mutex
	head    *_channelref
	numopen int64
	next_id int64
}

func _channels_init(channels *_channels) {
	channels.head = nil
	channels.numopen = 0
	channels.next_id = 0
}

func _channels_fini(channels *_channels) {
	channels.mutex.Lock()
	_channels_init(channels)
	channels.mutex.Unlock()
}

func _channels_next_id(channels *_channels) int64 { // needs lock
	cid := channels.next_id
	if cid < 0 {
		/* overflow */
		return -1
	}
	channels.next_id += 1
	return cid
}

// _channels_lookup finds the channel cid. With locked, the caller must
// unlock the mutex of channels after a success.
func _channels_lookup(channels *_channels, cid int64, locked bool, res **_channel_state) int {
	err := 0
	*res = nil
	channels.mutex.Lock()

	ref := _channelref_find(channels.head, cid, nil)
	if ref == nil {
		err = ERR_CHANNEL_NOT_FOUND
	} else if ref.chan_ == nil || !ref.chan_.open {
		err = ERR_CHANNEL_CLOSED
	} else {
		*res = ref.chan_
	}

	if err != 0 || !locked {
		channels.mutex.Unlock()
	}
	return err
}

func _channels_add(channels *_channels, chan_ *_channel_state) int64 {
	channels.mutex.Lock()
	defer channels.mutex.Unlock()

	// Create a new ref.
	cid := _channels_next_id(channels)
	if cid < 0 {
		return ERR_NO_NEXT_CHANNEL_ID
	}
	ref := _channelref_new(cid, chan_)

	// Add it to the list.
	// We assume that the channel is a new one (not already in the list).
	ref.next = channels.head
	channels.head = ref
	channels.numopen += 1

	return cid
}

func _channels_close(ts *ThreadState, channels *_channels, cid int64,
	end int, force bool) int {
	channels.mutex.Lock()
	defer channels.mutex.Unlock()

	ref := _channelref_find(channels.head, cid, nil)
	if ref == nil {
		return ERR_CHANNEL_NOT_FOUND
	}

	if ref.chan_ == nil {
		return ERR_CHANNEL_CLOSED
	} else if !force && end == CHANNEL_SEND && ref.chan_.closing != nil {
		return ERR_CHANNEL_CLOSED
	}
	err := _channel_release_all(ref.chan_, end, force)
	if err != 0 {
		if end == CHANNEL_SEND && err == ERR_CHANNEL_NOT_EMPTY {
			if ref.chan_.closing != nil {
				return ERR_CHANNEL_CLOSED
			}
			// Mark the channel as closing and return.  The channel
			// will be cleaned up in _channel_next().
			PyErr_Clear(ts)
			return _channel_set_closing(ref)
		}
		return err
	}
	_channel_free(ts, ts.interp.runtime, ref.chan_)
	ref.chan_ = nil
	return 0
}

func _channels_remove_ref(channels *_channels, ref, prev *_channelref,
	pchan **_channel_state) {
	if ref == channels.head {
		channels.head = ref.next
	} else {
		prev.next = ref.next
	}
	channels.numopen -= 1

	*pchan = ref.chan_
	_channelref_free(ref)
}

func _channels_remove(channels *_channels, cid int64, pchan **_channel_state) int {
	channels.mutex.Lock()
	defer channels.mutex.Unlock()

	*pchan = nil

	var prev *_channelref
	ref := _channelref_find(channels.head, cid, &prev)
	if ref == nil {
		return ERR_CHANNEL_NOT_FOUND
	}

	_channels_remove_ref(channels, ref, prev, pchan)
	return 0
}

func _channels_add_id_object(channels *_channels, cid int64) int {
	channels.mutex.Lock()
	defer channels.mutex.Unlock()

	ref := _channelref_find(channels.head, cid, nil)
	if ref == nil {
		return ERR_CHANNEL_NOT_FOUND
	}
	ref.objcount += 1
	return 0
}

// _channels_release_cid_object has no thread state (see the header).
func _channels_release_cid_object(rt *_PyRuntimeState, channels *_channels, cid int64) {
	channels.mutex.Lock()
	defer channels.mutex.Unlock()

	var prev *_channelref
	ref := _channelref_find(channels.head, cid, &prev)
	if ref == nil {
		// Already destroyed.
		return
	}
	ref.objcount -= 1

	// Destroy if no longer used.
	if ref.objcount == 0 {
		var chan_ *_channel_state
		_channels_remove_ref(channels, ref, prev, &chan_)
		if chan_ != nil {
			_channel_free(nil, rt, chan_)
		}
	}
}

type channel_id_and_info struct {
	id       int64
	defaults _channeldefaults
}

func _channels_list_all(channels *_channels) []channel_id_and_info {
	channels.mutex.Lock()
	defer channels.mutex.Unlock()
	ids := make([]channel_id_and_info, 0, channels.numopen)
	for ref := channels.head; ref != nil; ref = ref.next {
		if ref.chan_ != nil {
			ids = append(ids, channel_id_and_info{
				id:       ref.cid,
				defaults: ref.chan_.defaults,
			})
		}
	}
	return ids
}

func _channels_clear_interpreter(ts *ThreadState, channels *_channels, interpid int64) {
	channels.mutex.Lock()

	ref := channels.head
	for ; ref != nil; ref = ref.next {
		if ref.chan_ != nil {
			_channel_clear_interpreter(ts, ref.chan_, interpid)
		}
	}

	channels.mutex.Unlock()
}

/* support for closing non-empty channels */

type _channel_closing struct {
	ref *_channelref
}

func _channel_set_closing(ref *_channelref) int {
	chan_ := ref.chan_
	if chan_ == nil {
		// already closed
		return 0
	}
	chan_.mutex.Lock()
	defer chan_.mutex.Unlock()
	if chan_.closing != nil {
		return ERR_CHANNEL_CLOSED
	}
	chan_.closing = &_channel_closing{ref: ref}
	return 0
}

func _channel_clear_closing(chan_ *_channel_state) {
	chan_.mutex.Lock()
	chan_.closing = nil
	chan_.mutex.Unlock()
}

func _channel_finish_closing(ts *ThreadState, chan_ *_channel_state) {
	closing := chan_.closing
	if closing == nil {
		return
	}
	ref := closing.ref
	_channel_clear_closing(chan_)
	// Do the things that would have been done in _channels_close().
	ref.chan_ = nil
	_channel_free(ts, ts.interp.runtime, chan_)
}

/* "high"-level channel-related functions */

// Create a new channel.
func channel_create(channels *_channels, defaults _channeldefaults) int64 {
	return _channels_add(channels, _channel_new(defaults))
}

// Completely destroy the channel.
func channel_destroy(ts *ThreadState, channels *_channels, cid int64) int {
	var chan_ *_channel_state
	err := _channels_remove(channels, cid, &chan_)
	if err != 0 {
		return err
	}
	if chan_ != nil {
		_channel_free(ts, ts.interp.runtime, chan_)
	}
	return 0
}

// Push an object onto the channel.
// The current interpreter gets associated with the send end of the channel.
// Optionally request to be notified when it is received.
func channel_send(tstate *ThreadState, channels *_channels, cid int64, obj Value,
	waiting *_waiting_t, unboundop unboundop_t, fallback xidata_fallback_t) int {
	interp := tstate.interp
	interpid := PyInterpreterState_GetID(tstate, interp)

	// Look up the channel. orochi: twice, as the object is converted
	// without the lock (see the header).
	lookup := func(res **_channel_state) int {
		err := _channels_lookup(channels, cid, true, res)
		if err != 0 {
			return err
		}
		// Past this point we are responsible for releasing the mutex.

		if (*res).closing != nil {
			channels.mutex.Unlock()
			return ERR_CHANNEL_CLOSED
		}
		return 0
	}
	var chan_ *_channel_state
	err := lookup(&chan_)
	if err != 0 {
		return err
	}
	channels.mutex.Unlock()

	// Convert the object to cross-interpreter data.
	data := _PyXIData_New()
	if _PyObject_GetXIData(tstate, obj, fallback, data) != 0 {
		return -1
	}

	// Add the data to the channel.
	res := lookup(&chan_)
	if res == 0 {
		res = _channel_add(tstate, chan_, interpid, data, waiting, unboundop)
		channels.mutex.Unlock()
	}
	if res != 0 {
		// We may chain an exception here:
		interpchannels_release_xid_data(tstate, interp.runtime, data, 0)
		return res
	}

	return 0
}

// Basically, un-send an object.
func channel_clear_sent(ts *ThreadState, channels *_channels, cid int64, waiting *_waiting_t) {
	// Look up the channel.
	var chan_ *_channel_state
	err := _channels_lookup(channels, cid, true, &chan_)
	if err != 0 {
		// The channel was already closed, etc.
		return // Ignore the error.
	}
	// Past this point we are responsible for releasing the mutex.

	itemid := _waiting_get_itemid(waiting)
	_channel_remove(ts, chan_, itemid)

	channels.mutex.Unlock()
}

// Like channel_send(), but strictly wait for the object to be received.
func channel_send_wait(ts *ThreadState, channels *_channels, cid int64, obj Value,
	unboundop unboundop_t, timeout PyTime_t,
	fallback xidata_fallback_t) int {
	// We use a stack variable here, so we must ensure that &waiting
	// is not held by any channel item at the point this function exits.
	// orochi: a Go variable may outlive the function.
	waiting := &_waiting_t{}

	/* Queue up the object. */
	res := channel_send(ts, channels, cid, obj, waiting, unboundop, fallback)
	if res < 0 {
		return res
	}

	/* Wait until the object is received. */
	if wait_for_lock(ts, &waiting.mutex, timeout) < 0 {
		_waiting_finish_releasing(waiting)
		/* The send() call is failing now, so make sure the item
		   won't be received. */
		channel_clear_sent(ts, channels, cid, waiting)
		// orochi: a receiver that popped the item before may still make
		// its object. C has a race here: it reads "received" at once.
		if waiting.status.Load() != WAITING_RELEASED || waiting.received == 0 {
			return -1
		}
		// XXX Emit a warning if not a TimeoutError?
		PyErr_Clear(ts)
	} else {
		_waiting_finish_releasing(waiting)
		if waiting.received == 0 {
			return ERR_CHANNEL_CLOSED_WAITING
		}
	}

	/* success! */
	return 0
}

// Pop the next object off the channel.  Fail if empty.
// The current interpreter gets associated with the recv end of the channel.
// XXX Support a "wait" mutex?
func channel_recv(ts *ThreadState, channels *_channels, cid int64, res *Value, p_unboundop *unboundop_t) int {
	*res = NULL

	interp := _get_current_interp(ts)
	interpid := PyInterpreterState_GetID(ts, interp)

	// Look up the channel.
	var chan_ *_channel_state
	err := _channels_lookup(channels, cid, true, &chan_)
	if err != 0 {
		return err
	}
	// Past this point we are responsible for releasing the mutex.

	// Pop off the next item from the channel.
	var data *_PyXIData_t
	var waiting *_waiting_t
	err = _channel_next(ts, chan_, interpid, &data, &waiting, p_unboundop)
	channels.mutex.Unlock()
	if err != 0 {
		return err
	} else if data == nil {
		// The item was unbound.
		return 0
	}

	// Convert the data back to an object.
	obj := _PyXIData_NewObject(ts, data)
	if obj.IsNULL() {
		// It was allocated in channel_send(), so we free it.
		interpchannels_release_xid_data(ts, interp.runtime, data, XID_IGNORE_EXC|XID_FREE)
		if waiting != nil {
			_waiting_release(waiting, 0)
		}
		return -1
	}
	// It was allocated in channel_send(), so we free it.
	release_res := interpchannels_release_xid_data(ts, interp.runtime, data, XID_FREE)
	if release_res < 0 {
		// The source interpreter has been destroyed already.
		if waiting != nil {
			_waiting_release(waiting, 0)
		}
		return -1
	}

	// Notify the sender.
	if waiting != nil {
		_waiting_release(waiting, 1)
	}

	*res = obj
	return 0
}

// Disallow send/recv for the current interpreter.
// The channel is marked as closed if no other interpreters
// are currently associated.
func channel_release(ts *ThreadState, channels *_channels, cid int64, send, recv int) int {
	interp := _get_current_interp(ts)
	interpid := PyInterpreterState_GetID(ts, interp)

	// Look up the channel.
	var chan_ *_channel_state
	err := _channels_lookup(channels, cid, true, &chan_)
	if err != 0 {
		return err
	}
	// Past this point we are responsible for releasing the mutex.

	// Close one or both of the two ends.
	res := _channel_release_interpreter(chan_, interpid, send-recv)
	channels.mutex.Unlock()
	return res
}

// Close the channel (for all interpreters).  Fail if it's already closed.
// Close immediately if it's empty.  Otherwise, disallow sending and
// finally close once empty.  Optionally, immediately clear and close it.
func channel_close(ts *ThreadState, channels *_channels, cid int64, end int, force bool) int {
	return _channels_close(ts, channels, cid, end, force)
}

// Return true if the identified interpreter is associated
// with the given end of the channel.
func channel_is_associated(channels *_channels, cid, interpid int64, send bool) int {
	var chan_ *_channel_state
	// orochi: C reads the channel without the lock.
	err := _channels_lookup(channels, cid, true, &chan_)
	if err != 0 {
		return err
	}
	defer channels.mutex.Unlock()
	if send && chan_.closing != nil {
		return ERR_CHANNEL_CLOSED
	}

	first := chan_.ends.recv
	if send {
		first = chan_.ends.send
	}
	end := _channelend_find(first, interpid, nil)
	if end != nil && end.open {
		return 1
	}
	return 0
}

func channel_get_defaults(channels *_channels, cid int64, defaults *_channeldefaults) int {
	var channel *_channel_state
	err := _channels_lookup(channels, cid, true, &channel)
	if err != 0 {
		return err
	}
	*defaults = channel.defaults
	channels.mutex.Unlock()
	return 0
}

func _channel_get_count(channels *_channels, cid int64, p_count *int) int {
	var chan_ *_channel_state
	err := _channels_lookup(channels, cid, true, &chan_)
	if err != 0 {
		return err
	}
	count := chan_.queue.count
	channels.mutex.Unlock()

	*p_count = int(count)
	return 0
}

/* channel info */

type channel_info struct {
	status struct {
		// 1: closed; -1: closing
		closed int
		all    struct {
			nsend_only          int64 // not released
			nsend_only_released int64
			nrecv_only          int64 // not released
			nrecv_only_released int64
			nboth               int64 // not released
			nboth_released      int64
			nboth_send_released int64
			nboth_recv_released int64
		}
		cur struct {
			// 1: associated; -1: released
			send int
			recv int
		}
	}
	count int64
}

func _channel_get_info(ts *ThreadState, channels *_channels, cid int64, info *channel_info) int {
	*info = channel_info{}

	// Get the current interpreter.
	interp := _get_current_interp(ts)
	interpid := PyInterpreterState_GetID(ts, interp)

	// Hold the global lock until we're done.
	channels.mutex.Lock()
	defer channels.mutex.Unlock()

	// Find the channel.
	ref := _channelref_find(channels.head, cid, nil)
	if ref == nil {
		return ERR_CHANNEL_NOT_FOUND
	}
	chan_ := ref.chan_

	// Check if open.
	if chan_ == nil {
		info.status.closed = 1
		return 0
	}
	if !chan_.open {
		info.status.closed = 1
		return 0
	}
	if chan_.closing != nil {
		info.status.closed = -1
	} else {
		info.status.closed = 0
	}

	// Get the number of queued objects.
	info.count = chan_.queue.count

	// Get the ends statuses.
	status := func(end *_channelend) int {
		if end.open {
			return 1
		}
		return -1
	}
	all := &info.status.all
	for send := chan_.ends.send; send != nil; send = send.next {
		if send.interpid == interpid {
			info.status.cur.send = status(send)
		}

		if send.open {
			all.nsend_only += 1
		} else {
			all.nsend_only_released += 1
		}
	}
	for recv := chan_.ends.recv; recv != nil; recv = recv.next {
		if recv.interpid == interpid {
			info.status.cur.recv = status(recv)
		}

		// XXX This is O(n*n).  Why do we have 2 linked lists?
		send := chan_.ends.send
		for send != nil {
			if send.interpid == recv.interpid {
				break
			}
			send = send.next
		}
		if send == nil {
			if recv.open {
				all.nrecv_only += 1
			} else {
				all.nrecv_only_released += 1
			}
		} else {
			if recv.open {
				if send.open {
					all.nboth += 1
					all.nsend_only -= 1
				} else {
					all.nboth_recv_released += 1
					all.nsend_only_released -= 1
				}
			} else {
				if send.open {
					all.nboth_send_released += 1
					all.nsend_only -= 1
				} else {
					all.nboth_released += 1
					all.nsend_only_released -= 1
				}
			}
		}
	}
	return 0
}

const channel_info_doc = "ChannelInfo\n" +
	"\n" +
	"A named tuple of a channel's state."

var channel_info_fields = []PyStructSequence_Field{
	{"open", "both ends are open"},
	{"closing", "send is closed, recv is non-empty"},
	{"closed", "both ends are closed"},
	{"count", "queued objects"},

	{"num_interp_send", "interpreters bound to the send end"},
	{"num_interp_send_released",
		"interpreters bound to the send end and released"},

	{"num_interp_recv", "interpreters bound to the send end"},
	{"num_interp_recv_released",
		"interpreters bound to the send end and released"},

	{"num_interp_both", "interpreters bound to both ends"},
	{"num_interp_both_released",
		"interpreters bound to both ends and released_from_both"},
	{"num_interp_both_send_released",
		"interpreters bound to both ends and released_from_the send end"},
	{"num_interp_both_recv_released",
		"interpreters bound to both ends and released_from_the recv end"},

	{"send_associated", "current interpreter is bound to the send end"},
	{"send_released", "current interpreter *was* bound to the send end"},
	{"recv_associated", "current interpreter is bound to the recv end"},
	{"recv_released", "current interpreter *was* bound to the recv end"},
}

var channel_info_desc = PyStructSequence_Desc{
	_interpchannels_MODULE_NAME_STR + ".ChannelInfo",
	channel_info_doc,
	channel_info_fields,
	8,
}

func new_channel_info(ts *ThreadState, mod Value, info *channel_info) Value {
	state := interpchannels_get_module_state(ts, mod)

	self := PyStructSequence_New(ts, state.ChannelInfoType)
	if self.IsNULL() {
		return NULL
	}

	pos := 0
	setBool := func(val bool) {
		PyStructSequence_SET_ITEM(self, pos, PyBool_FromLong(val))
		pos++
	}
	setCount := func(val int64) {
		PyStructSequence_SET_ITEM(self, pos, PyLong_FromLongLong(val))
		pos++
	}
	setBool(info.status.closed == 0)
	setBool(info.status.closed == -1)
	setBool(info.status.closed == 1)
	setCount(info.count)
	setCount(info.status.all.nsend_only)
	setCount(info.status.all.nsend_only_released)
	setCount(info.status.all.nrecv_only)
	setCount(info.status.all.nrecv_only_released)
	setCount(info.status.all.nboth)
	setCount(info.status.all.nboth_released)
	setCount(info.status.all.nboth_send_released)
	setCount(info.status.all.nboth_recv_released)
	setBool(info.status.cur.send == 1)
	setBool(info.status.cur.send == -1)
	setBool(info.status.cur.recv == 1)
	setBool(info.status.cur.recv == -1)
	return self
}

/* ChannelID class */

type channelid struct {
	Object
	cid      int64
	end      int32
	resolve  int32
	channels *_channels
}

func channelid_CAST(op Value) *channelid {
	return (*channelid)(unsafe.Pointer(op.O))
}

type channel_id_converter_data struct {
	module Value
	cid    int64
	end    int
}

func channel_id_converter(ts *ThreadState, arg Value, ptr any) int {
	var cid int64
	end := 0
	data := ptr.(*channel_id_converter_data)
	state := interpchannels_get_module_state(ts, data.module)
	if PyObject_TypeCheck(arg, state.ChannelIDType) {
		cid = channelid_CAST(arg).cid
		end = int(channelid_CAST(arg).end)
	} else if PyIndex_Check(arg) {
		cid = PyLong_AsLongLong(ts, arg)
		if cid == -1 && PyErr_Occurred(ts) != nil {
			return 0
		}
		if cid < 0 {
			PyErr_Format(ts, PyExc_ValueError,
				"channel ID must be a non-negative int, got %R", arg)
			return 0
		}
	} else {
		PyErr_Format(ts, PyExc_TypeError,
			"channel ID must be an int, got %.100s",
			Py_TYPE(arg).TpName)
		return 0
	}
	data.cid = cid
	data.end = end
	return 1
}

// channelid_release is what channelid_dealloc reads of a ChannelID: it
// refers to neither the object nor the run, which the runtime would keep
// alive until the cleanup has run.
type channelid_release struct {
	runtime weak.Pointer[_PyRuntimeState]
	cid     int64
}

func newchannelid(ts *ThreadState, cls *TypeObject, cid int64, end int, channels *_channels,
	force, resolve int, res *Value) int {
	*res = NULL

	self := &channelid{
		Object:   Object{ObType: cls},
		cid:      cid,
		end:      int32(end),
		resolve:  int32(resolve),
		channels: channels,
	}

	err := _channels_add_id_object(channels, cid)
	if err != 0 {
		if force == 0 || err != ERR_CHANNEL_NOT_FOUND {
			return err
		}
		// orochi: C's dealloc looks the channel up again and finds none.
	} else {
		runtime.AddCleanup(self, guarded_cleanup(ts, channelid_dealloc), channelid_release{weak.Make(ts.interp.runtime), cid})
	}

	*res = valueOf(self)
	return 0
}

// _global_channels returns the channels of the run of ts.
func _global_channels(ts *ThreadState) *_channels {
	return &ts.interp.runtime.interpchannels.channels
}

func _channelid_new(ts *ThreadState, mod Value, cls *TypeObject,
	args *TupleObject, kwds *DictObject) Value {
	kwlist := []string{"id", "send", "recv", "force", "_resolve"}
	cid_data := channel_id_converter_data{
		module: mod,
	}
	send := -1
	recv := -1
	force := 0
	resolve := 0
	if !PyArg_ParseTupleAndKeywords(ts, args, kwds,
		"O&|$pppp:ChannelID.__new__", kwlist,
		channel_id_converter, &cid_data,
		&send, &recv, &force, &resolve) {
		return NULL
	}
	cid := cid_data.cid
	end := cid_data.end

	// Handle "send" and "recv".
	if send == 0 && recv == 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"'send' and 'recv' cannot both be False")
		return NULL
	} else if send == 1 {
		if recv == 0 || recv == -1 {
			end = CHANNEL_SEND
		} else {
			end = 0
		}
	} else if recv == 1 {
		end = CHANNEL_RECV
	}

	var cidobj Value
	err := newchannelid(ts, cls, cid, end, _global_channels(ts),
		force, resolve,
		&cidobj)
	if handle_channel_error(ts, err, mod, cid) != 0 {
		return NULL
	}
	return cidobj
}

func channelid_dealloc(self channelid_release) {
	if rt := self.runtime.Value(); rt != nil {
		_channels_release_cid_object(rt, &rt.interpchannels.channels, self.cid)
	}
}

func channelid_repr(ts *ThreadState, self Value) Value {
	name := _PyType_Name(Py_TYPE(self))

	cidobj := channelid_CAST(self)
	var fmt string
	if cidobj.end == CHANNEL_SEND {
		fmt = "%s(%lld, send=True)"
	} else if cidobj.end == CHANNEL_RECV {
		fmt = "%s(%lld, recv=True)"
	} else {
		fmt = "%s(%lld)"
	}
	return PyUnicode_FromFormat(ts, fmt, name, cidobj.cid)
}

func channelid_str(ts *ThreadState, self Value) Value {
	return PyUnicode_FromFormat(ts, "%lld", channelid_CAST(self).cid)
}

func channelid_int(ts *ThreadState, self Value) Value {
	return PyLong_FromLongLong(channelid_CAST(self).cid)
}

func channelid_hash(ts *ThreadState, self Value) Py_hash_t {
	return PyObject_Hash(ts, PyLong_FromLongLong(channelid_CAST(self).cid))
}

func channelid_richcompare(ts *ThreadState, self, other Value, op int) Value {
	if op != Py_EQ && op != Py_NE {
		return Py_NotImplemented
	}

	mod := interpchannels_get_current_module(ts)
	if mod.IsNULL() {
		// orochi: C returns NULL without an exception when sys.modules
		// has no _interpchannels.
		if PyErr_Occurred(ts) == nil {
			PyErr_SetString(ts, PyExc_SystemError, "sys.modules has no _interpchannels")
		}
		return NULL
	}
	_, state := interpchannels_imported_module(ts)
	if state == nil {
		return NULL
	}

	if !PyObject_TypeCheck(self, state.ChannelIDType) {
		return Py_NotImplemented
	}

	cidobj := channelid_CAST(self)
	var equal bool
	if PyObject_TypeCheck(other, state.ChannelIDType) {
		othercidobj := channelid_CAST(other) // fast safe cast
		equal = (cidobj.end == othercidobj.end) && (cidobj.cid == othercidobj.cid)
	} else if PyLong_Check(other) {
		/* Fast path */
		othercid, overflow := PyLong_AsLongLongAndOverflow(ts, other)
		if othercid == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		equal = overflow == 0 && (othercid >= 0) && (cidobj.cid == othercid)
	} else if PyNumber_Check(other) {
		return PyObject_RichCompare(ts, PyLong_FromLongLong(cidobj.cid), other, op)
	} else {
		return Py_NotImplemented
	}

	return PyBool_FromLong((op == Py_EQ) == equal)
}

func _channelobj_from_cidobj(ts *ThreadState, cidobj Value, end int) Value {
	cls := _get_current_channelend_type(ts, end)
	if cls == nil {
		return NULL
	}
	return PyObject_CallFunctionObjArgs(ts, typeValue(cls), cidobj)
}

type _channelid_xid struct {
	cid     int64
	end     int
	resolve int
}

func _channelid_from_xid(ts *ThreadState, data *_PyXIData_t) Value {
	xid := data.data.(*_channelid_xid)

	// It might not be imported yet, so we can't use _get_current_module().
	mod, state := interpchannels_imported_module(ts)
	if state == nil {
		return NULL
	}

	// Note that we do not preserve the "resolve" flag.
	var cidobj Value
	err := newchannelid(ts, state.ChannelIDType, xid.cid, xid.end,
		_global_channels(ts), 0, 0,
		&cidobj)
	if err != 0 {
		handle_channel_error(ts, err, mod, xid.cid)
		return NULL
	}
	if xid.end == 0 {
		return cidobj
	}
	if xid.resolve == 0 {
		return cidobj
	}

	/* Try returning a high-level channel end but fall back to the ID. */
	chan_ := _channelobj_from_cidobj(ts, cidobj, xid.end)
	if chan_.IsNULL() {
		PyErr_Clear(ts)
		return cidobj
	}
	return chan_
}

func _channelid_shared(tstate *ThreadState, obj Value, data *_PyXIData_t) int {
	st := interpchannels_get_current_module_state(tstate)
	if st == nil {
		return -1
	}
	if !PyObject_TypeCheck(obj, st.ChannelIDType) {
		PyErr_Format(tstate, PyExc_TypeError,
			"'_id' attribute must be an %N object, not %T",
			typeValue(st.ChannelIDType), obj)
		return -1
	}

	cidobj := channelid_CAST(obj)
	xid := &_channelid_xid{
		cid:     cidobj.cid,
		end:     int(cidobj.end),
		resolve: int(cidobj.resolve),
	}
	return _PyXIData_InitWithSize(data, tstate.interp, xid, obj, _channelid_from_xid)
}

func channelid_end(ts *ThreadState, self Value, end any) Value {
	force := 1
	cidobj := channelid_CAST(self)
	if end != nil {
		var obj Value
		err := newchannelid(ts, Py_TYPE(self), cidobj.cid, end.(int),
			cidobj.channels, force, int(cidobj.resolve),
			&obj)
		if err != 0 {
			mod, state := interpchannels_imported_module(ts)
			if state == nil {
				return NULL
			}
			handle_channel_error(ts, err, mod, cidobj.cid)
			return NULL
		}
		return obj
	}

	if cidobj.end == CHANNEL_SEND {
		return PyUnicode_InternFromString(ts, "send").value()
	}
	if cidobj.end == CHANNEL_RECV {
		return PyUnicode_InternFromString(ts, "recv").value()
	}
	return PyUnicode_InternFromString(ts, "both").value()
}

var channelid_getsets = []PyGetSetDef{
	{Name: "end", Get: channelid_end,
		Doc: "'send', 'recv', or 'both'"},
	{Name: "send", Get: channelid_end,
		Doc: "the 'send' end of the channel", Closure: CHANNEL_SEND},
	{Name: "recv", Get: channelid_end,
		Doc: "the 'recv' end of the channel", Closure: CHANNEL_RECV},
}

const channelid_doc = "A channel ID identifies a channel and may be used as an int."

var channelid_typespec = PyType_Spec{
	name:      _interpchannels_MODULE_NAME_STR + ".ChannelID",
	basicsize: 40, // sizeof(channelid)
	flags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE |
		Py_TPFLAGS_DISALLOW_INSTANTIATION | Py_TPFLAGS_IMMUTABLETYPE,
	layout: layoutOf[channelid](0),
	slots: func(t *TypeObject) {
		t.TpDoc = channelid_doc
		t.TpRepr = channelid_repr
		t.TpStr = channelid_str
		t.TpHash = channelid_hash
		t.TpRichcompare = channelid_richcompare
		t.TpGetset = channelid_getsets
		// number slots
		t.NbInt = channelid_int
		t.NbIndex = channelid_int
	},
}

func add_channelid_type(ts *ThreadState, mod Value) *TypeObject {
	cls := PyType_FromModuleAndSpec(ts, mod, &channelid_typespec, nil)
	if cls == nil {
		return nil
	}
	if PyModule_AddType(ts, mod, cls) < 0 {
		return nil
	}
	if ensure_xid_class(ts, cls, GETDATA(_channelid_shared)) < 0 {
		return nil
	}
	return cls
}

/* SendChannel and RecvChannel classes */

// XXX Use a new __xid__ protocol instead?

func _get_current_channelend_type(ts *ThreadState, end int) *TypeObject {
	state := interpchannels_get_current_module_state(ts)
	if state == nil {
		return nil
	}
	get := func() *TypeObject {
		if end == CHANNEL_SEND {
			return state.send_channel_type
		}
		return state.recv_channel_type
	}
	cls := get()
	if cls == nil {
		// Force the module to be loaded, to register the type.
		if interpchannels_ensure_highlevel_module_loaded(ts) < 0 {
			return nil
		}
		cls = get()
		if cls == nil {
			// orochi: assert(cls != NULL) in C.
			PyErr_SetString(ts, PyExc_SystemError, "the types of the channel ends are not registered")
		}
	}
	return cls
}

func _channelend_from_xid(ts *ThreadState, data *_PyXIData_t) Value {
	cidobj := _channelid_from_xid(ts, data)
	if cidobj.IsNULL() {
		return NULL
	}
	// orochi: C reads the end from the object as a ChannelID's, though the
	// object is a SendChannel or RecvChannel if "resolve" is set (what it
	// reads then makes a RecvChannel of both). Here it is the end that the
	// data has.
	cls := _get_current_channelend_type(ts, data.data.(*_channelid_xid).end)
	if cls == nil {
		return NULL
	}
	return PyObject_CallOneArg(ts, typeValue(cls), cidobj)
}

func _channelend_shared(tstate *ThreadState, obj Value, data *_PyXIData_t) int {
	cidobj := PyObject_GetAttrString(tstate, obj, "_id")
	if cidobj.IsNULL() {
		return -1
	}
	res := _channelid_shared(tstate, cidobj, data)
	if res < 0 {
		return -1
	}
	data.new_object = _channelend_from_xid // _PyXIData_SET_NEW_OBJECT
	return 0
}

func set_channelend_types(ts *ThreadState, mod Value, send, recv *TypeObject) int {
	state := interpchannels_get_module_state(ts, mod)

	// Clear the old values if the .py module was reloaded.
	if state.send_channel_type != nil {
		clear_xid_class(ts, state.send_channel_type)
		state.send_channel_type = nil
	}
	if state.recv_channel_type != nil {
		clear_xid_class(ts, state.recv_channel_type)
		state.recv_channel_type = nil
	}

	// Add and register the types.
	state.send_channel_type = send
	state.recv_channel_type = recv
	if ensure_xid_class(ts, send, GETDATA(_channelend_shared)) < 0 {
		state.send_channel_type = nil
		state.recv_channel_type = nil
		return -1
	}
	if ensure_xid_class(ts, recv, GETDATA(_channelend_shared)) < 0 {
		clear_xid_class(ts, state.send_channel_type)
		state.send_channel_type = nil
		state.recv_channel_type = nil
		return -1
	}

	return 0
}

/* module level code ********************************************************/

/* globals is the process-global state for the module.  It holds all
   the data that we need to share between interpreters, so it cannot
   hold PyObject values. */
// interpchannels_globals is that state of a run
// (_PyRuntimeState.interpchannels).
type interpchannels_globals struct {
	mutex        sync.Mutex
	module_count int
	channels     _channels
}

func interpchannels_globals_init(g *interpchannels_globals) int {
	g.mutex.Lock()
	g.module_count++
	if g.module_count == 1 {
		// Called for the first time.
		_channels_init(&g.channels)
	}
	g.mutex.Unlock()
	return 0
}

func interpchannels_globals_fini(g *interpchannels_globals) {
	g.mutex.Lock()
	g.module_count--
	if g.module_count == 0 {
		_channels_fini(&g.channels)
	}
	g.mutex.Unlock()
}

func interpchannels_clear_interpreter(ts *ThreadState, data any) {
	interp := data.(*Interpreter)
	g := &interp.runtime.interpchannels
	// orochi: C reads the count without the lock.
	g.mutex.Lock()
	module_count := g.module_count
	g.mutex.Unlock()
	if module_count == 0 {
		return
	}
	interpid := PyInterpreterState_GetID(ts, interp)
	_channels_clear_interpreter(ts, &g.channels, interpid)
}

func channelsmod_create(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	kwlist := []string{"unboundop", "fallback"}
	unboundarg := -1
	fallbackarg := -1
	if !PyArg_ParseTupleAndKeywords(ts, args, kwds, "|ii:create", kwlist,
		&unboundarg, &fallbackarg) {
		return NULL
	}
	var defaults _channeldefaults
	if resolve_unboundop(ts, unboundarg, UNBOUND_REPLACE,
		&defaults.unboundop) < 0 {
		return NULL
	}
	if resolve_fallback(ts, fallbackarg, _PyXIDATA_FULL_FALLBACK,
		&defaults.fallback) < 0 {
		return NULL
	}

	channels := _global_channels(ts)
	cid := channel_create(channels, defaults)
	if cid < 0 {
		// Negative `cid` can't be too big for a downcast:
		handle_channel_error(ts, int(cid), self, cid)
		return NULL
	}
	state := interpchannels_get_module_state(ts, self)
	var cidobj Value
	err := newchannelid(ts, state.ChannelIDType, cid, 0,
		channels, 0, 0,
		&cidobj)
	if handle_channel_error(ts, err, self, cid) != 0 {
		channel_destroy(ts, channels, cid)
		return NULL
	}
	return cidobj
}

const channelsmod_create_doc = "channel_create(unboundop) -> cid\n" +
	"\n" +
	"Create a new cross-interpreter channel and return a unique generated ID."

// channelsmod_parse_cid parses the arguments of the functions that take a
// channel ID and nothing else.
func channelsmod_parse_cid(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject, format string, cid *int64) bool {
	kwlist := []string{"cid"}
	cid_data := channel_id_converter_data{
		module: self,
	}
	if !PyArg_ParseTupleAndKeywords(ts, args, kwds, format, kwlist,
		channel_id_converter, &cid_data) {
		return false
	}
	*cid = cid_data.cid
	return true
}

func channelsmod_destroy(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	var cid int64
	if !channelsmod_parse_cid(ts, self, args, kwds, "O&:channel_destroy", &cid) {
		return NULL
	}

	err := channel_destroy(ts, _global_channels(ts), cid)
	if handle_channel_error(ts, err, self, cid) != 0 {
		return NULL
	}
	return Py_None
}

const channelsmod_destroy_doc = "channel_destroy(cid)\n" +
	"\n" +
	"Close and finalize the channel.  Afterward attempts to use the channel\n" +
	"will behave as though it never existed."

func channelsmod_list_all(ts *ThreadState, self Value) Value {
	channels := _global_channels(ts)
	return interpchannels_list_ids(ts, self, channels, _channels_list_all(channels))
}

// interpchannels_list_ids makes the list of list_all() from cids. orochi:
// the collector can remove a channel that no ChannelID names after its ID
// was read, without the GIL. It is not in the list then, where C, whose
// channels go with the GIL held, fails for an ID that is not found.
func interpchannels_list_ids(ts *ThreadState, self Value, channels *_channels, cids []channel_id_and_info) Value {
	ids := PyList_New(0).value()
	state := interpchannels_get_module_state(ts, self)
	for i := range cids {
		cur := &cids[i]
		var cidobj Value
		err := newchannelid(ts, state.ChannelIDType, cur.id, 0,
			channels, 0, 0,
			&cidobj)
		if err == ERR_CHANNEL_NOT_FOUND {
			continue
		}
		if handle_channel_error(ts, err, self, cur.id) != 0 {
			return NULL
		}

		item := PyTuple_Pack(cidobj,
			PyLong_FromLong(int64(cur.defaults.unboundop)),
			PyLong_FromLong(int64(cur.defaults.fallback)))
		if PyList_Append(ts, ids, item) < 0 {
			return NULL
		}
	}
	return ids
}

const channelsmod_list_all_doc = "channel_list_all() -> [cid]\n" +
	"\n" +
	"Return the list of all IDs for active channels."

func channelsmod_list_interpreters(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	kwlist := []string{"cid", "send"}
	cid_data := channel_id_converter_data{ /* Channel ID */
		module: self,
	}
	send := 0 /* Send or receive end? */

	if !PyArg_ParseTupleAndKeywords(ts,
		args, kwds, "O&$p:channel_list_interpreters",
		kwlist, channel_id_converter, &cid_data, &send) {
		return NULL
	}
	cid := cid_data.cid

	ids := PyList_New(0).value()

	// orochi: C walks the list without its lock.
	rt := ts.interp.runtime
	var interps []*Interpreter
	with_head_lock(rt, func() {
		for interp := PyInterpreterState_Head(rt); interp != nil; interp = PyInterpreterState_Next(interp) {
			interps = append(interps, interp)
		}
	})
	for _, interp := range interps {
		interpid := PyInterpreterState_GetID(ts, interp)
		res := channel_is_associated(&rt.interpchannels.channels, cid, interpid, send != 0)
		if res < 0 {
			handle_channel_error(ts, res, self, cid)
			return NULL
		}
		if res != 0 {
			if PyList_Insert(ts, ids, 0, _PyInterpreterState_GetIDObject(interp)) < 0 {
				return NULL
			}
		}
	}
	return ids
}

const channelsmod_list_interpreters_doc = "channel_list_interpreters(cid, *, send) -> [id]\n" +
	"\n" +
	"Return the list of all interpreter IDs associated with an end of the channel.\n" +
	"\n" +
	"The 'send' argument should be a boolean indicating whether to use the send or\n" +
	"receive end."

// channelsmod_send_object is what channelsmod_send and
// channelsmod_send_buffer (buffer) have in common: all but the format of
// the arguments, the default of blocking and the object that is sent.
func channelsmod_send_object(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject,
	format string, blocking int, buffer bool) Value {
	kwlist := []string{"cid", "obj", "unboundop", "fallback",
		"blocking", "timeout"}
	cid_data := channel_id_converter_data{
		module: self,
	}
	var obj Value
	unboundarg := -1
	fallbackarg := -1
	var timeout_obj Value
	if !PyArg_ParseTupleAndKeywords(ts, args, kwds,
		format, kwlist,
		channel_id_converter, &cid_data, &obj,
		&unboundarg, &fallbackarg,
		&blocking, &timeout_obj) {
		return NULL
	}
	cid := cid_data.cid
	var timeout PyTime_t
	if PyThread_ParseTimeoutArg(ts, timeout_obj, blocking, &timeout) < 0 {
		return NULL
	}
	channels := _global_channels(ts)
	defaults := _channeldefaults{-1, -1}
	if unboundarg < 0 || fallbackarg < 0 {
		err := channel_get_defaults(channels, cid, &defaults)
		if handle_channel_error(ts, err, self, cid) != 0 {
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

	if buffer {
		obj = PyMemoryView_FromObject(ts, obj)
		if obj.IsNULL() {
			return NULL
		}
	}

	/* Queue up the object. */
	err := 0
	if blocking != 0 {
		err = channel_send_wait(ts,
			channels, cid, obj, unboundop, timeout, fallback)
	} else {
		err = channel_send(ts,
			channels, cid, obj, nil, unboundop, fallback)
	}
	if handle_channel_error(ts, err, self, cid) != 0 {
		return NULL
	}

	return Py_None
}

func channelsmod_send(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	return channelsmod_send_object(ts, self, args, kwds, "O&O|ii$pO:channel_send", 1, false)
}

const channelsmod_send_doc = "channel_send(cid, obj, *, blocking=True, timeout=None)\n" +
	"\n" +
	"Add the object's data to the channel's queue.\n" +
	"By default this waits for the object to be received."

func channelsmod_send_buffer(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	return channelsmod_send_object(ts, self, args, kwds, "O&O|ii$pO:channel_send_buffer", -1, true)
}

const channelsmod_send_buffer_doc = "channel_send_buffer(cid, obj, *, blocking=True, timeout=None)\n" +
	"\n" +
	"Add the object's buffer to the channel's queue.\n" +
	"By default this waits for the object to be received."

func channelsmod_recv(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	kwlist := []string{"cid", "default"}
	cid_data := channel_id_converter_data{
		module: self,
	}
	var dflt Value
	if !PyArg_ParseTupleAndKeywords(ts, args, kwds, "O&|O:channel_recv", kwlist,
		channel_id_converter, &cid_data, &dflt) {
		return NULL
	}
	cid := cid_data.cid

	var obj Value
	unboundop := 0
	err := channel_recv(ts, _global_channels(ts), cid, &obj, &unboundop)
	if err == ERR_CHANNEL_EMPTY && !dflt.IsNULL() {
		// Use the default.
		obj = dflt
	} else if handle_channel_error(ts, err, self, cid) != 0 {
		return NULL
	} else if obj.IsNULL() {
		// The item was unbound.
		return PyTuple_Pack(Py_None, PyLong_FromLong(int64(unboundop)))
	}

	return PyTuple_Pack(obj, Py_None)
}

const channelsmod_recv_doc = "channel_recv(cid, [default]) -> (obj, unboundop)\n" +
	"\n" +
	"Return a new object from the data at the front of the channel's queue.\n" +
	"\n" +
	"If there is nothing to receive then raise ChannelEmptyError, unless\n" +
	"a default value is provided.  In that case return it."

// channelsmod_parse_ends parses the arguments of close and release.
func channelsmod_parse_ends(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject, format string,
	cid *int64, send, recv, force *int) bool {
	kwlist := []string{"cid", "send", "recv", "force"}
	cid_data := channel_id_converter_data{
		module: self,
	}
	if !PyArg_ParseTupleAndKeywords(ts, args, kwds,
		format, kwlist,
		channel_id_converter, &cid_data,
		send, recv, force) {
		return false
	}
	*cid = cid_data.cid
	return true
}

func channelsmod_close(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	var cid int64
	var send, recv, force int
	if !channelsmod_parse_ends(ts, self, args, kwds, "O&|$ppp:channel_close", &cid, &send, &recv, &force) {
		return NULL
	}

	err := channel_close(ts, _global_channels(ts), cid, send-recv, force != 0)
	if handle_channel_error(ts, err, self, cid) != 0 {
		return NULL
	}
	return Py_None
}

const channelsmod_close_doc = "channel_close(cid, *, send=None, recv=None, force=False)\n" +
	"\n" +
	"Close the channel for all interpreters.\n" +
	"\n" +
	"If the channel is empty then the keyword args are ignored and both\n" +
	"ends are immediately closed.  Otherwise, if 'force' is True then\n" +
	"all queued items are released and both ends are immediately\n" +
	"closed.\n" +
	"\n" +
	"If the channel is not empty *and* 'force' is False then following\n" +
	"happens:\n" +
	"\n" +
	" * recv is True (regardless of send):\n" +
	"   - raise ChannelNotEmptyError\n" +
	" * recv is None and send is None:\n" +
	"   - raise ChannelNotEmptyError\n" +
	" * send is True and recv is not True:\n" +
	"   - fully close the 'send' end\n" +
	"   - close the 'recv' end to interpreters not already receiving\n" +
	"   - fully close it once empty\n" +
	"\n" +
	"Closing an already closed channel results in a ChannelClosedError.\n" +
	"\n" +
	"Once the channel's ID has no more ref counts in any interpreter\n" +
	"the channel will be destroyed."

func channelsmod_release(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	// Note that only the current interpreter is affected.
	var cid int64
	var send, recv, force int
	if !channelsmod_parse_ends(ts, self, args, kwds, "O&|$ppp:channel_release", &cid, &send, &recv, &force) {
		return NULL
	}
	if send == 0 && recv == 0 {
		send = 1
		recv = 1
	}

	// XXX Handle force is True.
	// XXX Fix implicit release.

	err := channel_release(ts, _global_channels(ts), cid, send, recv)
	if handle_channel_error(ts, err, self, cid) != 0 {
		return NULL
	}
	return Py_None
}

const channelsmod_release_doc = "channel_release(cid, *, send=None, recv=None, force=True)\n" +
	"\n" +
	"Close the channel for the current interpreter.  'send' and 'recv'\n" +
	"(bool) may be used to indicate the ends to close.  By default both\n" +
	"ends are closed.  Closing an already closed end is a noop."

func channelsmod_get_count(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	var cid int64
	if !channelsmod_parse_cid(ts, self, args, kwds, "O&:get_count", &cid) {
		return NULL
	}

	count := -1
	err := _channel_get_count(_global_channels(ts), cid, &count)
	if handle_channel_error(ts, err, self, cid) != 0 {
		return NULL
	}
	return PyLong_FromSsize_t(count)
}

const channelsmod_get_count_doc = "get_count(cid)\n" +
	"\n" +
	"Return the number of items in the channel."

func channelsmod_get_info(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	var cid int64
	if !channelsmod_parse_cid(ts, self, args, kwds, "O&:_get_info", &cid) {
		return NULL
	}

	var info channel_info
	err := _channel_get_info(ts, _global_channels(ts), cid, &info)
	if handle_channel_error(ts, err, self, cid) != 0 {
		return NULL
	}
	return new_channel_info(ts, self, &info)
}

const channelsmod_get_info_doc = "get_info(cid)\n" +
	"\n" +
	"Return details about the channel."

func channelsmod_get_channel_defaults(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	var cid int64
	if !channelsmod_parse_cid(ts, self, args, kwds, "O&:get_channel_defaults", &cid) {
		return NULL
	}

	var defaults _channeldefaults
	err := channel_get_defaults(_global_channels(ts), cid, &defaults)
	if handle_channel_error(ts, err, self, cid) != 0 {
		return NULL
	}

	return PyTuple_Pack(PyLong_FromLong(int64(defaults.unboundop)),
		PyLong_FromLong(int64(defaults.fallback)))
}

const channelsmod_get_channel_defaults_doc = "get_channel_defaults(cid)\n" +
	"\n" +
	"Return the channel's default values, set when it was created."

func channelsmod__channel_id(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	state := interpchannels_get_module_state(ts, self)
	return _channelid_new(ts, self, state.ChannelIDType, args, kwds)
}

func channelsmod__register_end_types(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	kwlist := []string{"send", "recv"}
	var send, recv Value
	if !PyArg_ParseTupleAndKeywords(ts, args, kwds,
		"OO:_register_end_types", kwlist,
		&send, &recv) {
		return NULL
	}
	if !PyType_Check(send) {
		PyErr_SetString(ts, PyExc_TypeError, "expected a type for 'send'")
		return NULL
	}
	if !PyType_Check(recv) {
		PyErr_SetString(ts, PyExc_TypeError, "expected a type for 'recv'")
		return NULL
	}

	if set_channelend_types(ts, self, asType(send), asType(recv)) < 0 {
		return NULL
	}

	return Py_None
}

var interpchannels_module_functions = []PyMethodDef{
	{MlName: "create", MlMeth: methVarargsKw(channelsmod_create),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: channelsmod_create_doc},
	{MlName: "destroy", MlMeth: methVarargsKw(channelsmod_destroy),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: channelsmod_destroy_doc},
	{MlName: "list_all", MlMeth: methNoargs(channelsmod_list_all),
		MlFlags: METH_NOARGS, MlDoc: channelsmod_list_all_doc},
	{MlName: "list_interpreters", MlMeth: methVarargsKw(channelsmod_list_interpreters),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: channelsmod_list_interpreters_doc},
	{MlName: "send", MlMeth: methVarargsKw(channelsmod_send),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: channelsmod_send_doc},
	{MlName: "send_buffer", MlMeth: methVarargsKw(channelsmod_send_buffer),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: channelsmod_send_buffer_doc},
	{MlName: "recv", MlMeth: methVarargsKw(channelsmod_recv),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: channelsmod_recv_doc},
	{MlName: "close", MlMeth: methVarargsKw(channelsmod_close),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: channelsmod_close_doc},
	{MlName: "release", MlMeth: methVarargsKw(channelsmod_release),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: channelsmod_release_doc},
	{MlName: "get_count", MlMeth: methVarargsKw(channelsmod_get_count),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: channelsmod_get_count_doc},
	{MlName: "get_info", MlMeth: methVarargsKw(channelsmod_get_info),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: channelsmod_get_info_doc},
	{MlName: "get_channel_defaults", MlMeth: methVarargsKw(channelsmod_get_channel_defaults),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: channelsmod_get_channel_defaults_doc},
	{MlName: "_channel_id", MlMeth: methVarargsKw(channelsmod__channel_id),
		MlFlags: METH_VARARGS | METH_KEYWORDS},
	{MlName: "_register_end_types", MlMeth: methVarargsKw(channelsmod__register_end_types),
		MlFlags: METH_VARARGS | METH_KEYWORDS},
}

/* initialization function */

const interpchannels_module_doc = "This module provides primitive operations to manage Python interpreters.\n" +
	"The 'interpreters' module provides a more convenient interface."

func interpchannels_module_exec(ts *ThreadState, mod Value) int {
	state := &interpchannels_module_state{}
	PyModule_SetState(mod, state)

	g := &ts.interp.runtime.interpchannels
	err := interpchannels_globals_init(g)
	if handle_channel_error(ts, err, mod, -1) != 0 {
		return -1
	}
	fail := func() int {
		interpchannels_clear_xid_types(ts, state)
		interpchannels_globals_fini(g)
		return -1
	}

	/* Add exception types */
	if interpchannels_exceptions_init(ts, mod) != 0 {
		return fail()
	}

	/* Add other types */

	// ChannelInfo
	state.ChannelInfoType = PyStructSequence_NewType(ts, &channel_info_desc)
	if state.ChannelInfoType == nil {
		return fail()
	}
	if PyModule_AddType(ts, mod, state.ChannelInfoType) < 0 {
		return fail()
	}

	// ChannelID
	state.ChannelIDType = add_channelid_type(ts, mod)
	if state.ChannelIDType == nil {
		return fail()
	}

	/* Make sure chnnels drop objects owned by this interpreter. */
	interp := _get_current_interp(ts)
	PyUnstable_AtExit(ts, interp, interpchannels_clear_interpreter, interp)

	return 0
}

var interpchannels_moduledef = PyModuleDef{
	MName:    _interpchannels_MODULE_NAME_STR,
	MDoc:     interpchannels_module_doc,
	MMethods: interpchannels_module_functions,
	MExec:    interpchannels_module_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__interpchannels makes the _interpchannels module.
func PyInit__interpchannels(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &interpchannels_moduledef)
}

func init() {
	PyImport_AppendInittab(_interpchannels_MODULE_NAME_STR, PyInit__interpchannels)
}
