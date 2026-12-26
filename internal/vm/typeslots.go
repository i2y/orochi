// Translates the slot machinery of Objects/typeobject.c of CPython 3.15.3:
// the slotdefs table, the slot_* functions that call special methods of
// classes, the wrap_* functions behind slot wrappers (int.__add__, ...),
// the buffer wrapper of PEP 688 (_PyBufferWrapper_Type), add_operators,
// update_slot and fixup_slot_dispatchers.

package vm

import (
	"slices"
	"unsafe"
)

// wrapperfunc is the function of a slot wrapper: it calls the slot
// function wrapped with self and the arguments.
type wrapperfunc func(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer) Value

// wrapperfuncKwds is a wrapperfunc that takes keyword arguments
// (PyWrapperFlag_KEYWORDS).
type wrapperfuncKwds func(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer, kwds *DictObject) Value

// PyWrapperFlag_KEYWORDS marks wrappers that take keyword arguments.
const PyWrapperFlag_KEYWORDS = 1

// wrapperbase is an entry of slotdefs: a special method name, the slot it
// fills, the slot_* function that calls the method, and the wrapper that
// calls the slot.
type wrapperbase struct {
	name string
	// offset is the offset of the slot (slotAt).
	offset uintptr
	// function is the slot_* function (a function value's pointer), or
	// nil.
	function   unsafe.Pointer
	wrapper    wrapperfunc
	wrapperKw  wrapperfuncKwds
	doc        string
	flags      int
	nameStrobj *StrObject
	// direct is what wrapSlotDirect does in place of wrapper.
	direct uint8
	// nameBit is the bit of name in a slotNameSet.
	nameBit uint8
}

// suiteSlots is added to the offset of a slot of TypeSlots, to tell it from
// the offsets in TypeObject.
const suiteSlots = 1 << 12

// slotAt returns the function in the slot at off of t, as a pointer (nil
// when the slot is empty).
func slotAt(t *TypeObject, off uintptr) unsafe.Pointer {
	if off >= suiteSlots {
		return suiteSlotAt(t, off)
	}
	return *(*unsafe.Pointer)(unsafe.Add(unsafe.Pointer(t), off))
}

// suiteSlotAt is slotAt for a slot of the suites.
func suiteSlotAt(t *TypeObject, off uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Add(unsafe.Pointer(t.TypeSlots), off-suiteSlots))
}

// setSlotAt stores the function value pointer f in the slot at off of t.
func setSlotAt(t *TypeObject, off uintptr, f unsafe.Pointer) {
	if off >= suiteSlots {
		if suiteSlotAt(t, off) != f {
			*(*unsafe.Pointer)(unsafe.Add(unsafe.Pointer(t.OwnSlots()), off-suiteSlots)) = f
		}
		return
	}
	*(*unsafe.Pointer)(unsafe.Add(unsafe.Pointer(t), off)) = f
}

// asFunc converts the function value pointer p to the function type F.
func asFunc[F any](p unsafe.Pointer) F { return *(*F)(unsafe.Pointer(&p)) }

// The offsets of the slots (slotAt).
const (
	offTpRepr        = unsafe.Offsetof(TypeObject{}.TpRepr)
	offTpHash        = unsafe.Offsetof(TypeObject{}.TpHash)
	offTpCall        = unsafe.Offsetof(TypeObject{}.TpCall)
	offTpStr         = unsafe.Offsetof(TypeObject{}.TpStr)
	offTpGetattro    = unsafe.Offsetof(TypeObject{}.TpGetattro)
	offTpSetattro    = unsafe.Offsetof(TypeObject{}.TpSetattro)
	offTpRichcompare = unsafe.Offsetof(TypeObject{}.TpRichcompare)
	offTpIter        = unsafe.Offsetof(TypeObject{}.TpIter)
	offTpIternext    = unsafe.Offsetof(TypeObject{}.TpIternext)
	offTpDescrGet    = unsafe.Offsetof(TypeObject{}.TpDescrGet)
	offTpDescrSet    = unsafe.Offsetof(TypeObject{}.TpDescrSet)
	offTpInit        = unsafe.Offsetof(TypeObject{}.TpInit)
	offTpNew         = unsafe.Offsetof(TypeObject{}.TpNew)
	offTpFinalize    = unsafe.Offsetof(TypeObject{}.TpFinalize)

	offAmAwait = suiteSlots + unsafe.Offsetof(TypeSlots{}.AmAwait)
	offAmAiter = suiteSlots + unsafe.Offsetof(TypeSlots{}.AmAiter)
	offAmAnext = suiteSlots + unsafe.Offsetof(TypeSlots{}.AmAnext)
	offAmSend  = suiteSlots + unsafe.Offsetof(TypeSlots{}.AmSend)

	offNbAdd                   = suiteSlots + unsafe.Offsetof(TypeSlots{}.NbAdd)
	offNbSubtract              = suiteSlots + unsafe.Offsetof(TypeSlots{}.NbSubtract)
	offNbMultiply              = suiteSlots + unsafe.Offsetof(TypeSlots{}.NbMultiply)
	offNbRemainder             = suiteSlots + unsafe.Offsetof(TypeSlots{}.NbRemainder)
	offNbDivmod                = suiteSlots + unsafe.Offsetof(TypeSlots{}.NbDivmod)
	offNbPower                 = suiteSlots + unsafe.Offsetof(TypeSlots{}.NbPower)
	offNbNegative              = suiteSlots + unsafe.Offsetof(TypeSlots{}.NbNegative)
	offNbPositive              = suiteSlots + unsafe.Offsetof(TypeSlots{}.NbPositive)
	offNbAbsolute              = suiteSlots + unsafe.Offsetof(TypeSlots{}.NbAbsolute)
	offNbBool                  = suiteSlots + unsafe.Offsetof(TypeSlots{}.NbBool)
	offNbInvert                = suiteSlots + unsafe.Offsetof(TypeSlots{}.NbInvert)
	offNbLshift                = suiteSlots + unsafe.Offsetof(TypeSlots{}.NbLshift)
	offNbRshift                = suiteSlots + unsafe.Offsetof(TypeSlots{}.NbRshift)
	offNbAnd                   = suiteSlots + unsafe.Offsetof(TypeSlots{}.NbAnd)
	offNbXor                   = suiteSlots + unsafe.Offsetof(TypeSlots{}.NbXor)
	offNbOr                    = suiteSlots + unsafe.Offsetof(TypeSlots{}.NbOr)
	offNbInt                   = suiteSlots + unsafe.Offsetof(TypeSlots{}.NbInt)
	offNbFloat                 = suiteSlots + unsafe.Offsetof(TypeSlots{}.NbFloat)
	offNbInplaceAdd            = suiteSlots + unsafe.Offsetof(TypeSlots{}.NbInplaceAdd)
	offNbInplaceSubtract       = suiteSlots + unsafe.Offsetof(TypeSlots{}.NbInplaceSubtract)
	offNbInplaceMultiply       = suiteSlots + unsafe.Offsetof(TypeSlots{}.NbInplaceMultiply)
	offNbInplaceRemainder      = suiteSlots + unsafe.Offsetof(TypeSlots{}.NbInplaceRemainder)
	offNbInplacePower          = suiteSlots + unsafe.Offsetof(TypeSlots{}.NbInplacePower)
	offNbInplaceLshift         = suiteSlots + unsafe.Offsetof(TypeSlots{}.NbInplaceLshift)
	offNbInplaceRshift         = suiteSlots + unsafe.Offsetof(TypeSlots{}.NbInplaceRshift)
	offNbInplaceAnd            = suiteSlots + unsafe.Offsetof(TypeSlots{}.NbInplaceAnd)
	offNbInplaceXor            = suiteSlots + unsafe.Offsetof(TypeSlots{}.NbInplaceXor)
	offNbInplaceOr             = suiteSlots + unsafe.Offsetof(TypeSlots{}.NbInplaceOr)
	offNbFloorDivide           = suiteSlots + unsafe.Offsetof(TypeSlots{}.NbFloorDivide)
	offNbTrueDivide            = suiteSlots + unsafe.Offsetof(TypeSlots{}.NbTrueDivide)
	offNbInplaceFloorDivide    = suiteSlots + unsafe.Offsetof(TypeSlots{}.NbInplaceFloorDivide)
	offNbInplaceTrueDivide     = suiteSlots + unsafe.Offsetof(TypeSlots{}.NbInplaceTrueDivide)
	offNbIndex                 = suiteSlots + unsafe.Offsetof(TypeSlots{}.NbIndex)
	offNbMatrixMultiply        = suiteSlots + unsafe.Offsetof(TypeSlots{}.NbMatrixMultiply)
	offNbInplaceMatrixMultiply = suiteSlots + unsafe.Offsetof(TypeSlots{}.NbInplaceMatrixMultiply)

	offMpLength       = suiteSlots + unsafe.Offsetof(TypeSlots{}.MpLength)
	offMpSubscript    = suiteSlots + unsafe.Offsetof(TypeSlots{}.MpSubscript)
	offMpAssSubscript = suiteSlots + unsafe.Offsetof(TypeSlots{}.MpAssSubscript)

	offSqLength        = suiteSlots + unsafe.Offsetof(TypeSlots{}.SqLength)
	offSqConcat        = suiteSlots + unsafe.Offsetof(TypeSlots{}.SqConcat)
	offSqRepeat        = suiteSlots + unsafe.Offsetof(TypeSlots{}.SqRepeat)
	offSqItem          = suiteSlots + unsafe.Offsetof(TypeSlots{}.SqItem)
	offSqAssItem       = suiteSlots + unsafe.Offsetof(TypeSlots{}.SqAssItem)
	offSqContains      = suiteSlots + unsafe.Offsetof(TypeSlots{}.SqContains)
	offSqInplaceConcat = suiteSlots + unsafe.Offsetof(TypeSlots{}.SqInplaceConcat)
	offSqInplaceRepeat = suiteSlots + unsafe.Offsetof(TypeSlots{}.SqInplaceRepeat)
)

// check_num_args checks that args has n items.
func check_num_args(ts *ThreadState, args *TupleObject, n int) bool {
	if n == len(args.ObItem) {
		return true
	}
	s := "s"
	if n == 1 {
		s = ""
	}
	PyErr_Format(ts, PyExc_TypeError, "expected %d argument%s, got %zd", n, s, len(args.ObItem))
	return false
}

// check_pow_args returns the number of arguments of __pow__ (1 or 2), or
// -1.
func check_pow_args(ts *ThreadState, args *TupleObject) int {
	size := len(args.ObItem)
	if size >= 1 && size <= 2 {
		return size
	}
	PyErr_Format(ts, PyExc_TypeError, "expected %d or %d arguments, got %zd", 1, 2, size)
	return -1
}

// Generic wrappers for overloadable 'operators' such as __getitem__.

// The wrappers that wrapSlotDirect stands for (wrapperbase.direct).
const (
	directNone = iota
	directUnary
	directBinary
	directContains
	directGetattr
	directSetitem
	directSetattr
	directDescrGet
	directCompare // directCompare + op
)

// directKind returns the kind of wrapper for wrapSlotDirect.
func directKind(wrapper wrapperfunc) uint8 {
	for _, w := range []struct {
		wrapper wrapperfunc
		kind    uint8
	}{
		{wrap_unaryfunc, directUnary}, {wrap_binaryfunc, directBinary}, {wrap_binaryfunc_l, directBinary},
		{wrap_objobjproc, directContains}, {wrap_getattro, directGetattr}, {wrap_objobjargproc, directSetitem},
		{wrap_setattr, directSetattr}, {wrap_descr_get, directDescrGet}, {richcmp_lt, directCompare + Py_LT}, {richcmp_le, directCompare + Py_LE},
		{richcmp_eq, directCompare + Py_EQ}, {richcmp_ne, directCompare + Py_NE}, {richcmp_gt, directCompare + Py_GT},
		{richcmp_ge, directCompare + Py_GE},
	} {
		if isFunc(wrapper, w.wrapper) {
			return w.kind
		}
	}
	return directNone
}

