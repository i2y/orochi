// The code of the executable: the frozen modules (importlib, codecs), the
// embedded library and, in a program that orochi-compile has made, its own
// modules.
//
// The first interpreter that imports such a module reads its code from marshal
// data. When the process makes another interpreter, what has been read is made
// into templates (codeTemplate), from which this and all later interpreters make
// their code objects, without reading the data again. The interpreters share what
// nothing can change: the interned strs, the ints, floats, complex and bytes
// objects, the tuples and slices of such objects, the arrays of names, the
// encoded instructions and positions, the exception tables, and the specialized
// instructions, which each copies. Each has its own code objects, frozensets
// (both can have weak references), strs that are not interned (sys.intern would
// change them), and the tuples that hold one of these.
//
// An interned str is the only one of its text in an interpreter, so the strs of
// the templates must be in its table from its beginning: it sees those of
// sharedStrs that are there when it is made, and uses a template only when it
// sees all strs of it. What is shared does not change and holds nothing of an
// interpreter: its objects are made for it.

package vm

import (
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"unsafe"
	"weak"

	"github.com/i2y/orochi/internal/bytecode"
)

// codeData is the marshal data of a code object, a string of the executable.
type codeData struct {
	p *byte
	n int
}

func codeDataOf(data string) codeData { return codeData{unsafe.StringData(data), len(data)} }

// libraryCode is the state of the templates.
var libraryCode struct {
	making sync.Mutex // held while templates are made

	mu sync.Mutex
	// templates are the templates of code objects, by their marshal data.
	templates map[codeData]*codeTemplate
	// noted are the data that interpreters have read, true for those that have
	// a template or are wanted for the next interpreter. size is the bytes of
	// these.
	noted  map[codeData]bool
	wanted []string
	size   int
}

// libraryCodeMax is how many bytes of marshal data make templates. The modules of
// a start are about 400,000 bytes, and the library has 13 MB: a process whose
// programs import ever new modules does not fill the memory with them.
const libraryCodeMax = 4 << 20

// shareLibraryCode makes the templates that are wanted, and returns the number of
// the shared strs for a new interpreter. The interpreters that are made meanwhile
// wait for the templates: that takes a few milliseconds, and each import of a
// module is faster with them.
func shareLibraryCode() uint32 {
	s := &libraryCode
	s.making.Lock()
	defer s.making.Unlock()
	s.mu.Lock()
	wanted := s.wanted
	s.wanted = nil
	s.mu.Unlock()
	if len(wanted) != 0 {
		makeCodeTemplates(wanted)
	}
	return sharedStrs.n.Load()
}

// noteLibraryCode notes that the interpreter of ts has read the code object with
// the marshal data data, which is part of the executable. What a start reads is
// wanted at once, for every interpreter reads it, and the code of another module
// when it is read for the second time, by whichever interpreter: a module that is
// imported once leaves nothing in the process.
//
// Nothing but the code of the executable may come here: its names are among the
// strs that later interpreters begin with, where a program could find them
// (sys.intern(s) is s).
func noteLibraryCode(ts *ThreadState, data string) {
	if ts.interp.config.CodeDebugRanges == 0 {
		return // its code objects have no columns
	}
	key := codeDataOf(data)
	s := &libraryCode
	s.mu.Lock()
	defer s.mu.Unlock()
	wanted, again := s.noted[key]
	if wanted || s.size+len(data) > libraryCodeMax {
		return
	}
	if s.noted == nil {
		s.noted = make(map[codeData]bool)
	}
	if !again && ts.interp.started {
		s.noted[key] = false
		return
	}
	s.noted[key] = true
	s.wanted = append(s.wanted, data)
	s.size += len(data)
}

