package vm

// The parts of the interpreter's instructions on objects of unknown types that
// run no Python code, for compiled code that makes the whole instruction, with
// its frame written, where these do not take the operands: ok is then false,
// and nothing has happened.
//
// orochi: none of this is CPython's.

// AOTQuickAttr is the LOAD_ATTR at pc of an attribute that is a value in the
// instance obj, as the inline cache of the instruction says.
func AOTQuickAttr(frame *AOTFrame, pc int, obj Value) (v Value, ok bool) {
	c := &asCode(frame.fExecutable).coCaches[pc]
	tp := Py_TYPE(obj)
	for i := -1; i < 3; i++ {
		ce := c
		if i >= 0 {
			if c.poly == nil {
				break
			}
			ce = &c.poly.entries[i]
		}
		if ce.kind != cacheAttrInstance || !attrCacheTypeValid(ce, tp) {
			continue
		}
		if ext, ok := attrCacheShape(ce, obj); ok && ext != nil && uint(ce.index) < uint(len(ext.shapeValues)) {
			v = ext.shapeValues[ce.index]
			return v, !v.IsNULL()
		}
	}
	return NULL, false
}

// AOTQuickMethod is the LOAD_ATTR with the method flag at pc of the object obj
// where its inline cache has the method.
func AOTQuickMethod(frame *AOTFrame, pc int, obj Value) (meth Value, ok bool) {
	c := &asCode(frame.fExecutable).coCaches[pc]
	if c.kind == cacheAttrMethod && attrCacheTypeValid(c, Py_TYPE(obj)) {
		if _, ok := attrCacheShape(c, obj); ok {
			meth = c.value.get()
			return meth, !meth.IsNULL()
		}
	}
	return NULL, false
}

// AOTQuickNext is the step of the iterator it, as AOTNext makes it; state is
// AOTIterStop for every other object, and for an iterator of the globals of
// frame, of which compiled code can hold newer values.
func AOTQuickNext(ts *ThreadState, frame *AOTFrame, it Value) (v Value, state int) {
	if it.O == nil || aotIteratesGlobals(frame, it) {
		return NULL, AOTIterStop
	}
	return AOTNext(ts, it)
}

func aotIteratesGlobals(frame *AOTFrame, it Value) bool {
	switch it.O.ObType {
	case &PyDictIterKey_Type, &PyDictIterValue_Type, &PyDictIterItem_Type:
		return cast[dictiterobject](it.O).diDict == frame.fGlobals
	case &PyEnum_Type:
		return aotIteratesGlobals(frame, cast[enumobject](it.O).en_sit)
	case &PyZip_Type:
		for _, x := range aotZipSafe(it) {
			if aotIteratesGlobals(frame, x) {
				return true
			}
		}
	}
	return false
}
