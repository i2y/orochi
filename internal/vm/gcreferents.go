// The traversal behind gc.get_referents: CPython's tp_traverse functions
// of the central object types, with the subtype_traverse composition of
// instances of classes.
//
// orochi: TypeObject has no tp_traverse slot (Go's collector traces the
// objects, so the types do not carry one). gcTraverse dispatches on the
// type instead. Types whose traversal is not translated here are scanned
// from their Go layout (gcReflectTraverse): every Value and object
// pointer of the instance struct is a referent, except the object header.
// The scan does not follow other pointers, interfaces and maps: they lead to
// the state of the implementation, whose objects are not referents of this
// one. gcReflectFollow has the few structs that belong to one object and
// are entered, and a GCTreeOwner names the Go structures that are its own.
// That scan is a close approximation of the
// tp_traverse functions, not a field-by-field translation of them; where
// CPython does not visit an object that cannot be part of a cycle (the
// names of a type or of a descriptor, say), the scan can return more. The
// central types above are translated exactly so that the containers, the
// instances of classes, functions, modules and types match CPython.
//
// orochi: a list, dict or set that a builtin object has made for itself
// (gcPrivateFields) is not a referent, but its items are. CPython gives
// the container, and a program that changes it can make the builtin take an
// object for one of another type.

package vm

import (
	"github.com/i2y/orochi/internal/bytecode"
	"reflect"
	"slices"
	"unsafe"
)

// gcReferentScanner appends the objects a traversal visits to result.
type gcReferentScanner struct {
	ts     *ThreadState
	result Value
	err    int
}

// visit is gcReferentScanner's visitproc.
func (s *gcReferentScanner) visit(obj Value) {
	if s.err != 0 || obj.IsNULL() {
		return
	}
	if PyList_Append(s.ts, s.result, obj) < 0 {
		s.err = -1
	}
}

// visitproc is the visitproc form of visit, for the traversals that take
// one (capsules).
func (s *gcReferentScanner) visitproc(ts *ThreadState, obj Value, arg any) int {
	s.visit(obj)
	return s.err
}

// visitPointer visits the object p points to when p is not nil.
func visitPointer[T any](s *gcReferentScanner, p *T) {
	if p != nil {
		s.visit(valueOf(p))
	}
}

// gcTraverse visits the direct referents of obj, as Py_TYPE(obj)'s
// tp_traverse would.
func gcTraverse(ts *ThreadState, obj, result Value) int {
	s := &gcReferentScanner{ts: ts, result: result}
	gcTraverseObject(s, obj)
	return s.err
}

// gcTraverseObject visits the direct referents of obj with s.
func gcTraverseObject(s *gcReferentScanner, obj Value) {
	tp := Py_TYPE(obj)
	if PyType_Check(obj) {
		if tp.TpFlags&Py_TPFLAGS_HEAPTYPE != 0 {
			// subtype_traverse, for a metaclass of Python code.
			gcVisitSlots(s, obj, tp.layout)
			s.visit(typeValue(tp))
		}
		gcTypeTraverse(s, asType(obj))
		return
	}

	if tp.layout != nil && tp.layout.host != nil {
		// A host instance (hosttype.go) visits its type alone: the rest of
		// it is the host's, the Go value that it refers to among it, which
		// the scan of the layout would enter.
		s.visit(typeValue(tp))
		return
	}
	if tp.TpFlags&Py_TPFLAGS_HEAPTYPE != 0 && tp.layout != nil && (tp.layout.extOffset != 0 || tp.layout.bare) {
		// subtype_traverse: the slots first, then the instance dict, the
		// heap type and the referents of the solid built-in base.
		gcVisitSlots(s, obj, tp.layout)
		base := gcSolidBase(tp)
		if base.TpDictoffset == 0 {
			if dictptr := _PyObject_ComputedDictPointer(obj); dictptr != nil && *dictptr != nil {
				s.visit((*dictptr).value())
			} else if ext, ok := instanceShapeStorage(obj); ok {
				// _PyObject_VisitManagedDict: the attributes of an instance
				// whose __dict__ was not made (shapeobject.go).
				for _, v := range ext.shapeValues {
					s.visit(v)
				}
			}
		}
		s.visit(typeValue(tp))
		gcTraverseBuiltin(s, obj, base)
		return
	}
	gcTraverseBuiltin(s, obj, tp)
}