// makeCodeTemplates makes the templates of the code objects that wanted are the
// marshal data of. The caller holds libraryCode.making.
func makeCodeTemplates(wanted []string) {
	// The objects are made in an interpreter that runs no code, which
	// nothing but this function sees.
	interp := &Interpreter{
		typeCache:        new_type_cache(),
		nshared:          sharedStrs.n.Load(),
		keepsInterned:    true,
		staticSubclasses: make(map[*TypeObject][]weak.Pointer[TypeObject]),
		staticDicts:      make([]*DictObject, len(staticDictTypes)),
		recursionLimit:   defaultRecursionLimit,
		intMaxStrDigits:  defaultMaxStrDigits,
	}
	interp.config.CodeDebugRanges = 1
	ts := &ThreadState{interp: interp, cRecursionRemaining: defaultCRecursionLimit, pyRecursionRemaining: defaultRecursionLimit}
	if interp.nshared == nstatic {
		for _, table := range startNameTables {
			table(func(name string) { PyUnicode_InternFromString(ts, name) })
		}
	}
	made := make(map[codeData]*codeTemplate, len(wanted))
	var objects []templateObject
	for _, data := range wanted {
		co := readTrusted(ts, data, true, r_object)
		if co.IsNULL() || !PyCode_Check(co) {
			PyErr_Clear(ts)
			continue
		}
		b := codeTemplateBuilder{ts: ts, objects: objects[:0], refs: make(map[*Object]templateRef)}
		root, ok := b.add(co)
		objects = b.objects
		if !ok {
			continue
		}
		made[codeDataOf(data)] = &codeTemplate{root: int(root.own), objects: slices.Clone(objects), nstrs: b.nstrs}
		specializedCodes.add(objects)
	}
	for _, s := range interp.interned.strs {
		if s != nil {
			s.cat = catNone
			unicodeHash(s)
		}
	}
	sharedStrs.add(&interp.interned)
	n := sharedStrs.n.Load()
	libraryCode.mu.Lock()
	defer libraryCode.mu.Unlock()
	if libraryCode.templates == nil {
		libraryCode.templates = made
	} else {
		maps.Copy(libraryCode.templates, made)
	}
	for _, t := range made {
		t.nshared = n
	}
}

// startNameTables call name with the names of the functions and the constants of
// the built-in modules that every start makes, each of which is interned then.
// They read the tables of this package and nothing of an interpreter: another
// name that a start has interned can be one of its host's, and a program of the
// next interpreter could ask for it (sys.intern(s) is s).
var startNameTables []func(name func(string))

func init() {
	startNameTables = append(startNameTables, func(name func(string)) {
		for _, def := range []*PyModuleDef{&builtinsmodule, &sysmodule, &imp_module, &thread_module, &weakrefmodule,
			&marshalmodule, &timemodule, &codecsmodule} {
			def.functionNames(name)
		}
	})
}

// functionNames calls name with the name of each function of def.
func (def *PyModuleDef) functionNames(name func(string)) {
	for i := range def.MMethods {
		name(def.MMethods[i].MlName)
	}
}

// A codeTemplate makes equal code objects of one marshal data.
type codeTemplate struct {
	// objects are what each interpreter has of its own, each after those
	// that it refers to, and root is the index of the code object.
	objects []templateObject
	root    int
	nstrs   int // the number of strs among objects
	// nshared is the number of the shared strs that an interpreter must see:
	// those of the template are among them.
	nshared uint32
}

// A templateObject is one object of a template: a *StrObject, *templateTuple,
// *templateSet or *templateCode.
type templateObject any

type templateTuple struct {
	tuple *TupleObject
	holes []templateHole
}

type templateSet struct {
	set   *PySetObject
	holes []templateHole // in its table
}

type templateCode struct {
	co *PyCodeObject
	// consts, filename, name and qualname are the indexes of its own ones
	// among the objects, or -1 for those of co.
	consts, filename, name, qualname int32
}

// A templateHole is the place at of a tuple or a table, for the object own.
type templateHole struct{ at, own int32 }

// A templateRef is an object of a template: own is its index, or -1 for one
// that all interpreters share, value.
type templateRef struct {
	value Value
	own   int32
}

type codeTemplateBuilder struct {
	ts      *ThreadState
	objects []templateObject
	nstrs   int
	refs    map[*Object]templateRef // own is templateOpen for a tuple that add is in
}

const templateOpen = -2

