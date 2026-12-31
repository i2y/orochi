package asgi

import (
	"net/http"

	"github.com/i2y/orochi/internal/vm"
)

// session is what a request and a websocket have in common: a call of the
// application, app(scope, receive, send), in a task of the event loop. It is
// the Python object that the driver's coroutine tells the end of that call.
//
// The thread of the loop uses it with the GIL. The protocol's own fields say
// what it shares with the goroutine of the connection.
type session struct {
	vm.Object
	w     *worker
	proto protocol
	r     *http.Request
	addr  string // the server's, and unix: see web.LocalAddr
	unix  bool

	// receive and send are the callables that the application gets.
	receive, send channel

	// receivers and senders are the futures that calls of receive and send
	// wait for.
	receivers, senders []vm.Value

	raisedGone bool // a send raised ClientDisconnected

	task       vm.Value
	prev, next *session // in worker.live
}

// protocol is the part of a session that HTTP and websockets do differently.
// All its methods run in the thread of the loop, with the GIL.
type protocol interface {
	// scope returns the scope, or NULL with an exception set.
	scope(ts *vm.ThreadState) vm.Value
	// receiveStep and sendStep are the step of an awaited receive() and
	// send(message).
	receiveStep(ts *vm.ThreadState) (vm.Value, step)
	sendStep(ts *vm.ThreadState, message vm.Value) step
	// ended says that the application has returned result, or raised exc
	// (the other one is NULL).
	ended(ts *vm.ThreadState, result, exc vm.Value)
	// failed says that the application was not called: the server could not
	// make the scope or the task.
	failed()
	// began says that the session has reached the loop: from now on only
	// this worker can answer it.
	began()
	// refuse gives back a session that came too late, when the loop had
	// ended: another worker gets it.
	refuse()
	// goingAway says that the server is shutting down.
	goingAway()
}

// step is the outcome of a step of receive or send.
type step uint8

const (
	stepError step = iota // an exception is set
	stepDone
	stepWait // the call waits for the next event of its kind
)

func (s *session) init(w *worker, proto protocol, r *http.Request, addr string, unix bool) {
	s.ObType = &sessionType
	s.w, s.proto, s.r, s.addr, s.unix = w, proto, r, addr, unix
	s.receive = channel{Object: vm.Object{ObType: &receiveType}, s: s}
	s.send = channel{Object: vm.Object{ObType: &sendType}, s: s}
}

// begin calls the application for s in a new task, whose first step it runs
// at once. It returns false with an exception that ends the loop.
func (w *worker) begin(ts *vm.ThreadState, s *session) bool {
	s.prev, s.next = w.live.prev, &w.live
	s.prev.next, s.next.prev = s, s
	w.nlive++
	s.proto.began()

	scope := s.proto.scope(ts)
	if scope.IsNULL() {
		return w.beginFailed(ts, s)
	}
	coro := vm.PyObject_Vectorcall(ts, w.run, []vm.Value{
		w.application, scope, vm.ValueOf(&s.receive), vm.ValueOf(&s.send), vm.ValueOf(s),
	}, nil)
	if coro.IsNULL() {
		return w.beginFailed(ts, s)
	}
	context := vm.PyContext_Copy(ts, w.context)
	var task vm.Value
	if w.factory.IsNULL() || vm.Is(w.factory, vm.Py_None) {
		task = vm.PyObject_Vectorcall(ts, w.taskType, []vm.Value{coro, w.loop, context, vm.Py_True}, w.names.kwTask)
	} else {
		task = vm.PyObject_VectorcallMethod(ts, w.names.createTask, []vm.Value{w.loop, coro, context}, w.names.kwContext)
	}
	if task.IsNULL() {
		return w.beginFailed(ts, s)
	}
	if s.next != nil {
		s.task = task
	}
	return true
}

