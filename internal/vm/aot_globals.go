package vm

// AOTSetGlobal does the STORE_GLOBAL at pc of frame, whose name is
// co_names[nameIndex], and reports whether it did. It does nothing when the
// store can run Python code (a dict that is not exact or has keys that are no
// strs) or fails: the interpreter runs the instruction then.
func AOTSetGlobal(ts *ThreadState, frame *AOTFrame, pc, nameIndex int, v Value) bool {
	code := cast[PyCodeObject](frame.fExecutable)
	globals := frame.fGlobals
	if globals == nil || !PyAnyDict_CheckExact(globals.value()) || !DK_IS_UNICODE(globals.maKeys) {
		return false
	}
	if storeDictWithCache(ts, globals, code.coNames.ObItem[nameIndex], v, cacheAt(code, pc)) != 0 {
		PyErr_Clear(ts)
		return false
	}
	return true
}
