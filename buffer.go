package orochi

import (
	"encoding/binary"
	"fmt"
	"math"
	"reflect"
	"slices"
	"unsafe"

	"github.com/i2y/orochi/internal/vm"
)

// Buffer is memory that Python and Go code share: that of a Python object which
// Thread.Buffer gives, or a Go slice which NewBuffer makes a Buffer of for the
// memoryviews of a class (ClassDef.Buffer).
type Buffer struct {
	view   vm.HostBuffer
	thread *Thread // whose Buffer made it, or nil
	held   *vm.Py_buffer
	err    error // of NewBuffer
}

// BufferElement are the types of the items of a Buffer that Go code uses as such.
type BufferElement interface {
	~int8 | ~int16 | ~int32 | ~int64 | ~int | ~uint8 | ~uint16 | ~uint32 | ~uint64 | ~uint | ~float32 | ~float64
}

// Buffer returns the memory of obj, an object with the buffer protocol: bytes, a
// bytearray, a memoryview, an array.array, an mmap or an instance of a class with
// ClassDef.Buffer. Nothing is copied. With writable, the memory can be changed, and
// an object that cannot be, such as bytes, raises BufferError; without it, it must
// not be changed, though Go does not prevent it. The items of a memoryview with
// gaps, such as m[::2], are refused with BufferError.
//
// The Buffer lasts until Release, or until the function that t is for, or its Run,
// returns, whichever comes first. A bytearray cannot change its size meanwhile. Go
// code must not use the slices of the Buffer afterwards.
//
// The function of Thread.Detach may use the slices too. Other Python threads can
// then change the memory at the same time, as with a function of a C extension. The
// work of an AsyncFunc runs after the function that got the Buffer has returned: it
// needs a copy.
func (t *Thread) Buffer(obj Object, writable bool) (*Buffer, error) {
	t.check()
	defer t.passes(t.begins())
	if err := t.checkObject(obj); err != nil {
		return nil, err
	}
	flags := vm.PyBUF_FORMAT | vm.PyBUF_C_CONTIGUOUS
	if writable {
		flags |= vm.PyBUF_WRITABLE
	}
	held := new(vm.Py_buffer)
	if vm.PyObject_GetBuffer(t.ts, obj.value, held, flags) != 0 {
		return nil, t.pyError()
	}
	b := &Buffer{thread: t, held: held, view: vm.HostBuffer{
		Data: held.Buf[:held.Len:held.Len], Format: held.Format, Itemsize: held.Itemsize, Shape: slices.Clone(held.Shape), Readonly: !writable,
	}}
	if b.view.Format == "" {
		b.view.Format = "B"
	}
	if b.view.Data == nil {
		b.view.Data = []byte{}
	}
	rest := t.more()
	rest.buffers = append(rest.buffers, b)
	return b, nil
}

// Release ends the use of the memory of a Buffer of Thread.Buffer, whose function
// must still run, and with the GIL. After it, and for a Buffer of NewBuffer, it does
// nothing.
func (b *Buffer) Release() {
	if b.held == nil {
		return
	}
	b.thread.check()
	defer b.thread.passes(b.thread.begins())
	buffers := b.thread.rest.buffers
	b.thread.rest.buffers = slices.DeleteFunc(buffers, func(x *Buffer) bool { return x == b })
	b.release()
}

func (b *Buffer) release() {
	held := b.held
	b.held, b.view = nil, vm.HostBuffer{}
	vm.PyBuffer_Release(b.thread.ts, held)
}

// endBuffers ends the Buffers of t that are left when its function returns.
func (t *Thread) endBuffers() {
	if t.rest != nil && len(t.rest.buffers) != 0 {
		t.releaseBuffers()
	}
}

func (t *Thread) releaseBuffers() {
	if !vm.X_PyThreadState_IsAttached(t.ts) {
		return // the interpreter is closed, and this thread ended in its wait for the GIL
	}
	defer t.passes(t.begins())
	for len(t.rest.buffers) != 0 {
		last := len(t.rest.buffers) - 1
		b := t.rest.buffers[last]
		t.rest.buffers = t.rest.buffers[:last]
		b.release()
	}
}

// Bytes returns the memory: all the items one after the other, the last dimension
// first. It is nil after Release.
func (b *Buffer) Bytes() []byte { return b.view.Data }