// wrapSlotDirect calls the slot wrapped as the wrapper of base does, without a
// tuple of args. It reports false, and does nothing, for another wrapper and
// another number of arguments.
func wrapSlotDirect(ts *ThreadState, base *wrapperbase, self Value, args []Value, wrapped unsafe.Pointer) (Value, bool) {
	kind := base.direct
	switch len(args) {
	case 0:
		if kind == directUnary {
			return asFunc[unaryfunc](wrapped)(ts, self), true
		}
	case 1:
		switch {
		case kind == directBinary:
			return asFunc[binaryfunc](wrapped)(ts, self, args[0]), true
		case kind == directContains:
			return wrap_objobjproc_args(ts, self, args[0], wrapped), true
		case kind == directGetattr && PyUnicode_Check(args[0]):
			return asFunc[getattrofunc](wrapped)(ts, self, asStr(args[0])), true
		case kind == directDescrGet:
			return wrap_descr_get_args(ts, self, args[0], NULL, wrapped), true
		case kind >= directCompare:
			return asFunc[richcmpfunc](wrapped)(ts, self, args[0], int(kind-directCompare)), true
		}
	case 2:
		switch {
		case kind == directSetitem:
			return wrap_objobjargproc_args(ts, self, args[0], args[1], wrapped), true
		case kind == directDescrGet:
			return wrap_descr_get_args(ts, self, args[0], args[1], wrapped), true
		case kind == directSetattr && PyUnicode_Check(args[0]):
			fn := asFunc[setattrofunc](wrapped)
			if !hackcheck(ts, self, fn, "__setattr__") || fn(ts, self, asStr(args[0]), args[1]) < 0 {
				return NULL, true
			}
			return Py_None, true
		}
	}
	return NULL, false
}

func wrap_lenfunc(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer) Value {
	if !check_num_args(ts, args, 0) {
		return NULL
	}
	res := asFunc[lenfunc](wrapped)(ts, self)
	if res == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return MakeInt(int64(res))
}

func wrap_inquirypred(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer) Value {
	if !check_num_args(ts, args, 0) {
		return NULL
	}
	res := asFunc[inquiry](wrapped)(ts, self)
	if res == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyBool_FromLong(res != 0)
}

func wrap_binaryfunc(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer) Value {
	if !check_num_args(ts, args, 1) {
		return NULL
	}
	return asFunc[binaryfunc](wrapped)(ts, self, args.ObItem[0])
}

func wrap_binaryfunc_l(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer) Value {
	if !check_num_args(ts, args, 1) {
		return NULL
	}
	return asFunc[binaryfunc](wrapped)(ts, self, args.ObItem[0])
}

func wrap_binaryfunc_r(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer) Value {
	if !check_num_args(ts, args, 1) {
		return NULL
	}
	return asFunc[binaryfunc](wrapped)(ts, args.ObItem[0], self)
}

// wrap_ternaryfunc only works for __pow__().
func wrap_ternaryfunc(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer) Value {
	size := check_pow_args(ts, args)
	if size == -1 {
		return NULL
	}
	third := Py_None
	if size == 2 {
		third = args.ObItem[1]
	}
	return asFunc[ternaryfunc](wrapped)(ts, self, args.ObItem[0], third)
}

// wrap_ternaryfunc_r only works for __rpow__().
func wrap_ternaryfunc_r(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer) Value {
	size := check_pow_args(ts, args)
	if size == -1 {
		return NULL
	}
	third := Py_None
	if size == 2 {
		third = args.ObItem[1]
	}
	return asFunc[ternaryfunc](wrapped)(ts, args.ObItem[0], self, third)
}

func wrap_unaryfunc(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer) Value {
	if !check_num_args(ts, args, 0) {
		return NULL
	}
	return asFunc[unaryfunc](wrapped)(ts, self)
}

func wrap_indexargfunc(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer) Value {
	if !check_num_args(ts, args, 1) {
		return NULL
	}
	i := PyNumber_AsSsize_t(ts, args.ObItem[0], PyExc_OverflowError)
	if i == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return asFunc[ssizeargfunc](wrapped)(ts, self, i)
}

// getindex converts arg to an index of the sequence self, adding its
// length to a negative index.
func getindex(ts *ThreadState, self, arg Value) int {
	i := PyNumber_AsSsize_t(ts, arg, PyExc_OverflowError)
	if i == -1 && PyErr_Occurred(ts) != nil {
		return -1
	}
	if i < 0 {
		if sqLength := Py_TYPE(self).SqLength; sqLength != nil {
			n := sqLength(ts, self)
			if n < 0 {
				return -1
			}
			i += n
		}
	}
	return i
}

func wrap_sq_item(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer) Value {
	if len(args.ObItem) == 1 {
		i := getindex(ts, self, args.ObItem[0])
		if i == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		return asFunc[ssizeargfunc](wrapped)(ts, self, i)
	}
	check_num_args(ts, args, 1)
	return NULL
}

func wrap_sq_setitem(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer) Value {
	var arg, value Value
	if !PyArg_UnpackTuple(ts, args, "__setitem__", 2, 2, &arg, &value) {
		return NULL
	}
	i := getindex(ts, self, arg)
	if i == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	res := asFunc[ssizeobjargproc](wrapped)(ts, self, i, value)
	if res == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return Py_None
}

func wrap_sq_delitem(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer) Value {
	if !check_num_args(ts, args, 1) {
		return NULL
	}
	i := getindex(ts, self, args.ObItem[0])
	if i == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	res := asFunc[ssizeobjargproc](wrapped)(ts, self, i, NULL)
	if res == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return Py_None
}

// wrap_objobjproc wraps an objobjproc (XXX objobjproc is a misnomer;
// should be objargpred).
func wrap_objobjproc(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer) Value {
	if !check_num_args(ts, args, 1) {
		return NULL
	}
	return wrap_objobjproc_args(ts, self, args.ObItem[0], wrapped)
}

func wrap_objobjproc_args(ts *ThreadState, self, value Value, wrapped unsafe.Pointer) Value {
	res := asFunc[objobjproc](wrapped)(ts, self, value)
	if res == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyBool_FromLong(res != 0)
}

func wrap_objobjargproc(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer) Value {
	var key, value Value
	if !PyArg_UnpackTuple(ts, args, "__setitem__", 2, 2, &key, &value) {
		return NULL
	}
	return wrap_objobjargproc_args(ts, self, key, value, wrapped)
}

func wrap_objobjargproc_args(ts *ThreadState, self, key, value Value, wrapped unsafe.Pointer) Value {
	res := asFunc[objobjargproc](wrapped)(ts, self, key, value)
	if res == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return Py_None
}

func wrap_delitem(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer) Value {
	if !check_num_args(ts, args, 1) {
		return NULL
	}
	res := asFunc[objobjargproc](wrapped)(ts, self, args.ObItem[0], NULL)
	if res == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return Py_None
}

// hackcheck checks for object.__setattr__ or __delattr__ applied to a
// type, which must not jump over intermediate C-level overrides. This is
// called the Carlo Verre hack after its discoverer.
func hackcheck(ts *ThreadState, self Value, fn setattrofunc, what string) bool {
	if !PyType_Check(self) {
		return true
	}
	t := Py_TYPE(self)
	mro := t.TpMro
	if mro == nil {
		// Probably ok not to check the call in this case.
		return true
	}
	// Find the (base) type that defined the type's slot function.
	definingType := t
	for i := len(mro.ObItem) - 1; i >= 0; i-- {
		base := asType(mro.ObItem[i])
		if isFunc(base.TpSetattro, slot_tp_setattro) {
			// Ignore Python classes: they never define their own C-level
			// setattro.
		} else if isFunc(base.TpSetattro, t.TpSetattro) {
			definingType = base
			break
		}
	}
	// Reject calls that jump over intermediate C-level overrides.
	for base := definingType; base != nil; base = base.TpBase {
		if isFunc(base.TpSetattro, fn) {
			// 'func' is the right slot function to call.
			break
		} else if !isFunc(base.TpSetattro, slot_tp_setattro) {
			// 'base' is not a Python class and overrides 'func'. Its
			// tp_setattro should be called instead.
			PyErr_Format(ts, PyExc_TypeError, "can't apply this %s to %s object", what, t.TpName)
			return false
		}
	}
	return true
}

// attrNameError raises the TypeError of PyObject_SetAttr for a name that
// is not a str, for the slots that the wrappers call, which take a str.
func attrNameError(ts *ThreadState, name Value) Value {
	return PyErr_Format(ts, PyExc_TypeError, "attribute name must be string, not '%.200s'", Py_TYPE(name).TpName)
}

// setattrNameError is attrNameError for the name of an attribute to set or
// delete. orochi: tp_setattro takes the name as a *StrObject, so the refusal
// of an immutable type, which type_setattro raises before it looks at the
// name, is here for a name that is not a str.
func setattrNameError(ts *ThreadState, self, name Value) Value {
	if PyType_Check(self) && asType(self).TpFlags&Py_TPFLAGS_IMMUTABLETYPE != 0 {
		return PyErr_Format(ts, PyExc_TypeError, "cannot set %R attribute of immutable type '%s'", name, asType(self).TpName)
	}
	return attrNameError(ts, name)
}

func wrap_setattr(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer) Value {
	var name, value Value
	if !PyArg_UnpackTuple(ts, args, "__setattr__", 2, 2, &name, &value) {
		return NULL
	}
	fn := asFunc[setattrofunc](wrapped)
	if !hackcheck(ts, self, fn, "__setattr__") {
		return NULL
	}
	if !PyUnicode_Check(name) {
		if isFunc(fn, setattrofunc(local_setattro)) {
			local_setattro_name(ts, self, name)
		} else {
			setattrNameError(ts, self, name)
		}
		return NULL
	}
	if fn(ts, self, asStr(name), value) < 0 {
		return NULL
	}
	return Py_None
}

func wrap_delattr(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer) Value {
	if !check_num_args(ts, args, 1) {
		return NULL
	}
	fn := asFunc[setattrofunc](wrapped)
	if !hackcheck(ts, self, fn, "__delattr__") {
		return NULL
	}
	name := args.ObItem[0]
	if !PyUnicode_Check(name) {
		if isFunc(fn, setattrofunc(local_setattro)) {
			local_setattro_name(ts, self, name)
		} else {
			setattrNameError(ts, self, name)
		}
		return NULL
	}
	if fn(ts, self, asStr(name), NULL) < 0 {
		return NULL
	}
	return Py_None
}

// wrap_getattro is the wrapper of tp_getattro (CPython's wrap_binaryfunc
// over a getattrofunc).
func wrap_getattro(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer) Value {
	if !check_num_args(ts, args, 1) {
		return NULL
	}
	name := args.ObItem[0]
	fn := asFunc[getattrofunc](wrapped)
	if !PyUnicode_Check(name) {
		if isFunc(fn, getattrofunc(local_getattro)) {
			return local_getattro_name(ts, self, name)
		}
		return attrNameError(ts, name)
	}
	return fn(ts, self, asStr(name))
}

func wrap_hashfunc(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer) Value {
	if !check_num_args(ts, args, 0) {
		return NULL
	}
	res := asFunc[hashfunc](wrapped)(ts, self)
	if res == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return MakeInt(res)
}

// wrap_call calls the tp_call wrapped.
func wrap_call(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer, kwds *DictObject) Value {
	fn := asFunc[vectorcallfunc](wrapped)
	if kwds == nil || PyDict_GET_SIZE(kwds) == 0 {
		return fn(ts, self, args.ObItem, nil)
	}
	stack, kwnames := _PyStack_UnpackDict(ts, args.ObItem, kwds)
	if kwnames == nil {
		return NULL
	}
	return fn(ts, self, stack, kwnames)
}

