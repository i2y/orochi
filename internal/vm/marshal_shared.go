package vm

import (
	"hash/maphash"
	"strings"
	"sync"
	"unsafe"
	"weak"
)

// sharedCode finds the marshal data of the code objects that the process has
// unmarshaled, by their hash, so that the interpreters that import the same
// file refer to one copy of its data: their strs, their positions and the
// instructions that have not run. It does not keep the data alive.
var sharedCode struct {
	sync.Mutex
	data map[uint64]sharedCodeData
	at   int // the number of entries at which to drop the dead ones
}

// sharedCodeSeed is the seed of the hashes of sharedCode.
var sharedCodeSeed = maphash.MakeSeed()

type sharedCodeData struct {
	p weak.Pointer[byte]
	n int
}

// shareCodeData returns a string equal to data, the marshal data of a code
// object: that of an earlier call if it is still in use, else data, or a copy
// of it unless own says that data is a string of its own on the heap. (A bytes
// object may refer to a part of a larger string or of the executable.)
func shareCodeData(data string, own bool) string {
	h := maphash.String(sharedCodeSeed, data)
	s := &sharedCode
	s.Lock()
	defer s.Unlock()
	if s.data == nil {
		s.data, s.at = make(map[uint64]sharedCodeData), 256
	}
	if e, ok := s.data[h]; ok && e.n == len(data) {
		if p := e.p.Value(); p != nil {
			if old := unsafe.String(p, e.n); old == data {
				return old
			}
		}
	}
	if !own {
		data = strings.Clone(data)
	}
	if len(s.data) >= s.at {
		for h, e := range s.data {
			if e.p.Value() == nil {
				delete(s.data, h)
			}
		}
		s.at = max(256, 2*len(s.data))
	}
	s.data[h] = sharedCodeData{p: weak.Make(unsafe.StringData(data)), n: len(data)}
	return data
}
