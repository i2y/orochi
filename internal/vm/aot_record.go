package vm

// The recorder of orochi-compile -record: it runs a program in the
// interpreter and notes the types that its functions meet, for the profile
// that orochi-compile -types reads (internal/aotprofile, which describes what
// is in it).
//
// orochi: none of this is CPython's. The recorder is a tool of sys.monitoring
// (PEP 669), so that a program that is not recorded pays nothing for it. Its id
// is 4, one of the two that sys.monitoring has no name for. PY_START is on for all
// code; the code objects of the program's files get the other events, and
// those of other files are disabled at their first run. The callbacks run no
// Python code: they look at objects of exact builtin types, and at the dicts
// and slots of the instances of the program's classes, whose attributes they
// read where these are stored.

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/i2y/orochi/internal/aotprofile"
	"github.com/i2y/orochi/internal/bytecode"
)

// The bounds of what the recorder keeps and looks at.
const (
	aotRecMaxAlts  = 8   // the types of one variable
	aotRecMaxCalls = 8   // the combinations of argument types of a function
	aotRecMaxAttrs = 256 // the attributes of a class
	aotRecDepth    = 4   // how deep it looks into containers and instances
	aotRecItems    = 32  // the items of a container that it looks at
	aotRecBudget   = 256 // the objects that it looks at for one variable
	// The first aotRecFirst times that a variable is seen, and then once in
	// aotRecFirst, it looks into containers and instances. The other times
	// it looks at the types of the objects themselves.
	aotRecFirst = 64
	// aotRecIdle is the number of calls of C functions after which a call
	// instruction that has called nothing else is no longer looked at.
	aotRecIdle = 100
)

// AOTRecorder records the types that the functions of a program meet.
type AOTRecorder struct {
	// roots are the paths of the program's directory, with '/' at the end: as
	// it was given, and without symbolic links.
	roots []string
	tool  int

	codes   map[*PyCodeObject]*aotRecCode
	order   []*aotRecCode
	classes map[*TypeObject]*aotRecClass // nil for a class that is not the program's
	corder  []*aotRecClass
	// modules are the paths of the program's files by the names of their
	// modules.
	modules map[string]string
	budget  int
	ts      *ThreadState // the thread of the callback that runs
}

// NewAOTRecorder returns a recorder for the program whose files are in the
// directory root.
func NewAOTRecorder(root string) *AOTRecorder {
	r := &AOTRecorder{
		tool:    -1,
		codes:   make(map[*PyCodeObject]*aotRecCode),
		classes: make(map[*TypeObject]*aotRecClass),
		modules: make(map[string]string),
	}
	add := func(dir string) {
		dir = strings.TrimSuffix(filepath.ToSlash(filepath.Clean(dir)), "/") + "/"
		if !slices.Contains(r.roots, dir) {
			r.roots = append(r.roots, dir)
		}
	}
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}
	add(root)
	if real, err := filepath.EvalSymlinks(root); err == nil {
		add(real)
	}
	return r
}

// AOTRecordMain runs the program of the command line args with the recorder r,
// as the orochi command does (Py_BytesMainWithEmbeddedStdlib), and returns the
// exit status. What r recorded is complete when it returns, however the
// program ended, but for the end of the process itself (os._exit, a signal).
func AOTRecordMain(args []string, stdin io.Reader, stdout, stderr io.Writer, library fs.FS, cacheDir string, r *AOTRecorder) int {
	return pymainRecord(&_PyArgv{UseBytesArgv: 1, BytesArgv: args}, stdin, stdout, stderr, library, cacheDir, r)
}

// aotRecCode is what is recorded of a code object.
type aotRecCode struct {
	path, name string
	line       int
	hash       string
	params     []aotRecParam
	calls      []*aotRecCall
	returns    aotRecUnion
	yields     aotRecUnion
	nresults   int64
	loops      map[int]*aotRecLoop
	sites      map[int]*aotRecSite
	// vars are the names of the module that its code assigns (<module>), and
	// globals their types at its end.
	module  bool
	vars    []*StrObject
	globals []aotRecUnion
}

// aotRecParam is a parameter: its register and whether that holds a cell.
type aotRecParam struct {
	name string
	reg  int
	cell bool
}