// gcVisitSlots visits what the __slots__ of obj hold (traverse_slots). l is the
// layout of its type, or nil.
func gcVisitSlots(s *gcReferentScanner, obj Value, l *layout) {
	if l == nil || l.extOffset == 0 {
		return
	}
	ext := instExtOf(obj, l)
	for i := 0; i < l.nslots && i < len(ext.slots); i++ {
		s.visit(ext.slots[i])
	}
}

// gcSolidBase returns the nearest base of tp that is not a heap type: the
// built-in type whose struct begins the instances of tp.
func gcSolidBase(tp *TypeObject) *TypeObject {
	for tp.TpFlags&Py_TPFLAGS_HEAPTYPE != 0 && tp.TpBase != nil {
		tp = tp.TpBase
	}
	return tp
}

// gcTypeTraverse is type_traverse of typeobject.c, without tp_cache
// (orochi: there is none).
func gcTypeTraverse(s *gcReferentScanner, t *TypeObject) {
	/* There's no need to visit others because they can't be involved
	   in cycles:
	   type->tp_subclasses is a list of weak references,
	   ((PyHeapTypeObject *)type)->ht_slots is a tuple of strings,
	   ((PyHeapTypeObject *)type)->ht_*name are strings.
	*/
	// orochi: the dict of the interpreter (lookup_tp_dict), never the
	// template of a static type that all the interpreters share. Only heap
	// types are traversed (_PyObject_IS_GC), as in CPython, and their dict
	// is the type's.
	visitPointer(s, lookup_tp_dict(s.ts, t))
	visitPointer(s, t.TpMro)
	visitPointer(s, t.TpBases)
	visitPointer(s, t.TpBase)
	s.visit(t.HtModule.value())
}

// gcTraverseInterpreterFrame is _PyFrame_Traverse. Fast locals, cells and
// free variables are frame state; temporary registers approximate the
// values below CPython's stack pointer, so only the temporaries live at
// the frame's instruction are referents, and not the output that it has yet
// to write (frameRegisterHeld), which can have a value of an earlier
// instruction, or poison in a framestress build.
func gcTraverseInterpreterFrame(s *gcReferentScanner, frame *_PyInterpreterFrame) {
	visitPointer(s, frame.frameObj)
	s.visit(objectValue(frame.fLocals))
	s.visit(objectValue(frame.fFuncobj))
	s.visit(objectValue(frame.fExecutable))
	if frame.fExecutable == nil {
		return
	}
	code := _PyFrame_GetCode(frame)
	var live []uint64
	suspended := false
	liveness := code.liveness()
	if frame.ofGenerator() && frame.instrPtr >= 0 && frame.instrPtr < len(code.code) &&
		monitoringBaseOp(code, frame.instrPtr) == bytecode.OpYield {
		live = python_suspended_yield_live_registers(code, frame.instrPtr)
		suspended = true
	}
	// A handler around the instruction can have a register in its set that
	// nothing has written yet: that of a with statement does.
	unwritten := framestressDeadValue()
	for r, v := range frame.localsplus {
		if v.IsNULL() || v.O == unwritten.O {
			continue
		}
		if r >= code.coNlocalsplus {
			if word := uint(r) / 64; suspended && (int(word) >= len(live) || live[word]&(uint64(1)<<(uint(r)%64)) == 0) ||
				!suspended && !liveness.frameRegisterHeld(frame.instrPtr, r) {
				continue
			}
			v = virtualIterable(anextAwaitable(&frame.localsplus[r]))
		}
		s.visit(v)
	}
}

// gcBaseExceptionTraverse is BaseException_traverse.
func gcBaseExceptionTraverse(s *gcReferentScanner, obj Value) {
	self := asBaseException(obj)
	visitPointer(s, self.dict)
	visitPointer(s, self.args)
	s.visit(self.notes)
	s.visit(self.traceback)
	s.visit(self.cause)
	s.visit(self.context)
}

