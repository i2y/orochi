// The method suites of types that share them (TypeSlots). CPython's heap types
// hold their suites by value, 424 bytes for each class; here a class points to
// the suites of its base for as long as both have the same slots.
//
// What several types point to is never written again (TypeSlots.shared). So a
// type that gets another slot first gets a copy of its own, whether it is the
// base or the subclass, and what it stores is seen by nobody else until
// update_slot has walked over the subclasses. The suites of the static types,
// which all interpreters of the process use, are shared from the moment that the
// static types are ready.

package vm

import "unsafe"

// emptyTypeSlots are the suites of all types that fill none of their slots.
// PyType_Ready gives them to a type without suites; a type that is never readied
// names them in its literal.
var emptyTypeSlots = TypeSlots{shared: true}

// inheritableSuiteSlots are the slots of the suites that inherit_slots copies
// (COPYNUM, COPYASYNC, COPYSEQ, COPYMAP and COPYBUF in C): not am_send.
var inheritableSuiteSlots = []uintptr{
	offNbAdd, offNbSubtract, offNbMultiply, offNbRemainder, offNbDivmod, offNbPower,
	offNbNegative, offNbPositive, offNbAbsolute, offNbBool, offNbInvert, offNbLshift,
	offNbRshift, offNbAnd, offNbXor, offNbOr, offNbInt, offNbFloat, offNbInplaceAdd,
	offNbInplaceSubtract, offNbInplaceMultiply, offNbInplaceRemainder, offNbInplacePower,
	offNbInplaceLshift, offNbInplaceRshift, offNbInplaceAnd, offNbInplaceXor, offNbInplaceOr,
	offNbTrueDivide, offNbFloorDivide, offNbInplaceTrueDivide, offNbInplaceFloorDivide,
	offNbIndex, offNbMatrixMultiply, offNbInplaceMatrixMultiply,
	offAmAwait, offAmAiter, offAmAnext,
	offSqLength, offSqConcat, offSqRepeat, offSqItem, offSqAssItem, offSqContains,
	offSqInplaceConcat, offSqInplaceRepeat,
	offMpLength, offMpSubscript, offMpAssSubscript,
	offBfGetbuffer, offBfReleasebuffer,
}

// hasTruth reports whether the truth of the objects of a type with these suites is
// not always true (PyObject_IsTrue).
func (s *TypeSlots) hasTruth() bool {
	return s.NbBool != nil || s.MpLength != nil || s.SqLength != nil
}

// OwnSlots returns the method suites of t to write to: a copy that only t has
// when it shares them. The caller must not store the pointer.
func (t *TypeObject) OwnSlots() *TypeSlots {
	switch s := t.TypeSlots; {
	case s == nil:
		t.TypeSlots = &TypeSlots{}
	case s.shared:
		own := *s
		own.shared = false
		t.TypeSlots = &own
	}
	return t.TypeSlots
}

// slotPointers are the slots of TypeSlots, as pointers of function values.
type slotPointers [unsafe.Offsetof(TypeSlots{}.shared) / unsafe.Sizeof(unsafe.Pointer(nil))]unsafe.Pointer

func (s *TypeSlots) pointers() *slotPointers { return (*slotPointers)(unsafe.Pointer(s)) }

// shareSlots makes t use the suites of base.
func shareSlots(t, base *TypeObject) {
	s := base.TypeSlots
	if !s.shared { // the interpreters read those of a static type at once
		s.shared = true
	}
	t.TypeSlots = s
}

// shareBaseSlots makes t share the suites of one of its bases when those that it
// has of its own are the same.
func shareBaseSlots(t *TypeObject) {
	if t.TypeSlots.shared {
		return
	}
	for _, b := range t.TpBases.ObItem {
		if base := asType(b); *base.pointers() == *t.pointers() {
			shareSlots(t, base)
			return
		}
	}
}

// inheritSuites sets the slots that suites lacks and base defines.
func inheritSuites(suites *TypeSlots, base *TypeObject) {
	from, before := base.TypeSlots, &emptyTypeSlots
	if base.TpBase != nil {
		before = base.TpBase.TypeSlots
	}
	if from == before {
		return
	}
	to, slots, inherited := suites.pointers(), from.pointers(), before.pointers()
	for _, off := range inheritableSuiteSlots {
		i := (off - suiteSlots) / unsafe.Sizeof(to[0])
		if to[i] == nil && slots[i] != inherited[i] {
			to[i] = slots[i]
		}
	}
}

// setInheritedSuites gives t, which is not ready yet, suites: its own slots and
// those of its bases.
func setInheritedSuites(t *TypeObject, suites *TypeSlots) {
	switch base := t.TpBase; {
	case base != nil && *suites.pointers() == *base.pointers():
		shareSlots(t, base)
	case *suites.pointers() != *t.pointers():
		*t.OwnSlots().pointers() = *suites.pointers()
	}
}
