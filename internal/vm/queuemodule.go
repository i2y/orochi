// Modules/_queuemodule.c: the _queue module of CPython 3.15.3,
// translated function by function. orochi:
//
//   - C creates SimpleQueueType per module with PyType_FromModuleAndSpec
//     and finds the module state with PyType_GetModuleByDef. orochi
//     shares one static type between interpreters, as its other modules
//     do (multibytecodec.go has the compromise); the module state is one
//     per interpreter, made when it is first needed, as zlibmodule.go's
//     is.
//   - The critical sections of the methods are the GIL, as everywhere in
//     orochi.
//   - Go's collector frees the ring buffers and clears the weak
//     references; the deallocation, the finalization of RingBuf and the
//     GC traversal are left out.

package vm

import (
	"runtime"
	"sync"
	"unsafe"

	"weak"
)

// simplequeue_state is the state of the _queue module (CPython's
// simplequeue_state). orochi: SimpleQueueType is the static type.
type simplequeue_state struct {
	EmptyError Value
}

// simplequeueStates are the module states by interpreter (the compromise
// of the header).
var simplequeueStates struct {
	sync.Mutex
	m map[weak.Pointer[Interpreter]]*simplequeue_state
}

// simplequeue_get_state returns the state of the _queue module of the
// interpreter of ts, making it when it is first needed.
func simplequeue_get_state(ts *ThreadState) *simplequeue_state {
	interp := ts.interp
	key := weak.Make(interp)
	simplequeueStates.Lock()
	state := simplequeueStates.m[key]
	simplequeueStates.Unlock()
	if state != nil {
		return state
	}
	state = &simplequeue_state{}

	// PyErr_NewExceptionWithDoc: the docstring is the __doc__ of the
	// class's namespace.
	dict := newDict()
	doc := PyUnicode_FromString("Exception raised by Queue.get(block=0)/get_nowait().")
	if PyDict_SetItemString(ts, dict.value(), "__doc__", doc) < 0 {
		panic("orochi: cannot make _queue.Empty: " + formatExceptionForPanic(ts))
	}
	state.EmptyError = PyErr_NewException(ts, "_queue.Empty", NULL, dict)
	if state.EmptyError.IsNULL() {
		// orochi: see zlib_get_state.
		panic("orochi: cannot make _queue.Empty: " + formatExceptionForPanic(ts))
	}

	simplequeueStates.Lock()
	defer simplequeueStates.Unlock()
	if prev := simplequeueStates.m[key]; prev != nil {
		return prev
	}
	if simplequeueStates.m == nil {
		simplequeueStates.m = make(map[weak.Pointer[Interpreter]]*simplequeue_state)
	}
	simplequeueStates.m[key] = state
	runtime.AddCleanup(interp, func(key weak.Pointer[Interpreter]) {
		simplequeueStates.Lock()
		delete(simplequeueStates.m, key)
		simplequeueStates.Unlock()
	}, key)
	return state
}

// INITIAL_RING_BUF_CAPACITY is the initial capacity of the ring buffer.
const INITIAL_RING_BUF_CAPACITY = 8

// queueRingBuf is the ring buffer of a SimpleQueue (CPython's RingBuf).
// orochi: items is a slice of items_cap, the ring of the indexes
// reading it; the references that C counts are Go's.
type queueRingBuf struct {
	// Where to place the next item
	putIdx int

	// Where to get the next item
	getIdx int

	items []Value

	// Number of items stored
	numItems int
}

// itemsCap is the total number of items that may be stored (CPython's
// items_cap).
func (buf *queueRingBuf) itemsCap() int { return len(buf.items) }

// RingBuf_Init initializes buf.
func (buf *queueRingBuf) RingBuf_Init() {
	buf.putIdx = 0
	buf.getIdx = 0
	buf.items = make([]Value, INITIAL_RING_BUF_CAPACITY)
	buf.numItems = 0
}

// RingBuf_At returns the item idx places into the buffer.
func (buf *queueRingBuf) RingBuf_At(idx int) Value {
	return buf.items[(buf.getIdx+idx)%buf.itemsCap()]
}