// gcExceptionTraverse is the tp_traverse of the exception type typ.
func gcExceptionTraverse(s *gcReferentScanner, obj Value, typ *TypeObject) {
	switch {
	case PyType_IsSubtype(typ, PyExc_BaseExceptionGroup):
		self := cast[PyBaseExceptionGroupObject](obj.O)
		s.visit(self.msg)
		s.visit(self.excs)
		s.visit(self.excsStr)
	case PyType_IsSubtype(typ, PyExc_OSError):
		self := cast[PyOSErrorObject](obj.O)
		s.visit(self.myerrno)
		s.visit(self.strerror)
		s.visit(self.filename)
		s.visit(self.filename2)
	case PyType_IsSubtype(typ, PyExc_ImportError):
		self := cast[PyImportErrorObject](obj.O)
		s.visit(self.msg)
		s.visit(self.name)
		s.visit(self.path)
		s.visit(self.nameFrom)
	case PyType_IsSubtype(typ, PyExc_StopIteration):
		s.visit(cast[PyStopIterationObject](obj.O).value)
	case PyType_IsSubtype(typ, PyExc_SystemExit):
		s.visit(cast[PySystemExitObject](obj.O).code)
	case PyType_IsSubtype(typ, PyExc_AttributeError):
		self := cast[PyAttributeErrorObject](obj.O)
		s.visit(self.obj)
		s.visit(self.name)
	case PyType_IsSubtype(typ, PyExc_NameError):
		s.visit(cast[PyNameErrorObject](obj.O).name)
	case PyType_IsSubtype(typ, PyExc_SyntaxError):
		self := cast[PySyntaxErrorObject](obj.O)
		s.visit(self.msg)
		s.visit(self.filename)
		s.visit(self.lineno)
		s.visit(self.offset)
		s.visit(self.endLineno)
		s.visit(self.endOffset)
		s.visit(self.text)
		s.visit(self.printFileAndLine)
		s.visit(self.metadata)
	}
	gcBaseExceptionTraverse(s, obj)
}