// aotRecCall is one combination of argument types: the types of the objects,
// with a mark for the ints past int64, and what was seen in them.
type aotRecCall struct {
	count int64
	types []*TypeObject
	big   uint64
	args  []aotRecUnion
}

type aotRecLoop struct {
	line  int
	count int64
	names []string
	regs  []aotRecParam // the variables of a function
	vars  []aotRecUnion
}

type aotRecSite struct {
	line    int
	count   int64
	callees map[string]int64
	self    aotRecUnion
	// last is the code or the class that the call before called, and lastName
	// its name. The callable itself is not kept: that would keep alive what a
	// closure or a method holds.
	last     *Object
	lastName string
	idle     int
}

type aotRecClass struct {
	path, name string
	count      int64
	names      []string
	attrs      map[string]*aotRecUnion
}

// aotRecUnion is the types that a variable had.
type aotRecUnion struct {
	alts []*aotRecAlt
	many bool // too many
}

// aotRecAlt is one of them, with what was seen in the containers of the type.
type aotRecAlt struct {
	typ  *TypeObject
	big  bool
	name string
	key  *aotRecUnion
	elem *aotRecUnion
	// items are the types at each index of the tuples, while all had one
	// length; elem has them otherwise.
	items []*aotRecUnion
	any   bool // a tuple was seen
}

// String is the union in the form of aotprofile.
func (u *aotRecUnion) String() string {
	if u == nil {
		return ""
	}
	if u.many {
		return "object"
	}
	names := make([]string, 0, len(u.alts))
	none := false
	for _, a := range u.alts {
		if a.typ == Py_TYPE(Py_None) {
			none = true
			continue
		}
		if s := a.String(); !slices.Contains(names, s) {
			names = append(names, s)
		}
	}
	sort.Strings(names)
	if none {
		names = append(names, "None")
	}
	return strings.Join(names, " | ")
}

func (a *aotRecAlt) String() string {
	var args []string
	switch {
	case a.items != nil:
		for _, u := range a.items {
			args = append(args, u.String())
		}
	case a.typ == &PyTuple_Type && a.elem != nil:
		args = []string{a.elem.String(), "..."}
	case a.key != nil && a.elem != nil:
		args = []string{a.key.String(), a.elem.String()}
	case a.elem != nil:
		args = []string{a.elem.String()}
	}
	if len(args) == 0 || args[0] == "" {
		return a.name
	}
	return a.name + "[" + strings.Join(args, ", ") + "]"
}

// see notes the type of v in u and, with deep, what is in it.
func (r *AOTRecorder) see(u *aotRecUnion, v Value, depth int, deep bool) {
	if v.IsNULL() || u.many || r.budget <= 0 {
		return
	}
	r.budget--
	t := Py_TYPE(v)
	big := t == &PyLong_Type && !v.isSmallInt()
	var alt *aotRecAlt
	for _, a := range u.alts {
		if a.typ == t && a.big == big {
			alt = a
			break
		}
	}
	if alt == nil {
		if len(u.alts) == aotRecMaxAlts {
			u.alts, u.many = nil, true
			return
		}
		alt = &aotRecAlt{typ: t, big: big, name: r.typeName(t, big)}
		u.alts = append(u.alts, alt)
		deep = true
	}
	if !deep {
		return
	}
	union := func(p **aotRecUnion) *aotRecUnion {
		if *p == nil {
			*p = &aotRecUnion{}
		}
		if depth <= 1 {
			(*p).alts, (*p).many = nil, true
		}
		return *p
	}
	switch t {
	case &PyList_Type:
		items := asList(v).ObItem
		if len(items) > 0 {
			elem := union(&alt.elem)
			for i := range aotRecSample(len(items)) {
				r.see(elem, items[i], depth-1, true)
			}
		}
	case &PyTuple_Type:
		items := asTuple(v).ObItem
		if !alt.any && len(items) > 0 && len(items) <= aotRecMaxAlts {
			alt.items = make([]*aotRecUnion, len(items))
		} else if alt.items != nil && len(alt.items) != len(items) {
			// Tuples of several lengths.
			alt.elem = &aotRecUnion{}
			for _, u := range alt.items {
				alt.elem.merge(u)
			}
			alt.items = nil
		}
		alt.any = true
		for i := range aotRecSample(len(items)) {
			if alt.items != nil {
				r.see(union(&alt.items[i]), items[i], depth-1, true)
			} else {
				r.see(union(&alt.elem), items[i], depth-1, true)
			}
		}
	case &PyDict_Type:
		pos := 0
		var key, value Value
		for i := 0; i < aotRecItems && PyDict_Next(v, &pos, &key, &value); i++ {
			r.see(union(&alt.key), key, depth-1, true)
			r.see(union(&alt.elem), value, depth-1, true)
		}
	case &PySet_Type, &PyFrozenSet_Type:
		pos := 0
		var item Value
		var hash Py_hash_t
		for i := 0; i < aotRecItems && _PySet_NextEntryRef(v, &pos, &item, &hash); i++ {
			r.see(union(&alt.elem), item, depth-1, true)
		}
	default:
		if c := r.class(t); c != nil {
			r.seeInstance(c, v, depth)
		}
	}
}

