package vm

// The parts of the interpreter's instructions on objects of unknown types that
// run no Python code, for compiled code that makes the whole instruction, with
// its frame written, where these do not take the operands: ok is then false,
// and nothing has happened.
//
// orochi: none of this is CPython's.

// AOTQuickAttr is the LOAD_ATTR at pc of an attribute that is a value in the
// instance obj, or one of the class obj, as the inline cache of the instruction
// says.
func AOTQuickAttr(frame *AOTFrame, pc int, obj Value) (v Value, ok bool) {
	c := cacheAt(cast[PyCodeObject](frame.fExecutable), pc)
	tp := Py_TYPE(obj)
	for i := -1; i < 3; i++ {
		ce := c
		if i >= 0 {
			if !c.polymorphic {
				break
			}
			ce = &c.poly().entries[i]
		}
		if ce.kind != cacheAttrInstance || !attrCacheTypeValid(ce, tp) {
			continue
		}
		if ext, ok := attrCacheShape(ce, obj); ok && ext != nil && uint(ce.index) < uint(len(ext.shapeValues)) {
			v = ext.shapeValues[ce.index]
			return v, !v.IsNULL()
		}
	}
	if c.kind == cacheAttrClassObject {
		return classLoadAttrCacheHit(obj, c)
	}
	return NULL, false
}

// AOTQuickMethod is the LOAD_ATTR with the method flag at pc of the object obj
// where its inline cache has the method.
func AOTQuickMethod(frame *AOTFrame, pc int, obj Value) (meth Value, ok bool) {
	c := cacheAt(cast[PyCodeObject](frame.fExecutable), pc)
	if c.kind == cacheAttrMethod && attrCacheTypeValid(c, Py_TYPE(obj)) {
		if _, ok := attrCacheShape(c, obj); ok {
			meth = c.value.get()
			return meth, !meth.IsNULL()
		}
	}
	return NULL, false
}

// AOTQuickNext is the step of the iterator it, as AOTNext makes it; state is
// AOTIterStop for every other object.
func AOTQuickNext(ts *ThreadState, it Value) (v Value, state int) {
	if it.O == nil {
		return NULL, AOTIterStop
	}
	return AOTNext(ts, it)
}
