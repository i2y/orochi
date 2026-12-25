// The code of the executable: the frozen modules (importlib, codecs), the
// embedded library and, in a program that orochi-compile has made, its own
// modules.
//
// The first interpreter that imports such a module reads its code from marshal
// data. When the process makes another interpreter, what has been read is made
// into templates (codeTemplate), from which this and all later interpreters make
// their code objects, without reading the data again. The interpreters share what
// nothing can change: the interned strs, the ints, floats, complex and bytes
// objects, the tuples and slices of such objects, the encoded instructions and
// positions, the exception tables, and the specialized instructions, which each
// copies. Each has its own code objects, frozensets (both can have weak
// references), strs that are not interned (sys.intern would change them), and
// the tuples that hold one of these.
//
// An interned str is the only one of its text in an interpreter, so the strs of
// the templates must be in its table from its beginning. An interpreter takes
// the newest codeShare when it is made, and keeps it; what others add to the
// next one it does not see. A codeShare does not change once it is published,
// and holds nothing of an interpreter: its objects are made for it.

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

// A codeShare is what the interpreters made since it was published share of
// the code of the executable.
type codeShare struct {
	// interned are the static strings (staticInterned), the interned strs of
	// the templates, and the names of startNameTables.
	interned map[string]*StrObject
	// templates are the templates of code objects, by their marshal data.
	templates map[codeData]*codeTemplate
	// specialized are the specialized instructions of the code of the
	// templates, by the address of its encoded instructions.
	specialized map[*byte]*specializedCode
}

// codeData is the marshal data of a code object, a string of the executable.
type codeData struct {
	p *byte
	n int
}

func codeDataOf(data string) codeData { return codeData{unsafe.StringData(data), len(data)} }

// libraryCode is the state of the templates.
var libraryCode struct {
	making sync.Mutex // of share, held while the next one is made
	share  *codeShare // the newest, or nil

	mu sync.Mutex
	// noted are the data that interpreters have read, true for those that have
	// a template or are wanted for the next codeShare. size and wantedSize are
	// the bytes of both and of the wanted ones.
	noted            map[codeData]bool
	wanted           []string
	size, wantedSize int
	// waited is the number of the interpreters made since something is wanted.
	waited int
}

// libraryCodeMax is how many bytes of marshal data make templates. The modules of
// a start are about 400,000 bytes, and the library has 13 MB: a process whose
// programs import ever new modules does not fill the memory with them.
const libraryCodeMax = 4 << 20

// currentCodeShare returns the newest codeShare for a new interpreter, or nil
// when nothing has been read. It makes the next one before when that is due
// (takeLibraryCode); the interpreters that are made meanwhile wait for it: it
// takes a few milliseconds, and each import of a module is faster with it.
func currentCodeShare() *codeShare {
	s := &libraryCode
	s.making.Lock()
	defer s.making.Unlock()
	if wanted := takeLibraryCode(); wanted != nil {
		s.share = newCodeShare(s.share, wanted)
	}
	return s.share
}

// noteLibraryCode notes that the interpreter of ts has read the code object with
// the marshal data data, which is part of the executable. What a start reads is
// wanted at once, for every interpreter reads it, and the code of another module
// when it is read for the second time: a module that one program alone imports
// leaves nothing in the process.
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
	s.wantedSize += len(data)
}

// A codeShare has maps of its own, which live as long as an interpreter that was
// made with it. So the next one waits until it has a quarter more, or until
// sixteen interpreters have been made without it.
const (
	codeShareMore = 4
	codeShareWait = 16
)

// takeLibraryCode returns the data that the next codeShare is to have the
// templates of too, or nil while none is due.
func takeLibraryCode() []string {
	s := &libraryCode
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.wanted) == 0 {
		return nil
	}
	have := s.size - s.wantedSize
	if s.waited++; s.wantedSize < have/codeShareMore && s.waited < codeShareWait {
		return nil
	}
	wanted := s.wanted
	s.wanted, s.wantedSize, s.waited = nil, 0, 0
	return wanted
}