// gcTraverseBuiltin visits the referents of obj as the built-in type typ.
// obj may be the instance of a class derived from typ: its memory starts
// with typ's struct.
func gcTraverseBuiltin(s *gcReferentScanner, obj Value, typ *TypeObject) {
	switch {
	case PyType_FastSubclass(typ, Py_TPFLAGS_LIST_SUBCLASS):
		// list_traverse.
		l := asList(obj)
		for i := len(l.ObItem) - 1; i >= 0; i-- {
			s.visit(l.ObItem[i])
		}
	case PyType_FastSubclass(typ, Py_TPFLAGS_TUPLE_SUBCLASS):
		// tuple_traverse.
		t := asTuple(obj)
		for i := len(t.ObItem) - 1; i >= 0; i-- {
			s.visit(t.ObItem[i])
		}
	case typ == &PyODict_Type:
		// odict_traverse: the instance dict, the keys of the nodes, then
		// dict_traverse.
		od := _PyODictObject_CAST(obj)
		visitPointer(s, od.odInstDict)
		for node := od.odFirst; node != nil; node = node.next {
			s.visit(node.key)
		}
		gcTraverseBuiltin(s, obj, &PyDict_Type)
	case typ == &PyODictIter_Type:
		// odictiter_traverse. orochi: there is no di_result (see
		// odictobject.go).
		di := cast[odictiterobject](obj.O)
		visitPointer(s, di.diOdict)
		s.visit(di.diCurrent)
	case PyType_FastSubclass(typ, Py_TPFLAGS_DICT_SUBCLASS):
		// dict_traverse. orochi has no split tables.
		d := asDict(obj)
		n := int(d.maKeys.dkNentries)
		if DK_IS_UNICODE(d.maKeys) {
			entries := DK_UNICODE_ENTRIES(d.maKeys)
			for i := 0; i < n; i++ {
				s.visit(entries[i].meValue)
			}
		} else {
			entries := DK_ENTRIES(d.maKeys)
			for i := 0; i < n; i++ {
				if !entries[i].meValue.IsNULL() {
					s.visit(entries[i].meValue)
					s.visit(entries[i].key())
				}
			}
		}
	case typ == &PySet_Type || typ == &PyFrozenSet_Type:
		// set_traverse.
		so := asSet(obj)
		pos := 0
		var entry *setentry
		for set_next(so, &pos, &entry) {
			s.visit(entry.key.value())
		}
	case typ == &PyCell_Type:
		s.visit(asCell(obj).obRef)
	case typ == &PyFunction_Type:
		// func_traverse.
		f := asFunction(obj)
		visitPointer(s, f.funcCode)
		visitPointer(s, f.funcGlobals)
		s.visit(builtinsValue(f.funcBuiltins))
		s.visit(f.funcModule.value())
		visitPointer(s, f.funcDefaults)
		visitPointer(s, f.funcKwdefaults)
		s.visit(f.funcDoc.value())
		visitPointer(s, f.funcName)
		visitPointer(s, f.funcDict)
		visitPointer(s, f.funcClosure)
		s.visit(f.annotations())
		s.visit(f.annotate())
		visitPointer(s, f.typeparams())
		visitPointer(s, f.funcQualname)
	case typ == &PyModule_Type:
		// module_traverse. orochi's built-in modules have no m_traverse;
		// the objects their mdState refers to are implementation state,
		// except where the state itself is scanned through another object.
		visitPointer(s, asModule(obj).mdDict)
	case typ == &PyMethod_Type:
		m := asMethod(obj)
		s.visit(m.imFunc)
		s.visit(m.imSelf)
	case typ == &PyInstanceMethod_Type:
		s.visit(cast[PyInstanceMethodObject](obj.O).fn)
	case PyType_IsSubtype(typ, &PyCFunction_Type):
		// meth_traverse.
		m := cast[PyCFunctionObject](obj.O)
		visitPointer(s, m.mClass)
		s.visit(m.mSelf)
		s.visit(m.mModule)
	case typ == &PySlice_Type:
		sl := asSlice(obj)
		s.visit(sl.start)
		s.visit(sl.stop)
		s.visit(sl.step)
	case typ == &PyMethodDescr_Type || typ == &PyClassMethodDescr_Type ||
		typ == &PyMemberDescr_Type || typ == &PyGetSetDescr_Type || typ == &PyWrapperDescr_Type:
		// descr_traverse visits the type, not the names (strings, which
		// cannot be part of a cycle).
		visitPointer(s, asDescr(obj).dType)
	case PyType_FastSubclass(typ, Py_TPFLAGS_BASE_EXC_SUBCLASS):
		gcExceptionTraverse(s, obj, typ)
	case typ == &PyFilter_Type:
		self := _filterobject_CAST(obj)
		s.visit(self.it)
		s.visit(self.fn)
	case typ == &PyMap_Type:
		self := _mapobject_CAST(obj)
		s.visit(self.iters)
		s.visit(self.fn)
	case typ == &PyZip_Type:
		// orochi: result, the tuple CPython reuses, is gone (bltinmodule.go).
		s.visit(_zipobject_CAST(obj).ittuple)
	case typ == &PyEnum_Type:
		// orochi: en_result is gone (enumobject.go); one is a borrowed
		// reference, so neither is a referent.
		self := _enumobject_CAST(obj)
		s.visit(self.en_sit)
		s.visit(self.en_longindex)
	case typ == &deque_type:
		// deque_traverse. The blocks are a linked list, of any length.
		deque := cast[dequeobject](obj.O)
		s.visitStaticHeapType(obj, typ)
		index := deque.leftindex
		for b := deque.leftblock; b != deque.rightblock; b = b.rightlink {
			for ; index < BLOCKLEN; index++ {
				s.visit(b.data[index])
			}
			index = 0
		}
		for ; index <= deque.rightindex; index++ {
			s.visit(deque.rightblock.data[index])
		}
	case typ == &lru_cache_type:
		// lru_cache_tp_traverse, with the items of the cache (see
		// gcPrivateFields): the keys and the results, not the links.
		self := lru_cache_object_CAST(obj)
		s.visitStaticHeapType(obj, typ)
		s.visitItems(self.cache)
		s.visit(self.func_)
		s.visit(self.kwd_mark)
		s.visit(self.cache_info_type)
		visitPointer(s, self.dict)
	case typ == &PyContext_Type:
		// context_tp_traverse. ctxPrev can be &noContext.
		ctx := cast[PyContext](obj.O)
		visitPointer(s, ctx.previous())
		visitPointer(s, ctx.ctxVars)
	case typ == &PyFrame_Type:
		// frame_traverse, without f_overwritten_fast_locals (frame.go).
		f := asFrame(obj)
		visitPointer(s, f.fBack)
		s.visit(f.fTrace.value())
		if x := f.extras; x != nil {
			s.visit(objectValue(x.locals))
			s.visit(objectValue(x.localsCache))
		}
		if f.fFrame != nil && f.fFrame.owner == FRAME_OWNED_BY_FRAME_OBJECT {
			gcTraverseInterpreterFrame(s, f.fFrame)
		}
	case typ == &PyGen_Type || typ == &PyCoro_Type || typ == &PyAsyncGen_Type:
		// gen_traverse; async_gen_traverse first visits the finalizer.
		gen := _PyGen_CAST(obj)
		if typ == &PyAsyncGen_Type {
			s.visit(Value{O: gen.giOriginOrFinalizer})
		}
		s.visit(gen.giName.value())
		s.visit(gen.giQualname.value())
		if gen.giFrameState != FRAME_CLEARED {
			gen.showSelf()
			gcTraverseInterpreterFrame(s, gen.iframe())
			if gen.giFrame.special&frameSelf != 0 {
				gen.hideSelf()
			}
			s.visit(objectValue(gen.giFrame.excState.excValue))
		} else {
			s.visit(gen.giCode.value())
		}
	case typ == &_PyCoroWrapper_Type:
		visitPointer(s, cast[PyCoroWrapper](obj.O).cwCoroutine)
	case typ == &PyTraceBack_Type:
		tb := asTraceback(obj)
		visitPointer(s, tb.tbNext)
		visitPointer(s, tb.tbFrame)
	case typ == &PyMemoryView_Type:
		// memory_traverse. view.obj is not visited: the managed buffer
		// owns the exporter.
		visitPointer(s, _PyMemoryView_CAST(obj).mbuf)
	case typ == &_PyManagedBuffer_Type:
		s.visit(cast[_PyManagedBufferObject](obj.O).master.Obj)
	case typ == &_PyMemoryIter_Type:
		visitPointer(s, cast[memoryiterobject](obj.O).itSeq)
	case typ == &ProfilerType:
		profiler_traverse(s, obj)
	case typ == &PyCapsule_Type:
		// capsule_traverse is already translated in capsule.go.
		if capsule_traverse(s.ts, obj, s.visitproc, nil) != 0 && s.err == 0 {
			s.err = -1
		}
	case typ == &PyDec_Type || typ == &PyDecSignalDictMixin_Type:
		// dec_traverse and signaldict_traverse: the type alone.
		s.visitStaticHeapType(obj, typ)
	case typ == &PyDecContext_Type:
		// context_traverse, without the state of the module.
		self := cast[PyDecContextObject](obj.O)
		s.visitStaticHeapType(obj, typ)
		s.visit(self.traps)
		s.visit(self.flags)
	case typ == &PyDecContextManager_Type:
		// ctxmanager_traverse.
		self := cast[PyDecContextManagerObject](obj.O)
		s.visitStaticHeapType(obj, typ)
		s.visit(self.local)
		s.visit(self.global)
	default:
		gcReflectTraverse(s, obj, typ)
	}
}