// Format returns the format of an item as the module struct writes it, "B" for
// bytes.
func (b *Buffer) Format() string { return b.view.Format }

// ItemSize returns the number of bytes of an item.
func (b *Buffer) ItemSize() int { return b.view.Itemsize }

// Shape returns the number of items in each dimension.
func (b *Buffer) Shape() []int { return slices.Clone(b.view.Shape) }

// BufferOf returns the memory of b as a slice of its items, which must have the
// type E: a buffer with the format "d" has float64s. It copies nothing. An error is
// a TypeError for another type, and a BufferError for memory that is not aligned for
// E, as a part of another buffer can be.
func BufferOf[E BufferElement](b *Buffer) ([]E, error) {
	typ := reflect.TypeFor[E]()
	if !formatHas(b.view.Format, b.view.Itemsize, typ) {
		return nil, TypeError.Errorf("a buffer of %s items is needed, not one with the format '%s'", typ, b.view.Format)
	}
	n := len(b.view.Data) / int(typ.Size())
	if n == 0 {
		return nil, nil
	}
	p := unsafe.Pointer(unsafe.SliceData(b.view.Data))
	if uintptr(p)%uintptr(typ.Align()) != 0 {
		return nil, BufferError.Errorf("the memory of the buffer is not aligned for %s items", typ)
	}
	return unsafe.Slice((*E)(p), n), nil
}

// formatHas reports whether an item with the format and the size is a typ of Go.
func formatHas(format string, size int, typ reflect.Type) bool {
	if size != int(typ.Size()) || format == "" {
		return false
	}
	switch order := format[0]; order {
	case '@', '=', '<', '>', '!':
		little := binary.NativeEndian.Uint16([]byte{1, 0}) == 1
		if size > 1 && (order == '<' && !little || (order == '>' || order == '!') && little) {
			return false
		}
		format = format[1:]
	}
	if len(format) != 1 {
		return false
	}
	var kinds string
	switch typ.Kind() {
	case reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Int:
		kinds = "bhilqn"
	case reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uint:
		kinds = "BHILQN"
	default:
		kinds = "fd"
	}
	return slices.Contains([]byte(kinds), format[0])
}

// NewBuffer returns a Buffer whose memory is that of data, for ClassDef.Buffer.
// shape has the number of items in each dimension; without it there is one, of all
// the items. With writable, Python code can change the items.
func NewBuffer[E BufferElement](data []E, writable bool, shape ...int) *Buffer {
	typ := reflect.TypeFor[E]()
	size := int(typ.Size())
	b := &Buffer{view: vm.HostBuffer{Itemsize: size, Shape: slices.Clone(shape), Readonly: !writable}}
	if len(data) != 0 {
		b.view.Data = unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(data))), len(data)*size)
	}
	switch typ.Kind() {
	case reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Int:
		b.view.Format = map[int]string{1: "b", 2: "h", 4: "i", 8: "q"}[size]
	case reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uint:
		b.view.Format = map[int]string{1: "B", 2: "H", 4: "I", 8: "Q"}[size]
	default:
		b.view.Format = map[int]string{4: "f", 8: "d"}[size]
	}
	if len(shape) == 0 {
		b.view.Shape = []int{len(data)}
		return b
	}
	items := 1
	for _, n := range shape {
		if n < 0 || n != 0 && items > math.MaxInt/n {
			items = -1
			break
		}
		items *= n
	}
	if items != len(data) || len(shape) > vm.PyBUF_MAX_NDIM {
		b.err = fmt.Errorf("NewBuffer: %d items do not have the shape %v", len(data), shape)
	}
	return b
}

// buffer is the function of the buffer protocol of the class.
func (p *protocols[T]) buffer(ts *vm.ThreadState, self vm.Value) (vm.HostBuffer, bool) {
	res := with(p, ts, self, " Buffer", nil, func(t *Thread, v T) (*Buffer, error) {
		b, err := p.c.def.Buffer(t, v)
		switch {
		case err != nil:
			return nil, err
		case b == nil:
			return nil, fmt.Errorf("%s Buffer returned no buffer and no error", p.tpName)
		case b.err != nil:
			return nil, b.err
		case b.thread != nil:
			return nil, fmt.Errorf("%s Buffer returned a buffer that NewBuffer did not make", p.tpName)
		}
		return b, nil
	})
	if res == nil {
		return vm.HostBuffer{}, false
	}
	return res.view, true
}