// add returns what stands for v in the template, and false for an object of a
// kind that code objects of files do not have.
func (b *codeTemplateBuilder) add(v Value) (templateRef, bool) {
	if v.O == nil || v.O == smallIntObject || v.O == floatObject {
		return templateRef{v, -1}, !v.IsNULL()
	}
	if r, ok := b.refs[v.O]; ok {
		return r, r.own != templateOpen
	}
	r := templateRef{v, -1}
	switch {
	case Is(v, Py_None), Is(v, Py_Ellipsis), Is(v, Py_True), Is(v, Py_False), PyLong_CheckExact(v), PyFloat_CheckExact(v), PyComplex_CheckExact(v):
	case PyUnicode_CheckExact(v):
		// makeCodeTemplates readies the new interned ones, and the static ones,
		// which running interpreters use, are ready.
		if s := asStr(v); s.interned == SSTATE_NOT_INTERNED {
			s.cat = catNone
			unicodeHash(s)
			b.nstrs++
			r = b.own(s)
		}
	case PyBytes_CheckExact(v):
		bytes_hash(b.ts, v)
	case PyTuple_CheckExact(v):
		b.refs[v.O] = templateRef{v, templateOpen}
		holes, ok := b.addAll(len(asTuple(v).ObItem), func(i int) Value { return asTuple(v).ObItem[i] })
		if !ok {
			return r, false
		}
		if len(holes) != 0 {
			r = b.own(&templateTuple{asTuple(v), slices.Clone(holes)})
		} else if PyObject_Hash(b.ts, v) == -1 {
			PyErr_Clear(b.ts)
		}
	case PySlice_Check(v):
		s := cast[PySliceObject](v.O)
		for _, part := range []Value{s.start, s.stop, s.step} {
			if p, ok := b.add(part); !ok || p.own != -1 {
				return r, false
			}
		}
	case PyFrozenSet_CheckExact(v):
		set := cast[PySetObject](v.O)
		holes, ok := b.addAll(len(set.table), func(i int) Value { return set.table[i].key.value() })
		if !ok {
			return r, false
		}
		PyObject_Hash(b.ts, v)
		r = b.own(&templateSet{set, slices.Clone(holes)})
	case PyCode_Check(v):
		co := asCode(v)
		// The names, which are interned, are always shared.
		for _, name := range co.allNames() {
			if s, ok := b.add(name.value()); !ok || s.own != -1 {
				return r, false
			}
		}
		c := &templateCode{co: co}
		for _, f := range []struct {
			v   Value
			own *int32
		}{{co.coConsts.value(), &c.consts}, {co.coFilename.value(), &c.filename}, {co.coName.value(), &c.name}, {co.coQualname.value(), &c.qualname}} {
			s, ok := b.add(f.v)
			if !ok {
				return r, false
			}
			*f.own = s.own
		}
		r = b.own(c)
	default:
		return r, false
	}
	b.refs[v.O] = r
	return r, true
}

// own adds o to the objects that each interpreter has of its own.
func (b *codeTemplateBuilder) own(o templateObject) templateRef {
	b.objects = append(b.objects, o)
	return templateRef{own: int32(len(b.objects) - 1)}
}

// addAll adds the n items, of which NULL are left out, and returns the places
// of those that each interpreter has of its own.
func (b *codeTemplateBuilder) addAll(n int, item func(i int) Value) (holes []templateHole, ok bool) {
	for i := range n {
		v := item(i)
		if v.IsNULL() {
			continue
		}
		r, ok := b.add(v)
		if !ok {
			return nil, false
		}
		if r.own != -1 {
			holes = append(holes, templateHole{int32(i), r.own})
		}
	}
	return holes, true
}