// merge adds the types of w to u.
func (u *aotRecUnion) merge(w *aotRecUnion) {
	if w == nil || u.many {
		return
	}
	if w.many {
		u.alts, u.many = nil, true
		return
	}
	for _, b := range w.alts {
		i := slices.IndexFunc(u.alts, func(a *aotRecAlt) bool { return a.typ == b.typ && a.big == b.big })
		switch {
		case i < 0 && len(u.alts) == aotRecMaxAlts:
			u.alts, u.many = nil, true
			return
		case i < 0:
			u.alts = append(u.alts, b)
			continue
		}
		a := u.alts[i]
		a.key = mergeUnions(a.key, b.key)
		if a.items != nil && len(a.items) == len(b.items) {
			for i := range a.items {
				a.items[i] = mergeUnions(a.items[i], b.items[i])
			}
			continue
		}
		for _, x := range append(a.items, b.items...) {
			a.elem = mergeUnions(a.elem, x)
		}
		a.items = nil
		a.elem = mergeUnions(a.elem, b.elem)
	}
}

func mergeUnions(u, w *aotRecUnion) *aotRecUnion {
	switch {
	case w == nil:
		return u
	case u == nil:
		u = &aotRecUnion{}
	}
	u.merge(w)
	return u
}

// aotRecSample yields the indexes of the items of a sequence of n that the
// recorder looks at: all of a short one, and of a long one the first, the
// last and some between them.
func aotRecSample(n int) func(yield func(int) bool) {
	return func(yield func(int) bool) {
		if n <= aotRecItems {
			for i := range n {
				if !yield(i) {
					return
				}
			}
			return
		}
		for i := range aotRecItems {
			at := i * (n - 1) / (aotRecItems - 1)
			if i < aotRecItems/4 {
				at = i
			}
			if !yield(at) {
				return
			}
		}
	}
}

// typeName is the name of t in a profile.
func (r *AOTRecorder) typeName(t *TypeObject, big bool) string {
	switch {
	case big:
		return "bigint"
	case t == Py_TYPE(Py_None):
		return "None"
	case t.TpFlags&Py_TPFLAGS_HEAPTYPE == 0:
		return t.TpName
	}
	if c := r.class(t); c != nil {
		return aotprofile.ClassName(c.path, c.name)
	}
	name := t.HtQualname.goString()
	if module := r.moduleOf(t); module != "" && module != "builtins" {
		name = module + "." + name
	}
	return aotprofile.PlainName(name)
}

// moduleOf is the __module__ in the dict of the heap type t, or "".
func (r *AOTRecorder) moduleOf(t *TypeObject) string { return r.dictStr(t.TpDict, _Py_ID.__module__) }

// dictStr is the str at the key name of dict, or "": a lookup that runs
// no Python code and raises nothing.
func (r *AOTRecorder) dictStr(dict *DictObject, name *StrObject) string {
	if v := r.dictGet(dict, name); !v.IsNULL() && PyUnicode_CheckExact(v) {
		return asStr(v).goString()
	}
	return ""
}