func wrap_del(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer) Value {
	if !check_num_args(ts, args, 0) {
		return NULL
	}
	asFunc[destructor](wrapped)(ts, self)
	return Py_None
}

func wrap_richcmpfunc(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer, op int) Value {
	if !check_num_args(ts, args, 1) {
		return NULL
	}
	return asFunc[richcmpfunc](wrapped)(ts, self, args.ObItem[0], op)
}

func richcmp_lt(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer) Value {
	return wrap_richcmpfunc(ts, self, args, wrapped, Py_LT)
}
func richcmp_le(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer) Value {
	return wrap_richcmpfunc(ts, self, args, wrapped, Py_LE)
}
func richcmp_eq(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer) Value {
	return wrap_richcmpfunc(ts, self, args, wrapped, Py_EQ)
}
func richcmp_ne(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer) Value {
	return wrap_richcmpfunc(ts, self, args, wrapped, Py_NE)
}
func richcmp_gt(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer) Value {
	return wrap_richcmpfunc(ts, self, args, wrapped, Py_GT)
}
func richcmp_ge(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer) Value {
	return wrap_richcmpfunc(ts, self, args, wrapped, Py_GE)
}

func wrap_next(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer) Value {
	if !check_num_args(ts, args, 0) {
		return NULL
	}
	res := asFunc[iternextfunc](wrapped)(ts, self)
	if res.IsNULL() && PyErr_Occurred(ts) == nil {
		PyErr_SetNone(ts, PyExc_StopIteration)
	}
	return res
}

func wrap_descr_get(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer) Value {
	var obj, typ Value
	if !PyArg_UnpackTuple(ts, args, "__get__", 1, 2, &obj, &typ) {
		return NULL
	}
	return wrap_descr_get_args(ts, self, obj, typ, wrapped)
}

// wrap_descr_get_args is wrap_descr_get for the arguments obj and typ, which is
// NULL when it is not given.
func wrap_descr_get_args(ts *ThreadState, self, obj, typ Value, wrapped unsafe.Pointer) Value {
	if Is(obj, Py_None) {
		obj = NULL
	}
	if Is(typ, Py_None) {
		typ = NULL
	}
	if typ.IsNULL() && obj.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError, "__get__(None, None) is invalid")
		return NULL
	}
	return asFunc[descrgetfunc](wrapped)(ts, self, obj, typ)
}

func wrap_descr_set(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer) Value {
	var obj, value Value
	if !PyArg_UnpackTuple(ts, args, "__set__", 2, 2, &obj, &value) {
		return NULL
	}
	if asFunc[descrsetfunc](wrapped)(ts, self, obj, value) < 0 {
		return NULL
	}
	return Py_None
}

func wrap_descr_delete(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer) Value {
	if !check_num_args(ts, args, 1) {
		return NULL
	}
	if asFunc[descrsetfunc](wrapped)(ts, self, args.ObItem[0], NULL) < 0 {
		return NULL
	}
	return Py_None
}

func wrap_buffer(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer) Value {
	var arg Value

	if !PyArg_UnpackTuple(ts, args, "__buffer__", 1, 1, &arg) {
		return NULL
	}
	flags := PyNumber_AsSsize_t(ts, arg, PyExc_OverflowError)
	if flags == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if flags > INT_MAX || flags < INT_MIN {
		PyErr_SetString(ts, PyExc_OverflowError,
			"buffer flags out of range")
		return NULL
	}

	return _PyMemoryView_FromBufferProc(ts, self, flags,
		asFunc[getbufferproc](wrapped))
}

func wrap_releasebuffer(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer) Value {
	var arg Value
	if !PyArg_UnpackTuple(ts, args, "__release_buffer__", 1, 1, &arg) {
		return NULL
	}
	if !PyMemoryView_Check(arg) {
		PyErr_SetString(ts, PyExc_TypeError,
			"expected a memoryview object")
		return NULL
	}
	mview := _PyMemoryView_CAST(arg)
	if mview.view.Obj.IsNULL() {
		// Already released, ignore
		return Py_None
	}
	if !Is(mview.view.Obj, self) {
		PyErr_SetString(ts, PyExc_ValueError,
			"memoryview's buffer is not this object")
		return NULL
	}
	if mview.flags&_Py_MEMORYVIEW_RELEASED != 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"memoryview's buffer has already been released")
		return NULL
	}
	res := PyObject_CallMethodNoArgs(ts, arg, _Py_ID.release.value())
	if res.IsNULL() {
		return NULL
	}
	return Py_None
}

func wrap_init(ts *ThreadState, self Value, args *TupleObject, wrapped unsafe.Pointer, kwds *DictObject) Value {
	if asFunc[initproc](wrapped)(ts, self, args, kwds) < 0 {
		return NULL
	}
	return Py_None
}

// Slot functions that call the corresponding __foo__ method of a class.

// slot0 calls the method dunder of self with no arguments (SLOT0).
func slot0(ts *ThreadState, self Value, dunder *StrObject) Value {
	return vectorcall_method(ts, dunder, []Value{self})
}

// slot1 calls the method dunder of self with arg1 (SLOT1).
func slot1(ts *ThreadState, self, arg1 Value, dunder *StrObject) Value {
	return vectorcall_method(ts, dunder, []Value{self, arg1})
}

// method_is_overloaded reports whether right.__class__ (a nontrivial
// subclass of left.__class__) overloads the method name.
func method_is_overloaded(ts *ThreadState, left, right Value, name *StrObject) int {
	var a, b Value
	if PyObject_GetOptionalAttr(ts, typeValue(Py_TYPE(right)), name.value(), &b) < 0 {
		return -1
	}
	if b.IsNULL() {
		// If right doesn't have it, it's not overloaded
		return 0
	}
	if PyObject_GetOptionalAttr(ts, typeValue(Py_TYPE(left)), name.value(), &a) < 0 {
		return -1
	}
	if a.IsNULL() {
		// If right has it but left doesn't, it's overloaded
		return 1
	}
	return PyObject_RichCompareBool(ts, a, b, Py_NE)
}

// slot1binfull is the body of the slot functions of binary operators
// (SLOT1BINFULL): self's dunder, and other's rdunder when other's type
// uses the same slot function testfunc.
func slot1binfull(ts *ThreadState, self, other Value, slot uintptr, testfunc unsafe.Pointer, dunder, rdunder *StrObject) Value {
	doOther := !Py_IS_TYPE(self, Py_TYPE(other)) && suiteSlotAt(Py_TYPE(other), slot) == testfunc
	if suiteSlotAt(Py_TYPE(self), slot) == testfunc {
		if doOther && PyType_IsSubtype(Py_TYPE(other), Py_TYPE(self)) {
			ok := method_is_overloaded(ts, self, other, rdunder)
			if ok < 0 {
				return NULL
			}
			if ok != 0 {
				r := vectorcall_maybe(ts, rdunder, []Value{other, self})
				if !Is(r, Py_NotImplemented) {
					return r
				}
				doOther = false
			}
		}
		r := Py_NotImplemented
		if !aotOperatorDone(ts, self) {
			r = vectorcall_maybe(ts, dunder, []Value{self, other})
		}
		if !Is(r, Py_NotImplemented) || Py_IS_TYPE(other, Py_TYPE(self)) {
			return r
		}
	}
	if doOther && !aotOperatorDone(ts, other) {
		return vectorcall_maybe(ts, rdunder, []Value{other, self})
	}
	return Py_NotImplemented
}

// len_result_as_ssize_t converts the result of a __len__ call to a
// Py_ssize_t, checking it as len() does (CPython's len_result_as_ssize_t).
func len_result_as_ssize_t(ts *ThreadState, res Value) int {
	res = _PyNumber_Index(ts, res)
	if res.IsNULL() {
		return -1
	}
	if _PyLong_IsNegative(res) {
		PyErr_SetString(ts, PyExc_ValueError, "__len__() should return >= 0")
		return -1
	}
	return PyNumber_AsSsize_t(ts, res, PyExc_OverflowError)
}

func slot_sq_length(ts *ThreadState, self Value) int {
	res := vectorcall_method(ts, _Py_ID.__len__, []Value{self})
	if res.IsNULL() {
		return -1
	}
	return len_result_as_ssize_t(ts, res)
}

func slot_sq_item(ts *ThreadState, self Value, i int) Value {
	return vectorcall_method(ts, _Py_ID.__getitem__, []Value{self, MakeInt(int64(i))})
}

func slot_sq_ass_item(ts *ThreadState, self Value, index int, value Value) int {
	indexObj := MakeInt(int64(index))
	var res Value
	if value.IsNULL() {
		res = vectorcall_method(ts, _Py_ID.__delitem__, []Value{self, indexObj})
	} else {
		res = vectorcall_method(ts, _Py_ID.__setitem__, []Value{self, indexObj, value})
	}
	if res.IsNULL() {
		return -1
	}
	return 0
}

func slot_sq_contains(ts *ThreadState, self, value Value) int {
	attrIsNone := false
	res := maybe_call_special_one_arg(ts, self, _Py_ID.__contains__, value, &attrIsNone)
	if attrIsNone {
		PyErr_Format(ts, PyExc_TypeError, "'%.200s' object is not a container", Py_TYPE(self).TpName)
		return -1
	} else if res.IsNULL() && PyErr_Occurred(ts) != nil {
		return -1
	} else if res.IsNULL() {
		return _PySequence_IterSearch(ts, self, value, PY_ITERSEARCH_CONTAINS)
	}
	return PyObject_IsTrue(ts, res)
}

func slot_mp_length(ts *ThreadState, self Value) int { return slot_sq_length(ts, self) }

func slot_mp_subscript(ts *ThreadState, self, arg1 Value) Value {
	return slot1(ts, self, arg1, _Py_ID.__getitem__)
}

func slot_mp_ass_subscript(ts *ThreadState, self, key, value Value) int {
	var res Value
	if value.IsNULL() {
		res = vectorcall_method(ts, _Py_ID.__delitem__, []Value{self, key})
	} else {
		res = vectorcall_method(ts, _Py_ID.__setitem__, []Value{self, key, value})
	}
	if res.IsNULL() {
		return -1
	}
	return 0
}

func slot_nb_add(ts *ThreadState, self, other Value) Value {
	return slot1binfull(ts, self, other, offNbAdd, funcPtr(slot_nb_add), _Py_ID.__add__, _Py_ID.__radd__)
}
func slot_nb_subtract(ts *ThreadState, self, other Value) Value {
	return slot1binfull(ts, self, other, offNbSubtract, funcPtr(slot_nb_subtract), _Py_ID.__sub__, _Py_ID.__rsub__)
}
func slot_nb_multiply(ts *ThreadState, self, other Value) Value {
	return slot1binfull(ts, self, other, offNbMultiply, funcPtr(slot_nb_multiply), _Py_ID.__mul__, _Py_ID.__rmul__)
}
func slot_nb_matrix_multiply(ts *ThreadState, self, other Value) Value {
	return slot1binfull(ts, self, other, offNbMatrixMultiply, funcPtr(slot_nb_matrix_multiply), _Py_ID.__matmul__, _Py_ID.__rmatmul__)
}
func slot_nb_remainder(ts *ThreadState, self, other Value) Value {
	return slot1binfull(ts, self, other, offNbRemainder, funcPtr(slot_nb_remainder), _Py_ID.__mod__, _Py_ID.__rmod__)
}
func slot_nb_divmod(ts *ThreadState, self, other Value) Value {
	return slot1binfull(ts, self, other, offNbDivmod, funcPtr(slot_nb_divmod), _Py_ID.__divmod__, _Py_ID.__rdivmod__)
}
func slot_nb_power_binary(ts *ThreadState, self, other Value) Value {
	return slot1binfull(ts, self, other, offNbPower, funcPtr(slot_nb_power), _Py_ID.__pow__, _Py_ID.__rpow__)
}

