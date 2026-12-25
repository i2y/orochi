// The code that every interpreter of a process runs while it starts: importlib,
// codecs, the encodings and, with the site module, os and what it imports. It is
// that of the executable: the frozen modules and the embedded library.
//
// The first interpreter reads this code from marshal data. When the process
// makes another one, what the first has read is made into templates
// (codeTemplate), from which this and all later interpreters make their code
// objects, without reading the data again. The interpreters share what nothing
// can change: the interned strs, the ints, floats, complex and bytes objects,
// the tuples and slices of such objects, the encoded instructions and
// positions, the exception tables, and the specialized instructions, which each
// copies. Each has its own code objects, frozensets (both can have weak
// references), strs that are not interned (sys.intern would change them), and
// the tuples that hold one of these.
//
// An interned str is the only one of its text in an interpreter, so the strs of
// the templates must be in its table from its beginning. An interpreter takes
// the newest startShare when it is made, and keeps it; what others add to the
// next one it does not see. A startShare does not change once it is published,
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

// A startShare is what the interpreters made since it was published share of
// the code of the start.
type startShare struct {
	// interned are the static strings (staticInterned), the interned strs of
	// the templates, and the names of startNameTables.
	interned map[string]*StrObject
	// templates are the templates of code objects, by their marshal data.
	templates map[codeData]*codeTemplate
	// specialized are the specialized instructions of the code of the
	// templates, by the address of its encoded instructions.
	specialized map[*byte]*specializedCode
}

// codeData is the marshal data of a code object: a string of the executable or
// of shareCodeData, equal data of which has one address.
type codeData struct {
	p *byte
	n int
}

func codeDataOf(data string) codeData { return codeData{unsafe.StringData(data), len(data)} }

// startCode is the state of the templates. Its mutex is held while a
// startShare is made.
var startCode struct {
	share atomic.Pointer[startShare]

	mu sync.Mutex
	// wanted are the data that starts have read since share was made, and
	// refused are those that make no template.
	wanted  []string
	refused map[codeData]bool
	size    int // the bytes of all the data
	pending atomic.Bool
}

// startCodeMax is how many bytes of marshal data make templates. The modules
// of a start are about 400,000 bytes; a host whose interpreters start with ever
// new libraries does not fill the memory with them.
const startCodeMax = 4 << 20

// currentStartShare returns the newest startShare, or nil before the first. It
// makes a new one when starts have read data that has no template, unless
// another interpreter is about to.
func currentStartShare() *startShare {
	s := &startCode
	if s.pending.Load() && s.mu.TryLock() {
		defer s.mu.Unlock()
		if s.pending.Load() {
			wanted := s.wanted
			s.wanted = nil
			s.pending.Store(false)
			s.share.Store(newStartShare(s.share.Load(), wanted))
		}
	}
	return s.share.Load()
}

// noteLibraryCode remembers that the start of the interpreter of ts is about to
// read the marshal data of pyc, the contents of a bytecode file, if pyc is in the
// memory of the embedded library. The interpreters share the code of the
// executable only, not that of files or of a library that the host gives.
func noteLibraryCode(ts *ThreadState, pyc Value) {
	interp := ts.interp
	if !interp.startReading || !PyBytes_Check(pyc) {
		return
	}
	interp.startLibraryCode = ""
	data := PyBytes_AS_STRING(pyc)
	if library, ok := interp.config.EmbeddedStdlib.(interface{ OwnsString(string) bool }); ok && len(data) > 16 && library.OwnsString(data) {
		interp.startLibraryCode = data[16:]
	}
}

// isLibraryCode reports whether data is what noteLibraryCode has remembered last:
// the importer unmarshals a copy of that.
func isLibraryCode(ts *ThreadState, data string) bool {
	interp := ts.interp
	known := interp.startLibraryCode
	interp.startLibraryCode = ""
	return known != "" && data == known
}