// visitStaticHeapType visits the type of obj for the traversal of typ, a
// heap type in C and a static one here, whose tp_traverse visits it.
// gcTraverseObject has done so for the instance of a class derived from typ.
func (s *gcReferentScanner) visitStaticHeapType(obj Value, typ *TypeObject) {
	if Py_IS_TYPE(obj, typ) {
		s.visit(typeValue(typ))
	}
}

var (
	gcReflectObjectType = reflect.TypeOf(Object{})
	gcReflectValueType  = reflect.TypeOf(Value{})
	gcReflectRefType    = reflect.TypeOf(valueRef{})
)

// gcReflectFollow are the structs, other than those of Python objects, that
// reflectScan enters through a pointer: parts of one object, which hold
// nothing but its referents. Files that not every build has add theirs.
var gcReflectFollow = map[reflect.Type]bool{
	reflect.TypeOf(ElementObjectExtra{}): true,
	reflect.TypeOf(PyMemoTable{}):        true,
	reflect.TypeOf(Pdata{}):              true,
	reflect.TypeOf(mbErrorCallback{}):    true,
}

// gcPrivateFields are the fields of builtin objects that hold a list, a dict
// or a set which the object has made for itself and which no attribute gives
// to Python code: the functions of the object rely on the types and the
// number of the items. The scan visits the items. The buffer of a BytesIO,
// a bytes object that write() changes, is left out. Files that not every
// build has add theirs.
var gcPrivateFields = map[reflect.Type][]string{
	reflect.TypeOf(_abc_data{}):          {"_abc_registry", "_abc_cache", "_abc_negative_cache"},
	reflect.TypeOf(cycleobject{}):        {"saved"},
	reflect.TypeOf(FutureObj{}):          {"FutCallbacks", "FutAwaitedBy"},
	reflect.TypeOf(localobject{}):        {"localdicts", "thread_watchdogs", "kw"},
	reflect.TypeOf(methodcallerobject{}): {"kwds"},
	reflect.TypeOf(PatternObject{}):      {"groupindex"},
	reflect.TypeOf(PicklerObject{}):      {"fastMemo"},
	reflect.TypeOf(ReaderObj{}):          {"fields"},
	reflect.TypeOf(TreeBuilderObject{}):  {"data", "stack"},
	reflect.TypeOf(UnpicklerObject{}):    {"memoDict"},
}

