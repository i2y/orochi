// The Debug format of the crate's structs, which repr() of a SchemaValidator
// and a SchemaSerializer shows: what Rust's {:#?} and {:?} write for derived
// Debug implementations.

package pydantic

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unsafe"
)

// debugger is Debug. A validator or a serializer that has debugNode shows its
// fields in a repr. The node of
//
//	Nullable(NullableValidator { validator: v, name: "n" })
//
// is
//
//	debugVariant("Nullable", "NullableValidator", debugField{"validator", v}, debugField{"name", "n"})
//
// A value in a node is a node, a debugger, a bool, an integer, a float64, a
// string, a Value (a Py<PyAny>), an optBool (an Option<bool>), or a slice of
// any of them in a debugList.
type debugger interface{ debugNode() any }

// debugStruct is a struct with named fields; without any it is its name alone.
type debugStruct struct {
	name   string
	fields []debugField
}

type debugField struct {
	name  string
	value any
}

// debugTuple is a tuple struct or a variant with values.
type debugTuple struct {
	name   string
	values []any
}

// debugRaw is a text that is written as it is, such as the name of a variant.
type debugRaw string

// debugList is a Vec, and debugSome is Some(value).
type (
	debugList []any
	debugSome struct{ value any }
)

// debugMap is a HashMap: the name of an entry is the text of its key.
type debugMap []debugField

// debugSet is a HashSet.
type debugSet []any

// debugEntries is a HashMap whose keys are nodes.
type debugEntries []debugEntry

type debugEntry struct{ key, value any }

const debugNone = debugRaw("None")

// debugVariant is the variant of CombinedValidator or CombinedSerializer that
// holds the struct name.
func debugVariant(variant, name string, fields ...debugField) debugTuple {
	return debugTuple{variant, []any{debugStruct{name, fields}}}
}

// debugOptional is an Option of an object: None for NULL.
func debugOptional(v Value) any {
	if v.IsNULL() {
		return debugNone
	}
	return debugSome{v}
}

// debugOptionalUsize is an Option<usize> whose None is -1.
func debugOptionalUsize(n int) any {
	if n < 0 {
		return debugNone
	}
	return debugSome{n}
}

// debugText returns the text of v: format!("{v:#?}") if pretty is set, and
// format!("{v:?}") otherwise.
func debugText(v any, pretty bool) string {
	w := debugWriter{pretty: pretty}
	w.write(v)
	return w.b.String()
}

type debugWriter struct {
	b      strings.Builder
	pretty bool
	depth  int
}

// group writes the n items of a node between open and end.
func (w *debugWriter) group(open, end, pad string, n int, item func(i int)) {
	w.b.WriteString(open)
	if n == 0 {
		w.b.WriteString(end)
		return
	}
	if w.pretty {
		w.depth++
		for i := range n {
			w.newline()
			item(i)
			w.b.WriteByte(',')
		}
		w.depth--
		w.newline()
	} else {
		w.b.WriteString(pad)
		for i := range n {
			if i != 0 {
				w.b.WriteString(", ")
			}
			item(i)
		}
		w.b.WriteString(pad)
	}
	w.b.WriteString(end)
}

func (w *debugWriter) newline() {
	w.b.WriteByte('\n')
	for range w.depth {
		w.b.WriteString("    ")
	}
}

func (w *debugWriter) write(v any) {
	switch v := v.(type) {
	case debugRaw:
		w.b.WriteString(string(v))
	case debugStruct:
		w.b.WriteString(v.name)
		if len(v.fields) != 0 {
			w.group(" {", "}", " ", len(v.fields), func(i int) {
				w.b.WriteString(v.fields[i].name + ": ")
				w.write(v.fields[i].value)
			})
		}
	case debugTuple:
		w.b.WriteString(v.name)
		w.group("(", ")", "", len(v.values), func(i int) { w.write(v.values[i]) })
	case debugSome:
		w.write(debugTuple{"Some", []any{v.value}})
	case debugList:
		w.group("[", "]", "", len(v), func(i int) { w.write(v[i]) })
	case debugSet:
		w.group("{", "}", "", len(v), func(i int) { w.write(v[i]) })
	case debugMap:
		w.group("{", "}", "", len(v), func(i int) {
			w.b.WriteString(v[i].name + ": ")
			w.write(v[i].value)
		})
	case debugEntries:
		w.group("{", "}", "", len(v), func(i int) {
			w.write(v[i].key)
			w.b.WriteString(": ")
			w.write(v[i].value)
		})
	case debugger:
		w.write(v.debugNode())
	case string:
		w.b.WriteString(rustDebugString(v))
	case float64:
		w.b.WriteString(rustDebugFloat(v))
	case optBool:
		if v == unset {
			w.write(debugNone)
		} else {
			w.write(debugSome{v == optTrue})
		}
	case Value:
		w.write(debugTuple{"Py", []any{debugRaw(debugAddress(v, w.pretty))}})
	default:
		// bool and the integers; and the name of the Go type for a validator
		// without debugNode.
		if _, ok := v.(interface{ getName() string }); ok {
			w.b.WriteString(strings.TrimPrefix(fmt.Sprintf("%T", v), "*pydantic."))
			return
		}
		fmt.Fprint(&w.b, v)
	}
}

// debugAddress is the pointer of the object v as Rust writes it.
func debugAddress(v Value, pretty bool) string {
	address := uintptr(unsafe.Pointer(v.O))
	if pretty {
		return fmt.Sprintf("0x%016x", address)
	}
	return fmt.Sprintf("0x%x", address)
}

// rustDebugFloat is format!("{f:?}").
func rustDebugFloat(f float64) string {
	abs := math.Abs(f)
	if math.IsNaN(f) || math.IsInf(f, 0) || abs < 1e16 && (abs == 0 || abs >= 1e-4) {
		s := rustFloatText(f)
		if abs < 1e16 && !strings.Contains(s, ".") {
			s += ".0"
		}
		return s
	}
	mantissa, exponent, _ := strings.Cut(strconv.FormatFloat(f, 'e', -1, 64), "e")
	if halfWayUp(f) {
		// The last digit is even, so this never carries.
		last := len(mantissa) - 1
		mantissa = mantissa[:last] + string(mantissa[last]+1)
	}
	n, _ := strconv.Atoi(exponent)
	return mantissa + "e" + strconv.Itoa(n)
}