// slot_nb_power is a copy of SLOT1BINFULL, but for three arguments.
func slot_nb_power(ts *ThreadState, self, other, modulus Value) Value {
	if Is(modulus, Py_None) {
		return slot_nb_power_binary(ts, self, other)
	}
	testfunc := funcPtr(slot_nb_power)
	doOther := !Py_IS_TYPE(self, Py_TYPE(other)) && slotAt(Py_TYPE(other), offNbPower) == testfunc
	if slotAt(Py_TYPE(self), offNbPower) == testfunc {
		if doOther && PyType_IsSubtype(Py_TYPE(other), Py_TYPE(self)) {
			ok := method_is_overloaded(ts, self, other, _Py_ID.__rpow__)
			if ok < 0 {
				return NULL
			}
			if ok != 0 {
				r := vectorcall_maybe(ts, _Py_ID.__rpow__, []Value{other, self, modulus})
				if !Is(r, Py_NotImplemented) {
					return r
				}
				doOther = false
			}
		}
		r := vectorcall_maybe(ts, _Py_ID.__pow__, []Value{self, other, modulus})
		if !Is(r, Py_NotImplemented) || Py_IS_TYPE(other, Py_TYPE(self)) {
			return r
		}
	}
	if doOther {
		return vectorcall_maybe(ts, _Py_ID.__rpow__, []Value{other, self, modulus})
	}
	return Py_NotImplemented
}

func slot_nb_negative(ts *ThreadState, self Value) Value { return slot0(ts, self, _Py_ID.__neg__) }
func slot_nb_positive(ts *ThreadState, self Value) Value { return slot0(ts, self, _Py_ID.__pos__) }
func slot_nb_absolute(ts *ThreadState, self Value) Value { return slot0(ts, self, _Py_ID.__abs__) }

func slot_nb_bool(ts *ThreadState, self Value) int {
	attrIsNone := false
	value := maybe_call_special_no_args(ts, self, _Py_ID.__bool__, &attrIsNone)
	if attrIsNone {
		PyErr_Format(ts, PyExc_TypeError, "'%.200s' cannot be interpreted as a boolean", Py_TYPE(self).TpName)
		return -1
	} else if value.IsNULL() && PyErr_Occurred(ts) == nil {
		value = _PyObject_MaybeCallSpecialNoArgs(ts, self, _Py_ID.__len__)
		if value.IsNULL() {
			if PyErr_Occurred(ts) != nil {
				return -1
			}
			return 1
		}
		len := len_result_as_ssize_t(ts, value)
		if len < 0 {
			return -1
		}
		if len > 0 {
			return 1
		}
		return 0
	}
	if value.IsNULL() {
		return -1
	}
	if PyBool_Check(value) {
		return PyObject_IsTrue(ts, value)
	}
	PyErr_Format(ts, PyExc_TypeError, "%T.__bool__() must return a bool, not %T", self, value)
	return -1
}

func slot_nb_index(ts *ThreadState, self Value) Value  { return slot0(ts, self, _Py_ID.__index__) }
func slot_nb_invert(ts *ThreadState, self Value) Value { return slot0(ts, self, _Py_ID.__invert__) }

func slot_nb_lshift(ts *ThreadState, self, other Value) Value {
	return slot1binfull(ts, self, other, offNbLshift, funcPtr(slot_nb_lshift), _Py_ID.__lshift__, _Py_ID.__rlshift__)
}
func slot_nb_rshift(ts *ThreadState, self, other Value) Value {
	return slot1binfull(ts, self, other, offNbRshift, funcPtr(slot_nb_rshift), _Py_ID.__rshift__, _Py_ID.__rrshift__)
}
func slot_nb_and(ts *ThreadState, self, other Value) Value {
	return slot1binfull(ts, self, other, offNbAnd, funcPtr(slot_nb_and), _Py_ID.__and__, _Py_ID.__rand__)
}
func slot_nb_xor(ts *ThreadState, self, other Value) Value {
	return slot1binfull(ts, self, other, offNbXor, funcPtr(slot_nb_xor), _Py_ID.__xor__, _Py_ID.__rxor__)
}
func slot_nb_or(ts *ThreadState, self, other Value) Value {
	return slot1binfull(ts, self, other, offNbOr, funcPtr(slot_nb_or), _Py_ID.__or__, _Py_ID.__ror__)
}

func slot_nb_int(ts *ThreadState, self Value) Value   { return slot0(ts, self, _Py_ID.__int__) }
func slot_nb_float(ts *ThreadState, self Value) Value { return slot0(ts, self, _Py_ID.__float__) }

func slot_nb_inplace_add(ts *ThreadState, self, arg1 Value) Value {
	return slot1(ts, self, arg1, _Py_ID.__iadd__)
}
func slot_nb_inplace_subtract(ts *ThreadState, self, arg1 Value) Value {
	return slot1(ts, self, arg1, _Py_ID.__isub__)
}
func slot_nb_inplace_multiply(ts *ThreadState, self, arg1 Value) Value {
	return slot1(ts, self, arg1, _Py_ID.__imul__)
}
func slot_nb_inplace_matrix_multiply(ts *ThreadState, self, arg1 Value) Value {
	return slot1(ts, self, arg1, _Py_ID.__imatmul__)
}
func slot_nb_inplace_remainder(ts *ThreadState, self, arg1 Value) Value {
	return slot1(ts, self, arg1, _Py_ID.__imod__)
}

// slot_nb_inplace_power can't use SLOT1, because nb_inplace_power is
// ternary.
func slot_nb_inplace_power(ts *ThreadState, self, arg1, arg2 Value) Value {
	return vectorcall_method(ts, _Py_ID.__ipow__, []Value{self, arg1})
}
func slot_nb_inplace_lshift(ts *ThreadState, self, arg1 Value) Value {
	return slot1(ts, self, arg1, _Py_ID.__ilshift__)
}
func slot_nb_inplace_rshift(ts *ThreadState, self, arg1 Value) Value {
	return slot1(ts, self, arg1, _Py_ID.__irshift__)
}
func slot_nb_inplace_and(ts *ThreadState, self, arg1 Value) Value {
	return slot1(ts, self, arg1, _Py_ID.__iand__)
}
func slot_nb_inplace_xor(ts *ThreadState, self, arg1 Value) Value {
	return slot1(ts, self, arg1, _Py_ID.__ixor__)
}
func slot_nb_inplace_or(ts *ThreadState, self, arg1 Value) Value {
	return slot1(ts, self, arg1, _Py_ID.__ior__)
}
func slot_nb_floor_divide(ts *ThreadState, self, other Value) Value {
	return slot1binfull(ts, self, other, offNbFloorDivide, funcPtr(slot_nb_floor_divide), _Py_ID.__floordiv__, _Py_ID.__rfloordiv__)
}
func slot_nb_true_divide(ts *ThreadState, self, other Value) Value {
	return slot1binfull(ts, self, other, offNbTrueDivide, funcPtr(slot_nb_true_divide), _Py_ID.__truediv__, _Py_ID.__rtruediv__)
}
func slot_nb_inplace_floor_divide(ts *ThreadState, self, arg1 Value) Value {
	return slot1(ts, self, arg1, _Py_ID.__ifloordiv__)
}
func slot_nb_inplace_true_divide(ts *ThreadState, self, arg1 Value) Value {
	return slot1(ts, self, arg1, _Py_ID.__itruediv__)
}

func slot_tp_repr(ts *ThreadState, self Value) Value {
	res := _PyObject_MaybeCallSpecialNoArgs(ts, self, _Py_ID.__repr__)
	if !res.IsNULL() {
		return res
	} else if PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyUnicode_FromFormat(ts, "<%s object at %p>", Py_TYPE(self).TpName, self)
}

func slot_tp_str(ts *ThreadState, self Value) Value { return slot0(ts, self, _Py_ID.__str__) }

func slot_tp_hash(ts *ThreadState, self Value) Py_hash_t {
	attrIsNone := false
	res := maybe_call_special_no_args(ts, self, _Py_ID.__hash__, &attrIsNone)
	if attrIsNone || res.IsNULL() {
		if PyErr_Occurred(ts) != nil {
			return -1
		}
		return PyObject_HashNotImplemented(ts, self)
	}
	if !PyLong_Check(res) {
		PyErr_SetString(ts, PyExc_TypeError, "__hash__ method should return an integer")
		return -1
	}
	// Transform the PyLong `res` to a Py_hash_t `h`. For an existing
	// hashable Python object x, hash(x) will always lie within the range
	// of Py_hash_t. Therefore our transformation must preserve values that
	// already lie within this range, to ensure that if x.__hash__()
	// returns hash(y) then hash(x) == hash(y).
	h := PyLong_AsSsize_t(ts, res)
	if h == -1 && PyErr_Occurred(ts) != nil {
		// res was not within the range of a Py_hash_t, so we're free to
		// use any sufficiently bit-mixing transformation; long.__hash__
		// will do nicely.
		PyErr_Clear(ts)
		return PyLong_Type.TpHash(ts, res)
	}
	// -1 is reserved for errors.
	if h == -1 {
		h = -2
	}
	return Py_hash_t(h)
}

// slot_tp_call calls the method __call__ of self.
//
// orochi: CPython's slot_tp_call is a tp_call, which it always calls through
// _PyObject_MakeTpCall or _PyObject_Call, inside
// _Py_EnterRecursiveCallTstate(" while calling a Python object"). Here it is
// the type's vectorcall function, so it counts the recursion itself: a
// __call__ that is an instance of the class (A.__call__ = A()) raises
// RecursionError instead of overflowing the Go stack.
func slot_tp_call(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var meth Value
	unbound := lookup_method(ts, self, _Py_ID.__call__, &meth)
	if unbound < 0 {
		return NULL
	}
	if _Py_EnterRecursiveCallTstate(ts, " while calling a Python object") != 0 {
		return NULL
	}
	var res Value
	if unbound != 0 {
		res = _PyObject_VectorcallPrepend(ts, meth, self, args, kwnames)
	} else {
		res = PyObject_Vectorcall(ts, meth, args, kwnames)
	}
	_Py_LeaveRecursiveCallTstate(ts)
	return res
}

// _Py_slot_tp_getattro is the tp_getattro of classes that override
// __getattribute__ without a __getattr__ hook.
func _Py_slot_tp_getattro(ts *ThreadState, self Value, name *StrObject) Value {
	return vectorcall_method(ts, _Py_ID.__getattribute__, []Value{self, name.value()})
}

// call_attribute calls the attribute hook attr of self with name.
func call_attribute(ts *ThreadState, self, attr Value, name *StrObject) Value {
	if _PyType_HasFeature(Py_TYPE(attr), Py_TPFLAGS_METHOD_DESCRIPTOR) {
		return vectorcallStack(ts, attr, []Value{self, name.value()}, nil)
	}
	if f := Py_TYPE(attr).TpDescrGet; f != nil {
		descr := f(ts, attr, self, typeValue(Py_TYPE(self)))
		if descr.IsNULL() {
			return NULL
		}
		attr = descr
	}
	return PyObject_CallOneArg(ts, attr, name.value())
}

// _Py_slot_tp_getattr_hook is the tp_getattro of classes that define
// __getattr__ or override __getattribute__.
func _Py_slot_tp_getattr_hook(ts *ThreadState, self Value, name *StrObject) Value {
	tp := Py_TYPE(self)
	// speed hack: we could use lookup_maybe, but that would resolve the
	// method fully for each attribute lookup for classes with __getattr__,
	// even when the attribute is present. So we use _PyType_LookupRef and
	// create the method only when needed, with call_attribute.
	getattr := _PyType_Lookup(ts, tp, _Py_ID.__getattr__)
	if getattr.IsNULL() {
		// No __getattr__ hook: use a simpler dispatcher
		tp.TpGetattro = _Py_slot_tp_getattro
		return _Py_slot_tp_getattro(ts, self, name)
	}
	// speed hack: we could use lookup_maybe, but that would resolve the
	// method fully for each attribute lookup for classes with __getattr__,
	// even when self has the default __getattribute__ method. So we use
	// _PyType_LookupRef and create the method only when needed, with
	// call_attribute.
	getattribute := _PyType_Lookup(ts, tp, _Py_ID.__getattribute__)
	var res Value
	if getattribute.IsNULL() ||
		(Py_IS_TYPE(getattribute, &PyWrapperDescr_Type) &&
			cast[PyWrapperDescrObject](getattribute.O).dWrapped == funcPtr(PyObject_GenericGetAttr)) {
		res = _PyObject_GenericGetAttrWithDict(ts, self, name, nil, true)
		// if res == NULL with no exception set, then it must be an
		// AttributeError suppressed by us.
		if res.IsNULL() && PyErr_Occurred(ts) == nil {
			res = call_attribute(ts, self, getattr, name)
		}
	} else {
		res = call_attribute(ts, self, getattribute, name)
		if res.IsNULL() && PyErr_ExceptionMatches(ts, PyExc_AttributeError) {
			PyErr_Clear(ts)
			res = call_attribute(ts, self, getattr, name)
		}
	}
	return res
}

