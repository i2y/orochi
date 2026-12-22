// The errors of the validators and their locations. Translates
// src/errors/line_error.rs and src/errors/location.rs.

package pydantic

import (
	"strconv"
	"strings"

	"github.com/i2y/orochi/internal/pydantic/jiter"
	"github.com/i2y/orochi/internal/vm"
)

// valErrKind is the variant of a ValError.
type valErrKind uint8

const (
	lineErrors    valErrKind = iota + 1 // LineErrors: lines says what is wrong with the input
	internalErr                         // InternalErr: a Python exception is set on the thread state
	omitErr                             // Omit: a validator raised PydanticOmit
	useDefaultErr                       // UseDefault: a validator raised PydanticUseDefault
)

// valError is ValError, the error of a ValResult. A nil *valError is Ok.
type valError struct {
	kind  valErrKind
	lines []lineError
}

// The errors without lines have no state: one of each is enough.
var (
	errInternal   = &valError{kind: internalErr}
	errOmit       = &valError{kind: omitErr}
	errUseDefault = &valError{kind: useDefaultErr}
)

// lineError is ValLineError.
type lineError struct {
	typ errorType
	// loc is reversed: the outermost item is the last.
	loc   location
	input inputValue
}

// newValError is ValError::new.
func newValError(typ errorType, in input) *valError {
	return newValErrorValue(typ, in.asErrorValue())
}

// newValErrorLoc is ValError::new_with_loc.
func newValErrorLoc(typ errorType, in input, item locItem) *valError {
	return newValError(typ, in).withOuterLocation(item)
}

// newValErrorValue is ValError::new_custom_input.
func newValErrorValue(typ errorType, value inputValue) *valError {
	// One allocation holds the error and its line.
	e := &struct {
		valError
		line [1]lineError
	}{line: [1]lineError{{typ: typ, input: value}}}
	e.kind = lineErrors
	e.lines = e.line[:]
	return &e.valError
}

// newValErrorLines is ValError::LineErrors(lines).
func newValErrorLines(lines []lineError) *valError {
	return &valError{kind: lineErrors, lines: lines}
}

// withOuterLocation is with_outer_location: it adds item to the locations of
// the lines of e, in place, and returns e.
func (e *valError) withOuterLocation(item locItem) *valError {
	for i := range e.lines {
		e.lines[i].withOuterLocation(item)
	}
	return e
}

// withOuterLocation adds item to the location of the line, in place.
func (l *lineError) withOuterLocation(item locItem) {
	if l.loc == nil {
		l.loc = make(location, 0, 3)
	}
	l.loc = append(l.loc, item)
}

// firstLocItem is first_loc_item: the outermost item of the location.
func (l *lineError) firstLocItem() (locItem, bool) {
	if len(l.loc) == 0 {
		return locItem{}, false
	}
	return l.loc[len(l.loc)-1], true
}

// inputValue is InputValue, the input that an error shows: a Python object, or
// the JSON value js when that is not nil.
type inputValue struct {
	py Value
	js *jiter.Value
}

// toPython returns the input as an object, or NULL with an exception set.
func (v inputValue) toPython(ts *TS) Value {
	if v.js != nil {
		return jsonToPython(ts, v.js)
	}
	return v.py
}

// location is Location, from the innermost item to the outermost: errors get
// their outer items one after the other, and append is quicker than an insert.
type location []locItem

// locItem is LocItem: a text (S and PyS) or an integer (I).
type locItem struct {
	// py is the str that has the text, as the user gave it (PyS), or NULL.
	py    Value
	text  string
	index int64
	isInt bool
}

func locText(s string) locItem { return locItem{text: s} }
func locInt(i int64) locItem   { return locItem{index: i, isInt: true} }

// locPyStr is a text that is there as the str v already, such as an alias: the
// location has this object, which can be of a subclass of str.
func locPyStr(v Value, s string) locItem { return locItem{py: v, text: s} }

// equal reports whether the items name the same place.
func (l locItem) equal(o locItem) bool {
	return l.isInt == o.isInt && l.index == o.index && l.text == o.text
}

// locFromPython is LocItem::from for an object: a str, an int of 64 bits, or
// the repr of anything else.
func locFromPython(ts *TS, v Value) locItem {
	if vm.PyUnicode_Check(v) {
		return locText(toStringLossy(v))
	}
	if i, ok := tryI64(ts, v); ok {
		return locInt(i)
	}
	return locText(safeRepr(ts, v))
}

func (l locItem) toPython() Value {
	if l.isInt {
		return vm.PyLong_FromLong(l.index)
	}
	if !l.py.IsNULL() {
		return l.py
	}
	return vm.PyUnicode_FromString(l.text)
}

// writeTo writes the item as the text of an error has it.
func (l locItem) writeTo(b *strings.Builder) {
	switch {
	case l.isInt:
		b.WriteString(strconv.FormatInt(l.index, 10))
	case strings.Contains(l.text, "."):
		b.WriteString("`" + l.text + "`")
	default:
		b.WriteString(l.text)
	}
}

// toPython returns the location as a tuple, from the outermost item on.
func (loc location) toPython() Value {
	t := vm.PyTuple_New(len(loc))
	for i, item := range loc {
		t.ObItem[len(loc)-1-i] = item.toPython()
	}
	return vm.ValueOf(t)
}

// writeTo is Location's Display without the line end that follows a location
// that has items.
func (loc location) writeTo(b *strings.Builder) {
	for i := len(loc) - 1; i >= 0; i-- {
		loc[i].writeTo(b)
		if i != 0 {
			b.WriteByte('.')
		}
	}
}

// locationFromPython is Location's try_from: v is what Python code gave as
// loc, or NULL. It returns false with TypeError set when v is no location.
func locationFromPython(ts *TS, v Value) (location, bool) {
	if v.IsNULL() {
		return nil, true
	}
	var loc location
	switch {
	case vm.PyTuple_Check(v):
		items := vm.ObjectOf[vm.TupleObject](v).ObItem
		loc = make(location, 0, len(items))
		for _, item := range items {
			loc = append(loc, locFromPython(ts, item))
		}
	case vm.PyList_Check(v):
		// The repr of an item can change the list.
		l := vm.ObjectOf[vm.ListObject](v)
		n := len(l.ObItem)
		loc = make(location, 0, n)
		for i := 0; i < n && i < len(l.ObItem); i++ {
			loc = append(loc, locFromPython(ts, l.ObItem[i]))
		}
	default:
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "Location must be a list or tuple of strings and ints")
		return nil, false
	}
	if len(loc) == 0 {
		return nil, true
	}
	for i, j := 0, len(loc)-1; i < j; i, j = i+1, j-1 {
		loc[i], loc[j] = loc[j], loc[i]
	}
	return loc, true
}
