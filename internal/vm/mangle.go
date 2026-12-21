// Translates _Py_IsPrivateName and _Py_Mangle of Python/symtable.c of
// CPython 3.15.3: the name mangling of private names, which __slots__,
// pickle and the __reduce__ of methods also apply.

package vm

import "math"

// _Py_IsPrivateName reports whether ident is a private name: it starts
// with two underscores but does not end with two.
func _Py_IsPrivateName(ident Value) bool {
	if !PyUnicode_Check(ident) {
		return false
	}
	id := asStr(ident)
	nlen := PyUnicode_GET_LENGTH(id)
	if nlen < 3 ||
		PyUnicode_READ_CHAR(id, 0) != '_' ||
		PyUnicode_READ_CHAR(id, 1) != '_' {
		return false
	}
	if PyUnicode_READ_CHAR(id, nlen-1) == '_' &&
		PyUnicode_READ_CHAR(id, nlen-2) == '_' {
		return false /* Don't mangle __whatever__ */
	}
	return true
}

// _Py_Mangle mangles the private name ident in the class privateobj:
// __private becomes _classname__private.
func _Py_Mangle(ts *ThreadState, privateobj, ident Value) Value {
	// Name mangling: __private becomes _classname__private. This is
	// independent from how the name is used.
	id := asStr(ident)
	nlen := PyUnicode_GET_LENGTH(id)
	// orochi: C reads the terminating NUL past a name of one character.
	readChar := func(s *StrObject, n, i int) rune {
		if i >= n {
			return 0
		}
		return PyUnicode_READ_CHAR(s, i)
	}
	if privateobj.IsNULL() || !PyUnicode_Check(privateobj) ||
		readChar(id, nlen, 0) != '_' || readChar(id, nlen, 1) != '_' {
		return ident
	}
	priv := asStr(privateobj)
	plen := PyUnicode_GET_LENGTH(priv)
	// Don't mangle __id__ or names with dots.
	//
	// The only time a name with a dot can occur is when we are compiling
	// an import statement that has a package name.
	if (PyUnicode_READ_CHAR(id, nlen-1) == '_' && PyUnicode_READ_CHAR(id, nlen-2) == '_') ||
		findChar(id, '.', 0, nlen) != -1 {
		return ident // Don't mangle __whatever__
	}
	// Strip leading underscores from class name
	ipriv := 0
	for ipriv < plen && PyUnicode_READ_CHAR(priv, ipriv) == '_' {
		ipriv++
	}
	if ipriv == plen {
		return ident // Don't mangle if class is just underscores
	}
	if nlen+(plen-ipriv) >= math.MaxInt-1 {
		PyErr_SetString(ts, PyExc_OverflowError, "private identifier too large to be mangled")
		return NULL
	}
	// ident = "_" + priv[ipriv:] + ident
	return unicodeJoin([]*StrObject{unicode_char('_'), PyUnicode_Substring(priv, ipriv, plen), id}).value()
}

// findChar returns the index of the first ch in s[start:end], or -1.
func findChar(s *StrObject, ch rune, start, end int) int {
	for i := start; i < end; i++ {
		if PyUnicode_READ_CHAR(s, i) == ch {
			return i
		}
	}
	return -1
}