func slot_tp_setattro(ts *ThreadState, self Value, name *StrObject, value Value) int {
	var res Value
	if value.IsNULL() {
		res = vectorcall_method(ts, _Py_ID.__delattr__, []Value{self, name.value()})
	} else {
		res = vectorcall_method(ts, _Py_ID.__setattr__, []Value{self, name.value(), value})
	}
	if res.IsNULL() {
		return -1
	}
	return 0
}

var name_op = [...]**StrObject{&_Py_ID.__lt__, &_Py_ID.__le__, &_Py_ID.__eq__, &_Py_ID.__ne__, &_Py_ID.__gt__, &_Py_ID.__ge__}

func slot_tp_richcompare(ts *ThreadState, self, other Value, op int) Value {
	if aotOperatorDone(ts, self) {
		return Py_NotImplemented
	}
	res := _PyObject_MaybeCallSpecialOneArg(ts, self, *name_op[op], other)
	if res.IsNULL() {
		if PyErr_Occurred(ts) != nil {
			return NULL
		}
		return Py_NotImplemented
	}
	return res
}

func has_dunder_getitem(ts *ThreadState, self Value) bool {
	var ref Value
	lookup_maybe_method(ts, self, _Py_ID.__getitem__, &ref)
	return !ref.IsNULL()
}

func slot_tp_iter(ts *ThreadState, self Value) Value {
	attrIsNone := false
	res := maybe_call_special_no_args(ts, self, _Py_ID.__iter__, &attrIsNone)
	if !res.IsNULL() {
		return res
	} else if PyErr_Occurred(ts) != nil {
		return NULL
	} else if attrIsNone || !has_dunder_getitem(ts, self) {
		return PyErr_Format(ts, PyExc_TypeError, "'%.200s' object is not iterable", Py_TYPE(self).TpName)
	}
	return PySeqIter_New(ts, self)
}

func slot_tp_iternext(ts *ThreadState, self Value) Value {
	var fn Value
	unbound := lookup_method(ts, self, _Py_ID.__next__, &fn)
	if unbound < 0 {
		return NULL
	}
	// orochi: the frame of a function checks the bounds of the Run and takes a
	// step. Another __next__, or one that makes a generator, can go on without
	// end in a loop of Go code, which has no other check.
	if !PyFunction_Check(fn) || asFunction(fn).funcCode.coFlags&(CO_GENERATOR|CO_COROUTINE|CO_ASYNC_GENERATOR) != 0 {
		if _PyIter_CheckBounds(ts, 1) != 0 {
			return NULL
		}
	}
	return vectorcall_unbound(ts, unbound, fn, []Value{self})
}

func slot_tp_descr_get(ts *ThreadState, self, obj, typ Value) Value {
	tp := Py_TYPE(self)
	get := _PyType_Lookup(ts, tp, _Py_ID.__get__)
	if get.IsNULL() {
		// Avoid further slowdowns
		if isFunc(tp.TpDescrGet, slot_tp_descr_get) {
			tp.TpDescrGet = nil
		}
		return self
	}
	if obj.IsNULL() {
		obj = Py_None
	}
	if typ.IsNULL() {
		typ = Py_None
	}
	// orochi: see property_descr_get, for class D: __get__ = zip; __iter__ = D().
	if _Py_EnterRecursiveCallTstate(ts, " while calling a Python object") != 0 {
		return NULL
	}
	res := vectorcallStack(ts, get, []Value{self, obj, typ}, nil)
	_Py_LeaveRecursiveCallTstate(ts)
	return res
}

func slot_tp_descr_set(ts *ThreadState, self, target, value Value) int {
	var res Value
	if value.IsNULL() {
		res = vectorcall_method(ts, _Py_ID.__delete__, []Value{self, target})
	} else {
		res = vectorcall_method(ts, _Py_ID.__set__, []Value{self, target, value})
	}
	if res.IsNULL() {
		return -1
	}
	return 0
}

func slot_tp_init(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) int {
	var meth Value
	unbound := lookup_method(ts, self, _Py_ID.__init__, &meth)
	if unbound < 0 {
		return -1
	}
	var res Value
	if unbound != 0 {
		res = _PyObject_Call_Prepend(ts, meth, self, args, kwds)
	} else {
		res = PyObject_Call(ts, meth, args, kwds)
	}
	if res.IsNULL() {
		return -1
	}
	if !Is(res, Py_None) {
		PyErr_Format(ts, PyExc_TypeError, "__init__() should return None, not '%.200s'", Py_TYPE(res).TpName)
		return -1
	}
	return 0
}

func slot_tp_new(ts *ThreadState, t *TypeObject, args *TupleObject, kwds *DictObject) Value {
	fn := PyObject_GetAttr(ts, typeValue(t), _Py_ID.__new__.value())
	if fn.IsNULL() {
		return NULL
	}
	return _PyObject_Call_Prepend(ts, fn, typeValue(t), args, kwds)
}

func slot_tp_finalize(ts *ThreadState, self Value) {
	// Save the current exception, if any.
	exc := PyErr_GetRaisedException(ts)
	// Execute __del__ method, if any.
	var del Value
	unbound := lookup_maybe_method(ts, self, _Py_ID.__del__, &del)
	if unbound >= 0 {
		res := call_unbound_noarg(ts, unbound, del, self)
		if res.IsNULL() {
			PyErr_FormatUnraisable(ts, "Exception ignored while calling deallocator %R", del)
		}
	}
	// Restore the saved exception.
	PyErr_SetRaisedException(ts, exc)
}

// PyBufferWrapper is the object of a buffer that slot_bf_getbuffer exports:
// it holds the memoryview that __buffer__ returned and the exporting
// object, for bufferwrapper_releasebuf.
//
// orochi: the buffer slots are fields of TypeObject, not of a
// PyBufferProcs that tp_as_buffer points to, so the checks of
// tp_as_buffer != NULL below are gone. bufferwrapper_traverse and
// bufferwrapper_dealloc disappear (Go collects the wrapper), and so do the
// checks of the results of PyLong_FromLong and PyObject_GC_New in
// slot_bf_getbuffer (a Go allocation does not fail) and the type lock of
// the free-threaded build around releasebuffer_maybe_call_super_unlocked.
type PyBufferWrapper struct {
	Object
	mv  Value
	obj Value
	// holder is the thread that has the wrapper in heldBuffers, or nil.
	holder *ThreadState
}

func PyBufferWrapper_CAST(op Value) *PyBufferWrapper { return cast[PyBufferWrapper](op.O) }

func bufferwrapper_releasebuf(ts *ThreadState, self Value, view *Py_buffer) {
	bw := PyBufferWrapper_CAST(self)

	if bw.mv.IsNULL() || bw.obj.IsNULL() {
		// Already released
		return
	}

	mv := bw.mv
	obj := bw.obj
	bw.unhold()

	Py_TYPE(mv).BfReleasebuffer(ts, mv, view)
	// We only need to call bf_releasebuffer if it's a Python function. If it's a C
	// bf_releasebuf, it will be called when the memoryview is released.
	if !Is(_PyMemoryView_CAST(mv).view.Obj, obj) &&
		funcPtr(Py_TYPE(obj).BfReleasebuffer) == funcPtr(slot_bf_releasebuffer) {
		releasebuffer_call_python(ts, obj, view)
	}

	bw.mv = NULL
	bw.obj = NULL

	// orochi: C's Py_CLEAR(bw->mv) frees the memoryview unless __buffer__
	// kept it, and with it goes the buffer of obj that super().__buffer__()
	// exported: the exports of other memoryviews wait until something needs
	// them back (memoryview_exports.go), but this one may have to call the
	// method __release_buffer__ of obj.
	if Is(_PyMemoryView_CAST(mv).view.Obj, obj) &&
		funcPtr(Py_TYPE(obj).BfReleasebuffer) == funcPtr(slot_bf_releasebuffer) {
		// The shape and strides may be the memoryview's own.
		view.Shape, view.Strides, view.Suboffsets = nil, nil, nil
		memoryview_release_dropped(ts, _PyMemoryView_CAST(mv), obj)
	}
}

// _PyBufferWrapper_Type is the type of the objects of the buffers that
// slot_bf_getbuffer exports (bufferwrapper_as_buffer has only
// bf_releasebuffer).
var _PyBufferWrapper_Type TypeObject

var bufferWrapper_slots = TypeSlots{
	PyBufferProcs: PyBufferProcs{ // bufferwrapper_as_buffer
		BfReleasebuffer: bufferwrapper_releasebuf,
	},
}

func init() {
	_PyBufferWrapper_Type = TypeObject{
		TpName:      "_buffer_wrapper",
		TpBasicsize: 32, // sizeof(PyBufferWrapper) of a 64-bit build
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TypeSlots:   &bufferWrapper_slots,
		layout:      layoutOf[PyBufferWrapper](0),
	}
	registerStaticType(&_PyBufferWrapper_Type)
}

func slot_bf_getbuffer(ts *ThreadState, self Value, buffer *Py_buffer, flags int) int {
	flags_obj := PyLong_FromLong(int64(flags))
	var wrapper *PyBufferWrapper
	ret := vectorcall_method(ts, _Py_ID.__buffer__, []Value{self, flags_obj})
	if ret.IsNULL() {
		goto fail
	}
	if !PyMemoryView_Check(ret) {
		PyErr_Format(ts, PyExc_TypeError,
			"%T.__buffer__() must return a memoryview, not %T", self, ret)
		goto fail
	}

	if PyObject_GetBuffer(ts, ret, buffer, flags) < 0 {
		goto fail
	}

	wrapper = &PyBufferWrapper{Object: Object{ObType: &_PyBufferWrapper_Type}}
	wrapper.mv = ret
	wrapper.obj = self

	buffer.Obj = valueOf(wrapper)
	memoryview_hold_buffer(ts, wrapper)
	return 0

fail:
	return -1
}

func releasebuffer_maybe_call_super_unlocked(ts *ThreadState, self Value, buffer *Py_buffer) releasebufferproc {
	self_type := Py_TYPE(self)
	mro := lookup_tp_mro(self_type)
	if mro == nil {
		return nil
	}

	n := PyTuple_GET_SIZE(mro)
	var i int

	/* No need to check the last one: it's gonna be skipped anyway.  */
	for i = 0; i < n-1; i++ {
		if Is(typeValue(self_type), PyTuple_GET_ITEM(mro, i)) {
			break
		}
	}
	i++ /* skip self_type */
	if i >= n {
		return nil
	}

	for ; i < n; i++ {
		obj := PyTuple_GET_ITEM(mro, i)
		if !PyType_Check(obj) {
			continue
		}
		base_type := asType(obj)
		if base_type.BfReleasebuffer != nil &&
			funcPtr(base_type.BfReleasebuffer) != funcPtr(slot_bf_releasebuffer) {
			return base_type.BfReleasebuffer
		}
	}

	return nil
}

