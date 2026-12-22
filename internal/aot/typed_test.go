package aot

import "testing"

// TestJoin checks the joins of types: commutative, idempotent, and the type
// of a register whose paths give it both.
func TestJoin(t *testing.T) {
	never, null := Type{}, Type{Kind: KindNull}
	fn := func(name string) Type { return Type{Kind: KindFunc, Name: name} }
	tests := []struct {
		t, u Type
		want string
	}{
		{TypeInt, TypeInt, "int"},
		{never, TypeInt, "int"},
		{never, never, "never"},
		{TypeInt, TypeFloat, "object"},
		{TypeInt, TypeBool, "object"},
		{TypeInt, TypeNone, "int | None"},
		{TypeNone, TypeNone, "None"},
		{TypeObject, TypeNone, "object"},
		{TypeObject, TypeInt, "object"},
		{TypeStr, TypeNone, "str | None"},
		{OptionalOf(TypeInt), TypeInt, "int | None"},
		{OptionalOf(TypeInt), TypeNone, "int | None"},
		{OptionalOf(TypeInt), OptionalOf(TypeInt), "int | None"},
		{OptionalOf(TypeInt), TypeFloat, "object"},
		{OptionalOf(TypeInt), OptionalOf(TypeFloat), "object"},
		{ListOf(TypeInt), ListOf(TypeInt), "list[int]"},
		{ListOf(TypeInt), ListOf(TypeFloat), "list[object]"},
		{ListOf(never), ListOf(TypeFloat), "list[float]"},
		{ListOf(TypeInt), ListOf(TypeNone), "list[int | None]"},
		{ListOf(TypeInt), TupleOf(TypeInt), "object"},
		{ListOf(TypeInt), TypeNone, "list[int] | None"},
		{ListOf(ListOf(TypeInt)), ListOf(ListOf(TypeBool)), "list[list[object]]"},
		{TupleOf(TypeInt), TupleOf(TypeFloat), "tuple[object, ...]"},
		{pairOf(never, never), pairOf(TypeInt, TypeStr), "pair[int, str]"},
		{iterOf(KindIter, "dict", never), iterOf(KindIter, "dict", TypeInt), "dict iterator[int]"},
		{TupleOfItems(TypeInt, TypeStr), TupleOfItems(TypeInt, TypeStr), "tuple[int, str]"},
		{TupleOfItems(TypeInt, TypeStr), TupleOfItems(TypeInt, TypeNone), "tuple[int, str | None]"},
		{TupleOfItems(TypeInt, TypeInt), TupleOfItems(TypeInt), "tuple[int, ...]"},
		{TupleOfItems(TypeInt, TypeStr), TupleOfItems(TypeInt), "tuple[object, ...]"},
		{TupleOfItems(TypeInt, TypeInt), TupleOf(TypeInt), "tuple[int, ...]"},
		{TupleOfItems(), TupleOfItems(), "tuple[()]"},
		{TupleOfItems(), TupleOfItems(TypeFloat), "tuple[float, ...]"},
		{TupleOfItems(TypeInt, TypeStr), ListOf(TypeInt), "object"},
		{SetOf(TypeInt), SetOf(TypeStr), "set[object]"},
		{DictOf(TypeStr, TypeInt), DictOf(TypeStr, TypeFloat), "dict[str, object]"},
		{DictOf(TypeStr, TypeInt), DictOf(TypeInt, TypeInt), "dict[object, int]"},
		{InstanceOf("A"), InstanceOf("A"), "A"},
		{InstanceOf("A"), InstanceOf("B"), "object"},
		{InstanceOf("A"), TypeNone, "A | None"},
		{fn("f"), fn("f"), "function f"},
		{fn("f"), fn("g"), "object"},
		{fn("f"), TypeNone, "object"},
		{null, null, "NULL"},
		{null, TypeInt, "self slot"},
	}
	for _, tt := range tests {
		for _, got := range []Type{Join(tt.t, tt.u), Join(tt.u, tt.t)} {
			if got.String() != tt.want {
				t.Errorf("Join(%s, %s) = %s, want %s", tt.t, tt.u, got, tt.want)
			}
			for _, x := range []Type{tt.t, tt.u, got} {
				if again := Join(got, x); !again.Equal(got) {
					t.Errorf("Join(%s, %s) = %s, not the join again", got, x, again)
				}
			}
		}
	}
}

// TestTypeDepth checks that nesting ends: a type that is nested in itself
// for ever reaches one that no longer changes.
func TestTypeDepth(t *testing.T) {
	x := ListOf(TypeInt)
	for i := 0; ; i++ {
		next := ListOf(x)
		if next.Equal(x) {
			break
		}
		if i > 10 {
			t.Fatalf("no end: %s", next)
		}
		x = next
	}
	if want := "list[list[list[object]]]"; x.String() != want {
		t.Errorf("the deepest type is %s, want %s", x, want)
	}
	if d := DictOf(TypeStr, DictOf(TypeInt, ListOf(TypeFloat))); d.String() != "dict[str, dict[int, list[float]]]" {
		t.Errorf("a type of the greatest depth is cut: %s", d)
	}
}

// TestTypeEqual checks that types are compared by what they say, not by the
// addresses of their parts.
func TestTypeEqual(t *testing.T) {
	a, b := DictOf(TypeStr, ListOf(TypeInt)), DictOf(TypeStr, ListOf(TypeInt))
	if !a.Equal(b) || !b.Equal(a) {
		t.Errorf("%s made twice is two types", a)
	}
	for _, c := range []Type{DictOf(TypeStr, ListOf(TypeFloat)), DictOf(TypeInt, ListOf(TypeInt)), ListOf(TypeInt), {Kind: KindDict}} {
		if a.Equal(c) || c.Equal(a) {
			t.Errorf("%s equals %s", a, c)
		}
	}
	// Tuples of known lengths, and one of any length.
	tuples := []Type{TupleOfItems(), TupleOfItems(TypeInt), TupleOfItems(TypeInt, TypeInt), TupleOfItems(TypeInt, TypeStr), TupleOf(TypeInt)}
	for i, x := range tuples {
		for j, y := range tuples {
			if x.Equal(y) != (i == j) {
				t.Errorf("%s equals %s: %t", x, y, x.Equal(y))
			}
		}
	}
	deep := TupleOfItems(ListOf(ListOf(ListOf(TypeInt))), TypeStr)
	if want := "tuple[list[list[object]], str]"; deep.String() != want {
		t.Errorf("a deep tuple is %s, want %s", deep, want)
	}
}

func pairOf(a, b Type) Type {
	t := TupleOfItems(a, b)
	t.Kind = KindPair
	return t
}
