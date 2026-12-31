//go:build (darwin || linux) && !orochi_nosqlite

package vm

import (
	"runtime/debug"
	"strings"
	"sync"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

// TestQueueMistakeWithWaiter makes a mistake while a queue between interpreters is
// locked, for which a thread of another interpreter waits with its own GIL: the end of
// the run gets that GIL.
func TestQueueMistakeWithWaiter(t *testing.T) {
	ts := newInitializedGuardedThreadState(t)
	PyEval_SaveThread(ts)
	locked := make(chan *_queue, 1)
	done := codeRun(ts, `
import threading
from concurrent import interpreters
q = interpreters.create_queue()
threads = []
for _ in range(2):
    i = interpreters.create()
    i.prepare_main(qid=q.id)
    i.exec('import _interpqueues')
    threads.append(threading.Thread(target=i.exec, args=('_interpqueues.put(qid, None, 1)',), daemon=True))
here()
for t in threads: t.start()
threading.Event().wait()
`, NULL, func(ts *ThreadState) {
		queue := _get_global_queues(ts).head.queue
		queue.mutex.Lock()
		locked <- queue
	})
	queue := within(t, "the queue", locked)
	if !comesTrue(func() bool { return queue.num_waiters.Load() == 2 }) {
		t.Fatal("the threads do not wait for the queue")
	}
	queue.items.first, queue.items.count = &_queueitem{}, 1 // and no last one
	queue.mutex.Unlock()
	if r := within(t, "the run", done); r != any(runExit{}) {
		t.Errorf("the run went on: %v", r)
	}
	if f := PyInterpreterState_Fault(ts.interp); f == nil || !strings.HasPrefix(f.Where, "vm._queue_add (") {
		t.Errorf("the fault is %+v", f)
	}
	returns(t, func() { PyRuntime_CloseEnded(ts) })
}

// TestQueueMistakes makes a mistake in each function that locks a queue: neither the lock
// nor the mark of a waiter stays, for which other threads wait.
func TestQueueMistakes(t *testing.T) {
	ts := newInitializedThreadState(t)
	id := ts.interp.id
	for name, f := range map[string]func(queues *_queues, qid int64, queue *_queue){
		"put": func(queues *_queues, qid int64, queue *_queue) {
			queue.items.last = nil
			queue_put(ts, queues, qid, Py_None, UNBOUND_REPLACE, 0)
		},
		"get": func(queues *_queues, qid int64, _ *_queue) {
			var v Value
			queue_get(ts, queues, qid, &v, nil)
		},
		"maxsize": func(queues *_queues, qid int64, _ *_queue) { queue_get_maxsize(queues, qid, nil) },
		"full":    func(queues *_queues, qid int64, _ *_queue) { queue_is_full(queues, qid, nil) },
		"count":   func(queues *_queues, qid int64, _ *_queue) { queue_get_count(queues, qid, nil) },
		"clear": func(queues *_queues, _ int64, queue *_queue) {
			*queue.items.first = _queueitem{interpid: id, data: &_PyXIData_t{}, unboundop: -1}
			_queues_clear_interpreter(ts, queues, id)
		},
	} {
		queues := new(_queues)
		_queues_init(queues, new(sync.Mutex))
		queue := &_queue{alive: 1}
		queue.items.first, queue.items.count = &_queueitem{}, 1
		queue.items.last = queue.items.first
		qid := _queues_add(queues, queue)
		if r := panicOf(func() { f(queues, qid, queue) }); r == nil {
			t.Errorf("%s: no mistake", name)
		}
		if !queue.mutex.TryLock() || !queues.mutex.TryLock() {
			t.Errorf("%s: a mutex is still locked", name)
		}
		if n := queue.num_waiters.Load(); n != 0 {
			t.Errorf("%s: %d waiters", name, n)
		}
	}
}

// TestSharedTypesMistakes makes a mistake in each function that locks the types whose
// objects all interpreters of the run can share: an entry of theirs refers to memory that
// cannot be read.
func TestSharedTypesMistakes(t *testing.T) {
	ts := newInitializedThreadState(t)
	data, err := unix.Mmap(-1, 0, unix.Getpagesize(), unix.PROT_NONE, unix.MAP_PRIVATE|unix.MAP_ANON)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Munmap(data)
	registry := &_PyXI_GET_GLOBAL_STATE(ts.interp).data_lookup.registry
	head := registry.head
	defer func() { registry.head = head }()
	registry.head = &_PyXIData_regitem_t{weakref: Value{O: (*Object)(unsafe.Pointer(unsafe.SliceData(data)))}, next: head}
	defer debug.SetPanicOnFault(debug.SetPanicOnFault(true))
	getdata := _PyXIData_getdata_t{basic: func(*ThreadState, Value, *_PyXIData_t) int { return 0 }}
	for name, f := range map[string]func(){
		"lookup":     func() { _PyXIData_Lookup(ts, Py_None) },
		"register":   func() { _PyXIData_RegisterClass(ts, typeValue(&PyLong_Type), getdata) },
		"unregister": func() { _PyXIData_UnregisterClass(ts, &PyLong_Type) },
	} {
		if r := panicOf(f); r == nil {
			t.Errorf("%s: no mistake", name)
		}
		if !registry.mutex.TryLock() {
			t.Errorf("%s: the types are still locked", name)
		}
		registry.mutex.Unlock()
	}
}
