package vm

// AOTOrd is ord(v) of the exact str v (builtin_ord); ok is false when v has
// not one character, where ord raises TypeError.
func AOTOrd(v Value) (r int64, ok bool) {
	s := asStr(v)
	if PyUnicode_GET_LENGTH(s) != 1 {
		return 0, false
	}
	return int64(PyUnicode_READ_CHAR(s, 0)), true
}