// beginFailed ends s after an exception that is not the application's.
func (w *worker) beginFailed(ts *vm.ThreadState, s *session) bool {
	exc := vm.PyErr_GetRaisedException(ts)
	if s.next != nil {
		s.proto.failed()
		w.end(s)
	}
	if !vm.PyErr_GivenExceptionMatches(ts, exc, vm.TypeValue(vm.PyExc_Exception)) {
		// KeyboardInterrupt and SystemExit leave the loop, as from a task.
		vm.PyErr_SetRaisedException(ts, exc)
		return false
	}
	w.logException(ts, "Exception in the ASGI server", exc)
	return true
}

// end takes s out of the sessions that live. It is called once, with the end
// of its task.
func (w *worker) end(s *session) {
	s.prev.next, s.next.prev = s.next, s.prev
	s.prev, s.next = nil, nil
	s.task = vm.NULL
	w.nlive--
	w.base.Release()
}

// sessionEnded is the method ended(result, exception) that the driver calls
// when the application has returned or raised.
func sessionEnded(ts *vm.ThreadState, self vm.Value, args []vm.Value) vm.Value {
	s := vm.ObjectOf[session](self)
	if len(args) != 2 || s.next == nil {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "ended() is the driver's, which calls it once")
		return vm.NULL
	}
	result, exc := args[0], args[1]
	if vm.Is(exc, vm.Py_None) {
		exc = vm.NULL
	} else {
		result = vm.NULL
	}
	s.proto.ended(ts, result, exc)
	s.w.end(s)
	if !s.w.checkStopped(ts) {
		return vm.NULL
	}
	return vm.Py_None
}

// logFailure logs the exception that the application raised, if it is an
// error.
func (s *session) logFailure(ts *vm.ThreadState, exc vm.Value) {
	if s.raisedGone && s.w.fromGone(ts, exc) {
		return // the client left: nobody's error
	}
	if (s.w.over || s.w.closing) && vm.PyErr_GivenExceptionMatches(ts, exc, s.w.cancelled) {
		return // the server ended it, and has said so
	}
	s.w.logException(ts, "Exception in ASGI application", exc)
}

// wakeAll makes the calls that wait for the futures in list go on.
func (s *session) wakeAll(ts *vm.ThreadState, list *[]vm.Value) bool {
	waiting := *list
	*list = nil
	for _, fut := range waiting {
		if !s.w.resolve(ts, fut, vm.Py_None) {
			return false
		}
	}
	return true
}

/* ----- receive and send */

// channel is one of the two callables of a session.
type channel struct {
	vm.Object
	s *session
}

// call is an awaitable: a call of receive or send. Like a coroutine, it does
// nothing before it is awaited.
type call struct {
	vm.Object
	s       *session
	message vm.Value // of send
	// fut and iter are the future that the call waits for, and its
	// iterator.
	fut, iter vm.Value
	sends     bool
	closed    bool
}

func receiveCall(ts *vm.ThreadState, callable vm.Value, args []vm.Value, kwnames *vm.TupleObject) vm.Value {
	if len(args) != 0 {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "receive() takes no arguments")
		return vm.NULL
	}
	return vm.ValueOf(&call{Object: vm.Object{ObType: &callType}, s: vm.ObjectOf[channel](callable).s})
}

func sendCall(ts *vm.ThreadState, callable vm.Value, args []vm.Value, kwnames *vm.TupleObject) vm.Value {
	if len(args) != 1 || kwnames != nil && len(kwnames.ObItem) == 1 && !vm.PyUnicode_EqualToUTF8(kwnames.ObItem[0], "message") {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "send() takes one argument, the message")
		return vm.NULL
	}
	return vm.ValueOf(&call{Object: vm.Object{ObType: &callType}, s: vm.ObjectOf[channel](callable).s, message: args[0], sends: true})
}

// waiters returns the list of the futures of the calls of the kind of a.
func (a *call) waiters() *[]vm.Value {
	if a.sends {
		return &a.s.senders
	}
	return &a.s.receivers
}

