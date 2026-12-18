package core

import (
	"bytes"
	"testing"
)

// TestStridedCopyFn checks each copy function PyArray_GetStridedCopyFn
// picks, aligned and unaligned, for every item size, against an item by
// item copy (C's memmove of each item). Most of them are not reached by
// TestNditer, whose arrays are all aligned and whose buffers are
// contiguous.
func TestStridedCopyFn(t *testing.T) {
	const N = 13
	for _, itemsize := range []npy_intp{1, 2, 4, 8, 16, 3} {
		descr := &PyArray_Descr{Elsize: itemsize}
		context := &PyArrayMethod_Context{Descriptors: []*PyArray_Descr{descr, descr}}
		for _, aligned := range []int{1, 0} {
			for _, sk := range []npy_intp{0, 1, 3, -1, -2} {
				for _, dk := range []npy_intp{1, 2, -1} {
					// itemsize 3 has no aligned copy; strides of 3 bytes
					// are never aligned for larger items.
					if aligned == 1 && npy_uint_alignment(itemsize) == 0 {
						continue
					}
					src_stride, dst_stride := sk*itemsize, dk*itemsize
					// An unaligned copy starts one byte into the buffers.
					shift := npy_intp(0)
					if aligned == 0 {
						shift = 1
					}
					span := (N + 1) * 3 * itemsize
					srcbuf := npy_alloc_buffer(2*span+8, false)
					dstbuf := npy_alloc_buffer(2*span+8, false)
					want := npy_alloc_buffer(2*span+8, false)
					for i := range srcbuf.b {
						srcbuf.b[i] = byte(i*7 + 1)
					}
					src := dataptr{srcbuf, span + shift}
					dst := dataptr{dstbuf, span + shift}
					wdst := dataptr{want, span + shift}
					for i := npy_intp(0); i < N; i++ {
						copy(wdst.add(i*dst_stride).bytes(itemsize), src.add(i*src_stride).bytes(itemsize))
					}
					fn := PyArray_GetStridedCopyFn(aligned, src_stride, dst_stride, itemsize)
					if fn(nil, context, []dataptr{src, dst}, []npy_intp{N},
						[]npy_intp{src_stride, dst_stride}, nil) != 0 {
						t.Fatalf("itemsize %d aligned %d strides %d %d: failed",
							itemsize, aligned, src_stride, dst_stride)
					}
					if !bytes.Equal(dstbuf.b, want.b) {
						t.Errorf("itemsize %d aligned %d strides %d %d: wrong copy",
							itemsize, aligned, src_stride, dst_stride)
					}
					// A copy of no items writes nothing.
					clear(dstbuf.b)
					fn(nil, context, []dataptr{src, dst}, []npy_intp{0},
						[]npy_intp{src_stride, dst_stride}, nil)
					if bytes.Count(dstbuf.b, []byte{0}) != len(dstbuf.b) {
						t.Errorf("itemsize %d aligned %d strides %d %d: an empty copy wrote",
							itemsize, aligned, src_stride, dst_stride)
					}
				}
			}
		}
	}
}