func releasebuffer_maybe_call_super(ts *ThreadState, self Value, buffer *Py_buffer) {
	var base_releasebuffer releasebufferproc

	base_releasebuffer = releasebuffer_maybe_call_super_unlocked(ts, self, buffer)

	if base_releasebuffer != nil {
		base_releasebuffer(ts, self, buffer)
	}
}

func releasebuffer_call_python(ts *ThreadState, self Value, buffer *Py_buffer) {
	if !_PyThreadState_IsAttached(ts) {
		// orochi: the release is a deferred call of a thread that ends
		// without the GIL (runtime_end.go, _PyThreadState_HangThread).
		return
	}
	if ts.bareRelease {
		return // orochi: a cancelled Run (finalizeBare)
	}
	// bf_releasebuffer may be called while an exception is already active.
	// We have no way to report additional errors up the stack, because
	// this slot returns void, so we simply stash away the active exception
	// and restore it after the call to Python returns.
	exc := PyErr_GetRaisedException(ts)

	var mv, ret Value
	is_buffer_wrapper := Py_TYPE(buffer.Obj) == &_PyBufferWrapper_Type
	if is_buffer_wrapper {
		// Make sure we pass the same memoryview to
		// __release_buffer__() that __buffer__() returned.
		bw := PyBufferWrapper_CAST(buffer.Obj)
		if bw.mv.IsNULL() {
			goto end
		}
		mv = bw.mv
	} else {
		// This means we are not dealing with a memoryview returned
		// from a Python __buffer__ function.
		mv = PyMemoryView_FromBuffer(ts, buffer)
		if mv.IsNULL() {
			PyErr_FormatUnraisable(ts, "Exception ignored in bf_releasebuffer of %s", Py_TYPE(self).TpName)
			goto end
		}
		// Set the memoryview to restricted mode, which forbids
		// users from saving any reference to the underlying buffer
		// (e.g., by doing .cast()). This is necessary to ensure
		// no Python code retains a reference to the to-be-released
		// buffer.
		_PyMemoryView_CAST(mv).flags |= _Py_MEMORYVIEW_RESTRICTED
	}
	ret = vectorcall_method(ts, _Py_ID.__release_buffer__, []Value{self, mv})
	if ret.IsNULL() {
		PyErr_FormatUnraisable(ts, "Exception ignored in __release_buffer__ of %s", Py_TYPE(self).TpName)
	}
	if !is_buffer_wrapper {
		res := PyObject_CallMethodNoArgs(ts, mv, _Py_ID.release.value())
		if res.IsNULL() {
			PyErr_FormatUnraisable(ts, "Exception ignored in bf_releasebuffer of %s", Py_TYPE(self).TpName)
		}
	}
end:
	PyErr_SetRaisedException(ts, exc)
}

/*
 * bf_releasebuffer is very delicate, because we need to ensure that
 * C bf_releasebuffer slots are called correctly (or we'll leak memory),
 * but we cannot trust any __release_buffer__ implemented in Python to
 * do so correctly. Therefore, if a base class has a C bf_releasebuffer
 * slot, we call it directly here. That is safe because this function
 * only gets called from C callers of the bf_releasebuffer slot. Python
 * code that calls __release_buffer__ directly instead goes through
 * wrap_releasebuffer(), which doesn't call the bf_releasebuffer slot
 * directly but instead simply releases the associated memoryview.
 */
func slot_bf_releasebuffer(ts *ThreadState, self Value, buffer *Py_buffer) {
	releasebuffer_call_python(ts, self, buffer)
	releasebuffer_maybe_call_super(ts, self, buffer)
}

func slot_am_generic(ts *ThreadState, self Value, name *StrObject) Value {
	res := _PyObject_MaybeCallSpecialNoArgs(ts, self, name)
	if res.IsNULL() && PyErr_Occurred(ts) == nil {
		PyErr_Format(ts, PyExc_AttributeError, "object %.50s does not have %U method", Py_TYPE(self).TpName, name.value())
	}
	return res
}

func slot_am_await(ts *ThreadState, self Value) Value {
	return slot_am_generic(ts, self, _Py_ID.__await__)
}
func slot_am_aiter(ts *ThreadState, self Value) Value {
	return slot_am_generic(ts, self, _Py_ID.__aiter__)
}
func slot_am_anext(ts *ThreadState, self Value) Value {
	return slot_am_generic(ts, self, _Py_ID.__anext__)
}

// slotdefs maps __foo__ names to slot offsets and slot_* functions.
// Entries of one slot are consecutive. orochi: CPython's entries for the
// char* slots tp_getattr and tp_setattr are left out.
var slotdefs []wrapperbase

func tpslot(name string, off uintptr, function unsafe.Pointer, wrapper wrapperfunc, doc string) wrapperbase {
	return wrapperbase{name: name, offset: off, function: function, wrapper: wrapper, doc: doc}
}

func flslotKw(name string, off uintptr, function unsafe.Pointer, wrapper wrapperfuncKwds, doc string) wrapperbase {
	return wrapperbase{name: name, offset: off, function: function, wrapperKw: wrapper, doc: doc, flags: PyWrapperFlag_KEYWORDS}
}

func unslot(name string, off uintptr, function unsafe.Pointer, wrapper wrapperfunc, doc string) wrapperbase {
	return tpslot(name, off, function, wrapper, name+"($self, /)\n--\n\n"+doc)
}

func ibslot(name string, off uintptr, function unsafe.Pointer, wrapper wrapperfunc, doc string) wrapperbase {
	return tpslot(name, off, function, wrapper, name+"($self, value, /)\n--\n\nReturn self"+doc+"value.")
}

func binslot(name string, off uintptr, function unsafe.Pointer, doc string) wrapperbase {
	return tpslot(name, off, function, wrap_binaryfunc_l, name+"($self, value, /)\n--\n\nReturn self"+doc+"value.")
}

func rbinslot(name string, off uintptr, function unsafe.Pointer, doc string) wrapperbase {
	return tpslot(name, off, function, wrap_binaryfunc_r, name+"($self, value, /)\n--\n\nReturn value"+doc+"self.")
}

func binslotnotinfix(name string, off uintptr, function unsafe.Pointer, doc string) wrapperbase {
	return tpslot(name, off, function, wrap_binaryfunc_l, name+"($self, value, /)\n--\n\n"+doc)
}

func rbinslotnotinfix(name string, off uintptr, function unsafe.Pointer, doc string) wrapperbase {
	return tpslot(name, off, function, wrap_binaryfunc_r, name+"($self, value, /)\n--\n\n"+doc)
}

// slotdefsByName lists the slotdefs of each name (resolve_slotdups'
// cache and update_slot's search, precomputed).
var slotdefsByName map[string][]*wrapperbase