// callSend is the am_send of a call: one step.
func callSend(ts *vm.ThreadState, self, arg vm.Value, result *vm.Value) vm.PySendResult {
	a := vm.ObjectOf[call](self)
	*result = vm.NULL
	if a.closed {
		vm.PyErr_SetString(ts, vm.PyExc_RuntimeError, "cannot reuse already awaited coroutine")
		return vm.PYGEN_ERROR
	}
	if !a.iter.IsNULL() {
		// The future is done, or the caller did not wait for it.
		if r := vm.PyIter_Send(ts, a.iter, vm.Py_None, result); r != vm.PYGEN_RETURN {
			if r == vm.PYGEN_ERROR {
				a.close()
			}
			return r
		}
		a.fut, a.iter = vm.NULL, vm.NULL
	}
	var value vm.Value
	var st step
	if a.sends {
		value, st = vm.Py_None, a.s.proto.sendStep(ts, a.message)
	} else {
		value, st = a.s.proto.receiveStep(ts)
	}
	switch st {
	case stepDone:
		a.close()
		*result = value
		return vm.PYGEN_RETURN
	case stepWait:
		if r, ok := a.wait(ts, result); ok {
			return r
		}
	}
	a.close()
	return vm.PYGEN_ERROR
}

// wait makes a wait for the next event of its kind: it yields a future to
// the task.
func (a *call) wait(ts *vm.ThreadState, result *vm.Value) (vm.PySendResult, bool) {
	fut := a.s.w.newFuture(ts)
	if fut.IsNULL() {
		return 0, false
	}
	iter := vm.PyObject_GetIter(ts, fut)
	if iter.IsNULL() {
		return 0, false
	}
	a.fut, a.iter = fut, iter
	list := a.waiters()
	*list = append(*list, fut)
	r := vm.PyIter_Send(ts, iter, vm.Py_None, result)
	return r, r != vm.PYGEN_ERROR
}

// close ends a, whose future, if it has one, nobody waits for any more.
func (a *call) close() {
	a.closed = true
	a.message, a.iter = vm.NULL, vm.NULL
	if a.fut.IsNULL() {
		return
	}
	list := a.waiters()
	for i, fut := range *list {
		if vm.Is(fut, a.fut) {
			*list = append((*list)[:i], (*list)[i+1:]...)
			break
		}
	}
	a.fut = vm.NULL
}

func callIternext(ts *vm.ThreadState, self vm.Value) vm.Value {
	return callSendMethod(ts, self, vm.Py_None)
}

// callSendMethod is the method send.
func callSendMethod(ts *vm.ThreadState, self, arg vm.Value) vm.Value {
	var result vm.Value
	switch callSend(ts, self, arg, &result) {
	case vm.PYGEN_NEXT:
		return result
	case vm.PYGEN_RETURN:
		vm.X_PyGen_SetStopIterationValue(ts, result)
	}
	return vm.NULL
}

// callThrow is the method throw: the exception goes through the future, or
// ends the call.
func callThrow(ts *vm.ThreadState, self vm.Value, args []vm.Value) vm.Value {
	a := vm.ObjectOf[call](self)
	if a.closed {
		vm.PyErr_SetString(ts, vm.PyExc_RuntimeError, "cannot reuse already awaited coroutine")
		return vm.NULL
	}
	if a.iter.IsNULL() {
		// The iterator of a future raises what it is given.
		fut := a.s.w.newFuture(ts)
		if fut.IsNULL() {
			return vm.NULL
		}
		if a.iter = vm.PyObject_GetIter(ts, fut); a.iter.IsNULL() {
			return vm.NULL
		}
	}
	r := vm.PyObject_CallMethodObjArgs(ts, a.iter, a.s.w.names.throw, args...)
	a.close()
	return r
}

func callClose(ts *vm.ThreadState, self vm.Value) vm.Value {
	vm.ObjectOf[call](self).close()
	return vm.Py_None
}

