package vm

import (
	"hash/maphash"
	"strings"
	"sync"
	"unsafe"
	"weak"
)

// dataParts are the parts of the marshal data of a code object that stay in use:
// the instructions, which are decoded when they first run, the positions, the
// kinds of the variables and the texts of the constants. The objects that
// marshal makes refer to the data while it reads, and dataParts notes them. At
// the end keep copies the parts to one block and moves the objects there, so
// that the data goes, about a fifth of which are lengths, references and names.
type dataParts struct {
	strs  []*StrObject
	bytes []*PyBytesObject
	codes []dataCode
	size  int
}

// A dataCode is a code object and the bytes objects that its fields are the
// contents of. They are among dataParts.bytes unless they have at most one byte.
type dataCode struct {
	co                     *PyCodeObject
	code, linetable, kinds *PyBytesObject
}

// newDataParts returns the empty parts of size bytes of marshal data, with room for
// as many as most data of this size has.
func newDataParts(size int) *dataParts {
	const bytes_per_code = 512
	n := size / bytes_per_code
	return &dataParts{strs: make([]*StrObject, 0, n/2), bytes: make([]*PyBytesObject, 0, 2*n+n/2), codes: make([]dataCode, 0, n)}
}

// addStr notes s, whose data is a part of the marshal data.
func (d *dataParts) addStr(s *StrObject) {
	d.strs = append(d.strs, s)
	d.size += len(s.data)
}

// addBytes notes b, whose bytes are a part of the marshal data unless there are at
// most one: such objects exist once in the process.
func (d *dataParts) addBytes(b *PyBytesObject) {
	if len(b.obSval) > 1 {
		d.bytes = append(d.bytes, b)
		d.size += len(b.obSval)
	}
}

// keep moves the objects of d to a block of their own, or to that of an
// interpreter that has read equal data, whose hash is h. It returns 0, or -1 with
// MemoryError set.
func (d *dataParts) keep(ts *ThreadState, h uint64) int {
	if d.size == 0 {
		return 0
	}
	block := sharedCode.block(h, d)
	if block == "" {
		if largeRefused(ts, d.size) {
			return -1
		}
		block = sharedCode.add(h, d)
	}
	at := 0
	next := func(n int) string {
		at += n
		return block[at-n : at]
	}
	for _, s := range d.strs {
		s.data = next(len(s.data))
	}
	for _, b := range d.bytes {
		b.obSval = next(len(b.obSval))
	}
	for i := range d.codes {
		c := &d.codes[i]
		c.co.setInstrsData(c.code.obSval)
		c.co.setLinetableData(c.linetable.obSval)
		c.co.coKindsAt = unsafe.StringData(c.kinds.obSval)
	}
	return 0
}

// equal reports whether block holds the parts of d.
func (d *dataParts) equal(block string) bool {
	if len(block) != d.size {
		return false
	}
	at := 0
	for _, s := range d.strs {
		if block[at:at+len(s.data)] != s.data {
			return false
		}
		at += len(s.data)
	}
	for _, b := range d.bytes {
		if block[at:at+len(b.obSval)] != b.obSval {
			return false
		}
		at += len(b.obSval)
	}
	return true
}

// copied returns a new block with the parts of d.
func (d *dataParts) copied() string {
	var b strings.Builder
	b.Grow(d.size)
	for _, s := range d.strs {
		b.WriteString(s.data)
	}
	for _, o := range d.bytes {
		b.WriteString(o.obSval)
	}
	return b.String()
}

// sharedCode finds the blocks that dataParts has made in the process, by the
// hash of the marshal data, so that the interpreters that import the same
// file have one block. It does not keep them alive.
var sharedCode sharedCodeBlocks

type sharedCodeBlocks struct {
	sync.Mutex
	blocks map[uint64]sharedCodeBlock
	at     int // the number of entries at which to drop the dead ones
}

type sharedCodeBlock struct {
	p weak.Pointer[byte]
	n int
}

// sharedCodeSeed is the seed of the hashes of sharedCode.
var sharedCodeSeed = maphash.MakeSeed()

// block returns the block of an earlier call of add with the hash h that is still in
// use and holds the parts of d, or "".
func (s *sharedCodeBlocks) block(h uint64, d *dataParts) string {
	s.Lock()
	e, ok := s.blocks[h]
	s.Unlock()
	if ok && e.n == d.size {
		if p := e.p.Value(); p != nil {
			if block := unsafe.String(p, e.n); d.equal(block) {
				return block
			}
		}
	}
	return ""
}

// add makes a block with the parts of d, whose size is not 0, for the hash h. Two
// interpreters that read equal data at the same time can make one each.
func (s *sharedCodeBlocks) add(h uint64, d *dataParts) string {
	block := d.copied()
	s.Lock()
	defer s.Unlock()
	if s.blocks == nil {
		s.blocks, s.at = make(map[uint64]sharedCodeBlock), 256
	}
	if len(s.blocks) >= s.at {
		for h, e := range s.blocks {
			if e.p.Value() == nil {
				delete(s.blocks, h)
			}
		}
		s.at = max(256, 2*len(s.blocks))
	}
	s.blocks[h] = sharedCodeBlock{p: weak.Make(unsafe.StringData(block)), n: len(block)}
	return block
}