// dictGet is the value at the key name of dict, or NULL.
func (r *AOTRecorder) dictGet(dict *DictObject, name *StrObject) Value {
	if dict == nil || !PyDict_CheckExact(dict.value()) {
		return NULL
	}
	var value Value
	if DK_IS_UNICODE(dict.maKeys) {
		if PyDict_GetItemRef(r.ts, dict.value(), name.value(), &value) < 0 {
			PyErr_Clear(r.ts)
		}
		return value
	}
	// The lookup could compare the name with a key that is no str, which can
	// run Python code.
	pos := 0
	var key Value
	for PyDict_Next(dict.value(), &pos, &key, &value) {
		if PyUnicode_CheckExact(key) && asStr(key).goString() == name.goString() {
			return value
		}
	}
	return NULL
}

// class returns the record of the class t, or nil when it is not one of the
// program's: a class whose __module__ is a module of the program.
func (r *AOTRecorder) class(t *TypeObject) *aotRecClass {
	if t.TpFlags&Py_TPFLAGS_HEAPTYPE == 0 {
		return nil
	}
	if c, ok := r.classes[t]; ok {
		return c
	}
	var c *aotRecClass
	if path := r.modules[r.moduleOf(t)]; path != "" {
		name := t.HtQualname.goString()
		for _, other := range r.corder {
			if other.path == path && other.name == name {
				c = other // the class statement ran again
			}
		}
		if c == nil {
			c = &aotRecClass{path: path, name: name, attrs: make(map[string]*aotRecUnion)}
			r.corder = append(r.corder, c)
		}
	}
	r.classes[t] = c
	return c
}

// seeInstance notes the attributes of v, an instance of the class c, that are
// in its dict and its slots.
func (r *AOTRecorder) seeInstance(c *aotRecClass, v Value, depth int) {
	c.count++
	if depth <= 1 || c.count > aotRecFirst && c.count%aotRecFirst != 0 {
		return
	}
	attr := func(name string, value Value) {
		if value.IsNULL() {
			return // a slot that is not set
		}
		u := c.attrs[name]
		if u == nil {
			if len(c.names) == aotRecMaxAttrs {
				return
			}
			u = &aotRecUnion{}
			c.attrs[name] = u
			c.names = append(c.names, name)
		}
		r.see(u, value, depth-1, true)
	}
	if p := _PyObject_GetDictPtr(v); p != nil && *p != nil && PyDict_CheckExact((*p).value()) {
		pos := 0
		var key, value Value
		for i := 0; i < aotRecMaxAttrs && PyDict_Next((*p).value(), &pos, &key, &value); i++ {
			if PyUnicode_CheckExact(key) {
				attr(asStr(key).goString(), value)
			}
		}
	}
	if ext, ok := instanceShapeStorage(v); ok {
		for s := ext.shape; s != nil && s.parent != nil; s = s.parent {
			if s.index < len(ext.shapeValues) {
				attr(s.key.goString(), ext.shapeValues[s.index])
			}
		}
	}
	for t := Py_TYPE(v); t != nil && t.TpFlags&Py_TPFLAGS_HEAPTYPE != 0; t = t.TpBase {
		for i := range t.TpMembers {
			if m := &t.TpMembers[i]; m.ObjectSlot {
				attr(m.Name, instExtOf(v, Py_TYPE(v).layout).slots[m.SlotIndex])
			}
		}
	}
}

// The callbacks.

// aotRecorderMethods are the callbacks of the recorder's events, functions of
// the interpreter whose run has the recorder _PyRuntimeState.aotRecorder.
var aotRecorderMethods = []struct {
	event int
	def   PyMethodDef
}{
	{PY_MONITORING_EVENT_PY_START, aotRecorderMethod((*AOTRecorder).start)},
	{PY_MONITORING_EVENT_PY_RETURN, aotRecorderMethod((*AOTRecorder).result)},
	{PY_MONITORING_EVENT_PY_YIELD, aotRecorderMethod((*AOTRecorder).yield)},
	{PY_MONITORING_EVENT_JUMP, aotRecorderMethod((*AOTRecorder).jump)},
	{PY_MONITORING_EVENT_CALL, aotRecorderMethod((*AOTRecorder).call)},
}

