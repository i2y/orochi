package asgi

import (
	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/internal/web"
)

// workerMethods are the methods with which the driver (orochi._asgi) reaches
// the worker.
var workerMethods = []vm.PyMethodDef{
	{MlName: "attach", MlMeth: vm.MethO(workerAttach), MlFlags: vm.METH_O},
	{MlName: "start", MlMeth: vm.MethFastcall(workerStart), MlFlags: vm.METH_FASTCALL},
	{MlName: "fail", MlMeth: vm.MethO(workerFail), MlFlags: vm.METH_O},
	{MlName: "log", MlMeth: vm.MethO(workerLog), MlFlags: vm.METH_O},
	{MlName: "select", MlMeth: vm.MethFastcall(workerSelect), MlFlags: vm.METH_FASTCALL},
	{MlName: "watch", MlMeth: vm.MethFastcall(workerWatch), MlFlags: vm.METH_FASTCALL},
	{MlName: "task_factory", MlMeth: vm.MethO(workerTaskFactory), MlFlags: vm.METH_O},
	{MlName: "wake", MlMeth: vm.MethNoargs(workerWake), MlFlags: vm.METH_NOARGS},
	{MlName: "closing", MlMeth: vm.MethNoargs(workerClosing), MlFlags: vm.METH_NOARGS},
	{MlName: "tasks", MlMeth: vm.MethNoargs(workerTasks), MlFlags: vm.METH_NOARGS},
	{MlName: "job", MlMeth: vm.MethFastcall(workerJob), MlFlags: vm.METH_FASTCALL},
	{MlName: "hand_over", MlMeth: vm.MethO(workerHandOver), MlFlags: vm.METH_O},
	{MlName: "keep", MlMeth: vm.MethO(workerKeep), MlFlags: vm.METH_O},
	{MlName: "call", MlMeth: vm.MethFastcall(workerCall), MlFlags: vm.METH_FASTCALL},
	{MlName: "idle", MlMeth: vm.MethO(workerIdle), MlFlags: vm.METH_O},
	{MlName: "dismiss", MlMeth: vm.MethNoargs(workerDismiss), MlFlags: vm.METH_NOARGS},
}

func workerOf(self vm.Value) *worker { return vm.ObjectOf[worker](self) }

// workerAttach is attach(loop), at the end of the __init__ of the loop.
func workerAttach(ts *vm.ThreadState, self, loop vm.Value) vm.Value {
	w := workerOf(self)
	if w.port != nil || ts != w.ts {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "attach() is the driver's, which calls it once")
		return vm.NULL
	}
	w.port = vm.PyHostPort_New(ts, loop, func() { w.post(evWorks, nil) })
	return vm.Py_None
}

// workerStart is start(loop, application, state, run, stopped, log_error,
// ClientDisconnected): the application has started, and requests can come.
func workerStart(ts *vm.ThreadState, self vm.Value, args []vm.Value) vm.Value {
	w := workerOf(self)
	if len(args) != 7 || w.started {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "start() is the driver's, which calls it once")
		return vm.NULL
	}
	if !vm.PyDict_Check(args[2]) {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "the state must be a dict")
		return vm.NULL
	}
	w.loop, w.application, w.state, w.run = args[0], args[1], args[2], args[3]
	w.stopped, w.logError, w.goneError = args[4], args[5], args[6]
	if w.futureType = vm.PyImport_ImportModuleAttrString(ts, "asyncio", "Future"); w.futureType.IsNULL() {
		return vm.NULL
	}
	if w.taskType = vm.PyImport_ImportModuleAttrString(ts, "asyncio", "Task"); w.taskType.IsNULL() {
		return vm.NULL
	}
	if w.cancelled = vm.PyImport_ImportModuleAttrString(ts, "asyncio", "CancelledError"); w.cancelled.IsNULL() {
		return vm.NULL
	}
	if w.context = vm.PyContext_CopyCurrent(ts); w.context.IsNULL() {
		return vm.NULL
	}
	w.started = true
	w.base.Ready()
	if !w.checkStopped(ts) { // the pool's Stop came before
		return vm.NULL
	}
	return vm.Py_None
}

// workerFail is fail(text): the start failed.
func workerFail(ts *vm.ThreadState, self, text vm.Value) vm.Value {
	workerOf(self).failure = web.Str(ts, text)
	return vm.Py_None
}

// workerLog is log(text).
func workerLog(ts *vm.ThreadState, self, text vm.Value) vm.Value {
	workerOf(self).log(web.Str(ts, text))
	return vm.Py_None
}

// workerSelect is select(timeout=None), the select of the loop's selector.
func workerSelect(ts *vm.ThreadState, self vm.Value, args []vm.Value) vm.Value {
	timeout := vm.Py_None
	if len(args) > 0 {
		timeout = args[0]
	}
	return workerOf(self).selectEvents(ts, timeout)
}

// workerWatch is watch(fd, old, events, key): the loop's selector watches
// the descriptor fd for events, and for old no more. key is its SelectorKey.
func workerWatch(ts *vm.ThreadState, self vm.Value, args []vm.Value) vm.Value {
	w := workerOf(self)
	if len(args) != 4 {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "watch() takes 4 arguments")
		return vm.NULL
	}
	fd, old, events := vm.PyLong_AsInt(ts, args[0]), vm.PyLong_AsInt(ts, args[1]), vm.PyLong_AsInt(ts, args[2])
	if vm.PyErr_Occurred(ts) != nil {
		return vm.NULL
	}
	if w.watcher == nil {
		if w.watcher = vm.NewFDWatcher(ts); w.watcher == nil {
			return vm.NULL
		}
		w.keys = make(map[int]watchedKey)
	}
	if w.watcher.Set(ts, fd, old, events) < 0 {
		return vm.NULL
	}
	if events == 0 {
		delete(w.keys, fd)
	} else {
		w.keys[fd] = watchedKey{key: args[3], events: events}
	}
	return vm.Py_None
}

// workerTaskFactory is task_factory(factory): the loop has a new task
// factory, or None.
func workerTaskFactory(ts *vm.ThreadState, self, factory vm.Value) vm.Value {
	workerOf(self).factory = factory
	return vm.Py_None
}

// workerWake is wake(): the loop returns from its select, or does not block
// in the next one. Any thread calls it.
func workerWake(ts *vm.ThreadState, self vm.Value) vm.Value {
	workerOf(self).kick()
	return vm.Py_None
}

// workerClosing is closing(): the loop has ended, and its tasks will be
// cancelled. Requests that have not begun go to another worker.
func workerClosing(ts *vm.ThreadState, self vm.Value) vm.Value {
	w := workerOf(self)
	w.closing = true
	w.base.Retire()
	return vm.Py_None
}

// workerTasks is tasks(): the tasks of the sessions that live.
func workerTasks(ts *vm.ThreadState, self vm.Value) vm.Value {
	w := workerOf(self)
	list := vm.PyList_New(0)
	for s := w.live.next; s != &w.live; s = s.next {
		if !s.task.IsNULL() && vm.PyList_Append(ts, vm.ValueOf(list), s.task) < 0 {
			return vm.NULL
		}
	}
	return vm.ValueOf(list)
}