/* ----- the types */

// host marks the layouts of the types: gc.get_referents does not look for
// Python objects in the requests and connections that their instances refer
// to.
type host struct{}

var sessionType, receiveType, sendType, callType, workerType, jobType, handType vm.TypeObject

var call_slots = vm.TypeSlots{
	PyAsyncMethods: vm.PyAsyncMethods{AmAwait: vm.PyObject_SelfIter, AmSend: callSend},
}

func init() {
	const flags = vm.Py_TPFLAGS_DEFAULT | vm.Py_TPFLAGS_HAVE_GC | vm.Py_TPFLAGS_DISALLOW_INSTANTIATION
	sessionType = vm.TypeObject{
		TpName:      "orochi._asgi.Session",
		TpBasicsize: 64,
		TpGetattro:  vm.PyObject_GenericGetAttr,
		TpFlags:     flags,
		TpMethods: []vm.PyMethodDef{
			{MlName: "ended", MlMeth: vm.MethFastcall(sessionEnded), MlFlags: vm.METH_FASTCALL},
		},
	}
	vm.SetLayout(&sessionType, vm.NewHostLayout[session](host{}))

	receiveType = vm.TypeObject{
		TpName:      "orochi._asgi.receive",
		TpBasicsize: 64,
		TpGetattro:  vm.PyObject_GenericGetAttr,
		TpFlags:     flags,
		TpCall:      receiveCall,
	}
	vm.SetLayout(&receiveType, vm.NewHostLayout[channel](host{}))
	sendType = vm.TypeObject{
		TpName:      "orochi._asgi.send",
		TpBasicsize: 64,
		TpGetattro:  vm.PyObject_GenericGetAttr,
		TpFlags:     flags,
		TpCall:      sendCall,
	}
	vm.SetLayout(&sendType, vm.NewHostLayout[channel](host{}))

	callType = vm.TypeObject{
		TpName:      "orochi._asgi.call",
		TpBasicsize: 64,
		TpGetattro:  vm.PyObject_GenericGetAttr,
		TpFlags:     flags,
		TpIter:      vm.PyObject_SelfIter,
		TpIternext:  callIternext,
		TypeSlots:   &call_slots,
		TpMethods: []vm.PyMethodDef{
			{MlName: "send", MlMeth: vm.MethO(callSendMethod), MlFlags: vm.METH_O},
			{MlName: "throw", MlMeth: vm.MethFastcall(callThrow), MlFlags: vm.METH_FASTCALL},
			{MlName: "close", MlMeth: vm.MethNoargs(callClose), MlFlags: vm.METH_NOARGS},
		},
	}
	vm.SetLayout(&callType, vm.NewHostLayout[call](host{}))

	workerType = vm.TypeObject{
		TpName:      "orochi._asgi.Worker",
		TpBasicsize: 64,
		TpGetattro:  vm.PyObject_GenericGetAttr,
		TpFlags:     flags,
		TpMethods:   workerMethods,
	}
	vm.SetLayout(&workerType, vm.NewHostLayout[worker](host{}))

	jobType = vm.TypeObject{
		TpName:      "orochi._asgi.Job",
		TpBasicsize: 64,
		TpGetattro:  vm.PyObject_GenericGetAttr,
		TpFlags:     flags,
		TpMethods:   jobMethods,
	}
	vm.SetLayout(&jobType, vm.NewHostLayout[job](host{}))

	handType = vm.TypeObject{
		TpName:      "orochi._asgi.Hand",
		TpBasicsize: 64,
		TpGetattro:  vm.PyObject_GenericGetAttr,
		TpFlags:     flags,
		TpMethods:   handMethods,
	}
	vm.SetLayout(&handType, vm.NewHostLayout[hand](host{}))

	for _, t := range []*vm.TypeObject{&sessionType, &receiveType, &sendType, &callType, &workerType, &jobType, &handType} {
		vm.RegisterStaticType(t)
	}
}