// aotRecorderMethod makes a callback of f, which gets the frame of the event
// and the arguments of the callback, and returns whether the event goes on
// being reported at its place.
func aotRecorderMethod(f func(r *AOTRecorder, frame *_PyInterpreterFrame, args []Value) bool) PyMethodDef {
	return PyMethodDef{
		MlName: "record",
		MlMeth: methFastcall(func(ts *ThreadState, self Value, args []Value) Value {
			r, frame := ts.interp.runtime.aotRecorder, ts.whatFrame
			if r == nil || frame == nil || !PyCode_Check(frame.fExecutable) {
				return monitoringDISABLE
			}
			r.ts = ts
			if !f(r, frame, args) {
				return monitoringDISABLE
			}
			return Py_None
		}),
		MlFlags: METH_FASTCALL,
	}
}

// aotRecEvents are the events of the code of the program.
const aotRecEvents = 1<<PY_MONITORING_EVENT_PY_START | 1<<PY_MONITORING_EVENT_PY_RETURN | 1<<PY_MONITORING_EVENT_PY_YIELD |
	1<<PY_MONITORING_EVENT_JUMP | 1<<PY_MONITORING_EVENT_CALL

// install starts the recording in the interpreter of ts.
func (r *AOTRecorder) install(ts *ThreadState) {
	m := &ts.interp.monitoring
	for _, tool := range [...]int{4, 3, PY_MONITORING_OPTIMIZER_ID} {
		if m.toolNames[tool].IsNULL() {
			r.tool = tool
			break
		}
	}
	if r.tool < 0 {
		return
	}
	m.toolNames[r.tool] = PyUnicode_FromString("orochi-compile")
	for i := range aotRecorderMethods {
		method := &aotRecorderMethods[i]
		_PyMonitoring_RegisterCallback(ts, r.tool, method.event, PyCFunction_NewEx(&method.def, NULL, NULL))
	}
	monitoringSetEvents(ts, r.tool, 1<<PY_MONITORING_EVENT_PY_START)
}

// path returns the path in the program of the file filename, or "".
func (r *AOTRecorder) path(filename string) string {
	filename = filepath.ToSlash(filename)
	for _, root := range r.roots {
		if rel, ok := strings.CutPrefix(filename, root); ok && rel != "" {
			return rel
		}
	}
	return ""
}

// code returns the record of co, whose first frame starts, or nil when it is
// not of the program.
func (r *AOTRecorder) code(frame *_PyInterpreterFrame, co *PyCodeObject) *aotRecCode {
	path := r.path(co.coFilename.goString())
	if path == "" {
		return nil
	}
	name := co.coQualname.goString()
	module := co.coFlags&CO_OPTIMIZED == 0
	if module && name != "<module>" {
		return nil // a class body
	}
	hash, ok := aotBodyHash(co)
	if !ok {
		return nil
	}
	for _, c := range r.order {
		// The file was run again, or a function was made with a copy of the
		// code.
		if c.path == path && c.line == co.coFirstlineno && c.name == name && c.hash == hash {
			return c
		}
	}
	c := &aotRecCode{path: path, name: name, line: co.coFirstlineno, hash: hash, module: module,
		loops: make(map[int]*aotRecLoop), sites: make(map[int]*aotRecSite)}
	if module {
		seen := make(map[int32]bool)
		for _, in := range genericInstructions(co) {
			if (in.Op == bytecode.OpStoreName || in.Op == bytecode.OpStoreGlobal) && !seen[in.B] {
				seen[in.B] = true
				c.vars = append(c.vars, asStr(co.coNames.ObItem[in.B]))
			}
		}
		c.globals = make([]aotRecUnion, len(c.vars))
	} else {
		c.params = aotRecParams(co, co.coArgcount+co.coKwonlyargcount)
	}
	r.order = append(r.order, c)
	return c
}

// aotBodyHash is the hash of a code object in a profile: that of AOTCodeHash
// without the first lines, so that a function that only moved in its file is
// the same one.
func aotBodyHash(co *PyCodeObject) (string, bool) {
	w := aotHashWriter{noLines: true}
	if !w.code(co, 0) {
		return "", false
	}
	sum := sha256.Sum256(w.buf)
	return hex.EncodeToString(sum[:16]), true
}