// resize_ringbuf resizes the underlying items array of buf to the new
// capacity and arranges the items contiguously in the new items array.
func (buf *queueRingBuf) resize_ringbuf(capacity int) {
	newCapacity := max(INITIAL_RING_BUF_CAPACITY, capacity)
	if newCapacity == buf.itemsCap() {
		return
	}

	newItems := make([]Value, newCapacity)

	// Copy the "tail" of the old items array. This corresponds to "head" of
	// the abstract ring buffer.
	tailSize := min(buf.numItems, buf.itemsCap()-buf.getIdx)
	if tailSize > 0 {
		copy(newItems, buf.items[buf.getIdx:buf.getIdx+tailSize])
	}

	// Copy the "head" of the old items array, if any. This corresponds to the
	// "tail" of the abstract ring buffer.
	headSize := buf.numItems - tailSize
	if headSize > 0 {
		copy(newItems[tailSize:], buf.items[:headSize])
	}

	buf.items = newItems
	buf.getIdx = 0
	buf.putIdx = buf.numItems
}

// RingBuf_Get returns the head of the buffer.
func (buf *queueRingBuf) RingBuf_Get() Value {
	if buf.numItems < buf.itemsCap()/4 {
		// Items is less than 25% occupied, shrink it by 50%. This allows for
		// growth without immediately needing to resize the underlying items
		// array.
		buf.resize_ringbuf(buf.itemsCap() / 2)
	}

	item := buf.items[buf.getIdx]
	buf.items[buf.getIdx] = NULL
	buf.getIdx = (buf.getIdx + 1) % buf.itemsCap()
	buf.numItems--
	return item
}

// RingBuf_Put puts item at the tail of the buffer, growing it when it is
// full.
func (buf *queueRingBuf) RingBuf_Put(item Value) {
	if buf.numItems == buf.itemsCap() {
		// Buffer is full, grow it.
		buf.resize_ringbuf(buf.itemsCap() * 2)
	}
	buf.items[buf.putIdx] = item
	buf.putIdx = (buf.putIdx + 1) % buf.itemsCap()
	buf.numItems++
}

// RingBuf_Len returns the number of items in the buffer.
func (buf *queueRingBuf) RingBuf_Len() int {
	return buf.numItems
}

// RingBuf_IsEmpty reports whether the buffer is empty.
func (buf *queueRingBuf) RingBuf_IsEmpty() bool {
	return buf.numItems == 0
}

// simplequeueobject is a SimpleQueue (CPython's simplequeueobject).
type simplequeueobject struct {
	Object

	// Are there threads waiting for items. orochi: the parking lot
	// compares the words of its waiters, which have 4 bytes (lock.go),
	// where C's bool has one.
	hasThreadsWaiting uint32

	// Items in the queue
	buf queueRingBuf

	weakreflist *weakrefList
}

func castSimpleQueue(v Value) *simplequeueobject { return cast[simplequeueobject](v.O) }

// SimpleQueueType is the type of SimpleQueue (C's per-module type; see
// the header).
var SimpleQueueType TypeObject

const simplequeue_new__doc__ = "SimpleQueue()\n--\n\nSimple, unbounded, reentrant FIFO queue."

// simplequeue_new_impl is the implementation of _queue.SimpleQueue.
func simplequeue_new_impl(ts *ThreadState, typ *TypeObject) Value {
	op := PyType_GenericAlloc(ts, typ, 0) // type->tp_alloc(type, 0)
	if op.IsNULL() {
		return NULL
	}
	self := castSimpleQueue(op)
	self.buf.RingBuf_Init()

	return op
}

// simplequeue_new is the clinic wrapper of SimpleQueueType's __new__: the
// arguments are only wrong when the type is SimpleQueue itself or its
// __init__ is SimpleQueue's, so that a subclass's __init__ can take them.
func simplequeue_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	baseTp := &SimpleQueueType

	if (typ == baseTp || isFunc(typ.TpInit, baseTp.TpInit)) &&
		!_PyArg_NoPositional(ts, "SimpleQueue", args) {
		return NULL
	}
	if (typ == baseTp || isFunc(typ.TpInit, baseTp.TpInit)) &&
		!_PyArg_NoKeywords(ts, "SimpleQueue", kwargs) {
		return NULL
	}
	return simplequeue_new_impl(ts, typ)
}

