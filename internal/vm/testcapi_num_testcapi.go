//go:build testcapi

// Helpers of the test modules' files about containers, numbers and objects.

package vm

// testcapi_name is the use of the C string c as a name that a function of
// the C API decodes with PyUnicode_FromString: the string, or false with
// that function's UnicodeDecodeError.
//
// orochi: PyUnicode_FromString cannot fail, as it takes a Go string in
// generalized UTF-8 that its callers made; so what C does inside the
// function under test is done here, where the C string becomes a Go string.
func testcapi_name(ts *ThreadState, c cstring) (string, bool) {
	name := testcapi_cstr(c)
	if PyUnicode_DecodeUTF8(ts, name, cstring{}).IsNULL() {
		return "", false
	}
	return name, true
}
