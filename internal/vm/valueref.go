// References to values in one word (orochi's own).

package vm

// valueRef is a Value in one word, for the fields of an object that nearly always
// hold another object or NULL: the second word of a Value is only used by the ints
// and floats that are held in it. One of these goes into a boxedNumber.
//
// The zero valueRef is NULL.
type valueRef struct{ o *Object }

// boxedNumber holds the int or float of a valueRef. It is never a value: only
// valueRef.value sees it.
type boxedNumber struct {
	Object
	number Value
}

var boxedNumber_Type = TypeObject{TpName: "boxed number", TypeSlots: &emptyTypeSlots}

// valueRefOf returns v as a valueRef.
func valueRefOf(v Value) valueRef {
	if v.O == smallIntObject || v.O == floatObject {
		return boxNumber(v)
	}
	return valueRef{v.O}
}

//go:noinline
func boxNumber(v Value) valueRef {
	return valueRef{&(&boxedNumber{Object: Object{ObType: &boxedNumber_Type}, number: v}).Object}
}

// value returns the Value of r.
func (r valueRef) value() Value {
	if r.o != nil && r.o.ObType == &boxedNumber_Type {
		return cast[boxedNumber](r.o).number
	}
	return Value{O: r.o}
}

// isNULL reports whether r is NULL.
func (r valueRef) isNULL() bool { return r.o == nil }
