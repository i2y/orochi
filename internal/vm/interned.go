// The tables of the interned strs.
//
// orochi: C keeps them in one dict whose keys and values are the strs. Here a
// table is an array of 32-bit hashes and one of the strs, with open addressing:
// the text of an entry is that of its str, so that an entry takes 12 bytes, and
// 16 to 24 with the empty places. The hash is not that of the str: a table is
// asked for texts that no str has been made for yet (r_read_ascii), and Go's
// hash of a string takes less time than SipHash.

package vm

import (
	"hash/maphash"
	"sync/atomic"
	"weak"

	"github.com/i2y/orochi/internal/gutf8"
)

// internSeed is the seed of the hashes of the tables, so that nobody can
// choose texts that fall on one place.
var internSeed = maphash.MakeSeed()

// internHash is the hash of the str whose generalized UTF-8 is key in the
// tables of the interned strs. It is odd, so that it is not 0, which marks an
// empty place: internPlace goes by the upper bits.
func internHash(key string) uint32 { return uint32(maphash.String(internSeed, key)) | 1 }

// internPlace is the place among n at which the search for the hash h begins.
func internPlace(h uint32, n int) int { return int(uint64(h) * uint64(n) >> 32) }

// internRoom is the number of places of a table for n strs: a quarter of them
// at least stays empty.
func internRoom(n int) int { return n + n/3 + 1 }

// internedIs reports whether key is the generalized UTF-8 of s.
func internedIs(s *StrObject, key string) bool {
	if s.ascii {
		return s.data == key
	}
	var buf [4]byte
	for i, n := 0, PyUnicode_GET_LENGTH(s); i < n; i++ {
		c := gutf8.AppendRune(buf[:0], PyUnicode_READ(int(s.kind), s.data, i))
		if len(key) < len(c) || key[:len(c)] != string(c) {
			return false
		}
		key = key[len(c):]
	}
	return key == ""
}

// An internTable holds interned strs, one for each text.
type internTable struct {
	hashes []uint32 // 0 for an empty place
	strs   []*StrObject
	n      int
}

// find returns the str whose generalized UTF-8 is key and whose hash is h, or
// nil.
func (t *internTable) find(key string, h uint32) *StrObject {
	hashes := t.hashes
	if len(hashes) == 0 {
		return nil
	}
	for i := internPlace(h, len(hashes)); hashes[i] != 0; {
		if hashes[i] == h {
			if s := t.strs[i]; internedIs(s, key) {
				return s
			}
		}
		if i++; i == len(hashes) {
			i = 0
		}
	}
	return nil
}

// has reports whether s, whose hash is h, is in the table.
func (t *internTable) has(s *StrObject, h uint32) bool {
	if len(t.hashes) == 0 {
		return false
	}
	for i := internPlace(h, len(t.hashes)); t.hashes[i] != 0; {
		if t.strs[i] == s {
			return true
		}
		if i++; i == len(t.hashes) {
			i = 0
		}
	}
	return false
}

// add adds s, whose hash is h and whose text is not in the table.
func (t *internTable) add(s *StrObject, h uint32) {
	if internRoom(t.n+1) > len(t.hashes) {
		from := *t
		n := len(from.hashes) + len(from.hashes)/2 + 64
		t.hashes, t.strs = make([]uint32, n), make([]*StrObject, n)
		for i, h := range from.hashes {
			if h != 0 {
				t.put(from.strs[i], h)
			}
		}
	}
	t.put(s, h)
	t.n++
}

// put stores s at the first empty place for h.
func (t *internTable) put(s *StrObject, h uint32) {
	i := internPlace(h, len(t.hashes))
	for t.hashes[i] != 0 {
		if i++; i == len(t.hashes) {
			i = 0
		}
	}
	t.hashes[i], t.strs[i] = h, s
}

// An internOldTable holds the interned strs of internedAge by weak pointers.
// Nothing is added to it: internedAge makes a new one.
type internOldTable struct {
	hashes []uint32 // 0 for an empty place
	strs   []weak.Pointer[StrObject]
	n      int // the dead ones too
}

// find returns the living str whose generalized UTF-8 is key and whose hash is
// h, or nil.
func (t *internOldTable) find(key string, h uint32) *StrObject {
	hashes := t.hashes
	if len(hashes) == 0 {
		return nil
	}
	for i := internPlace(h, len(hashes)); hashes[i] != 0; {
		if hashes[i] == h {
			if s := t.strs[i].Value(); s != nil && internedIs(s, key) {
				return s
			}
		}
		if i++; i == len(hashes) {
			i = 0
		}
	}
	return nil
}

// put stores p at the first empty place for h, unless the table has it.
func (t *internOldTable) put(p weak.Pointer[StrObject], h uint32) {
	i := internPlace(h, len(t.hashes))
	for t.hashes[i] != 0 {
		if t.hashes[i] == h && t.strs[i] == p {
			return
		}
		if i++; i == len(t.hashes) {
			i = 0
		}
	}
	t.hashes[i], t.strs[i] = h, p
	t.n++
}

// sharedStrs are the interned strs that the interpreters of the process share:
// first the static ones, of which there are nstatic, and then those of the
// templates of code_shared.go. A str is only added. An interned str is the only
// one of its text in an interpreter, so each sees only those that were there when
// it was made: the first interp.nshared.
var (
	sharedStrs sharedInternTable
	nstatic    uint32
)

// A sharedInternTable holds interned strs in the order in which they were added.
// find takes no lock and can run while add does. Calls of add exclude each other.
type sharedInternTable struct {
	places atomic.Pointer[sharedInternPlaces]
	n      atomic.Uint32
}

type sharedInternPlaces struct {
	// slots hold the hash of a str in the upper half and its number, from 1, in
	// the lower, or 0. A str is stored before its slot is.
	slots []atomic.Uint64
	strs  []*StrObject
}

