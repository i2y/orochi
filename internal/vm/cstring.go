// The C strings that may be NULL: the const char *encoding and errors
// arguments of the codec functions of Python/codecs.c,
// Objects/unicodeobject.c and Modules/_codecsmodule.c of CPython 3.14.6,
// where NULL (the default codec or error handler) differs from the empty
// string (a name that no codec or error handler has).

package vm

// cstring is a C string that may be NULL. Its zero value, cstring{}, is
// NULL; cstr(s) is the string s, which may be empty. It holds the string
// as it is, so making one allocates nothing.
type cstring struct {
	s  string
	ok bool
}

// cstr returns the C string s (not NULL).
func cstr(s string) cstring { return cstring{s, true} }

// isNULL reports whether c is NULL.
func (c cstring) isNULL() bool { return !c.ok }

// arg_as_cstr is arg_as_str (unicode_methods.go), Argument Clinic's
// conversion of a str argument to a C string, storing the C string in a
// cstring: for the parameters whose C string is NULL when the argument is
// missing.
func arg_as_cstr(ts *ThreadState, fname, displayname string, arg Value, out *cstring) bool {
	var s string
	if !arg_as_str(ts, fname, displayname, arg, &s) {
		return false
	}
	*out = cstr(s)
	return true
}
