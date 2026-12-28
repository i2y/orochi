package aot

// A layout is how generated code holds the values of a kind, and how it
// takes one out of a Value and writes it to a register. A kind that a new
// operation needs has a row in layouts; the rest of the generator reads what
// it does with a kind there.
type layout struct {
	// vars are the variables that hold a value: none for None and NULL, one
	// for most kinds, several for a range and the iterators.
	vars []layoutVar
	// box is the Go expression of the Value of what the variable %s holds.
	// It is empty for a kind that is never boxed.
	box string
	// as is the function of aotrt that takes a Value and returns what the
	// variable holds, and whether the Value is of the kind. It is empty for
	// None, which has a test of its own (IsNone), for the kinds that can be
	// any object, and for those that never come out of a Value.
	as string
	// set is the start of the call that writes the value to a register of
	// the frame f: the register and the variables follow.
	set string
	// rec is the method of aotrt.Rec that writes the value to a register of
	// a record, with the same arguments.
	rec string
	// arg is the guard of a parameter of the kind (Func.Args). It is empty
	// for the kinds that no parameter has.
	arg string
}

// layoutVar is a variable of a layout: the end of its name and its Go type.
type layoutVar struct{ suffix, typ string }

// valueLayout is the layout of a kind whose values are held as Values: as and
// arg are those of layout.
func valueLayout(box, as, arg string) layout {
	return layout{[]layoutVar{{"v", "aotrt.Value"}}, box, as, "aotrt.SetValue(f", "Value", arg}
}

// seqIter are the variables of the iterator of a list, a tuple or a str: the
// sequence, and the index of the next item or -1.
var seqIter = []layoutVar{{"sq", "aotrt.Value"}, {"ix", "int64"}}

var layouts = [lastKind + 1]layout{
	KindInt:   {[]layoutVar{{"i", "int64"}}, "aotrt.Int(%s)", "AsInt", "aotrt.SetInt(f", "Int", "ArgInt"},
	KindFloat: {[]layoutVar{{"f", "float64"}}, "aotrt.Float(%s)", "AsFloat", "aotrt.SetFloat(f", "Float", "ArgFloat"},
	KindBool:  {[]layoutVar{{"b", "bool"}}, "aotrt.Bool(%s)", "AsBool", "aotrt.SetBool(f", "Bool", "ArgBool"},
	KindNone:  {nil, "aotrt.None()", "", "aotrt.SetNone(f", "None", ""},
	KindNull:  {nil, "", "", "aotrt.SetNull(f", "", ""},

	KindFunc:       valueLayout("", "", ""),
	KindMathModule: valueLayout("", "", ""),
	KindModule:     valueLayout("", "", ""),
	KindMathFunc:   valueLayout("", "", ""),
	KindBuiltin:    valueLayout("", "", ""),
	KindSelf:       valueLayout("", "", ""),
	KindClass:      valueLayout("", "", ""),
	KindBound:      valueLayout("", "", ""),
	KindCell:       valueLayout("%s", "", ""),

	// A method of a builtin type is known from the type of its object: its
	// Value is made where a register gets it (funcGen.methodValue).
	KindMethod: {nil, "", "", "aotrt.SetValue(f", "Value", ""},
	// The function of a generator expression in place is made there too
	// (funcGen.genexp).
	KindGenexp: {nil, "", "", "aotrt.SetValue(f", "Value", ""},

	KindList:      valueLayout("%s", "AsList", "ArgList"),
	KindTuple:     valueLayout("%s", "AsTuple", "ArgTuple"),
	KindStr:       valueLayout("%s", "AsStr", "ArgStr"),
	KindBytes:     valueLayout("%s", "AsBytes", "ArgBytes"),
	KindByteArray: valueLayout("%s", "AsByteArray", "ArgByteArray"),
	KindDict:      valueLayout("%s", "AsDict", "ArgDict"),
	KindSet:       valueLayout("%s", "AsSet", "ArgSet"),
	KindDeque:     valueLayout("%s", "AsDeque", "ArgDeque"),
	KindInstance:  valueLayout("%s", "", "ArgAny"),
	KindOptional:  valueLayout("%s", "", "ArgAny"),
	KindObject:    valueLayout("%s", "", "ArgAny"),
	KindDef:       valueLayout("%s", "", "ArgAny"),

	// A range: its start, stop and step.
	KindRange: {[]layoutVar{{"lo", "int64"}, {"hi", "int64"}, {"st", "int64"}}, "", "", "aotrt.SetRange(ts, f", "Range", ""},
	// A slice: its start, stop and step.
	KindSlice: {[]layoutVar{{"lo", "int64"}, {"hi", "int64"}, {"st", "int64"}}, "", "", "aotrt.SetSlice(f", "Slice", ""},
	// The str of an int: the int.
	KindIntStr: {[]layoutVar{{"n", "int64"}}, "aotrt.IntStr(%s)", "", "aotrt.SetIntStr(f", "IntStr", ""},
	// The iterator of a range: the next item, the step, the items left.
	KindRangeIter: {[]layoutVar{{"nx", "int64"}, {"sp", "int64"}, {"ln", "int64"}}, "", "", "aotrt.SetRangeIter(f", "RangeIter", ""},
	KindListIter:  {seqIter, "", "", "aotrt.SetListIter(f", "ListIter", ""},
	KindTupleIter: {seqIter, "", "", "aotrt.SetTupleIter(f", "TupleIter", ""},
	KindStrIter:   {seqIter, "", "", "aotrt.SetStrIter(f", "StrIter", ""},
	KindBytesIter: {seqIter, "", "", "aotrt.SetBytesIter(f", "BytesIter", ""},
	KindView:      valueLayout("%s", "", ""),
	KindIter:      valueLayout("%s", "", ""),
	// The two items of the tuple.
	KindPair: {[]layoutVar{{"pa", "aotrt.Value"}, {"pb", "aotrt.Value"}}, "", "", "aotrt.SetPair(f", "Pair", ""},
	KindEnum: {[]layoutVar{{"n", "int64"}, {"sq", "aotrt.Value"}, {"ix", "int64"}}, "", "", "aotrt.SetEnum(f", "Enum", ""},
	KindZip:  {[]layoutVar{{"sq", "aotrt.Value"}, {"ix", "int64"}, {"sr", "aotrt.Value"}, {"iy", "int64"}}, "", "", "aotrt.SetZip(f", "Zip", ""},
}