// AOTProfileHashes compiles src, the source of the module file filename, as
// AOTModuleHashes does, and returns the hashes of a profile of its code
// objects, the module's own (<module>) included: more than one for a key where
// several functions of one name are in one line, such as lambdas.
func AOTProfileHashes(ts *ThreadState, src []byte, filename string) (map[AOTCodeKey][]string, error) {
	co := Py_CompileStringExFlags(ts, src, filename, Py_file_input, nil, -1)
	if co.IsNULL() {
		err := fmt.Errorf("orochi: compiling %s: %s", filename, formatExceptionForPanic(ts))
		PyErr_Clear(ts)
		return nil, err
	}
	hashes := make(map[AOTCodeKey][]string)
	var walk func(code *PyCodeObject)
	walk = func(code *PyCodeObject) {
		if hash, ok := aotBodyHash(code); ok {
			key := AOTCodeKey{code.coQualname.goString(), code.coFirstlineno}
			hashes[key] = append(hashes[key], hash)
		}
		for _, c := range code.coConsts.ObItem {
			if PyCode_Check(c) {
				walk(asCode(c))
			}
		}
	}
	walk(asCode(co))
	return hashes, nil
}

// aotRecParams are the first n variables of co.
func aotRecParams(co *PyCodeObject, n int) []aotRecParam {
	params := make([]aotRecParam, n)
	for i := range params {
		params[i] = aotRecParam{asStr(co.coLocalsplusnames.ObItem[i]).goString(), i, co.coLocalspluskinds[i]&(CO_FAST_CELL|CO_FAST_FREE) != 0}
	}
	return params
}

// value is the value of p in frame.
func (p *aotRecParam) value(frame *_PyInterpreterFrame) Value {
	v := frame.localsplus[p.reg]
	if p.cell && !v.IsNULL() && PyCell_Check(v) {
		return PyCell_GET(asCell(v))
	}
	return v
}

// start is PY_START.
func (r *AOTRecorder) start(frame *_PyInterpreterFrame, args []Value) bool {
	co := asCode(frame.fExecutable)
	c := r.codes[co]
	if c == nil {
		if name, path := r.dictStr(frame.fGlobals, _Py_ID.__name__), r.path(co.coFilename.goString()); path != "" && co.coFlags&CO_OPTIMIZED == 0 && co.coQualname.goString() == "<module>" {
			r.modules[name] = path
		}
		if c = r.code(frame, co); c == nil {
			return false
		}
		r.codes[co] = c
		md := co.monitoring()
		md.localEvents[r.tool] = aotRecEvents
		md.localVersions[r.tool] = r.ts.interp.monitoring.toolVersions[r.tool]
		monitoringRegisterCode(r.ts.interp, co, md)
		monitoringVersionChanged(r.ts)
	}
	if len(c.params) == 0 {
		if len(c.calls) == 0 {
			c.calls = []*aotRecCall{{}}
		}
		c.calls[0].count++
		return true
	}
	types := make([]*TypeObject, len(c.params))
	var big uint64
	for i := range c.params {
		if v := c.params[i].value(frame); !v.IsNULL() {
			types[i] = Py_TYPE(v)
			if types[i] == &PyLong_Type && !v.isSmallInt() {
				big |= 1 << (i % 64)
			}
		}
	}
	i := slices.IndexFunc(c.calls, func(k *aotRecCall) bool { return k.big == big && slices.Equal(k.types, types) })
	if i < 0 {
		if i = len(c.calls); i == aotRecMaxCalls {
			// The last one stands for all others.
			i--
		} else {
			c.calls = append(c.calls, &aotRecCall{types: types, big: big, args: make([]aotRecUnion, len(types))})
		}
	}
	call := c.calls[i]
	call.count++
	deep := call.count <= aotRecFirst || call.count%aotRecFirst == 0
	for i := range c.params {
		r.budget = aotRecBudget
		r.see(&call.args[i], c.params[i].value(frame), aotRecDepth, deep)
	}
	return true
}