// visitItems visits the items of v, a container of gcPrivateFields, or v
// itself when it is another object, such as the first of the items, which
// some of the fields hold without a list.
func (s *gcReferentScanner) visitItems(v Value) {
	switch {
	case v.IsNULL(), PyBytes_CheckExact(v):
	case PyList_CheckExact(v):
		for _, item := range asList(v).ObItem {
			s.visit(item)
		}
	case PyDict_CheckExact(v):
		d := asDict(v)
		for i := 0; i < int(d.maKeys.dkNentries); i++ {
			e := d.maKeys.slot(i)
			if e.meValue.IsNULL() {
				continue
			}
			if Py_IS_TYPE(e.meValue, &lru_list_elem_type) {
				link := lru_list_elem_CAST(e.meValue)
				s.visit(link.key)
				s.visit(link.result)
				continue
			}
			s.visit(d.maKeys.key(i))
			s.visit(e.meValue)
		}
	case PySet_CheckExact(v):
		pos := 0
		var entry *setentry
		for set_next(asSet(v), &pos, &entry) {
			s.visit(entry.key.value())
		}
	default:
		s.visit(v)
	}
}

// gcReflectTraverse scans obj, laid out as typ's layout, for the object
// references of its Go fields. See the file comment for the approximation.
func gcReflectTraverse(s *gcReferentScanner, obj Value, typ *TypeObject) {
	l := typ.layout
	if l == nil || l.goType == nil {
		return
	}
	v := reflect.NewAt(l.goType, unsafe.Pointer(obj.O))
	s.reflectScan(v.Elem())
	if owner, ok := v.Interface().(GCTreeOwner); ok {
		t := gcTreeScan{gcReferentScanner: s, pkg: l.goType.PkgPath(), seen: map[unsafe.Pointer]bool{}}
		// The type is a heap type, whose instances visit it.
		s.visit(typeValue(typ))
		for _, root := range owner.GCTree() {
			t.scan(reflect.ValueOf(root))
		}
	}
}

// GCTreeOwner is implemented by the pointer to the struct of an object of
// another package that owns Go structures with objects in them, such as the
// tree of the validators of a SchemaValidator: these objects are its
// referents. GCTree returns pointers to the structures.
//
// Only one object may own a structure. Another that shares it does not
// implement the interface, or gc.get_referents reports the objects twice for
// one reference.
//
// The tag `gc:"items"` of a field, which is a Value, says that it holds a list,
// a dict or a set of the structure's own, as gcPrivateFields does: the items
// are referents, not the container.
type GCTreeOwner interface {
	GCTree() []any
}

// gcTreeScan scans the structures of a GCTreeOwner. It enters pointers,
// interfaces and maps, but only to the structs of the package pkg: others,
// such as a ThreadState or a compiled regular expression, are not the owner's.
type gcTreeScan struct {
	*gcReferentScanner
	pkg string
	// seen are the structs that were entered: a tree can refer to itself.
	seen map[unsafe.Pointer]bool
}

