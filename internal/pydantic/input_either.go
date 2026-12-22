// Translates EitherString, EitherInt and EitherFloat of
// src/input/return_enums.rs: what the input methods return for a str, an int
// and a float, before anybody needs a Python object.

package pydantic

import (
	"math/big"

	"github.com/i2y/orochi/internal/vm"
)

// eitherStr is EitherString: the str py, or the text s when py is NULL. ascii
// says that all bytes of s are known to be below 0x80.
type eitherStr struct {
	py    Value
	s     string
	ascii bool
}

// text is as_cow: the UTF-8 of the str, or string_unicode.
func (e eitherStr) text(ts *TS) (string, *valError) {
	if e.py.IsNULL() {
		return e.s, nil
	}
	return strText(ts, e.py)
}

// object is as_py_string: the str, or NULL with an exception set.
func (e eitherStr) object(ts *TS, cache stringCacheMode) Value {
	if !e.py.IsNULL() {
		return e.py
	}
	return newPyString(ts, e.s, e.ascii, cache)
}

// eitherInt is EitherInt: the object py, or else big, or else i.
type eitherInt struct {
	py  Value
	i   int64
	big *big.Int
}

// object returns the int as a Python object.
func (e eitherInt) object() Value {
	switch {
	case !e.py.IsNULL():
		return e.py
	case e.big != nil:
		return vm.PyLong_FromBig(e.big)
	}
	return vm.PyLong_FromLongLong(e.i)
}

// intoI64 is into_i64, with the error int_parsing_size.
func (e eitherInt) intoI64(ts *TS) (int64, *valError) {
	if e.py.IsNULL() && e.big == nil {
		return e.i, nil
	}
	v := e.object()
	i, ok := tryI64(ts, v)
	if !ok {
		return 0, newValErrorValue(errIntParsingSize(), inputValue{py: v})
	}
	return i, nil
}

// asBool is as_bool: ok is false when the int is neither 0 nor 1.
func (e eitherInt) asBool(ts *TS) (b, ok bool) {
	i := e.i
	if !e.py.IsNULL() || e.big != nil {
		if i, ok = tryI64(ts, e.object()); !ok {
			return false, false
		}
	}
	return i == 1, i == 0 || i == 1
}

// eitherFloat is EitherFloat: the float object py, or f when py is NULL.
type eitherFloat struct {
	f  float64
	py Value
}

// asF64 is as_f64.
func (e eitherFloat) asF64() float64 {
	if e.py.IsNULL() {
		return e.f
	}
	return vm.PyFloat_AS_DOUBLE(e.py)
}

// object returns the float as a Python object.
func (e eitherFloat) object() Value {
	if e.py.IsNULL() {
		return vm.PyFloat_FromDouble(e.f)
	}
	return e.py
}