// result is PY_RETURN, whose third argument is the result.
func (r *AOTRecorder) result(frame *_PyInterpreterFrame, args []Value) bool {
	c := r.codes[asCode(frame.fExecutable)]
	if c == nil {
		return false
	}
	if c.module {
		for i, name := range c.vars {
			r.budget = aotRecBudget
			r.see(&c.globals[i], r.dictGet(frame.fGlobals, name), aotRecDepth, true)
		}
		return true
	}
	c.nresults++
	deep := c.nresults <= aotRecFirst || c.nresults%aotRecFirst == 0
	r.budget = aotRecBudget
	r.see(&c.returns, args[2], aotRecDepth, deep)
	if len(c.params) > 0 && deep {
		// The object of a method, whose attributes the method may have set.
		if v := c.params[0].value(frame); !v.IsNULL() {
			if class := r.class(Py_TYPE(v)); class != nil {
				r.budget = aotRecBudget
				r.seeInstance(class, v, aotRecDepth)
			}
		}
	}
	return true
}

// yield is PY_YIELD, whose third argument is the value.
func (r *AOTRecorder) yield(frame *_PyInterpreterFrame, args []Value) bool {
	c := r.codes[asCode(frame.fExecutable)]
	if c == nil {
		return false
	}
	c.nresults++
	r.budget = aotRecBudget
	r.see(&c.yields, args[2], aotRecDepth, c.nresults <= aotRecFirst || c.nresults%aotRecFirst == 0)
	return true
}

// jump is JUMP: the types of the variables at the back edge of a loop, as the
// next turn finds them.
func (r *AOTRecorder) jump(frame *_PyInterpreterFrame, args []Value) bool {
	co := asCode(frame.fExecutable)
	c := r.codes[co]
	pc := frame.instrPtr
	if c == nil || co.coMonitoring == nil || pc < 0 || pc >= len(co.coMonitoring.generic) {
		return false
	}
	in := co.coMonitoring.generic[pc]
	if in.Op != bytecode.OpJumpBackward {
		return false
	}
	head := int(in.A)
	loop := c.loops[head]
	if loop == nil {
		loop = &aotRecLoop{line: int(monitoringLine(co, head))}
		if c.module {
			for _, name := range c.vars {
				loop.names = append(loop.names, name.goString())
			}
		} else {
			loop.regs = aotRecParams(co, co.coNlocalsplus)
			for i := range loop.regs {
				loop.names = append(loop.names, loop.regs[i].name)
			}
		}
		loop.vars = make([]aotRecUnion, len(loop.names))
		c.loops[head] = loop
	}
	loop.count++
	deep := loop.count <= aotRecFirst || loop.count%aotRecFirst == 0
	for i := range loop.vars {
		var v Value
		if c.module {
			v = r.dictGet(frame.fGlobals, c.vars[i])
		} else {
			v = loop.regs[i].value(frame)
		}
		r.budget = aotRecBudget
		r.see(&loop.vars[i], v, aotRecDepth, deep)
	}
	return true
}

// call is CALL, whose third argument is the callable and whose fourth is its
// first argument.
func (r *AOTRecorder) call(frame *_PyInterpreterFrame, args []Value) bool {
	co := asCode(frame.fExecutable)
	c := r.codes[co]
	if c == nil {
		return false
	}
	pc := frame.instrPtr
	site := c.sites[pc]
	if site == nil {
		site = &aotRecSite{line: int(monitoringLine(co, pc)), callees: make(map[string]int64)}
		c.sites[pc] = site
	}
	callable, self := args[2], args[3]
	if PyMethod_Check(callable) {
		callable, self = asMethod(callable).imFunc, asMethod(callable).imSelf
	}
	last := (*Object)(nil)
	switch {
	case PyFunction_Check(callable):
		last = PyFunction_GET_CODE(callable).O
	case PyType_Check(callable):
		last = callable.O
	}
	if last == nil || last != site.last {
		site.last, site.lastName = last, r.calleeName(callable)
	}
	if site.lastName == "" {
		site.idle++
		return site.count != 0 || site.idle < aotRecIdle
	}
	site.count++
	if site.callees[site.lastName] == 0 && len(site.callees) == aotRecMaxAlts {
		site.lastName = "object"
	}
	site.callees[site.lastName]++
	if PyFunction_Check(callable) && !Is(self, monitoringMISSING) && r.class(Py_TYPE(self)) != nil &&
		strings.HasSuffix(aotRecQualPrefix(callable), ".") {
		r.budget = aotRecBudget
		r.see(&site.self, self, 1, false)
	}
	return true
}

