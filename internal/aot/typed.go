package aot

import (
	"fmt"
	"slices"
	"strings"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file defines the typed form of an accepted function: what the Go
// generator reads. The comments state two kinds of things: what the picker
// proved about the compiled path (the path on which no stop condition
// holds, so that every operation's result has the static type of the
// analysis), and what the generated code must do to stay on it (test the
// stop conditions, keep the values, write them back). When a stop
// condition of an instruction holds, the compiled code leaves that path: it
// writes the registers back to the frame and continues in the interpreter,
// which from then on may compute values of other types (a big int after an
// overflow); nothing below describes the interpreter's continuation.

// Kind is the kind of a static type.
type Kind uint8

// The kinds. The data kinds (IsData) are the only ones a local, an argument
// or a return value has; the others are held only by temporaries between
// the instruction that makes them and the one that consumes them.
const (
	// KindNever is no type: a register that holds no value the compiled
	// code knows of (see Slot), or the return type of a function whose
	// compiled code never returns normally.
	KindNever Kind = iota
	// KindInt is an int whose value fits in int64, which the interpreter
	// holds inline (Value with O == smallIntObject): not a bool, not an
	// instance of a subclass of int, not a big int. Generated code holds an
	// int64.
	KindInt
	// KindFloat is a float, held inline (O == floatObject). Generated code
	// holds a float64 whose bits are the float's (NaN payloads and the sign
	// of zero included).
	KindFloat
	// KindBool is True or False. Generated code holds a Go bool and boxes
	// it to Py_True or Py_False.
	KindBool
	// KindNone is None.
	KindNone
	// KindNull is NULL, which LoadNull writes into the self slot of a call
	// (register B+1 of the Call): the interpreter's NULL, not None.
	KindNull
	// KindFunc is the function object of an accepted function of the
	// program, which LoadGlobal or LoadMethod loaded (Type.Name: the
	// function's qualname for Pick; in a Program, module:qualname).
	KindFunc
	// KindMathModule is the module math, which LoadGlobal loaded.
	KindMathModule
	// KindModule is a module of the program, which LoadGlobal loaded
	// (Type.Name: its module name).
	KindModule
	// KindMathFunc is a function of the module math, which LoadMethod
	// loaded (Type.Name: its name in math), with KindNull in the register
	// after it.
	KindMathFunc
	// KindBuiltin is a builtin function or type, which LoadGlobal loaded
	// (Type.Name: one of Builtins).
	KindBuiltin
	// KindRange is the range object that a Call of the builtin range made
	// of 1 to 3 arguments of KindInt. Only GetIter reads it.
	KindRange
	// KindRangeIter is the iterator of a KindRange, which GetIter made: on
	// the compiled path always the interpreter's int64 range iterator
	// (PyRangeIter_Type, as fast_range_iter makes it), since GetIter stops
	// where range_iter would make a longrange_iterator (StopLongRange).
	// Only ForIter reads it. Its values are those of the range, int64s.
	KindRangeIter
	// KindList is an exact list (Py_IS_TYPE of PyList_Type, not an instance
	// of a subclass) whose items are meant to be of the kind Type.Elem
	// (KindInt, KindFloat or KindBool), as its annotation list[T] or the
	// display that made it says. Nothing makes that so: code that ran in
	// the interpreter can store anything into the list. So the compiled
	// code checks each item that it reads (StopItemType), and an item that
	// it stores may be of any data kind. Generated code holds the list's
	// Value.
	KindList
	// KindTuple is an exact tuple (Py_IS_TYPE of PyTuple_Type) whose items
	// are meant to be of the kind Type.Elem, as KindList's are: from an
	// annotation tuple[T, ...] (or tuple[T, ..., T]) or a display. Its
	// items too are checked where they are read. Generated code holds the
	// tuple's Value.
	KindTuple
	// KindListIter is the iterator of a KindList that GetIter made: the
	// interpreter's list_iterator (_PyListIterObject). Only ForIter reads
	// it; its items are checked as they are read, and are of the kind
	// Type.Elem on the compiled path. Generated code holds the list's Value
	// and the index of the next item (itIndex), -1 once the iterator is
	// exhausted (itSeq NULL).
	KindListIter
	// KindTupleIter is the iterator of a KindTuple that GetIter made: the
	// interpreter's tuple_iterator (_PyTupleIterObject), held as
	// KindListIter is. The index -1 is the exhausted iterator, whose itSeq
	// is NULL.
	KindTupleIter
	// KindObject is any object, not NULL, of which nothing is known: a
	// value that came from code that the picker cannot type, or one that has
	// different types on the paths that meet. Generated code holds its Value.
	KindObject
	// KindStr is an exact str. Generated code holds its Value.
	KindStr
	// KindDict is an exact dict whose keys and values are meant to be of the
	// types Type.Key and Type.Elem, as a list's items are of its Elem: each
	// one is checked where it is read. Generated code holds its Value.
	KindDict
	// KindSet is an exact set whose items are meant to be of the type
	// Type.Elem, checked where they are read. Generated code holds its Value.
	KindSet
	// KindDeque is an exact collections.deque, as KindSet.
	KindDeque
	// KindInstance is any object, not NULL, that is expected to be an
	// instance of the class Type.Name of the program (module:qualname in a
	// Program, the qualname for Pick) or of a class that derives from it.
	// Nothing tests that where the value comes from (Kind.IsAny). Generated
	// code holds its Value.
	KindInstance
	// KindOptional is any object, not NULL, that is expected to be None or a
	// value of the type Type.Elem, which is neither None nor an Optional;
	// nothing tests it either. Generated code holds its Value.
	KindOptional
	// KindSelf is the self slot that the interpreter's own lookup of a
	// method fills: the object of the method, or NULL. Only the Call reads
	// it. Generated code holds its Value, which may be NULL.
	KindSelf
	// KindMethod is a method of a builtin type, which LoadMethod loaded from
	// a value of exactly that type (Type.Name: the type and the method, as in
	// list.append), with the value in the register after it: the method
	// descriptor of the type, which nothing can replace. Only the Call reads
	// it. Generated code holds nothing.
	KindMethod
	// KindStrIter is the iterator of a KindStr that GetIter made: the
	// interpreter's str_iterator or str_ascii_iterator. Only ForIter reads
	// it; its items are strs of one character. Generated code holds the str's
	// Value and the index of the next character, -1 once the iterator is
	// exhausted.
	KindStrIter
	// KindSlice is the slice that BuildSlice made of ints and None for the
	// GetItem after it, the only instruction that reads it. Generated code
	// holds the start, the stop and the step as ints, where a bound that is
	// None is what stands for it (PySlice_Unpack). A register of the frame
	// gets the slice of these ints, which selects the same items.
	KindSlice
	// KindClass is a class of the program, which LoadGlobal loaded
	// (Type.Name: its key, as in the type of its instances). Only the Call
	// reads it.
	KindClass
	// KindBound is the function that LoadMethod found for a method call on an
	// instance of a class of the program: the method that Type.Name names (the
	// key of the class, a dot and the name of the method), or one of its
	// overrides. The register after it holds the object, or NULL for a static
	// method. Only the Call reads it.
	KindBound
	// KindIntStr is the str of an int that FormatSimple made for the
	// BuildString of the same f-string, the only instruction that reads it.
	// Generated code holds the int, whose digits BuildString writes.
	KindIntStr
	// KindBytes is an exact bytes and KindByteArray an exact bytearray.
	// Generated code holds their Values.
	KindBytes
	KindByteArray
	// KindBytesIter is the iterator of a value of the type Type.Elem, one of
	// these two, that GetIter made: the interpreter's bytes_iterator or
	// bytearray_iterator. Only ForIter reads it; its items are ints.
	// Generated code holds it as a KindStrIter.
	KindBytesIter
	// KindCell is a cell: the register of a variable that is in one, which
	// holds it for the whole run of the code, or a copy for the closure of an
	// inner function. Only LoadDeref, StoreDeref, DeleteDeref, Move and
	// BuildTuple read it. Generated code has a variable for the cell of a
	// local (funcGen.cell), and holds the Value of a copy.
	KindCell
	// KindView is the view of the keys, the values or the items of a dict
	// (Type.Name: keys, values or items), whose items are of the type
	// Type.Elem. No local holds one. Generated code holds its Value.
	KindView
	// KindIter is the interpreter's iterator of a dict, a set or a view, or an
	// enumerate, a zip or a reversed list (Type.Name), whose items are meant to
	// be of the type Type.Elem. No local holds one. Generated code holds its
	// Value.
	KindIter
	// KindPair is an item of an iterator that gives tuples of two, which the
	// UnpackSequence after the ForIter takes apart, the only instruction that
	// reads it. Generated code holds the Values of the two; a register of the
	// frame gets the tuple.
	KindPair
	// KindEnum is an enumerate of a list or a tuple, and KindZip a zip of two
	// of these, with items of the type Type.Elem, a tuple. Generated code holds
	// what is in them, the number and the sequences with the indexes of their
	// next items (-1: exhausted), and makes the object where the interpreter
	// goes on.
	KindEnum
	KindZip
	// KindDef is any object, not NULL, that is expected to be a function of
	// the def or lambda Type.Name of the program (candidate.key), which code
	// makes when it runs. As with KindInstance, nothing tests that where the
	// value comes from: a call tests the callable's code. Generated code
	// holds its Value.
	KindDef
	// KindGenexp is the function of a generator expression whose code stands in
	// place of its call (fold.go): Type.Name is the index of the MakeFunction.
	// Only that call reads it. Generated code holds nothing, and makes the
	// function where the interpreter goes on.
	KindGenexp
)

// lastKind is the last of the kinds.
const lastKind = KindGenexp

var kindNames = [...]string{
	KindNever:      "never",
	KindInt:        "int",
	KindFloat:      "float",
	KindBool:       "bool",
	KindNone:       "None",
	KindNull:       "NULL",
	KindFunc:       "function",
	KindMathModule: "module math",
	KindModule:     "module",
	KindMathFunc:   "math function",
	KindBuiltin:    "builtin",
	KindRange:      "range",
	KindRangeIter:  "range iterator",
	KindList:       "list",
	KindTuple:      "tuple",
	KindListIter:   "list iterator",
	KindTupleIter:  "tuple iterator",
	KindObject:     "object",
	KindStr:        "str",
	KindDict:       "dict",
	KindSet:        "set",
	KindDeque:      "deque",
	KindInstance:   "instance",
	KindOptional:   "optional",
	KindSelf:       "self slot",
	KindMethod:     "method",
	KindStrIter:    "str iterator",
	KindSlice:      "slice",
	KindClass:      "class",
	KindBound:      "bound method",
	KindIntStr:     "str of an int",
	KindBytes:      "bytes",
	KindByteArray:  "bytearray",
	KindBytesIter:  "bytes iterator",
	KindCell:       "cell",
	KindView:       "view",
	KindIter:       "iterator",
	KindPair:       "pair",
	KindEnum:       "enumerate of a sequence",
	KindZip:        "zip of sequences",
	KindDef:        "function value",
	KindGenexp:     "generator expression",
}

func (k Kind) String() string {
	if int(k) < len(kindNames) {
		return kindNames[k]
	}
	return fmt.Sprintf("Kind(%d)", k)
}

// IsData reports whether k is a data kind, one that a local can have: int,
// float, bool, None, a container, a str, an instance, or any object.
func (k Kind) IsData() bool {
	switch k {
	case KindList, KindTuple, KindObject, KindStr, KindBytes, KindByteArray, KindDict, KindSet, KindDeque, KindInstance, KindOptional, KindDef:
		return true
	}
	return k.IsScalar()
}

// IsScalar reports whether k is int, float, bool or None: the data kinds
// whose values the generated code holds as Go values of their own.
func (k Kind) IsScalar() bool {
	return k == KindInt || k == KindFloat || k == KindBool || k == KindNone
}

// IsAny reports whether a value of kind k can be any object: of a KindObject
// nothing is known, and a KindInstance and a KindOptional only say what the
// object is expected to be. The code that relies on it tests it where it
// does. A value of any other data kind is of that kind: it was tested where
// it came from.
func (k Kind) IsAny() bool {
	return k == KindObject || k == KindInstance || k == KindOptional || k == KindDef
}

// IsSeq reports whether k is a sequence kind, list or tuple, or the
// iterator of one.
func (k Kind) IsSeq() bool {
	return k == KindList || k == KindTuple || k == KindListIter || k == KindTupleIter
}

// IsItem reports whether k is a kind of the items that the compiled code
// unpacks from a sequence: int, float or bool.
func (k Kind) IsItem() bool { return k == KindInt || k == KindFloat || k == KindBool }

// Type is a static type: a kind and, for the kinds that name one object
// (KindFunc, KindMathFunc, KindModule and KindBuiltin) or a class
// (KindInstance), the name; for the kinds that hold objects (KindList,
// KindTuple and their iterators, KindDict, KindSet, KindDeque and KindOptional) the
// type of these, Elem, and for KindDict the type of the keys, Key. Types
// are compared with Equal, not with ==, which would compare Elem and Key by
// address (the compiler refuses it).
//
// Items are the types of the items of a KindTuple whose length is known, one
// by one, and Elem is then their join (KindNever for the empty tuple). They
// are a guess as Elem is: the code tests the length where it relies on it,
// and each item that it reads. Items is nil for a tuple of any length.
//
// For KindFunc in a Program the name is module:qualname, so that functions
// of one qualname in two modules are different types; for a Report made by
// Pick it is the qualname alone. For KindModule it is the module name under
// which the program knows the module.
//
// A register of an object kind (KindFunc, KindMathModule, KindModule,
// KindMathFunc, KindBuiltin) holds the object that the global (or the
// attribute of math or of a module of the program) held when the compiled
// code loaded it, at the LoadGlobal or the LoadMethod, whose StopGlobal test
// checked that it is the object the code was compiled for; the generated code
// keeps that Value, so that it can write the register back. A register of KindRange or KindRangeIter
// must be written back as the interpreter's range object (start, stop,
// step and length as ints) or range iterator (PyRangeIter_Type with start
// the next value it gives, the step, and len the count of values it has
// not yet given). A register of KindListIter or KindTupleIter is written
// back as the interpreter's list_iterator or tuple_iterator of the same
// sequence at the same index (aotrt.SetListIter, aotrt.SetTupleIter).
type Type struct {
	_     [0]func()
	Kind  Kind
	Name  string
	Elem  *Type
	Key   *Type
	Items []Type

	// site is where the code made the container (sites.go), or nil. It says
	// nothing of the type: Equal does not look at it.
	site *site
	// class is the class that Name names, for a KindInstance: Join finds the
	// base that two classes have in common by it. It is nil for a type that
	// was made of the name alone (InstanceOf).
	class *class
	// none says of any object that the program is only seen to pass None: that
	// is no type for the code (the other value is what it is for), but what
	// the code stores somewhere is None as far as the analysis sees. Equal
	// does not look at it either.
	none bool
	// num says of any object that the program is seen to have ints for it in
	// some places and floats in others, so that neither is a guess. Equal does
	// not look at it either.
	num bool
	// long says of any object that the program is seen to have ints for it, of
	// which some are outside the int64s. Equal does not look at it either.
	long bool
}

// isNumber reports whether what is seen of a t are numbers.
func (t Type) isNumber() bool { return isNum(t.Kind) || t.num }

// typeLong is the type of an int outside the int64s.
var typeLong = Type{Kind: KindObject, num: true, long: true}

// The data types.
var (
	TypeInt   = Type{Kind: KindInt}
	TypeFloat = Type{Kind: KindFloat}
	TypeBool  = Type{Kind: KindBool}
	TypeNone  = Type{Kind: KindNone}

	TypeObject = Type{Kind: KindObject}
	TypeStr    = Type{Kind: KindStr}

	TypeBytes     = Type{Kind: KindBytes}
	TypeByteArray = Type{Kind: KindByteArray}
)

// maxTypeDepth is how deep types are nested: a type inside this many others
// is any object, so that the analysis of code that nests a container in
// itself ends.
const maxTypeDepth = 4

// typeOf returns the type of kind k whose Elem is elem and, for a dict,
// whose Key is key, cut at maxTypeDepth.
func typeOf(k Kind, elem, key *Type) Type {
	return Type{Kind: k, Elem: elem, Key: key}.cut(maxTypeDepth)
}

// ListOf, TupleOf, SetOf, DequeOf and DictOf return the types of a list, a
// tuple, a set and a deque of items of the type elem, and of a dict.
func ListOf(elem Type) Type      { return typeOf(KindList, &elem, nil) }
func TupleOf(elem Type) Type     { return typeOf(KindTuple, &elem, nil) }
func SetOf(elem Type) Type       { return typeOf(KindSet, &elem, nil) }
func DequeOf(elem Type) Type     { return typeOf(KindDeque, &elem, nil) }
func DictOf(key, elem Type) Type { return typeOf(KindDict, &elem, &key) }

// maxTupleItems is the most items of a tuple whose types are kept one by one.
const maxTupleItems = 16

// TupleOfItems returns the type of a tuple of as many items as there are
// types, one for each. Of a long tuple it says only what all items are.
func TupleOfItems(items ...Type) Type {
	var elem Type
	for _, t := range items {
		elem = Join(elem, t)
	}
	if len(items) > maxTupleItems {
		return TupleOf(elem)
	}
	return Type{Kind: KindTuple, Elem: &elem, Items: append(make([]Type, 0, len(items)), items...)}.cut(maxTypeDepth)
}

// InstanceOf returns the type of an instance of the class name of the
// program.
func InstanceOf(name string) Type { return Type{Kind: KindInstance, Name: name} }

// OptionalOf returns the type of None or a t: t itself where it says that
// already.
func OptionalOf(t Type) Type {
	switch t.Kind {
	case KindNever:
		return TypeNone
	case KindNone, KindOptional, KindObject:
		return t
	}
	return typeOf(KindOptional, &t, nil)
}

// cut returns t with every type below the depth n made any object.
func (t Type) cut(n int) Type {
	if t.within(n) {
		return t
	}
	if n <= 1 {
		return TypeObject
	}
	if t.Elem != nil {
		e := t.Elem.cut(n - 1)
		t.Elem = &e
	}
	if t.Key != nil {
		k := t.Key.cut(n - 1)
		t.Key = &k
	}
	if t.Items != nil {
		items := make([]Type, len(t.Items))
		for i, x := range t.Items {
			items[i] = x.cut(n - 1)
		}
		t.Items = items
	}
	return t
}

// within reports whether cut(n) is t itself, as it nearly always is.
func (t *Type) within(n int) bool {
	if t.Elem == nil && t.Key == nil {
		return true
	}
	if n <= 1 || t.Elem != nil && !t.Elem.within(n-1) || t.Key != nil && !t.Key.within(n-1) {
		return false
	}
	for i := range t.Items {
		if !t.Items[i].within(n - 1) {
			return false
		}
	}
	return true
}

// Equal reports whether t and u are one type.
func (t Type) Equal(u Type) bool {
	return t.Kind == u.Kind && t.Name == u.Name && equalTypes(t.Elem, u.Elem) && equalTypes(t.Key, u.Key) &&
		(t.Items == nil) == (u.Items == nil) && slices.EqualFunc(t.Items, u.Items, Type.Equal)
}

func equalTypes(t, u *Type) bool {
	if t == u {
		return true
	}
	return t != nil && u != nil && t.Equal(*u)
}

// Join returns the type of a value that is a t on some paths and a u on the
// others: the one type of both, a container of the join of the items (one by
// one for two tuples of one known length), an instance of the nearest class
// that two classes derive from, an Optional of a type and None, and any object
// otherwise. KindNever, no value, adds nothing.
func Join(t, u Type) Type {
	switch {
	case t.Kind == KindNever:
		return u
	case u.Kind == KindNever:
		return t
	case t.Equal(u):
		return t.sameSite(u)
	case t.Kind == KindNull || t.Kind == KindSelf || u.Kind == KindNull || u.Kind == KindSelf:
		return Type{Kind: KindSelf}
	case t.Kind == KindNone && u.Kind.IsData():
		return OptionalOf(u)
	case u.Kind == KindNone && t.Kind.IsData():
		return OptionalOf(t)
	case t.Kind == KindOptional || u.Kind == KindOptional:
		if t.Kind == KindOptional {
			t = *t.Elem
		}
		if u.Kind == KindOptional {
			u = *u.Elem
		}
		return OptionalOf(Join(t, u))
	case t.Kind == KindInstance && u.Kind == KindInstance:
		if c := commonBase(t.class, u.class); c != nil {
			return c.instance()
		}
	case t.Kind == u.Kind && t.Elem != nil && u.Elem != nil:
		if t.Items != nil && u.Items != nil && len(t.Items) == len(u.Items) {
			items := make([]Type, len(t.Items))
			for i := range items {
				items[i] = Join(t.Items[i], u.Items[i])
			}
			v := TupleOfItems(items...)
			v.Kind = t.Kind // a KindPair stays one
			return v
		}
		elem := Join(*t.Elem, *u.Elem)
		if t.Key == nil || u.Key == nil {
			v := typeOf(t.Kind, &elem, nil).sameSite(t).sameSite(u)
			if t.Name == u.Name {
				v.Name = t.Name // the iterator of the same kind of object
			}
			return v
		}
		key := Join(*t.Key, *u.Key)
		return typeOf(t.Kind, &elem, &key).sameSite(t).sameSite(u)
	}
	return Type{Kind: KindObject, num: t.isNumber() && u.isNumber(), long: t.long && (u.long || isIndex(u.Kind)) || u.long && isIndex(t.Kind)}
}

// sameSite returns t, which is equal to u or a join with it, with the site of
// u where t has none.
func (t Type) sameSite(u Type) Type {
	if t.site == nil {
		t.site = u.site
	}
	t.none, t.num, t.long = t.none && u.none, t.num || u.num, t.long || u.long
	return t
}

// seen returns the type of the values of the type t that the program is seen
// to have.
func (t Type) seen() Type {
	if t.none {
		return TypeNone
	}
	return t
}

func (t Type) String() string {
	switch t.Kind {
	case KindFunc:
		return "function " + t.Name
	case KindMathFunc:
		return "math." + t.Name
	case KindModule:
		return "module " + t.Name
	case KindBuiltin:
		return "builtin " + t.Name
	case KindInstance, KindMethod:
		return t.Name
	case KindDef:
		return "a function " + t.Name
	case KindClass:
		return "class " + t.Name
	case KindBound:
		return "method " + t.Name
	}
	if t.Elem == nil {
		return t.Kind.String()
	}
	switch elem := t.Elem.String(); t.Kind {
	case KindTuple:
		if t.Items == nil {
			return "tuple[" + elem + ", ...]"
		}
		items := make([]string, len(t.Items))
		for i, x := range t.Items {
			items[i] = x.String()
		}
		if len(items) == 0 {
			return "tuple[()]"
		}
		return "tuple[" + strings.Join(items, ", ") + "]"
	case KindDict:
		return "dict[" + t.Key.String() + ", " + elem + "]"
	case KindView, KindIter:
		return t.Name + " " + t.Kind.String() + "[" + elem + "]"
	case KindPair:
		return "pair[" + t.Items[0].String() + ", " + t.Items[1].String() + "]"
	case KindOptional:
		return elem + " | None"
	default:
		return t.Kind.String() + "[" + elem + "]"
	}
}

// Binding says whether a register holds a value before an instruction.
type Binding uint8

const (
	// Unset: the register holds no value the compiled code knows of. For a
	// local, it is unbound (NULL in the frame) on every path to the
	// instruction. For a temporary, no path to the instruction wrote it, or
	// the paths wrote values of different types and no later instruction
	// reads it before writing it; the generated code neither reads it nor
	// writes it back.
	Unset Binding = iota
	// Set: the register holds a value of Slot.Type on every path to the
	// instruction.
	Set
	// MaybeSet: a local that holds a value of Slot.Type on some paths to the
	// instruction and is unbound on the others. The generated code keeps a
	// flag of whether it is bound, which StopUnbound tests and the write-back
	// of the locals reads (an unbound local is written back as NULL).
	MaybeSet
)

func (b Binding) String() string {
	switch b {
	case Set:
		return "set"
	case MaybeSet:
		return "maybe set"
	}
	return "unset"
}

// Slot is what the compiled code knows of one register before an
// instruction: Type when Binding is Set or MaybeSet.
type Slot struct {
	Type    Type
	Binding Binding
}

// Equal reports whether s and u say the same.
func (s Slot) Equal(u Slot) bool { return s.Binding == u.Binding && s.Type.Equal(u.Type) }

// StopKind is a condition on which the compiled code stops: it writes the
// registers back to the frame (every local that is Set or MaybeSet and
// bound, the temporaries of Instr.Live with their values, from their
// Slots) and the index of the instruction to frame.instrPtr, and continues
// the frame in the interpreter.
//
// A stop before the instruction (every kind except the five after-call
// kinds) is tested before the compiled code performs the instruction;
// when it holds, the interpreter performs the instruction itself (raising
// the error, making the big int, handling the eval breaker, ...) and runs
// the rest of the function. The instruction has no effect in compiled code
// before its stop tests pass.
//
// The after-call kinds (StopCallError, StopCallResult, StopCallLocals,
// StopCallBreaker) belong to a Call of an accepted function and are tested,
// in this order, after the callee returned. At these stops the frame's
// locals are the truth (the compiled code wrote them before the call, and
// code that ran during it may have changed them): the compiled code writes
// back only register A and the LiveAfter temporaries. The pending kinds
// (StopPendingLocals, StopPendingBreaker) are tested after the pending
// work that the compiled code does where the interpreter checks the eval
// breaker: at the function's entry (the NOP of RESUME), at a back edge and
// after a Call of a builtin or a math function. The compiled code wrote the
// state before the work, and the frame's locals are the truth at them, so
// it writes nothing more. The after-call and the pending kinds come after
// the other kinds of an instruction (StopKind.After).
type StopKind uint8

const (
	// StopUnbound (CheckFast): the local A is unbound. The interpreter
	// raises UnboundLocalError.
	StopUnbound StopKind = iota + 1
	// StopIntOverflow: the exact integer result is outside int64. The
	// interpreter makes a big int (or raises, for <<, OverflowError or
	// MemoryError). Int operations: Add, Subtract, Multiply (and their
	// in-place forms) of two ints; FloorDivide of the most negative int64
	// by -1; Power with a non-negative exponent; Lshift; Negative of the
	// most negative int64; abs() of it; LoadConst of the result of such an
	// operation of constants, which the compiler has folded.
	StopIntOverflow
	// StopZeroDivisor: the divisor (register C of TrueDivide,
	// FloorDivide, Remainder and their in-place forms) is zero: int 0,
	// False, 0.0 or -0.0. The interpreter raises ZeroDivisionError.
	StopZeroDivisor
	// StopNegativeShift: the shift count (register C of Lshift, Rshift) is
	// negative. The interpreter raises ValueError.
	StopNegativeShift
	// StopNegativeExponent: Power of two ints (bools included) whose
	// exponent (register C) is negative. The interpreter returns a float,
	// or raises ZeroDivisionError for a zero base.
	StopNegativeExponent
	// StopFloatPow: Power where an operand is a float, when the
	// interpreter's float_pow (without the boxing) does not return a
	// float: a negative finite base and a finite exponent that is not an
	// integer (the result is complex), a zero base and a negative exponent
	// (ZeroDivisionError), or a result that overflows (OverflowError).
	StopFloatPow
	// StopIntConversion: int(x), math.floor(x) or math.ceil(x) of a float
	// x that is a NaN or an infinity (ValueError, OverflowError) or whose
	// integral result is outside int64 (the interpreter makes a big int).
	StopIntConversion
	// StopMathError: the checks of the math function (math_1, math_1a,
	// math_2, loghelper, math_fmod_impl, math_pow_impl, as the math module
	// applies them to the arguments converted to double) report an error:
	// ValueError (domain) or OverflowError (range). The interpreter calls
	// the function again and raises it.
	StopMathError
	// StopRangeZeroStep: range(a, b, c) with c == 0. The interpreter raises
	// ValueError.
	StopRangeZeroStep
	// StopLongRange (GetIter of a range): range_iter would make a
	// longrange_iterator, not the int64 iterator: the range's length is
	// above the largest int64, or start + length * step may overflow (for
	// step > 0, stop > MaxInt64 - (step - 1); for step < 0, stop < MinInt64
	// + (-1 - step); only when the range is not empty). The interpreter
	// makes the iterator and runs the loop.
	StopLongRange
	// StopWideDivide (TrueDivide of two ints or bools): an operand is 2**53
	// or more in magnitude. Below that, both convert to float64 exactly and
	// float64 division is the correctly rounded quotient that
	// long_true_divide computes; beyond it, long_true_divide's algorithm
	// differs from dividing the converted operands, so the interpreter
	// computes it.
	StopWideDivide
	// StopNaN (Add, Subtract, Multiply, TrueDivide, FloorDivide, Remainder,
	// Power and their in-place forms, with a float): the machine code may
	// give another NaN (its sign and payload) than the interpreter, which
	// computes it instead. Of two NaNs the result is the one that the machine
	// code puts first, and Go may order the operands of the interpreter's
	// a + b otherwise: + and - test after the operation that the result and
	// both operands are NaNs; // % ** test the operands before the call of
	// the interpreter's core. One register read twice (x + x) is one NaN and
	// has no such stop. A product or a quotient stops when it is a NaN: Go
	// compiles x * -1.0 and (-x) * y to instructions that change the sign of
	// the result, also of a NaN, and x * 1.0 to none, where the
	// multiplication makes a signaling NaN a quiet one. One factor or divisor
	// that is a constant of which that is not so has no such stop.
	StopNaN
	// StopGlobal (LoadGlobal; LoadMethod of math or of a module of the
	// program): a name or an attribute that the code uses does not resolve to
	// the object the code was compiled for (Instr.Global), which the runtime
	// resolves once and then compares by identity: for GlobalFunc the
	// function object that the def bound (its code the code object compiled
	// for the def, its globals this frame's), for GlobalMath the
	// interpreter's own module math, for GlobalBuiltin the interpreter's own
	// builtin, found in the builtins with the name absent from the globals; for
	// an attribute the module's type is ModuleType exactly (a module's
	// __class__ can be set to a subclass, whose descriptors take precedence
	// over the module's dict), and its dict holds math's own function or the
	// function of the module of the program.
	// It also holds when the name is not bound at all (a call before the def
	// ran: the interpreter raises NameError), and when the frame's globals
	// or builtins are not exact dicts (LoadGlobal would call a subclass's
	// __getitem__). Code that ran since the function's entry (a callee that
	// continued in the interpreter, a signal handler, another thread when
	// the GIL was released) may have rebound the name, so the test belongs
	// to every load, not only to the entry. The generated code tests all the
	// names that it uses at once (closure.go), at the first load after the
	// entry and at the first after each instruction in which Python code can
	// run, and with it at a call before which there is no such load. What it
	// loaded before other code ran is what the interpreter uses too: of a
	// builtin and of a function of math the operation is known, and of a
	// function of the program the call asks again (StopCallee).
	StopGlobal
	// StopGlobalType (LoadGlobal or LoadAttr of a variable of a module of
	// the program): the value is of another type than those that the code of
	// the module stores (GlobalVar).
	StopGlobalType
	// StopCallee (Call of an accepted function, before the call): the
	// callable is not a function whose code is the code object compiled for
	// the callee (its __code__ was replaced, which the LoadGlobal's identity
	// test does not see, or the name was rebound to another object), or the
	// Python recursion has no room left (aotrt.CanCall). The interpreter
	// performs the call. Neither monitoring nor a step budget is on where
	// compiled code runs (StopPendingBreaker, StopCallBreaker), and pending
	// work does not stop the call: the callee does it at its entry.
	StopCallee
	// StopDefault (the same, before the call): a parameter for which the
	// call has no argument has no default now, or one of another type than
	// the parameter was compiled for. The interpreter makes the call.
	StopDefault
	// StopArgument (the same, before the call): an argument of which nothing
	// is known is not of the type that the parameter was compiled for. The
	// interpreter makes the call.
	StopArgument
	// StopCRecursion: an operation in which the interpreter counts the C
	// recursion (_Py_EnterRecursiveCallTstate) and raises RecursionError when
	// too little of it is left. The C count of compiled code is one more than
	// the interpreter's at the same point (design.md, the corrections of 3.3),
	// so the runtime's test of the room (aotrt.CompareRoom) is one higher than
	// the interpreter's, and compiled code stops where the interpreter's
	// operation would raise; the interpreter performs it and raises. The
	// operations:
	//   - comparisons with a bool or None operand (Lt to Ne), which go
	//     through PyObject_RichCompare;
	//   - min and max of other values than two ints (min_max's
	//     PyObject_RichCompareBool);
	//   - math.floor and math.ceil of an int or a bool (the call of
	//     int.__floor__ or int.__ceil__);
	//   - the functions that make the text of a value (aotrt.StrRoom).
	// The call of a function of one argument (METH_O: abs, chr, sqrt, ...)
	// counts it once, for which a running frame has room. The interpreter's
	// first run of such a call, whose inline cache is empty, counts it once
	// more; compiled code does what the later ones do, from the first one on,
	// and so raises one call from Go deeper than the interpreter would.
	StopCRecursion
	// StopCallError (after the call): the callee raised. The compiled code
	// continues the frame in the interpreter at the Call with throwflag,
	// which adds this frame's traceback entry and unwinds.
	StopCallError
	// StopCallResult (after the call): the value the callee returned does
	// not have the representation of the Call's result type (a callee that
	// continued in the interpreter may return a big int, a float where an
	// int was expected, or anything after a global was rebound; any value
	// when the result type is KindNever). The compiled code writes the
	// value, as it is, into register A and continues in the interpreter at
	// the next instruction.
	StopCallResult
	// StopCallLocals (after the call): a local of the frame no longer holds
	// what the compiled code holds. Code that ran during the call (the
	// callee in the interpreter, a signal handler, another thread, a
	// debugger) can write any local of this frame through its f_locals
	// proxy (PEP 667; framelocalsproxy_setitem stores into localsplus, and
	// may bind an unbound local, though it cannot unbind one). The frame
	// held every bound local before the call (CallFunc); after it,
	// it reloads them all from the frame (a new value of the same type is
	// taken as it is), and stops when one does not have the representation
	// of its static type or is bound where the compiled code has it
	// unbound. The frame's locals are then the truth: the compiled code
	// writes the result into register A and the LiveAfter temporaries,
	// writes no local, and continues in the interpreter at the next
	// instruction.
	StopCallLocals
	// StopCallBreaker (after the call): monitoring or a step budget is on
	// after the callee returned (aotrt.NoEntry). A callee that ran in the
	// interpreter may have turned on monitoring or tracing, and the
	// interpreter would fire this frame's events from then on, or started a
	// step budget (Thread.SetMaxSteps from a host function), whose steps
	// the interpreter would count from then on. The compiled code writes
	// the result into register A and continues in the interpreter at the
	// next instruction. The other bits of the eval
	// breaker (signals, pending calls, a GIL drop request) are not tested
	// here: the interpreter too handles them only at the entry of the next
	// frame, the pending check after the next call of a builtin, or the
	// next back edge, where compiled code does the work (StopPendingLocals).
	StopCallBreaker
	// StopPendingLocals (the function's entry, a JumpBackward, or after a
	// Call of a builtin or a math function): the check of the eval breaker
	// there (RESUME's _CHECK_PERIODIC, JumpBackward's, and CALL's after a C
	// function: aotrt.Breaker, aotrt.Pending) found pending work, a signal,
	// a pending call, a GIL drop request, a scheduled collection, the frame
	// sweep, ... The compiled code wrote the state (before the entry's NOP,
	// before the JumpBackward, after the call) and did the work as the
	// interpreter does it there (aotrt.DoPending). An exception that it
	// raised unwinds the frame from the instruction. The work can run
	// Python code (a signal handler, a finalizer, another thread while the
	// GIL is dropped), which can write the frame's locals through a frame
	// object's f_locals, so DoPending compares them with the values that
	// they had before the work (vm.Is), and the compiled code stops when one
	// differs: another value, a value of another representation, a local
	// bound where the compiled code has it unbound or the other way. It stops
	// too when a temporary holds what a global held that holds something else
	// now. Unlike a call (StopCallLocals), it reloads none: it goes on only
	// with its own values, so that the Go compiler's facts about them in a
	// loop hold. The frame continues in the interpreter where the interpreter
	// goes on after the check: after the entry's NOP, at the JumpBackward's
	// target, after the call.
	StopPendingLocals
	// StopPendingBreaker (where StopPendingLocals is): monitoring or a step
	// budget is on after the pending work (aotrt.NoEntry): a signal handler
	// set a tool's events or a trace function, or another thread did while
	// the GIL was dropped, or a signal handler started a step budget. The
	// interpreter fires this frame's events, or counts its steps, from then
	// on, so the frame continues in the interpreter, as at
	// StopPendingLocals. Compiled code runs under neither: the interpreter
	// and Go enter it only where both are off (the entry guards), and it
	// tests them where they can come on, after a call of code that runs in
	// the interpreter (StopCallBreaker) and here. So neither the back edge
	// nor a call of compiled code (aotrt.CanCall) tests them.
	StopPendingBreaker
	// The stops of the operations on lists and tuples.

	// StopIndex (GetItem of a list or a tuple, StoreItem of a list): the
	// index, after the length is added to a negative one (as list_subscript
	// and the interpreter's fast path of an exact list or tuple and an int
	// add it), is outside the sequence. The interpreter raises IndexError
	// ("list index out of range", "tuple index out of range", "list
	// assignment index out of range"). The stop is before the instruction,
	// which has no effect when it fails.
	StopIndex
	// StopItemType (GetItem, ForIter and UnpackSequence of a list or a
	// tuple): an item that the instruction reads does not have the
	// representation of the sequence's Elem: a big int, a bool, a float or
	// any other object where an int is expected, an int or any other object
	// where a float is, anything but True and False where a bool is. Nothing
	// keeps a list[int] holding ints: the interpreter stores whatever code
	// stores. The stop is before the instruction, whose read of an exact
	// list or tuple has no side effects: the interpreter runs the
	// instruction and gets the item (ForIter from the iterator that the
	// compiled code writes back at the item's index).
	StopItemType
	// StopUnpackLength (UnpackSequence of a list or a tuple): the
	// sequence's length is not the count of the targets. The interpreter
	// raises ValueError.
	StopUnpackLength
	// StopBuiltinError (Call of a builtin): the builtin raises for these
	// arguments, before it has done anything: ord of a str that has not one
	// character. The interpreter makes the call, which raises.
	StopBuiltinError
	// StopAttr (LoadAttr and StoreAttr): the object has no such attribute,
	// or the interpreter has to load or store it: a property or another
	// descriptor, a class with attribute functions of its own, an object
	// that is no instance of the class that it was expected to be and gets
	// its attributes in another way. Nothing has happened then.
	StopAttr
	// StopMethod (LoadMethod of a method of an instance or a class, the
	// LoadGlobal of super().name, isinstance, and Call of a method that can be a
	// function which does not take the arguments): the object is None, or its
	// attribute of the name is not one of the compiled functions that the
	// analysis found, or the code meets the function for the first time, or the
	// class is not the one that its name holds.
	StopMethod
	// StopNew (Call of a class, before the call): the class does not make its
	// objects in the plain way or has another __init__ than the compiled one,
	// or the code meets this __init__ for the first time.
	StopNew
	// StopOperator (an operator of an instance, and Return in the method of
	// one): the class of the right operand is a subclass of that of the left one,
	// so that its method may go first, or the method returns NotImplemented, so
	// that the other operand is asked.
	StopOperator
	// StopAttrType (LoadAttr): the value of the attribute is not of the type
	// that the analysis found. The interpreter loads it again, which has no
	// side effects.
	StopAttrType
	// StopStr (an operation of a str, a bytes or a bytearray): the interpreter
	// raises, since the result is too large, there is no memory for it, or an
	// operand has a value that the operation does not take (a step of 0, a
	// wrong format, no number in the str); int makes an int past int64 of the
	// str; or a bytearray changes its size while there may be a memoryview of it.
	StopStr
	// StopRaise (any instruction): the code comes to a path that leads to an
	// exception and nowhere else, or to a return of NotImplemented in the method
	// of an operator, which the interpreter runs from there.
	StopRaise
	// StopCell (LoadDeref and DeleteDeref): the cell of the variable is empty,
	// or what is in it is not of the type that the analysis found. The
	// interpreter raises, or goes on with the other value.
	StopCell
	// StopFunction (MakeFunction): the globals are a dict that can run Python
	// code when a name is looked up in it. The interpreter makes the function.
	StopFunction
	// The stops of frameless code (Function.Frameless), which has none of the
	// kinds that depend on a frame or on a name (StopKind.framed).

	// StopCallRoom (Call of an accepted function in frameless code, before the
	// call): the Python recursion has no room for the call, or the eval
	// breaker is set. The interpreter makes the call: it raises
	// RecursionError, or does the pending work at the callee's entry.
	StopCallRoom
	// StopCallLeft (Call of an accepted function in frameless code, after the
	// call): the callee stopped. The interpreter finishes the callee, and then
	// this function, from the result of the call.
	StopCallLeft
	// StopLoopPending (JumpBackward in frameless code): the eval breaker is
	// set. The interpreter does the pending work and goes on with the loop, in
	// the loop's own compiled form (Function.Loops) where it has one.
	StopLoopPending
	// StopKey (an operation of a dict or a set): the dict or the set does not
	// have the key (KeyError), or it cannot be looked up without running
	// Python code or raising, for what the key is or what the keys of the
	// table are. The stop is before the instruction, of which nothing is done.
	StopKey
	// StopContainer (an operation of a list, tuple, dict, set or an iterator):
	// the interpreter raises (an item that is not there, a dict that changed
	// size during iteration), compares items of types that can have an __eq__
	// or an __lt__ of their own, has no memory, or does more than the compiled
	// code knows. The stop is before the instruction, of which nothing is
	// done.
	StopContainer
	// StopOperand: an operand of which nothing is known, or that could be
	// None, is not of a type that the compiled code knows there: no int that
	// an int64 holds and no float where a number is expected, and in a
	// comparison, a test of the truth, len, int and float none of the types
	// whose operation runs no Python code; or the operation of the two numbers
	// is one that the interpreter does (int64 overflow, a zero divisor, two
	// NaNs). The stop is before the instruction, of which nothing is done.
	StopOperand
	// StopFold (an instruction of a generator expression that stands in place of
	// its call, fold.go): there is no item for min or max, or no float for sum,
	// which returns an int then, or the sum is a NaN; or the callee of a call in
	// it stopped. As with every stop there, the interpreter makes the call of the
	// generator function and all that follows it.
	StopFold
	// endStopKinds is one more than the last kind.
	endStopKinds
)

// NumStopKinds is the number of the stop kinds and 0, the index of the
// stops that have no kind in the counters' arrays.
const NumStopKinds = int(endStopKinds)

var stopNames = [...]string{
	StopUnbound:          "unbound local",
	StopIntOverflow:      "int64 overflow",
	StopZeroDivisor:      "zero divisor",
	StopNegativeShift:    "negative shift count",
	StopNegativeExponent: "negative int exponent",
	StopFloatPow:         "float pow error or complex result",
	StopIntConversion:    "float to int out of int64",
	StopMathError:        "math domain or range error",
	StopRangeZeroStep:    "range step zero",
	StopLongRange:        "range beyond the int64 iterator",
	StopWideDivide:       "int / int beyond 2**53",
	StopGlobal:           "global changed",
	StopGlobalType:       "global of another type",
	StopCallee:           "callee code replaced",
	StopDefault:          "default of another type",
	StopArgument:         "argument of another type",
	StopCRecursion:       "C recursion near the limit",
	StopCallError:        "callee raised",
	StopCallResult:       "callee result of another type",
	StopCallLocals:       "frame locals changed during the call",
	StopCallBreaker:      "eval breaker after the call",
	StopNaN:              "NaN",
	StopPendingLocals:    "frame locals changed by pending work",
	StopPendingBreaker:   "eval breaker after pending work",
	StopIndex:            "index out of range",
	StopItemType:         "item of another type",
	StopUnpackLength:     "unpacking of another length",
	StopBuiltinError:     "builtin raises",
	StopAttr:             "attribute for the interpreter",
	StopAttrType:         "attribute of another type",
	StopMethod:           "method for the interpreter",
	StopNew:              "object made by the interpreter",
	StopOperator:         "operator for the interpreter",
	StopStr:              "str operation raises",
	StopRaise:            "path that raises",
	StopCell:             "cell empty or of another type",
	StopFunction:         "globals for the interpreter",
	StopCallRoom:         "recursion limit or pending work at a call",
	StopCallLeft:         "callee stopped",
	StopLoopPending:      "pending work at a back edge",
	StopKey:              "key missing or not a plain one",
	StopContainer:        "container operation of the interpreter",
	StopOperand:          "operand of another type",
	StopFold:             "generator expression for the interpreter",
}

func (k StopKind) String() string {
	if int(k) < len(stopNames) && stopNames[k] != "" {
		return stopNames[k]
	}
	return fmt.Sprintf("StopKind(%d)", k)
}

// After reports whether k is tested after the instruction's work, the
// return of a Call's callee or the pending work of a check of the eval
// breaker, rather than before the instruction.
func (k StopKind) After() bool {
	switch k {
	case StopCallError, StopCallResult, StopCallLocals, StopCallBreaker, StopPendingLocals, StopPendingBreaker, StopCallLeft:
		return true
	}
	return false
}

// framed reports whether only code with a frame has stops of the kind k.
// Frameless code looks no name up and has no inline cache (what enters it has
// checked its closure and the room of the C recursion), does no pending work,
// and calls nothing that could change a frame.
func (k StopKind) framed() bool {
	switch k {
	case StopGlobal, StopCallee, StopCRecursion, StopCallError, StopCallResult, StopCallLocals, StopCallBreaker, StopPendingLocals, StopPendingBreaker:
		return true
	}
	return false
}

// CallKind is what a Call calls.
type CallKind uint8

const (
	// CallFunc: an accepted function of the program (Call.Func). Its
	// arguments have the kinds of its parameters (any data for a parameter
	// that can be any object, Kind.IsAny), so the runtime's guards on the
	// argument representations hold, and their count is the callee's
	// parameter count. The call goes through the callee's entry,
	// which tests its other guards (design 3.2: monitoring, tracing, a step
	// budget) and runs the callee in the interpreter when one fails; it
	// pushes the callee's frame and counts it in the recursion limit as the
	// interpreter does (design 3.3), so a RecursionError comes back as an
	// error of the callee (StopCallError). Before the call the frame holds
	// every bound local (f_locals shows dead locals too): the compiled code
	// writes those that it changed since it last wrote them, and the
	// instruction's index (design.md, the corrections of 3.3).
	CallFunc CallKind = iota + 1
	// CallMath: a function of the module math (Call.Name).
	CallMath
	// CallBuiltin: a builtin (Call.Name: one of Builtins).
	CallBuiltin
	// CallNew: a class of the program (Call.Name: its key), whose __init__ is
	// Call.Func, or nil for a class that has none. The code makes the object
	// and calls __init__ with it; the result is the object.
	CallNew
	// CallMethod: a method of an instance of a class of the program, Call.Func,
	// or one of its overrides, Call.Others: which one, the object says.
	CallMethod
	// CallTypeMethod: a method of a builtin type (Call.Name: the type and the
	// method, as in list.append), of a value of exactly that type.
	CallTypeMethod
)

func (k CallKind) String() string {
	switch k {
	case CallFunc:
		return "function"
	case CallMath:
		return "math"
	case CallBuiltin:
		return "builtin"
	case CallNew:
		return "class"
	case CallMethod:
		return "method"
	case CallTypeMethod:
		return "method of a type"
	}
	return fmt.Sprintf("CallKind(%d)", k)
}

// Call is the target of a Call instruction: register B holds the callable
// (of KindFunc, KindMathFunc or KindBuiltin), B+1 holds NULL, and the
// arguments are B+2 to B+1+len(Args).
type Call struct {
	Kind CallKind
	// Name is the callee's reference (CallFunc): its qualname in a Report
	// made by Pick, module:qualname in a Program. For CallMath it is the
	// name of the math function, for CallBuiltin the builtin's name.
	Name string
	// Func is the typed form of the callee (CallFunc only).
	Func *Function
	// Args are the static types of the arguments, in order. The last
	// Keywords of them are those of the keywords. The first of a CallMethod is
	// the object, which register B+1 holds, unless the method is static.
	Args     []Type
	Keywords int
	// Self is set when register B+1 holds the first argument.
	Self bool
	// Params says where each parameter of the callee gets its value
	// (CallFunc, CallNew and CallMethod). It is nil when the arguments are the
	// parameters, in their order.
	Params []ArgSource
	// Others are the overrides of the method that the object can have as well
	// (CallMethod only).
	Others []Override
	// Result is the static type of the result written into register A:
	// for CallFunc the callee's return type (KindNever when its compiled
	// code never returns, in which case the instruction has no successor
	// in compiled code), else the result of the math function or builtin.
	Result Type

	// ref is the picker's internal resolution of the callee, kept until
	// the typed forms are linked.
	ref *funcRef
}

// explicit is the number of the arguments that the call instruction counts: all
// but the object of a method call.
func (c *Call) explicit() int {
	if c.Self {
		return len(c.Args) - 1
	}
	return len(c.Args)
}

// Callees returns the functions of the program that the call c can run.
func (c *Call) Callees() []*Function {
	if c == nil || c.Func == nil {
		return nil
	}
	fns := []*Function{c.Func}
	for i := range c.Others {
		fns = append(fns, c.Others[i].Func)
	}
	return fns
}

// Override is another function that a CallMethod can call; its fields are as in
// Call.
type Override struct {
	Name   string
	Func   *Function
	Params []ArgSource

	ref *funcRef
}

// GlobalKind is what a global name read by LoadGlobal resolves to.
type GlobalKind uint8

const (
	// GlobalFunc: an accepted function defined by a def statement at the
	// top level of a module of the program, imported into this module by a
	// from-import or defined in it, the only binding of the name in this
	// module.
	GlobalFunc GlobalKind = iota + 1
	// GlobalMath: the module math, bound by `import math` at the module
	// level, the only binding of the name in the module.
	GlobalMath
	// GlobalModule: a module of the program, bound by an import at the
	// module level, the only binding of the name in this module.
	GlobalModule
	// GlobalBuiltin: a builtin, a name the module never binds, or
	// collections.deque, bound by `from collections import deque` at the module
	// level, the only binding of the name in the module.
	GlobalBuiltin
	// GlobalClass: a class of the program, bound by its class statement at the
	// top level of this module or by an import of it, the only binding of the
	// name in this module.
	GlobalClass
	// GlobalVar: a variable, whose value the code tests where it reads it.
	GlobalVar
	// GlobalMathFunc: a function of math, bound by `from math import f` at the
	// module level, the only binding of the name in the module.
	GlobalMathFunc
)

func (k GlobalKind) String() string {
	switch k {
	case GlobalFunc:
		return "function"
	case GlobalMath:
		return "module math"
	case GlobalModule:
		return "module"
	case GlobalBuiltin:
		return "builtin"
	case GlobalClass:
		return "class"
	case GlobalVar:
		return "variable"
	case GlobalMathFunc:
		return "function of math"
	}
	return fmt.Sprintf("GlobalKind(%d)", k)
}

// Global is a name that a function reads with LoadGlobal and the object it
// was compiled for. The runtime checks these identities (StopGlobal); the
// binding of the module's names at run time is not otherwise assumed.
type Global struct {
	Name string
	Kind GlobalKind
	// Func is the accepted function (GlobalFunc only). It belongs to the
	// Report of its own module, which is not necessarily this one.
	Func *Function
	// Module is the module of the program (GlobalModule only).
	Module *ProgramModule
	// Attrs are the functions of math that the function reads (GlobalMath),
	// the one of math that it is (GlobalMathFunc), the builtin that it is
	// (GlobalBuiltin), or the attributes of Module that it reads
	// (GlobalModule), sorted.
	Attrs []string
	// AttrFuncs are the typed forms of the attributes of Module, parallel
	// to Attrs (GlobalModule only). Each belongs to the Report of Module.
	AttrFuncs []*Function

	// ref and moduleRef are the picker's internal resolution of the name,
	// kept until the typed forms are linked.
	ref       *funcRef
	moduleRef *moduleRef
	attrRefs  map[string]*funcRef
	// class is the key of the class (GlobalClass only).
	class string
}

// interpreted reports whether g is a function of the program that does not
// compile. Code that calls it has the interpreter's code make the call.
func (g *Global) interpreted() bool { return g.Kind == GlobalFunc && g.Func == nil }

// ProgramModule is one source file of a program. A file reached under two
// import names is one ProgramModule: the runtime binds the code objects of
// every module object made from it to the same compiled functions.
type ProgramModule struct {
	// Names are the import names that reach the file, in the order in which
	// discovery reached them. The entry's first name is __main__; when the
	// entry is also imported under its own module name, that name follows.
	Names []string
	// Path is the file's path relative to the program's root, with '/'
	// separators.
	Path string
	// Report is the picker's judgement of the file's defs.
	Report *Report
}

// Program is the picker's judgement of a whole program.
type Program struct {
	// Root is the absolute path of the entry's directory.
	Root string
	// Entry is the entry file's path relative to Root, with '/' separators.
	Entry string
	// Modules are the source files that discovery followed, in discovery
	// order (the entry first). Namespace packages have no source file and
	// are not modules of the program, though discovery resolves through them.
	Modules []*ProgramModule
	// Unfollowed are the imports that discovery did not follow, in the
	// order in which they were found.
	Unfollowed []UnfollowedImport
	// Broken are the source files, other than the entry, that an import
	// names and that do not compile, in the order in which they were found.
	// As in the interpreter, only a program that runs such an import fails.
	Broken []*BrokenModule
	// Stale are the entries of the profile (ProgramOptions.Types) that are
	// not used, since their functions have changed.
	Stale []StaleTypes
}

// A BrokenModule is a source file that does not compile.
type BrokenModule struct {
	// Path is the file's path relative to the root, with '/' separators.
	Path string
	// Err is the SyntaxError, or another exception, of the parser or the
	// compiler.
	Err error
}

// Error returns the message of the exception.
func (m *BrokenModule) Error() string { return m.Err.Error() }

// Unwrap returns the exception.
func (m *BrokenModule) Unwrap() error { return m.Err }

// Instr is the typed form of one instruction of the function's code.
type Instr struct {
	// Reachable is false for an instruction that the compiled code never
	// runs (no path from the entry reaches it on the compiled path); its
	// other fields are then zero and the generator emits no code for it.
	Reachable bool
	// In is the state of every register before the instruction, indexed by
	// register: the localsplus (len(Code.LocalsPlusNames)) and then the
	// temporaries (Code.NRegs). Every register the instruction reads is Set,
	// with one static type, except the local of a CheckFast, which may be
	// MaybeSet (the CheckFast stops when it is unbound) or Unset (unbound on
	// every path: the CheckFast always stops and has no successor).
	In []*Slot
	// Result is the type of the value the instruction writes into its
	// register A, KindNever when it writes none. ForIter writes it only
	// when the iterator gives a value; LoadMethod also writes KindNull
	// into A+1.
	Result Type
	// Stops are the conditions that generated code with a frame tests (see
	// StopKind), in the order given: the before-instruction kinds first, then
	// the after-call kinds. (Function.Stops has those of the function's own
	// form.)
	Stops []StopKind
	// Live are the temporaries live before the instruction (those a later
	// instruction may read before writing them, bytecode.LiveInFrame),
	// in increasing order: the temporaries that a stop at this instruction
	// writes back. Each is Set in In.
	Live []int32
	// LiveAfter (a Call) are the temporaries other than A live after the
	// call (the Live of the next instruction), which a stop after the call
	// writes back with their Slots in In (the call writes only A); each is
	// Set in In.
	LiveAfter []int32
	// LiveRaised (an instruction of a try statement) are the temporaries that
	// the exception handler of the instruction reads, but for the exception:
	// the iterators of the loops around the statement. They are among Live.
	LiveRaised []int32
	// Call is the target of a Call.
	Call *Call
	// Global is the resolution of the name of a LoadGlobal.
	Global *Global
	// Attr is the name of the math or module function of a LoadMethod.
	Attr string

	// info is what the rule that compiles the instruction said of it, and
	// rule that rule, whose emitter writes the Go.
	info opInfo
	rule *rule
}

// Function is the typed form of an accepted function: a def of the module, at
// any depth, whose every instruction the picker proved to behave as in the
// interpreter on the compiled path.
type Function struct {
	Name, QualName string
	Filename       string
	FirstLineNo    int
	// Code is the function's code object as orochi's compiler made it:
	// generic instructions, before the specialization that the loader
	// applies in place (which keeps the instruction indexes).
	Code *bytecode.Code
	// folded says which instructions of Code are none of the function, but those
	// of a generator expression that stands in place of its call. It is nil where
	// there are none.
	folded *foldedCode
	// plain is the form of the function without a frame where that has variables
	// in registers that the one with a frame has in cells (foldedCode.plain), or
	// nil.
	plain *Function
	// Params is the specialization: the type of each parameter, in the order
	// of their registers, from its annotation, or any object (KindObject)
	// where that gives none. The runtime enters the compiled code only when
	// each argument has exactly that representation (see KindInt).
	Params []Type
	// Return is the static type of every value the compiled code returns,
	// a data type, or KindNever when no return is reachable on the
	// compiled path.
	Return Type
	// Locals is the static type of each local (indexed by register, the
	// localsplus): every value the compiled code holds in local r has type
	// Locals[r]. A local never bound on the compiled path has KindNever.
	Locals []Type
	// Instrs has one entry per instruction of Code.Instrs.
	Instrs []*Instr
	// Globals are the names the function reads with LoadGlobal, sorted.
	Globals []Global
	// Callees are the references of the accepted functions it calls,
	// sorted: qualnames for Pick, module:qualname in a Program.
	Callees []string
	// Loops are the headers (the first instructions) of the loops that are
	// compiled on their own as well, for the interpreter to enter.
	Loops []int
	// Frameless says that the function is compiled without a frame of the
	// interpreter (product.go).
	Frameless bool

	// loop is set for the typed form of a loop.
	loop *Loop
	// mod is the module, for what an instruction is expected to cost (cost.go).
	mod *moduleInfo
}

// Stops returns the conditions that the compiled code of f tests at the
// instruction pc.
func (f *Function) Stops(pc int) []StopKind {
	frameless := f.Frameless
	if frameless && f.plain != nil {
		f = f.plain
	}
	ti := f.Instrs[pc]
	if !frameless && !f.folded.inPlace(pc) {
		return ti.Stops
	}
	var out []StopKind
	for _, k := range ti.Stops {
		if !k.framed() || k == StopCallee && f.callsDef(pc) {
			out = append(out, k)
		}
	}
	if len(ti.Call.Callees()) != 0 {
		if !f.folded.inPlace(pc) { // see beforeCall
			out = append(out, StopCallRoom)
		}
		out = append(out, StopCallLeft)
	}
	if ti.Reachable && f.Code.Instrs[pc].Op == bytecode.OpJumpBackward {
		out = append(out, StopLoopPending)
	}
	return out
}

// NumStops counts the stop conditions of f's instructions by kind.
func (f *Function) NumStops() map[StopKind]int {
	n := make(map[StopKind]int)
	for pc := range f.Instrs {
		for _, s := range f.Stops(pc) {
			n[s]++
		}
	}
	return n
}

// Signature returns f's specialization and return type, as
// "(n: int) -> int".
func (f *Function) Signature() string {
	var b strings.Builder
	b.WriteByte('(')
	for i, p := range f.Params {
		if i > 0 {
			b.WriteString(", ")
		}
		name := "?"
		if i < len(f.Code.LocalsPlusNames) {
			name = f.Code.LocalsPlusNames[i]
		}
		fmt.Fprintf(&b, "%s: %s", name, p)
	}
	b.WriteString(") -> ")
	b.WriteString(f.Return.String())
	return b.String()
}

// Dump returns a listing of f's typed instructions: for each, the
// instruction, the types of the registers it reads, its result and its
// stops. Unreachable instructions are marked.
func (f *Function) Dump() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s\n", f.QualName, f.Signature())
	co := f.Code
	for pc, in := range co.Instrs {
		ti := f.Instrs[pc]
		line := int32(0)
		if pc < len(co.Positions) {
			line = co.Positions[pc].Line
		}
		fmt.Fprintf(&b, "%4d %-14s line %-3d", pc, in.Op, line)
		if !ti.Reachable {
			b.WriteString(" unreachable\n")
			continue
		}
		reads, _ := bytecode.RegEffects(co, in)
		var parts []string
		seen := map[int32]bool{}
		for _, r := range reads {
			if seen[r] || int(r) >= len(ti.In) {
				continue
			}
			seen[r] = true
			s := ti.In[r]
			t := s.Type.String()
			if s.Binding == MaybeSet {
				t += "?"
			} else if s.Binding == Unset {
				t = "unset"
			}
			parts = append(parts, fmt.Sprintf("r%d:%s", r, t))
		}
		if len(parts) > 0 {
			b.WriteString(" " + strings.Join(parts, " "))
		}
		if ti.Result.Kind != KindNever {
			fmt.Fprintf(&b, " -> %s", ti.Result)
		}
		if len(ti.Stops) > 0 {
			ss := make([]string, len(ti.Stops))
			for i, s := range ti.Stops {
				ss[i] = s.String()
			}
			fmt.Fprintf(&b, " stops[%s]", strings.Join(ss, ", "))
		}
		b.WriteByte('\n')
	}
	return b.String()
}