func init() {
	slotdefs = []wrapperbase{
		tpslot("__repr__", offTpRepr, funcPtr(slot_tp_repr), wrap_unaryfunc,
			"__repr__($self, /)\n--\n\nReturn repr(self)."),
		tpslot("__hash__", offTpHash, funcPtr(slot_tp_hash), wrap_hashfunc,
			"__hash__($self, /)\n--\n\nReturn hash(self)."),
		flslotKw("__call__", offTpCall, funcPtr(slot_tp_call), wrap_call,
			"__call__($self, /, *args, **kwargs)\n--\n\nCall self as a function."),
		tpslot("__str__", offTpStr, funcPtr(slot_tp_str), wrap_unaryfunc,
			"__str__($self, /)\n--\n\nReturn str(self)."),
		tpslot("__getattribute__", offTpGetattro, funcPtr(_Py_slot_tp_getattr_hook), wrap_getattro,
			"__getattribute__($self, name, /)\n--\n\nReturn getattr(self, name)."),
		tpslot("__getattr__", offTpGetattro, funcPtr(_Py_slot_tp_getattr_hook), nil,
			"__getattr__($self, name, /)\n--\n\nImplement getattr(self, name)."),
		tpslot("__setattr__", offTpSetattro, funcPtr(slot_tp_setattro), wrap_setattr,
			"__setattr__($self, name, value, /)\n--\n\nImplement setattr(self, name, value)."),
		tpslot("__delattr__", offTpSetattro, funcPtr(slot_tp_setattro), wrap_delattr,
			"__delattr__($self, name, /)\n--\n\nImplement delattr(self, name)."),
		tpslot("__lt__", offTpRichcompare, funcPtr(slot_tp_richcompare), richcmp_lt,
			"__lt__($self, value, /)\n--\n\nReturn self<value."),
		tpslot("__le__", offTpRichcompare, funcPtr(slot_tp_richcompare), richcmp_le,
			"__le__($self, value, /)\n--\n\nReturn self<=value."),
		tpslot("__eq__", offTpRichcompare, funcPtr(slot_tp_richcompare), richcmp_eq,
			"__eq__($self, value, /)\n--\n\nReturn self==value."),
		tpslot("__ne__", offTpRichcompare, funcPtr(slot_tp_richcompare), richcmp_ne,
			"__ne__($self, value, /)\n--\n\nReturn self!=value."),
		tpslot("__gt__", offTpRichcompare, funcPtr(slot_tp_richcompare), richcmp_gt,
			"__gt__($self, value, /)\n--\n\nReturn self>value."),
		tpslot("__ge__", offTpRichcompare, funcPtr(slot_tp_richcompare), richcmp_ge,
			"__ge__($self, value, /)\n--\n\nReturn self>=value."),
		tpslot("__iter__", offTpIter, funcPtr(slot_tp_iter), wrap_unaryfunc,
			"__iter__($self, /)\n--\n\nImplement iter(self)."),
		tpslot("__next__", offTpIternext, funcPtr(slot_tp_iternext), wrap_next,
			"__next__($self, /)\n--\n\nImplement next(self)."),
		tpslot("__get__", offTpDescrGet, funcPtr(slot_tp_descr_get), wrap_descr_get,
			"__get__($self, instance, owner=None, /)\n--\n\nReturn an attribute of instance, which is of type owner."),
		tpslot("__set__", offTpDescrSet, funcPtr(slot_tp_descr_set), wrap_descr_set,
			"__set__($self, instance, value, /)\n--\n\nSet an attribute of instance to value."),
		tpslot("__delete__", offTpDescrSet, funcPtr(slot_tp_descr_set), wrap_descr_delete,
			"__delete__($self, instance, /)\n--\n\nDelete an attribute of instance."),
		flslotKw("__init__", offTpInit, funcPtr(slot_tp_init), wrap_init,
			"__init__($self, /, *args, **kwargs)\n--\n\n"+
				"Initialize self.  See help(type(self)) for accurate signature."),
		tpslot("__new__", offTpNew, funcPtr(slot_tp_new), nil,
			"__new__(type, /, *args, **kwargs)\n--\n\n"+
				"Create and return new object.  See help(type) for accurate signature."),
		tpslot("__del__", offTpFinalize, funcPtr(slot_tp_finalize), wrap_del,
			"__del__($self, /)\n--\n\n"+
				"Called when the instance is about to be destroyed."),

		tpslot("__buffer__", offBfGetbuffer, funcPtr(slot_bf_getbuffer), wrap_buffer,
			"__buffer__($self, flags, /)\n--\n\n"+
				"Return a buffer object that exposes the underlying memory of the object."),
		tpslot("__release_buffer__", offBfReleasebuffer, funcPtr(slot_bf_releasebuffer), wrap_releasebuffer,
			"__release_buffer__($self, buffer, /)\n--\n\n"+
				"Release the buffer object that exposes the underlying memory of the object."),

		tpslot("__await__", offAmAwait, funcPtr(slot_am_await), wrap_unaryfunc,
			"__await__($self, /)\n--\n\nReturn an iterator to be used in await expression."),
		tpslot("__aiter__", offAmAiter, funcPtr(slot_am_aiter), wrap_unaryfunc,
			"__aiter__($self, /)\n--\n\nReturn an awaitable, that resolves in asynchronous iterator."),
		tpslot("__anext__", offAmAnext, funcPtr(slot_am_anext), wrap_unaryfunc,
			"__anext__($self, /)\n--\n\nReturn a value or raise StopAsyncIteration."),

		binslot("__add__", offNbAdd, funcPtr(slot_nb_add), "+"),
		rbinslot("__radd__", offNbAdd, funcPtr(slot_nb_add), "+"),
		binslot("__sub__", offNbSubtract, funcPtr(slot_nb_subtract), "-"),
		rbinslot("__rsub__", offNbSubtract, funcPtr(slot_nb_subtract), "-"),
		binslot("__mul__", offNbMultiply, funcPtr(slot_nb_multiply), "*"),
		rbinslot("__rmul__", offNbMultiply, funcPtr(slot_nb_multiply), "*"),
		binslot("__mod__", offNbRemainder, funcPtr(slot_nb_remainder), "%"),
		rbinslot("__rmod__", offNbRemainder, funcPtr(slot_nb_remainder), "%"),
		binslotnotinfix("__divmod__", offNbDivmod, funcPtr(slot_nb_divmod), "Return divmod(self, value)."),
		rbinslotnotinfix("__rdivmod__", offNbDivmod, funcPtr(slot_nb_divmod), "Return divmod(value, self)."),
		tpslot("__pow__", offNbPower, funcPtr(slot_nb_power), wrap_ternaryfunc,
			"__pow__($self, value, mod=None, /)\n--\n\nReturn pow(self, value, mod)."),
		tpslot("__rpow__", offNbPower, funcPtr(slot_nb_power), wrap_ternaryfunc_r,
			"__rpow__($self, value, mod=None, /)\n--\n\nReturn pow(value, self, mod)."),
		unslot("__neg__", offNbNegative, funcPtr(slot_nb_negative), wrap_unaryfunc, "-self"),
		unslot("__pos__", offNbPositive, funcPtr(slot_nb_positive), wrap_unaryfunc, "+self"),
		unslot("__abs__", offNbAbsolute, funcPtr(slot_nb_absolute), wrap_unaryfunc, "abs(self)"),
		unslot("__bool__", offNbBool, funcPtr(slot_nb_bool), wrap_inquirypred, "True if self else False"),
		unslot("__invert__", offNbInvert, funcPtr(slot_nb_invert), wrap_unaryfunc, "~self"),
		binslot("__lshift__", offNbLshift, funcPtr(slot_nb_lshift), "<<"),
		rbinslot("__rlshift__", offNbLshift, funcPtr(slot_nb_lshift), "<<"),
		binslot("__rshift__", offNbRshift, funcPtr(slot_nb_rshift), ">>"),
		rbinslot("__rrshift__", offNbRshift, funcPtr(slot_nb_rshift), ">>"),
		binslot("__and__", offNbAnd, funcPtr(slot_nb_and), "&"),
		rbinslot("__rand__", offNbAnd, funcPtr(slot_nb_and), "&"),
		binslot("__xor__", offNbXor, funcPtr(slot_nb_xor), "^"),
		rbinslot("__rxor__", offNbXor, funcPtr(slot_nb_xor), "^"),
		binslot("__or__", offNbOr, funcPtr(slot_nb_or), "|"),
		rbinslot("__ror__", offNbOr, funcPtr(slot_nb_or), "|"),
		unslot("__int__", offNbInt, funcPtr(slot_nb_int), wrap_unaryfunc, "int(self)"),
		unslot("__float__", offNbFloat, funcPtr(slot_nb_float), wrap_unaryfunc, "float(self)"),
		ibslot("__iadd__", offNbInplaceAdd, funcPtr(slot_nb_inplace_add), wrap_binaryfunc, "+="),
		ibslot("__isub__", offNbInplaceSubtract, funcPtr(slot_nb_inplace_subtract), wrap_binaryfunc, "-="),
		ibslot("__imul__", offNbInplaceMultiply, funcPtr(slot_nb_inplace_multiply), wrap_binaryfunc, "*="),
		ibslot("__imod__", offNbInplaceRemainder, funcPtr(slot_nb_inplace_remainder), wrap_binaryfunc, "%="),
		ibslot("__ipow__", offNbInplacePower, funcPtr(slot_nb_inplace_power), wrap_ternaryfunc, "**="),
		ibslot("__ilshift__", offNbInplaceLshift, funcPtr(slot_nb_inplace_lshift), wrap_binaryfunc, "<<="),
		ibslot("__irshift__", offNbInplaceRshift, funcPtr(slot_nb_inplace_rshift), wrap_binaryfunc, ">>="),
		ibslot("__iand__", offNbInplaceAnd, funcPtr(slot_nb_inplace_and), wrap_binaryfunc, "&="),
		ibslot("__ixor__", offNbInplaceXor, funcPtr(slot_nb_inplace_xor), wrap_binaryfunc, "^="),
		ibslot("__ior__", offNbInplaceOr, funcPtr(slot_nb_inplace_or), wrap_binaryfunc, "|="),
		binslot("__floordiv__", offNbFloorDivide, funcPtr(slot_nb_floor_divide), "//"),
		rbinslot("__rfloordiv__", offNbFloorDivide, funcPtr(slot_nb_floor_divide), "//"),
		binslot("__truediv__", offNbTrueDivide, funcPtr(slot_nb_true_divide), "/"),
		rbinslot("__rtruediv__", offNbTrueDivide, funcPtr(slot_nb_true_divide), "/"),
		ibslot("__ifloordiv__", offNbInplaceFloorDivide, funcPtr(slot_nb_inplace_floor_divide), wrap_binaryfunc, "//="),
		ibslot("__itruediv__", offNbInplaceTrueDivide, funcPtr(slot_nb_inplace_true_divide), wrap_binaryfunc, "/="),
		tpslot("__index__", offNbIndex, funcPtr(slot_nb_index), wrap_unaryfunc,
			"__index__($self, /)\n--\n\n"+
				"Return self converted to an integer, if self is suitable for use as an index into a list."),
		binslot("__matmul__", offNbMatrixMultiply, funcPtr(slot_nb_matrix_multiply), "@"),
		rbinslot("__rmatmul__", offNbMatrixMultiply, funcPtr(slot_nb_matrix_multiply), "@"),
		ibslot("__imatmul__", offNbInplaceMatrixMultiply, funcPtr(slot_nb_inplace_matrix_multiply), wrap_binaryfunc, "@="),
		tpslot("__len__", offMpLength, funcPtr(slot_mp_length), wrap_lenfunc,
			"__len__($self, /)\n--\n\nReturn len(self)."),
		tpslot("__getitem__", offMpSubscript, funcPtr(slot_mp_subscript), wrap_binaryfunc,
			"__getitem__($self, key, /)\n--\n\nReturn self[key]."),
		tpslot("__setitem__", offMpAssSubscript, funcPtr(slot_mp_ass_subscript), wrap_objobjargproc,
			"__setitem__($self, key, value, /)\n--\n\nSet self[key] to value."),
		tpslot("__delitem__", offMpAssSubscript, funcPtr(slot_mp_ass_subscript), wrap_delitem,
			"__delitem__($self, key, /)\n--\n\nDelete self[key]."),

		tpslot("__len__", offSqLength, funcPtr(slot_sq_length), wrap_lenfunc,
			"__len__($self, /)\n--\n\nReturn len(self)."),
		// Heap types defining __add__/__mul__ have sq_concat/sq_repeat ==
		// NULL. The logic in abstract.c always falls back to
		// nb_add/nb_multiply in this case. Defining both the nb_* and the
		// sq_* slots to call the user-defined methods has unexpected
		// side-effects, as shown by test_descr.notimplemented()
		tpslot("__add__", offSqConcat, nil, wrap_binaryfunc,
			"__add__($self, value, /)\n--\n\nReturn self+value."),
		tpslot("__mul__", offSqRepeat, nil, wrap_indexargfunc,
			"__mul__($self, value, /)\n--\n\nReturn self*value."),
		tpslot("__rmul__", offSqRepeat, nil, wrap_indexargfunc,
			"__rmul__($self, value, /)\n--\n\nReturn value*self."),
		tpslot("__getitem__", offSqItem, funcPtr(slot_sq_item), wrap_sq_item,
			"__getitem__($self, key, /)\n--\n\nReturn self[key]."),
		tpslot("__setitem__", offSqAssItem, funcPtr(slot_sq_ass_item), wrap_sq_setitem,
			"__setitem__($self, key, value, /)\n--\n\nSet self[key] to value."),
		tpslot("__delitem__", offSqAssItem, funcPtr(slot_sq_ass_item), wrap_sq_delitem,
			"__delitem__($self, key, /)\n--\n\nDelete self[key]."),
		tpslot("__contains__", offSqContains, funcPtr(slot_sq_contains), wrap_objobjproc,
			"__contains__($self, key, /)\n--\n\nReturn bool(key in self)."),
		tpslot("__iadd__", offSqInplaceConcat, nil, wrap_binaryfunc,
			"__iadd__($self, value, /)\n--\n\nImplement self+=value."),
		tpslot("__imul__", offSqInplaceRepeat, nil, wrap_indexargfunc,
			"__imul__($self, value, /)\n--\n\nImplement self*=value."),
	}
	slotdefsByName = make(map[string][]*wrapperbase)
	for i := range slotdefs {
		p := &slotdefs[i]
		p.direct = directKind(p.wrapper)
		slotdefsByName[p.name] = append(slotdefsByName[p.name], p)
		p.nameBit = uint8(i)
		if first := slotdefsByName[p.name][0]; first != p {
			p.nameBit = first.nameBit
		}
		if i == 0 || p.offset != slotdefs[i-1].offset {
			slotGroups = append(slotGroups, slotGroup{first: i, offset: p.offset})
		}
		slotGroups[len(slotGroups)-1].names[p.nameBit/64] |= 1 << (p.nameBit % 64)
	}
}

// slotNameStrs returns the interned strs of the names of slotdefs.
func slotNameStrs(ts *ThreadState) []*StrObject {
	if names := ts.interp.slotNames; names != nil {
		return names
	}
	names := make([]*StrObject, len(slotdefs))
	for i := range slotdefs {
		names[i] = internedStr(ts, slotdefs[i].name)
	}
	ts.interp.slotNames = names
	return names
}

// slotNameSet is a set of names of slotdefs, by nameBit.
type slotNameSet [4]uint64

func (s *slotNameSet) has(p *wrapperbase) bool {
	return s[p.nameBit/64]&(1<<(p.nameBit%64)) != 0
}

func (s *slotNameSet) hasAny(o *slotNameSet) bool {
	return s[0]&o[0]|s[1]&o[1]|s[2]&o[2]|s[3]&o[3] != 0
}

// slotGroup is the slotdefs of one slot, which are next to each other: the index of
// the first and the names of all.
type slotGroup struct {
	first  int
	offset uintptr
	names  slotNameSet
}

// slotGroups are the groups of slotdefs.
var slotGroups []slotGroup

// slotNamesOf returns the names of slotdefs that a dict of the MRO of t has, or
// all of them when it cannot tell. orochi: a class has few of them, and C looks
// for each one in each dict.
func slotNamesOf(ts *ThreadState, t *TypeObject) slotNameSet {
	all := slotNameSet{^uint64(0), ^uint64(0), ^uint64(0), ^uint64(0)}
	var set slotNameSet
	if t.TpMro == nil {
		return all
	}
	for _, base := range t.TpMro.ObItem {
		dict := lookup_tp_dict(ts, asType(base))
		if dict == nil || !DK_IS_UNICODE(dict.maKeys) {
			return all
		}
		entries := DK_UNICODE_ENTRIES(dict.maKeys)[:dict.maKeys.dkNentries]
		for i := range entries {
			e := &entries[i]
			if e.meValue.IsNULL() || e.meKey == nil {
				continue
			}
			key := e.str()
			if !key.ascii || len(key.data) < 6 || key.data[:2] != "__" {
				continue
			}
			if defs := slotdefsByName[key.data]; defs != nil {
				set[defs[0].nameBit/64] |= 1 << (defs[0].nameBit % 64)
			}
		}
	}
	return set
}