// aotRecQualPrefix is the qualified name of the function f up to its own
// name: "C." for a method of C.
func aotRecQualPrefix(f Value) string {
	co := asCode(PyFunction_GET_CODE(f))
	return strings.TrimSuffix(co.coQualname.goString(), co.coName.goString())
}

// calleeName is the name in the profile of a callable, or "" when it is not a
// function or a class of the program.
func (r *AOTRecorder) calleeName(callable Value) string {
	switch {
	case PyFunction_Check(callable):
		co := asCode(PyFunction_GET_CODE(callable))
		if path := r.path(co.coFilename.goString()); path != "" {
			return aotprofile.ClassName(path, co.coQualname.goString())
		}
	case PyType_Check(callable):
		if c := r.class(asType(callable)); c != nil {
			return aotprofile.ClassName(c.path, c.name)
		}
	}
	return ""
}

// Profile returns what was recorded.
func (r *AOTRecorder) Profile() *aotprofile.Profile {
	p := &aotprofile.Profile{Functions: []*aotprofile.Function{}}
	for _, c := range r.order {
		f := &aotprofile.Function{Path: c.path, Name: c.name, Line: c.line, Hash: c.hash,
			Returns: c.returns.String(), Yields: c.yields.String()}
		for _, k := range c.calls {
			call := aotprofile.Call{Count: k.count}
			for i := range k.args {
				if call.Args == nil {
					call.Args = make(map[string]string)
				}
				call.Args[c.params[i].name] = k.args[i].String()
			}
			f.Calls = append(f.Calls, call)
		}
		for head, l := range c.loops {
			loop := aotprofile.Loop{Line: l.line, Index: head, Count: l.count, Vars: aotRecVars(l.names, l.vars)}
			f.Loops = append(f.Loops, loop)
		}
		for pc, s := range c.sites {
			if s.count != 0 {
				f.Sites = append(f.Sites, aotprofile.Site{Line: s.line, Index: pc, Callees: s.callees, Self: s.self.String()})
			}
		}
		if c.module {
			names := make([]string, len(c.vars))
			for i, name := range c.vars {
				names[i] = name.goString()
			}
			f.Globals = aotRecVars(names, c.globals)
		}
		p.Functions = append(p.Functions, f)
	}
	for _, c := range r.corder {
		class := &aotprofile.Class{Path: c.path, Name: c.name, Attrs: make(map[string]string)}
		for name, u := range c.attrs {
			class.Attrs[name] = u.String()
		}
		p.Classes = append(p.Classes, class)
	}
	p.Sort()
	return p
}

// aotRecVars are the types of the variables names. Functions, classes and
// modules are left out: the program's code says what they are.
func aotRecVars(names []string, vars []aotRecUnion) map[string]string {
	m := make(map[string]string)
	for i, name := range names {
		switch s := vars[i].String(); s {
		case "", "function", "type", "module", "builtin_function_or_method":
		default:
			m[name] = s
		}
	}
	return m
}

// pymainRecord is pymainMainEmbedded for a run that r records.
func pymainRecord(args *_PyArgv, stdin io.Reader, stdout, stderr io.Writer, library fs.FS, cacheDir string, r *AOTRecorder) int {
	runtime := new(_PyRuntimeState)
	_PyRuntimeState_Init(runtime, stdin, stdout, stderr, nil)
	runtime.embeddedStdlib = library
	runtime.embeddedStdlibCacheDir = cacheDir
	runtime.isCommand = true
	runtime.aotRecorder = r
	return runUnwindingExit(runtime, func() int {
		tstate, status := pymain_init(runtime, args)
		if _PyStatus_IS_EXIT(status) {
			pymain_free(runtime)
			return status.Exitcode
		}
		if _PyStatus_EXCEPTION(status) {
			return pymain_exit_error(runtime, status)
		}
		return Py_RunMain(tstate)
	})
}