// queueHandoffData is the HandoffData of a put: the item to hand to a
// waiting thread, if there is one.
type queueHandoffData struct {
	handedOff bool
	queue     *simplequeueobject
	item      Value
}

// maybe_handoff_item is the unpark callback of put: when a thread waits
// on the queue, it takes the item directly.
func queue_maybe_handoff_item(arg any, park_arg any, has_more_waiters int) {
	data := arg.(*queueHandoffData)
	if park_arg == nil {
		// No threads were waiting
		data.handedOff = false
	} else {
		// There was at least one waiting thread, hand off the item
		item := park_arg.(*Value)
		*item = data.item
		data.handedOff = true
	}
	data.queue.hasThreadsWaiting = uint32(has_more_waiters)
}

const _queue_SimpleQueue_put__doc__ = "put($self, /, item, block=True, timeout=None)\n" +
	"--\n" +
	"\n" +
	"Put the item on the queue.\n" +
	"\n" +
	"The optional 'block' and 'timeout' arguments are ignored, as this\n" +
	"method never blocks.  They are provided for compatibility with the\n" +
	"Queue class."

var _queue_SimpleQueue_put_parser = _PyArg_Parser{
	keywords: []string{"item", "block", "timeout"},
	fname:    "put",
}

// _queue_SimpleQueue_put_impl is the implementation of SimpleQueue.put.
func _queue_SimpleQueue_put_impl(ts *ThreadState, self *simplequeueobject, item Value, block int, timeout Value) Value {
	data := &queueHandoffData{
		item:  item,
		queue: self,
	}
	if self.hasThreadsWaiting != 0 {
		// Try to hand the item off directly if there are threads waiting
		_PyParkingLot_Unpark(unsafe.Pointer(&self.hasThreadsWaiting), queue_maybe_handoff_item, data)
	}
	if !data.handedOff {
		self.buf.RingBuf_Put(item)
	}
	return Py_None
}