func (s *gcTreeScan) scan(v reflect.Value) {
	if s.err != 0 || !v.IsValid() {
		return
	}
	t := v.Type()
	switch v.Kind() {
	case reflect.Struct:
		if t == gcReflectValueType || t == gcReflectRefType {
			s.visit(reflectedValue(v))
			return
		}
		for i := 0; i < v.NumField(); i++ {
			if t.Field(i).Tag.Get("gc") == "items" {
				s.visitItems(reflectedValue(v.Field(i)))
				continue
			}
			s.scan(v.Field(i))
		}
	case reflect.Interface:
		s.scan(v.Elem())
	case reflect.Pointer:
		if v.IsNil() {
			return
		}
		if obj, ok := pythonObjectPointer(t, v.UnsafePointer()); ok {
			s.visit(obj)
			return
		}
		if t.Elem().PkgPath() != s.pkg || s.seen[v.UnsafePointer()] {
			return
		}
		s.seen[v.UnsafePointer()] = true
		s.scan(v.Elem())
	case reflect.Slice, reflect.Array:
		switch t.Elem().Kind() {
		case reflect.Struct, reflect.Interface, reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
			for i := 0; i < v.Len(); i++ {
				s.scan(v.Index(i))
			}
		}
	case reflect.Map:
		for it := v.MapRange(); it.Next(); {
			s.scan(it.Key())
			s.scan(it.Value())
		}
	}
}

// isPythonObjectStruct reports whether t is the struct of a Python object:
// its first field is the Object header.
func isPythonObjectStruct(t reflect.Type) bool {
	return t.Kind() == reflect.Struct && t.NumField() != 0 && t.Field(0).Type == gcReflectObjectType
}

// pythonObjectPointer returns the Value of p, a pointer to the struct of a
// Python object.
func pythonObjectPointer(t reflect.Type, ptr unsafe.Pointer) (Value, bool) {
	if ptr == nil {
		return NULL, true
	}
	if t.Elem() == gcReflectObjectType || isPythonObjectStruct(t.Elem()) {
		return objectValue((*Object)(ptr)), true
	}
	return NULL, false
}

// reflectedValue returns the Value that v, a Value or a valueRef, is.
func reflectedValue(v reflect.Value) Value {
	if v.Type() == gcReflectRefType {
		return valueRef{(*Object)(v.Field(0).UnsafePointer())}.value()
	}
	of := v.FieldByName("O")
	var o *Object
	if !of.IsNil() {
		o = (*Object)(unsafe.Pointer(of.Pointer()))
	}
	return Value{N: v.FieldByName("N").Uint(), O: o}
}

// reflectScan scans v for Python object references.
func (s *gcReferentScanner) reflectScan(v reflect.Value) {
	if s.err != 0 || !v.IsValid() {
		return
	}
	t := v.Type()
	if t == gcReflectValueType || t == gcReflectRefType {
		s.visit(reflectedValue(v))
		return
	}

	switch v.Kind() {
	case reflect.Struct:
		if t == gcReflectObjectType {
			// The type in the object header is not a referent of the
			// traversal of a built-in object. Instances of heap types visit
			// their type explicitly in gcTraverseObject.
			return
		}
		private := gcPrivateFields[t]
		for i := 0; i < v.NumField(); i++ {
			field := t.Field(i)
			if i == 0 && field.Type == gcReflectObjectType {
				continue
			}
			if private != nil && slices.Contains(private, field.Name) {
				if f := v.Field(i); f.Kind() != reflect.Pointer {
					s.visitItems(reflectedValue(f))
				} else if !f.IsNil() {
					s.visitItems((*DictObject)(f.UnsafePointer()).value())
				}
				continue
			}
			s.reflectScan(v.Field(i))
		}
	case reflect.Pointer:
		if v.IsNil() {
			return
		}
		if obj, ok := pythonObjectPointer(t, v.UnsafePointer()); ok {
			s.visit(obj)
			return
		}
		if gcReflectFollow[t.Elem()] {
			s.reflectScan(v.Elem())
		}
	case reflect.Slice, reflect.Array:
		// The bytes of a buffer hold no object: they are not walked, and the
		// slice is not read, which a thread that has left the GIL (a TLS
		// write) may be about to change.
		switch t.Elem().Kind() {
		case reflect.Struct, reflect.Interface, reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
			for i := 0; i < v.Len(); i++ {
				s.reflectScan(v.Index(i))
			}
		}
	}
}