// find returns the str among the first n whose generalized UTF-8 is key and
// whose hash is h, or nil.
func (t *sharedInternTable) find(key string, h, n uint32) *StrObject {
	p := t.places.Load()
	if p == nil {
		return nil // while the static types are readied
	}
	for i := internPlace(h, len(p.slots)); ; {
		slot := p.slots[i].Load()
		if slot == 0 {
			return nil
		}
		// The str of a higher number can be under way.
		if at := uint32(slot); uint32(slot>>32) == h && at <= n {
			if s := p.strs[at-1]; internedIs(s, key) {
				return s
			}
		}
		if i++; i == len(p.slots) {
			i = 0
		}
	}
}

// add adds the strs of from, which the table does not have. What reads them has
// taken the new t.n.
func (t *sharedInternTable) add(from *internTable) {
	n := int(t.n.Load())
	p := t.places.Load()
	if room := internRoom(n + from.n); p == nil || room > len(p.slots) {
		if p != nil {
			room = max(room, len(p.slots)+len(p.slots)/2)
		}
		// The number of strs that fit is that for which internRoom gives room.
		next := &sharedInternPlaces{slots: make([]atomic.Uint64, room), strs: make([]*StrObject, max(n+from.n, room*3/4))}
		if p != nil {
			copy(next.strs, p.strs[:n])
			for i := range p.slots {
				if slot := p.slots[i].Load(); slot != 0 {
					next.put(slot)
				}
			}
		}
		p = next
	}
	for i, h := range from.hashes {
		if h != 0 {
			p.strs[n] = from.strs[i]
			n++
			p.put(uint64(h)<<32 | uint64(n))
		}
	}
	t.places.Store(p)
	t.n.Store(uint32(n))
}

// put stores slot at the first empty place for its hash.
func (p *sharedInternPlaces) put(slot uint64) {
	i := internPlace(uint32(slot>>32), len(p.slots))
	for p.slots[i].Load() != 0 {
		if i++; i == len(p.slots) {
			i = 0
		}
	}
	p.slots[i].Store(slot)
}

// internedMin is the number of strings in the table of the interned strings
// below which internedAge does not run.
const internedMin = 8192

// internedAge lets Go free the interned strings that nothing else refers to.
// orochi: C's unicode_dealloc removes a mortal interned string from the table,
// which holds no reference; here the table holds the strings that were interned
// lately, so that finding one costs nothing more, and each time it has got as
// many new ones as there are old ones, they become old: a weak pointer holds
// each until it is asked for again, or found freed here the next time.
func internedAge(interp *Interpreter) {
	from := interp.internedOld
	living := 0
	for i, h := range from.hashes {
		// The living ones move to the front of the table, which is not
		// used any more.
		if h != 0 && from.strs[i].Value() != nil {
			from.hashes[living], from.strs[living] = h, from.strs[i]
			living++
		}
	}
	room := internRoom(living + interp.interned.n)
	old := internOldTable{hashes: make([]uint32, room), strs: make([]weak.Pointer[StrObject], room)}
	for i, h := range from.hashes[:living] {
		old.put(from.strs[i], h)
	}
	for i, h := range interp.interned.hashes {
		if h != 0 {
			old.put(weak.Make(interp.interned.strs[i]), h)
		}
	}
	interp.interned, interp.internedOld = internTable{}, old
}

// internedLookup returns the interned string whose generalized UTF-8 is key, or
// nil when there is none or it is one of the old ones (internedAge).
func internedLookup(interp *Interpreter, key string) *StrObject {
	h := internHash(key)
	if s := sharedStrs.find(key, h, interp.nshared); s != nil {
		return s
	}
	return interp.interned.find(key, h)
}

// internStr returns the string of interp's table equal to s.
func internStr(interp *Interpreter, s *StrObject) *StrObject {
	// The key is the generalized UTF-8, which is one-to-one.
	key := PyUnicode_AsUTF8(s)
	h := internHash(key)
	if t := sharedStrs.find(key, h, interp.nshared); t != nil {
		return t
	}
	if t := interp.interned.find(key, h); t != nil {
		return t
	}
	return internNew(interp, s, key, h)
}

// internNew is internStr for an s that is neither shared nor among the strs that
// were interned lately.
func internNew(interp *Interpreter, s *StrObject, key string, h uint32) *StrObject {
	if t := interp.internedOld.find(key, h); t != nil {
		s = t
	}
	if interp.interned.n >= max(internedMin, interp.internedOld.n) && !interp.keepsInterned {
		internedAge(interp)
	}
	s.interned = SSTATE_INTERNED_MORTAL
	interp.interned.add(s, h)
	return s
}

// internedSize is the number of the interned strings of interp that are not
// static.
func internedSize(interp *Interpreter) int {
	n := interp.interned.n + int(interp.nshared-nstatic)
	for i, h := range interp.internedOld.hashes {
		if h != 0 {
			if s := interp.internedOld.strs[i].Value(); s != nil && !interp.interned.has(s, h) {
				n++
			}
		}
	}
	return n
}

// PyUnicode_InternFromString returns the interned str of the generalized
// UTF-8 s.
func PyUnicode_InternFromString(ts *ThreadState, s string) *StrObject {
	interp := ts.interp
	h := internHash(s)
	if t := sharedStrs.find(s, h, interp.nshared); t != nil {
		return t
	}
	if t := interp.interned.find(s, h); t != nil {
		return t
	}
	if nstatic == 0 {
		return internNew(interp, staticStr(s), s, h)
	}
	u := unicodeFromString(s)
	if !u.ascii {
		return internStr(interp, u) // s can be invalid, which u is not
	}
	return internNew(interp, u, s, h)
}
