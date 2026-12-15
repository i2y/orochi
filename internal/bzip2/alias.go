package bzip2

import "unsafe"

// The compression state aliases its arrays exactly as bzip2 does: arr2 is
// the byte block, the fallback sorter's uint32 equivalence classes and the
// compressed bitstream, and arr1 is first the sorted pointers and then the
// uint16 MTF values. These are non-pointer allocations, so the aliases do
// not interact with Go's write barrier.
func uint32Bytes(a []uint32) []byte {
	if len(a) == 0 {
		return nil
	}
	return unsafe.Slice((*byte)(unsafe.Pointer(&a[0])), len(a)*4)
}

func uint32Uint16s(a []uint32) []uint16 {
	if len(a) == 0 {
		return nil
	}
	return unsafe.Slice((*uint16)(unsafe.Pointer(&a[0])), len(a)*2)
}

func uint16sAtBytes(b []byte, off, n int) []uint16 {
	return unsafe.Slice((*uint16)(unsafe.Pointer(&b[off])), n)
}