// newCodeShare returns old, which can be nil, with the templates of the code
// objects that wanted are the marshal data of.
func newCodeShare(old *codeShare, wanted []string) *codeShare {
	if old == nil {
		old = &codeShare{interned: staticInterned}
	}
	share := &codeShare{
		interned:    old.interned,
		templates:   maps.Clone(old.templates),
		specialized: maps.Clone(old.specialized),
	}
	if share.templates == nil {
		share.templates, share.specialized = make(map[codeData]*codeTemplate), make(map[*byte]*specializedCode)
	}
	// The objects are made in an interpreter that runs no code, which
	// nothing but this function sees.
	interp := &Interpreter{
		typeCache:        new_type_cache(),
		interned:         make(map[string]*StrObject),
		sharedInterned:   old.interned,
		keepsInterned:    true,
		staticSubclasses: make(map[*TypeObject][]weak.Pointer[TypeObject]),
		staticDicts:      make([]*DictObject, len(staticDictTypes)),
		recursionLimit:   defaultRecursionLimit,
		intMaxStrDigits:  defaultMaxStrDigits,
	}
	interp.config.CodeDebugRanges = 1
	ts := &ThreadState{interp: interp, cRecursionRemaining: defaultCRecursionLimit, pyRecursionRemaining: defaultRecursionLimit}
	if old.templates == nil {
		for _, table := range startNameTables {
			table(func(name string) { PyUnicode_InternFromString(ts, name) })
		}
	}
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
		share.templates[codeDataOf(data)] = &codeTemplate{root: int(root.own), objects: slices.Clone(objects), nstrs: b.nstrs}
		share.addSpecialized(objects)
	}
	share.interned = make(map[string]*StrObject, len(old.interned)+len(interp.interned))
	maps.Copy(share.interned, old.interned)
	for key, s := range interp.interned {
		s.cat = catNone
		unicodeHash(s)
		share.interned[key] = s
	}
	return share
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

// addSpecialized makes the places of the specialized instructions of the code
// objects among objects.
func (share *codeShare) addSpecialized(objects []templateObject) {
	for _, o := range objects {
		c, ok := o.(*templateCode)
		if !ok || c.co.instrsData() == "" {
			continue
		}
		p := unsafe.StringData(c.co.instrsData())
		if _, twice := share.specialized[p]; twice {
			// Two code objects of one bytes object: which tables belong to it
			// cannot be told.
			share.specialized[p] = nil
		} else {
			share.specialized[p] = new(specializedCode)
		}
	}
}

// A codeTemplate makes equal code objects of one marshal data.
type codeTemplate struct {
	// objects are what each interpreter has of its own, each after those
	// that it refers to, and root is the index of the code object.
	objects []templateObject
	root    int
	nstrs   int // the number of strs among objects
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
		// newCodeShare readies the new interned ones, and the static ones,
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
		// The tuples of names are always shared.
		for _, shared := range []Value{co.coNames.value(), co.coLocalsplusnames.value()} {
			if s, ok := b.add(shared); !ok || s.own != -1 {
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
		coNames:           t.coNames,
		coArgcount:        t.coArgcount,
		coKwonlyargcount:  t.coKwonlyargcount,
		coNfreevars:       t.coNfreevars,
		coFlags:           t.coFlags,
		coConsts:          t.coConsts,
		coPosonlyargcount: t.coPosonlyargcount,
		coFirstlineno:     t.coFirstlineno,
		coNcellvars:       t.coNcellvars,
		coVersion:         ts.interp.nextCodeVersion(),
		coLocalsplusnames: t.coLocalsplusnames,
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
	if share := ts.interp.codeShare; share != nil && ts.interp.config.CodeDebugRanges != 0 {
		return share.templates[codeDataOf(data)]
	}
	return nil
}

// specializedCode holds what codeQuicken makes of the code objects of one code
// of a template: the first interpreter that runs it leaves it here.
type specializedCode struct {
	code atomic.Pointer[specializedInstrs]
}

// load returns what an interpreter has left in s, which can be nil, or nil.
func (s *specializedCode) load() *specializedInstrs {
	if s == nil {
		return nil
	}
	return s.code.Load()
}

type specializedInstrs struct {
	instrs  []bytecode.Instr
	pool    []bytecode.PoolConst
	ncaches int32
}

// sharedSpecialized returns the place of the specialized instructions of co,
// or nil when it is not of a template.
func sharedSpecialized(ts *ThreadState, co *PyCodeObject) *specializedCode {
	if ts == nil || ts.interp.codeShare == nil || co.instrsData() == "" || co.code != nil {
		return nil
	}
	return ts.interp.codeShare.specialized[unsafe.StringData(co.instrsData())]
}