// instantiate returns a new code object of the template for the interpreter of
// ts.
func (t *codeTemplate) instantiate(ts *ThreadState) Value {
	made := make([]*Object, len(t.objects))
	// A str cannot have weak references: nobody sees that those of a module
	// live as long as one of them does.
	strs := make([]StrObject, t.nstrs)
	bind := aotRegistry.n.Load() != 0
	for i, o := range t.objects {
		switch o := o.(type) {
		case *templateCode:
			co := o.instantiate(ts, made)
			if bind {
				aotBind(co)
			}
			made[i] = &co.Object
		case *StrObject:
			s := &strs[0]
			strs = strs[1:]
			s.Object, s.data, s.hash, s.kind, s.ascii = o.Object, o.data, o.hash, o.kind, o.ascii
			made[i] = &s.Object
		case *templateTuple:
			tup := newTupleObject(len(o.tuple.ObItem))
			copy(tup.ObItem, o.tuple.ObItem)
			for _, h := range o.holes {
				tup.ObItem[h.at] = Value{O: made[h.own]}
			}
			made[i] = &tup.Object
		case *templateSet:
			made[i] = &o.instantiate(made).Object
		}
	}
	return Value{O: made[t.root]}
}

func (c *templateCode) instantiate(ts *ThreadState, made []*Object) *PyCodeObject {
	t := c.co
	co := &PyCodeObject{
		Object:            t.Object,
		coEntry:           t.coEntry,
		coSimpleCall:      t.coSimpleCall,
		coFirsttraceable:  t.coFirsttraceable,
		coFramesize:       t.coFramesize,
		coNlocalsplus:     t.coNlocalsplus,
		coNamesAt:         t.coNamesAt,
		coNnames:          t.coNnames,
		coArgcount:        t.coArgcount,
		coKwonlyargcount:  t.coKwonlyargcount,
		coNfreevars:       t.coNfreevars,
		coFlags:           t.coFlags,
		coConsts:          t.coConsts,
		coPosonlyargcount: t.coPosonlyargcount,
		coFirstlineno:     t.coFirstlineno,
		coNcellvars:       t.coNcellvars,
		coVersion:         ts.interp.nextCodeVersion(),
		coKindsAt:         t.coKindsAt,
		coFilename:        t.coFilename,
		coName:            t.coName,
		coQualname:        t.coQualname,
		coInstrsAt:        t.coInstrsAt,
		coInstrsLen:       t.coInstrsLen,
		coLinetableAt:     t.coLinetableAt,
		coLinetableLen:    t.coLinetableLen,
		codeRare:          &noCodeRare,
	}
	if len(t.coExceptiontable) != 0 {
		co.rare().coExceptiontable = t.coExceptiontable
	}
	if c.consts >= 0 {
		co.coConsts = asTuple(Value{O: made[c.consts]})
	}
	if c.filename >= 0 {
		co.coFilename = asStr(Value{O: made[c.filename]})
	}
	if c.name >= 0 {
		co.coName = asStr(Value{O: made[c.name]})
	}
	if c.qualname >= 0 {
		co.coQualname = asStr(Value{O: made[c.qualname]})
	}
	co.setExactArgs()
	return co
}

// instantiate returns a copy of the set whose table is the same, so that it has
// the order of the one that marshal makes.
func (t *templateSet) instantiate(made []*Object) *PySetObject {
	from := t.set
	set := &PySetObject{Object: from.Object, fill: from.fill, used: from.used, mask: from.mask, hash: from.hash, finger: from.finger, gcTracking: from.gcTracking}
	if len(from.table) == PySet_MINSIZE {
		set.smalltable = from.smalltable
		set.table = set.smalltable[:]
	} else {
		set.table = slices.Clone(from.table)
	}
	for _, h := range t.holes {
		set.table[h.at].key.O = made[h.own]
	}
	return set
}

// codeTemplateOf returns the template that the interpreter of ts has for the
// marshal data data, a string that codeDataOf identifies, or nil.
func codeTemplateOf(ts *ThreadState, data string) *codeTemplate {
	if ts.interp.config.CodeDebugRanges == 0 {
		return nil
	}
	libraryCode.mu.Lock()
	defer libraryCode.mu.Unlock()
	if t := libraryCode.templates[codeDataOf(data)]; t != nil && t.nshared <= ts.interp.nshared {
		return t
	}
	return nil
}

// specializedCodes are the places of the specialized instructions of the code
// objects of the templates, by the address of their encoded instructions. find
// takes no lock and can run while add does: interpreters that run in parallel
// do not wait for each other when they first run a function. Calls of add
// exclude each other.
var specializedCodes specializedTable

