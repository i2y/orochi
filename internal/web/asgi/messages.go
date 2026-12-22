package asgi

import (
	"strconv"

	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/internal/web"
)

// messageItem returns message[key], or NULL with an exception set.
func messageItem(ts *vm.ThreadState, message, key vm.Value) vm.Value {
	v, st := messageGet(ts, message, key)
	if st == stepDone && v.IsNULL() {
		return vm.PyObject_GetItem(ts, message, key) // the KeyError
	}
	return v
}

// messageGet returns message[key], or NULL when there is none.
func messageGet(ts *vm.ThreadState, message, key vm.Value) (vm.Value, step) {
	var v vm.Value
	var r int
	if vm.PyDict_CheckExact(message) {
		r = vm.PyDict_GetItemRef(ts, message, key, &v)
	} else {
		r = vm.PyMapping_GetOptionalItem(ts, message, key, &v)
	}
	if r < 0 {
		return vm.NULL, stepError
	}
	return v, stepDone
}

// messageType returns message["type"].
func messageType(ts *vm.ThreadState, n *names, message vm.Value) (string, bool) {
	v := messageItem(ts, message, n.typ)
	if v.IsNULL() {
		return "", false
	}
	if s, ok := vm.PyUnicode_AsGoString(v); ok {
		return s, true
	}
	return str(ts, v), true
}

// str returns str(v) for a message to a person.
func str(ts *vm.ThreadState, v vm.Value) string {
	s := vm.PyObject_Str(ts, v)
	if s.IsNULL() {
		vm.PyErr_Clear(ts)
		return "?"
	}
	text, _ := vm.PyUnicode_AsGoString(s)
	return text
}

// messageFlag returns the truth of message.get(key, False).
func messageFlag(ts *vm.ThreadState, message, key vm.Value) (bool, step) {
	v, st := messageGet(ts, message, key)
	if st != stepDone || v.IsNULL() {
		return false, st
	}
	truth := vm.PyObject_IsTrue(ts, v)
	if truth < 0 {
		return false, stepError
	}
	return truth > 0, stepDone
}

// messageBytes returns the bytes of message.get(key, b"").
func messageBytes(ts *vm.ThreadState, message, key vm.Value) (string, bool) {
	v, st := messageGet(ts, message, key)
	if st != stepDone {
		return "", false
	}
	if v.IsNULL() {
		return "", true
	}
	return bytesOf(ts, v)
}

// bytesOf returns the contents of the bytes-like object v. Those of a bytes
// object, which does not change, are not copied.
func bytesOf(ts *vm.ThreadState, v vm.Value) (string, bool) {
	if vm.PyBytes_Check(v) {
		return vm.PyBytes_AS_STRING(v), true
	}
	var view vm.Py_buffer
	if vm.PyObject_GetBuffer(ts, v, &view, vm.PyBUF_SIMPLE) < 0 {
		return "", false
	}
	s := string(view.Buf[:view.Len])
	vm.PyBuffer_Release(ts, &view)
	return s, true
}

// messageHeaders returns message.get("headers", ()), an iterable of pairs of
// bytes, as names and values.
func messageHeaders(ts *vm.ThreadState, n *names, message vm.Value) ([]string, bool) {
	v, st := messageGet(ts, message, n.headers)
	if st != stepDone {
		return nil, false
	}
	if v.IsNULL() || vm.Is(v, vm.Py_None) {
		return nil, true
	}
	list := v
	if !vm.PyList_CheckExact(v) && !vm.PyTuple_CheckExact(v) {
		if list = vm.PySequence_List(ts, v); list.IsNULL() {
			return nil, false
		}
	}
	items := vm.PySequence_Fast_ITEMS(list)
	pairs := make([]string, 0, 2*len(items))
	for i := 0; i < len(items); i++ {
		pair := vm.PySequence_Fast(ts, items[i], "a header must be a pair of a name and a value")
		if pair.IsNULL() {
			return nil, false
		}
		two := vm.PySequence_Fast_ITEMS(pair)
		if len(two) != 2 {
			vm.PyErr_SetString(ts, vm.PyExc_ValueError,
				"a header must be a pair of a name and a value, not "+strconv.Itoa(len(two))+" items")
			return nil, false
		}
		name, ok := bytesOf(ts, two[0])
		if !ok {
			return nil, false
		}
		value, ok := bytesOf(ts, two[1])
		if !ok {
			return nil, false
		}
		if !web.ValidHeaderName(name) {
			vm.PyErr_SetString(ts, vm.PyExc_RuntimeError, "Invalid HTTP header name.")
			return nil, false
		}
		if !web.ValidHeaderValue(value) {
			vm.PyErr_SetString(ts, vm.PyExc_RuntimeError, "Invalid HTTP header value.")
			return nil, false
		}
		pairs = append(pairs, name, value)
	}
	return pairs, true
}

// raiseGone raises ClientDisconnected, an OSError: what send() of the
// versions from 2.4 of the specification does once the client is gone.
func (w *worker) raiseGone(ts *vm.ThreadState) {
	exc := vm.PyObject_CallOneArg(ts, w.goneError, vm.PyUnicode_FromString("the client has disconnected"))
	if !exc.IsNULL() {
		vm.PyErr_SetObject(ts, vm.Py_TYPE(exc), exc)
	}
}

// fromGone reports whether exc is a ClientDisconnected, or was raised while
// one was handled.
func (w *worker) fromGone(ts *vm.ThreadState, exc vm.Value) bool {
	for range 100 {
		if exc.IsNULL() || vm.Is(exc, vm.Py_None) {
			return false
		}
		if vm.PyErr_GivenExceptionMatches(ts, exc, w.goneError) {
			return true
		}
		exc = vm.PyException_GetContext(exc)
	}
	return false
}