// _queue_SimpleQueue_put is the clinic wrapper of SimpleQueue.put.
func _queue_SimpleQueue_put(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var returnValue Value
	var argsbuf [3]Value
	nargs := builtinNargs(args, kwnames)
	noptargs := len(args) - 1
	var item Value
	block := 1
	timeout := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_queue_SimpleQueue_put_parser,
		/*minpos*/ 1 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	item = args[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[1].IsNULL() {
		block = PyObject_IsTrue(ts, args[1])
		if block < 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	timeout = args[2]
skip_optional_pos:
	returnValue = _queue_SimpleQueue_put_impl(ts, castSimpleQueue(self), item, block, timeout)

exit:
	return returnValue
}

const _queue_SimpleQueue_put_nowait__doc__ = "put_nowait($self, /, item)\n" +
	"--\n" +
	"\n" +
	"Put an item into the queue without blocking.\n" +
	"\n" +
	"This is exactly equivalent to `put(item)` and is only provided\n" +
	"for compatibility with the Queue class."

var _queue_SimpleQueue_put_nowait_parser = _PyArg_Parser{
	keywords: []string{"item"},
	fname:    "put_nowait",
}

// _queue_SimpleQueue_put_nowait_impl is the implementation of
// SimpleQueue.put_nowait.
func _queue_SimpleQueue_put_nowait_impl(ts *ThreadState, self *simplequeueobject, item Value) Value {
	return _queue_SimpleQueue_put_impl(ts, self, item, 0, Py_None)
}

// _queue_SimpleQueue_put_nowait is the clinic wrapper of
// SimpleQueue.put_nowait.
func _queue_SimpleQueue_put_nowait(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var returnValue Value
	var argsbuf [1]Value
	nargs := builtinNargs(args, kwnames)
	var item Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_queue_SimpleQueue_put_nowait_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	item = args[0]
	returnValue = _queue_SimpleQueue_put_nowait_impl(ts, castSimpleQueue(self), item)

exit:
	return returnValue
}

// empty_error raises the Empty exception of the module and returns NULL.
// orochi: C reaches it through the defining class of the method; here
// the state is the interpreter's (see the header).
func queue_empty_error(ts *ThreadState) Value {
	state := simplequeue_get_state(ts)
	PyErr_SetNone(ts, asType(state.EmptyError))
	return NULL
}

const _queue_SimpleQueue_get__doc__ = "get($self, /, block=True, timeout=None)\n" +
	"--\n" +
	"\n" +
	"Remove and return an item from the queue.\n" +
	"\n" +
	"If optional args 'block' is true and 'timeout' is None (the\n" +
	"default), block if necessary until an item is available.  If\n" +
	"'timeout' is a non-negative number, it blocks at most 'timeout'\n" +
	"seconds and raises the Empty exception if no item was available\n" +
	"within that time.\n" +
	"Otherwise ('block' is false), return an item if one is immediately\n" +
	"available, else raise the Empty exception ('timeout' is ignored\n" +
	"in that case)."

var _queue_SimpleQueue_get_parser = _PyArg_Parser{
	keywords: []string{"block", "timeout"},
	fname:    "get",
}

// _queue_SimpleQueue_get_impl is the implementation of SimpleQueue.get.
func _queue_SimpleQueue_get_impl(ts *ThreadState, self *simplequeueobject, block int, timeout_obj Value) Value {
	var endtime PyTime_t = 0

	if block != 0 && !Is(timeout_obj, Py_None) {
		/* With timeout */
		var timeout PyTime_t
		if _PyTime_FromSecondsObject(ts, &timeout,
			timeout_obj, _PyTime_ROUND_CEILING) < 0 {
			return NULL
		}
		if timeout < 0 {
			PyErr_SetString(ts, PyExc_ValueError,
				"'timeout' must be a non-negative number")
			return NULL
		}
		endtime = _PyDeadline_Init(timeout)
	}

	for {
		if !self.buf.RingBuf_IsEmpty() {
			return self.buf.RingBuf_Get()
		}

		if block == 0 {
			return queue_empty_error(ts)
		}

		var timeout_ns PyTime_t = -1
		if endtime != 0 {
			timeout_ns = _PyDeadline_Get(endtime)
			if timeout_ns < 0 {
				return queue_empty_error(ts)
			}
		}

		waiting := uint32(1)
		self.hasThreadsWaiting = waiting

		var item Value = NULL
		st := _PyParkingLot_Park(ts, unsafe.Pointer(&self.hasThreadsWaiting), unsafe.Pointer(&waiting),
			unsafe.Sizeof(waiting), timeout_ns, &item,
			/* detach */ 1)
		switch st {
		case Py_PARK_OK:
			return item
		case Py_PARK_TIMEOUT:
			return queue_empty_error(ts)
		case Py_PARK_INTR:
			// Interrupted
			if Py_MakePendingCalls(ts) < 0 {
				return NULL
			}
		case Py_PARK_AGAIN:
			// This should be impossible with the current implementation of
			// PyParkingLot, but would be possible if critical sections /
			// the GIL were released before the thread was added to the
			// internal thread queue in the parking lot.
		default:
			panic("orochi: unexpected parking lot status")
		}
	}
}

// _queue_SimpleQueue_get is the clinic wrapper of SimpleQueue.get.
// orochi: C's method is METH_METHOD for the defining class, which
// empty_error reaches the module through; here the state is the
// interpreter's (see the header), and the method is METH_FASTCALL.
func _queue_SimpleQueue_get(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var returnValue Value
	var argsbuf [2]Value
	nargs := builtinNargs(args, kwnames)
	noptargs := len(args)
	block := 1
	timeout_obj := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_queue_SimpleQueue_get_parser,
		/*minpos*/ 0 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[0].IsNULL() {
		block = PyObject_IsTrue(ts, args[0])
		if block < 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	timeout_obj = args[1]
skip_optional_pos:
	returnValue = _queue_SimpleQueue_get_impl(ts, castSimpleQueue(self), block, timeout_obj)

exit:
	return returnValue
}

const _queue_SimpleQueue_get_nowait__doc__ = "get_nowait($self, /)\n" +
	"--\n" +
	"\n" +
	"Remove and return an item from the queue without blocking.\n" +
	"\n" +
	"Only get an item if one is immediately available. Otherwise\n" +
	"raise the Empty exception."

// _queue_SimpleQueue_get_nowait_impl is the implementation of
// SimpleQueue.get_nowait.
func _queue_SimpleQueue_get_nowait_impl(ts *ThreadState, self *simplequeueobject) Value {
	return _queue_SimpleQueue_get_impl(ts, self, 0, Py_None)
}

// _queue_SimpleQueue_get_nowait is the clinic wrapper of
// SimpleQueue.get_nowait.
func _queue_SimpleQueue_get_nowait(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	if builtinNargs(args, kwnames) != 0 || (kwnames != nil && len(kwnames.ObItem) != 0) {
		PyErr_SetString(ts, PyExc_TypeError, "get_nowait() takes no arguments")
		return NULL
	}
	return _queue_SimpleQueue_get_nowait_impl(ts, castSimpleQueue(self))
}

const _queue_SimpleQueue_empty__doc__ = "empty($self, /)\n" +
	"--\n" +
	"\n" +
	"Return True if the queue is empty, False otherwise (not reliable!)."

// _queue_SimpleQueue_empty_impl is the implementation of
// SimpleQueue.empty.
func _queue_SimpleQueue_empty_impl(self *simplequeueobject) int {
	if self.buf.RingBuf_IsEmpty() {
		return 1
	}
	return 0
}

// _queue_SimpleQueue_empty is the clinic wrapper of SimpleQueue.empty
// (METH_NOARGS).
func _queue_SimpleQueue_empty(ts *ThreadState, self Value) Value {
	ret := _queue_SimpleQueue_empty_impl(castSimpleQueue(self))
	return PyBool_FromLong(ret != 0)
}

const _queue_SimpleQueue_qsize__doc__ = "qsize($self, /)\n" +
	"--\n" +
	"\n" +
	"Return the approximate size of the queue (not reliable!)."

// _queue_SimpleQueue_qsize_impl is the implementation of
// SimpleQueue.qsize.
func _queue_SimpleQueue_qsize_impl(self *simplequeueobject) int {
	return self.buf.RingBuf_Len()
}

const _queue_SimpleQueue___sizeof____doc__ = "__sizeof__($self, /)\n" +
	"--\n" +
	"\n" +
	"Returns size in memory, in bytes."

// _queue_SimpleQueue___sizeof___impl is the implementation of
// SimpleQueue.__sizeof__. orochi: the sizes are CPython's on a 64-bit
// POSIX system: sizeof(simplequeueobject) is 72 and a PyObject* is 8.
func _queue_SimpleQueue___sizeof___impl(self *simplequeueobject) int {
	return 72 + self.buf.itemsCap()*8
}

// _queue_SimpleQueue___sizeof__ is the clinic wrapper of
// SimpleQueue.__sizeof__ (METH_NOARGS).
func _queue_SimpleQueue___sizeof__(ts *ThreadState, self Value) Value {
	return PyLong_FromSsize_t(_queue_SimpleQueue___sizeof___impl(castSimpleQueue(self)))
}

// _queue_SimpleQueue_qsize is the clinic wrapper of SimpleQueue.qsize
// (METH_NOARGS).
func _queue_SimpleQueue_qsize(ts *ThreadState, self Value) Value {
	ret := _queue_SimpleQueue_qsize_impl(castSimpleQueue(self))
	if ret == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromSsize_t(ret)
}

var (
	_QUEUE_SIMPLEQUEUE_EMPTY_METHODDEF      = PyMethodDef{MlName: "empty", MlMeth: methNoargs(_queue_SimpleQueue_empty), MlFlags: METH_NOARGS, MlDoc: _queue_SimpleQueue_empty__doc__}
	_QUEUE_SIMPLEQUEUE_GET_METHODDEF        = PyMethodDef{MlName: "get", MlMeth: methFastcallKw(_queue_SimpleQueue_get), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _queue_SimpleQueue_get__doc__}
	_QUEUE_SIMPLEQUEUE_GET_NOWAIT_METHODDEF = PyMethodDef{MlName: "get_nowait", MlMeth: methFastcallKw(_queue_SimpleQueue_get_nowait), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _queue_SimpleQueue_get_nowait__doc__}
	_QUEUE_SIMPLEQUEUE_PUT_METHODDEF        = PyMethodDef{MlName: "put", MlMeth: methFastcallKw(_queue_SimpleQueue_put), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _queue_SimpleQueue_put__doc__}
	_QUEUE_SIMPLEQUEUE_PUT_NOWAIT_METHODDEF = PyMethodDef{MlName: "put_nowait", MlMeth: methFastcallKw(_queue_SimpleQueue_put_nowait), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _queue_SimpleQueue_put_nowait__doc__}
	_QUEUE_SIMPLEQUEUE_QSIZE_METHODDEF      = PyMethodDef{MlName: "qsize", MlMeth: methNoargs(_queue_SimpleQueue_qsize), MlFlags: METH_NOARGS, MlDoc: _queue_SimpleQueue_qsize__doc__}
	_QUEUE_SIMPLEQUEUE___SIZEOF___METHODDEF = PyMethodDef{MlName: "__sizeof__", MlMeth: methNoargs(_queue_SimpleQueue___sizeof__), MlFlags: METH_NOARGS, MlDoc: _queue_SimpleQueue___sizeof____doc__}
)

var simplequeue_methods = []PyMethodDef{
	_QUEUE_SIMPLEQUEUE_EMPTY_METHODDEF,
	_QUEUE_SIMPLEQUEUE_GET_METHODDEF,
	_QUEUE_SIMPLEQUEUE_GET_NOWAIT_METHODDEF,
	_QUEUE_SIMPLEQUEUE_PUT_METHODDEF,
	_QUEUE_SIMPLEQUEUE_PUT_NOWAIT_METHODDEF,
	_QUEUE_SIMPLEQUEUE_QSIZE_METHODDEF,
	_QUEUE_SIMPLEQUEUE___SIZEOF___METHODDEF,
	{MlName: "__class_getitem__", MlMeth: methO(Py_GenericAlias), MlFlags: METH_O | METH_CLASS, MlDoc: "SimpleQueues are generic over the type of their contents"},
}

func init() {
	// simplequeue_spec. orochi: the type is static (see the header);
	// the __weaklistoffset__ member is the weakreflist of the layout.
	SimpleQueueType = TypeObject{
		TpName:      "_queue.SimpleQueue",
		specSlots:   true,
		TpBasicsize: 72, // sizeof(simplequeueobject)
		TpDoc:       simplequeue_new__doc__,
		TpMethods:   simplequeue_methods,
		TpNew:       simplequeue_new,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpWeaklistoffset: 64, // offsetof(simplequeueobject, weakreflist)
		layout:           layoutOfWeak(0, func(o *simplequeueobject) **weakrefList { return &o.weakreflist }),
	}
	registerStaticType(&SimpleQueueType)

	PyImport_AppendInittab("_queue", PyInit__queue)
}

const queue_module_doc = "C implementation of the Python queue module.\n" +
	"This module is an implementation detail, please do not use it directly."

// queuemodule_exec is the Py_mod_exec slot of the _queue module.
func queuemodule_exec(ts *ThreadState, module Value) int {
	state := simplequeue_get_state(ts)

	// orochi: SimpleQueueType is static and ready (registerStaticType).

	if PyModule_AddObjectRef(ts, module, "Empty", state.EmptyError) < 0 {
		return -1
	}

	if PyModule_AddType(ts, module, &SimpleQueueType) < 0 {
		return -1
	}

	return 0
}

// queuemodule is the definition of the _queue module.
var queuemodule = PyModuleDef{
	MName:  "_queue",
	MDoc:   queue_module_doc,
	MExec:  queuemodule_exec,
	MSlots: perInterpreterGILModuleSlots,
}

// PyInit__queue makes the _queue module.
func PyInit__queue(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &queuemodule)
}