// resolve_slotdups returns the offset of the one slot of type that is
// filled among the slots named name, or ^0 when none or several are.
func resolve_slotdups(t *TypeObject, name string) uintptr {
	// Look in all slots of the type matching the name. If exactly one of
	// these has a filled-in slot, return a pointer to that slot.
	// Otherwise, return NULL.
	res := ^uintptr(0)
	for _, p := range slotdefsByName[name] {
		if slotAt(t, p.offset) == nil {
			continue
		}
		if res != ^uintptr(0) {
			return ^uintptr(0)
		}
		res = p.offset
	}
	return res
}

// update_one_slot sets the slot of the slotdefs starting at index i from
// the special methods of type (see CPython's long comment): the function
// of a slot wrapper of the right class, else the generic slot_* function.
// It returns the index of the next slotdef with a different offset. names,
// when not nil, is slotNamesOf(ts, t).
func update_one_slot(ts *ThreadState, t *TypeObject, i int, names *slotNameSet) int {
	// The correct specialized C function, like "tp_repr of str" in the
	// example above
	var specific unsafe.Pointer
	// A generic wrapper that uses method lookup (safe but slow)
	var generic unsafe.Pointer
	// Set to 1 if the generic wrapper is necessary
	useGeneric := false
	offset := slotdefs[i].offset
	strs := slotNameStrs(ts)
	for ; i < len(slotdefs) && slotdefs[i].offset == offset; i++ {
		p := &slotdefs[i]
		var descr Value
		res := 0
		if names == nil || names.has(p) {
			res = find_name_in_mro(ts, t, strs[i], &descr)
		}
		if res <= 0 {
			if offset == offTpIternext {
				specific = funcPtr(_PyObject_NextNotImplemented)
			}
			continue
		}
		if Py_IS_TYPE(descr, &PyWrapperDescr_Type) && cast[PyWrapperDescrObject](descr.O).dBase.name == p.name {
			tptr := resolve_slotdups(t, p.name)
			if tptr == ^uintptr(0) || tptr == offset {
				generic = p.function
			}
			d := cast[PyWrapperDescrObject](descr.O)
			if (specific == nil || specific == d.dWrapped) && sameWrapper(d.dBase, p) &&
				is_subtype_with_mro(t.TpMro, t, d.dType) {
				specific = d.dWrapped
			} else {
				// We cannot use the specific slot function because either
				// - it is not unique: there are multiple methods for this
				//   slot and they conflict
				// - the signature is wrong (as checked by the ->wrapper
				//   comparison above)
				// - it's wrapping the wrong class
				useGeneric = true
			}
		} else if Py_IS_TYPE(descr, &PyCFunction_Type) && cast[PyCFunctionObject](descr.O).mMl == &tp_new_methoddef &&
			offset == offTpNew {
			// The __new__ wrapper is not a wrapper descriptor, so must be
			// special-cased differently. If we don't do this, creating an
			// instance will always use slot_tp_new which will look up
			// __new__ in the MRO which will call tp_new_wrapper which will
			// look through the base classes looking for a static base and
			// call its tp_new (usually PyType_GenericNew), after
			// performing various sanity checks and constructing a new
			// argument list. Cut all that nonsense short -- this speeds up
			// instance creation tremendously.
			specific = slotAt(t, offTpNew)
		} else if Is(descr, Py_None) && offset == offTpHash {
			// We specifically allow __hash__ to be set to None to prevent
			// inheritance of the default implementation from
			// object.__hash__
			specific = funcPtr(PyObject_HashNotImplemented)
		} else {
			useGeneric = true
			if generic == nil && Py_IS_TYPE(descr, &PyMethodDescr_Type) &&
				methodDefFuncPtr(cast[PyMethodDescrObject](descr.O).dMethod) == slotAt(t, offset) {
				generic = slotAt(t, offset)
			} else {
				generic = p.function
			}
			if p.function == funcPtr(slot_tp_call) {
				// A generic __call__ is incompatible with vectorcall
				t.TpFlags &^= Py_TPFLAGS_HAVE_VECTORCALL
			}
		}
	}
	if specific != nil && !useGeneric {
		generic = specific
	}
	becomes := t.assumedPlain && generic != nil && (offset == offTpDescrGet || offset == offTpDescrSet) && slotAt(t, offset) == nil
	setSlotAt(t, offset, generic)
	if becomes {
		plainValuesChanged(ts)
	}
	return i
}

// sameWrapper reports whether the slotdefs a and b have the same wrapper
// function (d_base->wrapper == p->wrapper).
func sameWrapper(a, b *wrapperbase) bool {
	if a.wrapper != nil || b.wrapper != nil {
		return funcPtr(a.wrapper) == funcPtr(b.wrapper)
	}
	return funcPtr(a.wrapperKw) == funcPtr(b.wrapperKw)
}

// methodDefFuncPtr returns the pointer of the function of ml.
func methodDefFuncPtr(ml *PyMethodDef) unsafe.Pointer {
	switch f := ml.MlMeth.(type) {
	case methNoargs:
		return funcPtr(f)
	case methO:
		return funcPtr(f)
	case methVarargs:
		return funcPtr(f)
	case methVarargsKw:
		return funcPtr(f)
	case methFastcall:
		return funcPtr(f)
	case methFastcallKw:
		return funcPtr(f)
	}
	return nil
}

// update_slots_callback updates in type the slots whose slotdefs start at
// the indices pp.
func update_slots_callback(ts *ThreadState, t *TypeObject, pp []int) int {
	for _, i := range pp {
		update_one_slot(ts, t, i, nil)
	}
	return 0
}

// update_slot updates the slots after assignment to a class (type)
// attribute.
func update_slot(ts *ThreadState, t *TypeObject, name *StrObject) int {
	var pp []int
	for i := range slotdefs {
		// bpo-40521: Using interned strings.
		if _PyUnicode_EqualToASCIIString(name, slotdefs[i].name) {
			j := i
			for j > 0 && slotdefs[j-1].offset == slotdefs[i].offset {
				j--
			}
			pp = append(pp, j)
		}
	}
	if pp == nil {
		return 0 // Not an attribute that affects any slots
	}
	return update_subclasses(ts, t, name, pp, &slotUpdate{})
}

// slotUpdate is the walk of update_slot over the subclasses. orochi: C visits
// a class once for each way to it, and a few tens of classes can have more
// ways than a computer walks. The walk cannot stop in the middle: the class has
// its attribute already, and the slots of its subclasses would never follow. So
// from visit slotUpdateVisits on, it visits each class at most once more: it
// looks the slots up in the MRO of the class, where each visit finds the same.
type slotUpdate struct {
	visits int
	seen   map[*TypeObject]bool
}

const slotUpdateVisits = 1 << 10

// again reports whether the walk is to visit t, for the first time or again.
func (u *slotUpdate) again(t *TypeObject) bool {
	if u.visits < slotUpdateVisits {
		u.visits++
		return true
	}
	if u.seen[t] {
		return false
	}
	if u.seen == nil {
		u.seen = make(map[*TypeObject]bool)
	}
	u.seen[t] = true
	return true
}

// update_subclasses calls update_slots_callback for type and its
// subclasses, except those that define name.
//
// orochi: C's update_subclasses and recurse_down_subclasses call each other.
// The loop visits the classes in the same order (see type_modified_unlocked).
func update_subclasses(ts *ThreadState, t *TypeObject, attrName *StrObject, pp []int, u *slotUpdate) int {
	if update_slots_callback(ts, t, pp) < 0 {
		return -1
	}
	var todo []*TypeObject
	push := func(t *TypeObject) {
		n := len(todo)
		todo = append(todo, subclassesOf(ts, t)...)
		slices.Reverse(todo[n:])
	}
	for push(t); len(todo) != 0; {
		subclass := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if !u.again(subclass) {
			continue
		}
		// Avoid recursing down into unaffected classes
		if subclass.TpDict != nil {
			r := PyDict_Contains(ts, subclass.TpDict.value(), attrName.value())
			if r < 0 {
				return -1
			}
			if r > 0 {
				continue
			}
		}
		if update_slots_callback(ts, subclass, pp) < 0 {
			return -1
		}
		push(subclass)
	}
	return 0
}

// fixup_slot_dispatchers stores the proper functions in the slot
// dispatches at class (type) definition time, based upon which operations
// the class overrides in its dict.
func fixup_slot_dispatchers(ts *ThreadState, t *TypeObject) {
	names := slotNamesOf(ts, t)
	for i := range slotGroups {
		if g := &slotGroups[i]; names.hasAny(&g.names) || g.offset == offTpIternext {
			update_one_slot(ts, t, g.first, &names)
		} else {
			setSlotAt(t, g.offset, nil) // as update_one_slot does without a name
		}
	}
	shareBaseSlots(t)
}

// update_all_slots updates every slot of type.
func update_all_slots(ts *ThreadState, t *TypeObject) {
	// Clear the VALID_VERSION flag of 'type' and all its subclasses.
	type_modified_unlocked(ts, t)
	for i := range slotdefs {
		// update_slot returns int but can't actually fail
		update_slot(ts, t, internedStr(ts, slotdefs[i].name))
	}
}

// slot_inherited reports whether the slot of slotdef that holds slot is
// the one type inherited from its base.
//
// orochi: slot is the function value in the slot, not a pointer to it;
// the slots inherited in pairs are told by slotdef's offset.
func slot_inherited(t *TypeObject, slotdef *wrapperbase, slot unsafe.Pointer) bool {
	slotBase := slotAt(t.TpBase, slotdef.offset)
	if slotBase == nil || slot != slotBase {
		return false
	}

	// Some slots are inherited in pairs.
	if slotdef.offset == offTpHash {
		return funcPtr(t.TpRichcompare) == funcPtr(t.TpBase.TpRichcompare)
	} else if slotdef.offset == offTpRichcompare {
		return funcPtr(t.TpHash) == funcPtr(t.TpBase.TpHash)
	}

	// It must be inherited (see type_ready_inherit()).
	return true
}

// add_operators adds the slot wrappers of the slots that type fills to its
// dict (the opposite of fixup_slot_dispatchers).
func add_operators(ts *ThreadState, t *TypeObject) int {
	dict := t.TpDict.value()
	strs := slotNameStrs(ts)
	static := t.TpFlags&_Py_TPFLAGS_STATIC_BUILTIN != 0
	// orochi: the slots are found first, so that the dict of a static type
	// gets the size that it needs, with what type_ready_fill_dict adds. own
	// has their indexes in slotdefs.
	own := make([]int, 0, 128)
	for i := range slotdefs {
		p := &slotdefs[i]
		if p.wrapper == nil && p.wrapperKw == nil {
			continue
		}
		ptr := slotAt(t, p.offset)
		if ptr == nil {
			continue
		}
		// Also ignore when the type slot has been inherited.
		if static && !t.specSlots &&
			t.TpBase != nil &&
			slot_inherited(t, p, ptr) {
			continue
		}
		own = append(own, i)
	}
	if static {
		reserveStaticDict(ts, t.TpDict, len(own)+len(t.TpMethods)+len(t.TpMembers)+len(t.TpGetset)+1)
	}
	for _, i := range own {
		p := &slotdefs[i]
		ptr := slotAt(t, p.offset)
		name := strs[i].value()
		r := PyDict_Contains(ts, dict, name)
		if r > 0 {
			continue
		}
		if r < 0 {
			return -1
		}
		if ptr == funcPtr(PyObject_HashNotImplemented) {
			// Classes may prevent the inheritance of the tp_hash slot by
			// storing PyObject_HashNotImplemented in it. Make it visible as
			// a None value for the __hash__ attribute.
			if PyDict_SetItem(ts, dict, name, Py_None) < 0 {
				return -1
			}
		} else {
			descr := PyDescr_NewWrapper(ts, t, p, ptr)
			if PyDict_SetItem(ts, dict, name, descr) < 0 {
				return -1
			}
		}
	}
	return 0
}