// noteStartCode remembers that the start of the interpreter of ts has read the
// code object with the marshal data data, which is of the executable.
func noteStartCode(ts *ThreadState, data string) {
	if interp := ts.interp; interp.startReading && interp.config.CodeDebugRanges != 0 {
		interp.startReads = append(interp.startReads, data)
	}
}

// startCodeRead gives what the start of interp has read to the next startShare.
// An interpreter whose start fails gives nothing.
func startCodeRead(interp *Interpreter) {
	reads := interp.startReads
	interp.startReading, interp.startReads, interp.startLibraryCode = false, nil, ""
	if len(reads) == 0 {
		return
	}
	s := &startCode
	s.mu.Lock()
	defer s.mu.Unlock()
	share := s.share.Load()
	for _, data := range reads {
		key := codeDataOf(data)
		if share != nil && share.templates[key] != nil || s.refused[key] || s.size+len(data) > startCodeMax ||
			slices.ContainsFunc(s.wanted, func(w string) bool { return codeDataOf(w) == key }) {
			continue
		}
		s.size += len(data)
		s.wanted = append(s.wanted, data)
		s.pending.Store(true)
	}
}

// newStartShare returns old, which can be nil, with the templates of the code
// objects that wanted are the marshal data of. The caller holds startCode.mu.
func newStartShare(old *startShare, wanted []string) *startShare {
	if old == nil {
		old = &startShare{interned: staticInterned}
	}
	share := &startShare{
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
	for _, data := range wanted {
		co := readTrusted(ts, data, true, r_object)
		if co.IsNULL() || !PyCode_Check(co) {
			PyErr_Clear(ts)
			refuseStartCode(data)
			continue
		}
		b := codeTemplateBuilder{ts: ts, refs: make(map[*Object]templateRef)}
		root, ok := b.add(co)
		if !ok {
			refuseStartCode(data)
			continue
		}
		share.templates[codeDataOf(data)] = &codeTemplate{root: root.own, objects: b.objects, nstrs: b.nstrs}
		share.addSpecialized(b.objects)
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
func (share *startShare) addSpecialized(objects []templateObject) {
	for i := range objects {
		c := objects[i].code
		if c == nil || c.co.coInstrs == "" {
			continue
		}
		p := unsafe.StringData(c.co.coInstrs)
		if _, twice := share.specialized[p]; twice {
			// Two code objects of one bytes object: which tables belong to it
			// cannot be told.
			share.specialized[p] = nil
		} else {
			share.specialized[p] = new(specializedCode)
		}
	}
}

func refuseStartCode(data string) {
	if startCode.refused == nil {
		startCode.refused = make(map[codeData]bool)
	}
	startCode.refused[codeDataOf(data)] = true
}

// A codeTemplate makes equal code objects of one marshal data.
type codeTemplate struct {
	// objects are what each interpreter has of its own, each after those
	// that it refers to, and root is the index of the code object.
	objects []templateObject
	root    int
	nstrs   int // the number of strs among objects
}

// A templateObject is one object of a template: the one of its fields that is
// not nil says which kind.
type templateObject struct {
	str   *StrObject
	tuple *templateTuple
	set   *templateSet
	code  *templateCode
}

type templateTuple struct {
	items []Value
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
	consts, filename, name, qualname int
}

// A templateHole is the place at of a tuple or a table, for the object own.
type templateHole struct{ at, own int }

// A templateRef is an object of a template: own is its index, or -1 for one
// that all interpreters share, value.
type templateRef struct {
	value Value
	own   int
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
		// newStartShare readies the new interned ones, and the static ones,
		// which running interpreters use, are ready.
		if s := asStr(v); s.interned == SSTATE_NOT_INTERNED {
			s.cat = catNone
			unicodeHash(s)
			b.nstrs++
			r = b.own(templateObject{str: s})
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
			r = b.own(templateObject{tuple: &templateTuple{asTuple(v).ObItem, holes}})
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
		r = b.own(templateObject{set: &templateSet{set, holes}})
	case PyCode_Check(v):
		co := asCode(v)
		// The bytes and tuples of names are always shared.
		for _, shared := range []Value{co.coNames.value(), co.coLocalsplusnames.value(), valueOf(co.coLocalspluskindsObject)} {
			if s, ok := b.add(shared); !ok || s.own != -1 {
				return r, false
			}
		}
		c := &templateCode{co: co}
		for _, f := range []struct {
			v   Value
			own *int
		}{{co.coConsts.value(), &c.consts}, {co.coFilename.value(), &c.filename}, {co.coName.value(), &c.name}, {co.coQualname.value(), &c.qualname}} {
			s, ok := b.add(f.v)
			if !ok {
				return r, false
			}
			*f.own = s.own
		}
		r = b.own(templateObject{code: c})
	default:
		return r, false
	}
	b.refs[v.O] = r
	return r, true
}

// own adds o to the objects that each interpreter has of its own.
func (b *codeTemplateBuilder) own(o templateObject) templateRef {
	b.objects = append(b.objects, o)
	return templateRef{own: len(b.objects) - 1}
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
			holes = append(holes, templateHole{i, r.own})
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
	for i := range t.objects {
		switch o := &t.objects[i]; {
		case o.code != nil:
			co := o.code.instantiate(ts, made)
			if bind {
				aotBind(co)
			}
			made[i] = &co.Object
		case o.str != nil:
			s := &strs[0]
			strs = strs[1:]
			s.Object, s.data, s.hash, s.kind, s.ascii = o.str.Object, o.str.data, o.str.hash, o.str.kind, o.str.ascii
			made[i] = &s.Object
		case o.tuple != nil:
			tup := &TupleObject{Object: Object{ObType: &PyTuple_Type}, obHash: -1}
			if n := len(o.tuple.items); n <= len(tup.inlineItems) {
				tup.ObItem = tup.inlineItems[:n:n]
			} else {
				tup.ObItem = make([]Value, n)
			}
			copy(tup.ObItem, o.tuple.items)
			for _, h := range o.tuple.holes {
				tup.ObItem[h.at] = Value{O: made[h.own]}
			}
			made[i] = &tup.Object
		case o.set != nil:
			made[i] = &o.set.instantiate(made).Object
		}
	}
	return Value{O: made[t.root]}
}

func (c *templateCode) instantiate(ts *ThreadState, made []*Object) *PyCodeObject {
	t := c.co
	co := &PyCodeObject{
		Object:                  t.Object,
		coEntry:                 t.coEntry,
		coSimpleCall:            t.coSimpleCall,
		coFirsttraceable:        t.coFirsttraceable,
		coFramesize:             t.coFramesize,
		coNlocalsplus:           t.coNlocalsplus,
		coNames:                 t.coNames,
		coArgcount:              t.coArgcount,
		coKwonlyargcount:        t.coKwonlyargcount,
		coNfreevars:             t.coNfreevars,
		coFlags:                 t.coFlags,
		coConsts:                t.coConsts,
		coExceptiontable:        t.coExceptiontable,
		coPosonlyargcount:       t.coPosonlyargcount,
		coStacksize:             t.coStacksize,
		coFirstlineno:           t.coFirstlineno,
		coNlocals:               t.coNlocals,
		coNcellvars:             t.coNcellvars,
		coVersion:               ts.interp.nextCodeVersion(),
		coLocalsplusnames:       t.coLocalsplusnames,
		coLocalspluskindsObject: t.coLocalspluskindsObject,
		coLocalspluskinds:       t.coLocalspluskinds,
		coFilename:              t.coFilename,
		coName:                  t.coName,
		coQualname:              t.coQualname,
		coLinetable:             t.coLinetable,
		coInstrs:                t.coInstrs,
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
	if share := ts.interp.startShare; share != nil && ts.interp.config.CodeDebugRanges != 0 {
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
	if ts == nil || ts.interp.startShare == nil || co.coInstrs == "" || co.code != nil {
		return nil
	}
	return ts.interp.startShare.specialized[unsafe.StringData(co.coInstrs)]
}
