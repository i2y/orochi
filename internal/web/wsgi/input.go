package wsgi

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"net/http"
	"syscall"
	"unsafe"

	"github.com/i2y/orochi/internal/vm"
)

// bodyReader reads the body of a request and counts its bytes.
type bodyReader struct{ q *request }

func (b bodyReader) Read(p []byte) (int, error) {
	if !b.q.enter() {
		return 0, errOver
	}
	defer b.q.leave()
	n, err := b.q.r.Body.Read(p)
	b.q.bodyRead += int64(n)
	return n, err
}

// readBody runs read, which reads the body, without the GIL. It returns
// false with an exception set for a client that sent less than it said.
func (q *request) readBody(ts *vm.ThreadState, read func(r *bufio.Reader) error) bool {
	save := vm.PyEval_SaveThread(ts)
	q.io.Lock()
	err := errOver
	if !q.isOver() {
		if q.body == nil {
			q.body = bufio.NewReader(bodyReader{q})
		}
		if err = q.guard(ts, func() error { return read(q.body) }); err == io.EOF {
			err = nil
		} else if err != nil {
			q.bodyErr = err
		}
	}
	q.io.Unlock()
	vm.PyEval_RestoreThread(save)
	var tooLarge *http.MaxBytesError
	switch {
	case err == nil:
		return true
	case err == errOver:
		vm.PyErr_SetString(ts, vm.PyExc_ValueError, "I/O operation on closed file.")
	case errors.As(err, &tooLarge):
		q.raiseLeft(ts, syscall.EMSGSIZE)
	default:
		q.raiseLeft(ts, syscall.ECONNRESET)
	}
	return false
}

// sizeArg returns the size of a read: -1, for all, when it is missing, None
// or negative.
func sizeArg(ts *vm.ThreadState, name string, args []vm.Value) (int, bool) {
	if len(args) > 1 {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, name+"() takes at most one argument")
		return 0, false
	}
	if len(args) == 0 || vm.Is(args[0], vm.Py_None) {
		return -1, true
	}
	n := vm.PyNumber_AsSsize_t(ts, args[0], vm.PyExc_OverflowError)
	if n == -1 && vm.PyErr_Occurred(ts) != nil {
		return 0, false
	}
	return max(n, -1), true
}

// bytesValue returns a bytes object that has the memory of b, which nobody
// changes any more.
func bytesValue(b []byte) vm.Value {
	if len(b) == 0 {
		return vm.PyBytes_FromStringAndSize("")
	}
	return vm.PyBytes_FromStringAndSize(unsafe.String(&b[0], len(b)))
}

func inputOf(self vm.Value) *request { return vm.ObjectOf[inputObject](self).q }

// inputRead is read(size=-1). Its buffer grows with what comes, not with
// what is asked for, or what the client says that it sends.
func inputRead(ts *vm.ThreadState, self vm.Value, args []vm.Value) vm.Value {
	size, ok := sizeArg(ts, "read", args)
	if !ok {
		return vm.NULL
	}
	var data []byte
	ok = inputOf(self).readBody(ts, func(r *bufio.Reader) error {
		want := size
		if want < 0 {
			want = int(^uint(0) >> 1)
		}
		data = make([]byte, 0, min(want, max(r.Buffered(), 4096)))
		for len(data) < want {
			if len(data) == cap(data) {
				// One byte more finds the end without a larger buffer.
				if _, err := r.Peek(1); err != nil {
					return err
				}
				grown := make([]byte, len(data), min(want, 2*cap(data)))
				copy(grown, data)
				data = grown
			}
			n, err := r.Read(data[len(data):cap(data)])
			data = data[:len(data)+n]
			if err != nil {
				return err
			}
		}
		return nil
	})
	if !ok {
		return vm.NULL
	}
	return bytesValue(data)
}

// line reads a line of at most size bytes, or of any length for -1.
func (q *request) line(ts *vm.ThreadState, size int) ([]byte, bool) {
	var data []byte
	ok := q.readBody(ts, func(r *bufio.Reader) error {
		for size < 0 || len(data) < size {
			if _, err := r.Peek(1); err != nil {
				return err
			}
			part, _ := r.Peek(r.Buffered())
			if size >= 0 {
				part = part[:min(len(part), size-len(data))]
			}
			end := bytes.IndexByte(part, '\n')
			if end >= 0 {
				part = part[:end+1]
			}
			data = append(data, part...)
			r.Discard(len(part))
			if end >= 0 {
				break
			}
		}
		return nil
	})
	return data, ok
}

func inputReadline(ts *vm.ThreadState, self vm.Value, args []vm.Value) vm.Value {
	size, ok := sizeArg(ts, "readline", args)
	if !ok {
		return vm.NULL
	}
	data, ok := inputOf(self).line(ts, size)
	if !ok {
		return vm.NULL
	}
	return bytesValue(data)
}

// inputReadlines is readlines(hint=-1): lines until they have hint bytes or
// more.
func inputReadlines(ts *vm.ThreadState, self vm.Value, args []vm.Value) vm.Value {
	hint, ok := sizeArg(ts, "readlines", args)
	if !ok {
		return vm.NULL
	}
	list := vm.PyList_New(0)
	for total := 0; hint <= 0 || total < hint; {
		data, ok := inputOf(self).line(ts, -1)
		if !ok {
			return vm.NULL
		}
		if len(data) == 0 {
			break
		}
		total += len(data)
		if vm.PyList_Append(ts, vm.ValueOf(list), bytesValue(data)) < 0 || vm.PyErr_CheckSignals(ts) != 0 {
			return vm.NULL
		}
	}
	return vm.ValueOf(list)
}

func inputNext(ts *vm.ThreadState, self vm.Value) vm.Value {
	data, ok := inputOf(self).line(ts, -1)
	if !ok || len(data) == 0 {
		return vm.NULL // without an exception it is the end
	}
	return bytesValue(data)
}