type specializedTable struct {
	places atomic.Pointer[[]atomic.Pointer[specializedCode]]
	n      int
}

// specializedCode holds what codeQuicken makes of the code objects of one code
// of a template: the first interpreter that runs it leaves it here.
type specializedCode struct {
	encoded *byte
	code    atomic.Pointer[specializedInstrs] // or &specializedClosed
}

type specializedInstrs struct {
	instrs  []bytecode.Instr
	pool    []bytecode.PoolConst
	ncaches int32
}

// specializedClosed is in a place that nothing is left in or taken from.
var specializedClosed specializedInstrs

// load returns what an interpreter has left in s, which can be nil, or nil.
func (s *specializedCode) load() *specializedInstrs {
	if s == nil {
		return nil
	}
	if made := s.code.Load(); made != &specializedClosed {
		return made
	}
	return nil
}

// leave leaves made in s for the other interpreters.
func (s *specializedCode) leave(made *specializedInstrs) { s.code.CompareAndSwap(nil, made) }

// specializedSearch returns the index of the place of encoded in places and what
// is there, or that of the empty one where it would be and nil. (An empty place that
// is read again can have got another code by then.)
func specializedSearch(places []atomic.Pointer[specializedCode], encoded *byte) (int, *specializedCode) {
	// The address does not change: it is one of the executable or of the heap.
	h := uint32(uint64(uintptr(unsafe.Pointer(encoded))) * 0x9E3779B97F4A7C15 >> 32)
	i := internPlace(h, len(places))
	for {
		if c := places[i].Load(); c == nil || c.encoded == encoded {
			return i, c
		}
		if i++; i == len(places) {
			i = 0
		}
	}
}

// find returns the place of the code whose encoded instructions are at encoded,
// or nil.
func (t *specializedTable) find(encoded *byte) *specializedCode {
	places := t.places.Load()
	if places == nil {
		return nil
	}
	_, c := specializedSearch(*places, encoded)
	return c
}

// add makes the places of the code objects among objects, those of one template.
func (t *specializedTable) add(objects []templateObject) {
	n := 0
	for _, o := range objects {
		if _, ok := o.(*templateCode); ok {
			n++
		}
	}
	places := t.places.Load()
	if room := internRoom(t.n + n); places == nil || room > len(*places) {
		if places != nil {
			room = max(room, len(*places)+len(*places)/2)
		}
		next := make([]atomic.Pointer[specializedCode], room)
		if places != nil {
			for i := range *places {
				if c := (*places)[i].Load(); c != nil {
					at, _ := specializedSearch(next, c.encoded)
					next[at].Store(c)
				}
			}
		}
		places = &next
		t.places.Store(places)
	}
	// All places are closed until the last code object has been seen: another
	// interpreter that has read the same code itself can find them already.
	made := make([]specializedCode, 0, n)
	var twice map[*specializedCode]bool
	for _, o := range objects {
		c, ok := o.(*templateCode)
		if !ok || c.co.instrsData() == "" {
			continue
		}
		encoded := unsafe.StringData(c.co.instrsData())
		at, old := specializedSearch(*places, encoded)
		if old != nil {
			// Two code objects of one bytes object: which tables belong to it
			// cannot be told, so the place stays closed.
			if twice == nil {
				twice = make(map[*specializedCode]bool)
			}
			twice[old] = true
			old.code.Store(&specializedClosed)
			continue
		}
		made = made[:len(made)+1]
		place := &made[len(made)-1]
		place.encoded = encoded
		place.code.Store(&specializedClosed)
		(*places)[at].Store(place)
	}
	t.n += len(made)
	for i := range made {
		if !twice[&made[i]] {
			made[i].code.Store(nil)
		}
	}
}

// sharedSpecialized returns the place of the specialized instructions of co,
// or nil when it is not of a template.
func sharedSpecialized(co *PyCodeObject) *specializedCode {
	if co.instrsData() == "" || co.code != nil {
		return nil
	}
	return specializedCodes.find(unsafe.StringData(co.instrsData()))
}
