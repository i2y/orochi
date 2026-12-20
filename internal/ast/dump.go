package ast

import (
	"fmt"
	"math/big"
	"reflect"
	"strconv"
	"strings"

	"github.com/i2y/orochi/internal/gutf8"
	"github.com/i2y/orochi/internal/pyfmt"
	"github.com/i2y/orochi/internal/pyunicode"
)

// IsPrintable reports whether the code point r is printable as
// Py_UNICODE_ISPRINTABLE says (not Cc, Cf, Cs, Co, Cn, Zl, Zp or Zs, except
// the space), by CPython's Unicode 16 tables.
var IsPrintable = pyunicode.IsPrintable

// Dump formats n as ast.dump(n, include_attributes=includeAttributes) does in
// CPython 3.14 (annotate_fields=True, indent=None, show_empty=False).
func Dump(n Node, includeAttributes bool) string {
	var b strings.Builder
	dumpValue(&b, reflect.ValueOf(n), dumpOptions{attrs: includeAttributes})
	return b.String()
}

// Dump315 is Dump as ast.dump does it in CPython 3.15, which also omits a
// field of type expr_context whose value is Load().
func Dump315(n Node, includeAttributes bool) string {
	var b strings.Builder
	dumpValue(&b, reflect.ValueOf(n), dumpOptions{attrs: includeAttributes, omitLoad: true})
	return b.String()
}

// dumpOptions are the options of a dump: attrs is include_attributes, and
// omitLoad omits the Load context of expressions, as CPython 3.15 does.
type dumpOptions struct {
	attrs, omitLoad bool
}

var (
	nodeType     = reflect.TypeFor[Node]()
	locType      = reflect.TypeFor[Loc]()
	bigIntType   = reflect.TypeFor[*big.Int]()
	stringerType = reflect.TypeFor[fmt.Stringer]()

	exprContextType = reflect.TypeFor[ExprContextTy]()
)

func dumpValue(b *strings.Builder, v reflect.Value, opts dumpOptions) {
	switch {
	case !v.IsValid():
		b.WriteString("None")
		return
	case v.Kind() == reflect.Interface:
		if v.IsNil() {
			b.WriteString("None")
			return
		}
		dumpValue(b, v.Elem(), opts)
		return
	}
	if v.Type().Implements(nodeType) && v.Kind() == reflect.Pointer {
		if v.IsNil() {
			b.WriteString("None")
			return
		}
		dumpNode(b, v, opts)
		return
	}
	switch x := v.Interface().(type) {
	case OperatorTy, BoolopTy, UnaryopTy, CmpopTy, ExprContextTy:
		b.WriteString(x.(fmt.Stringer).String())
		b.WriteString("()")
	case string:
		b.WriteString(ReprStr(x))
	case *string:
		if x == nil {
			b.WriteString("None")
		} else {
			b.WriteString(ReprStr(*x))
		}
	case int:
		b.WriteString(strconv.Itoa(x))
	default:
		b.WriteString(ReprConstant(x))
	}
}

func dumpNode(b *strings.Builder, v reflect.Value, opts dumpOptions) {
	n := v.Interface().(Node)
	b.WriteString(n.NodeKind().String())
	b.WriteByte('(')
	sv := v.Elem()
	st := sv.Type()
	first := true
	sep := func() {
		if !first {
			b.WriteString(", ")
		}
		first = false
	}
	for i := range st.NumField() {
		f := st.Field(i)
		if f.Type == locType {
			continue
		}
		name, flags, _ := strings.Cut(f.Tag.Get("py"), ",")
		fv := sv.Field(i)
		switch flags {
		case "seq":
			if fv.Len() == 0 {
				continue
			}
			sep()
			b.WriteString(name)
			b.WriteString("=[")
			for j := range fv.Len() {
				if j > 0 {
					b.WriteString(", ")
				}
				dumpValue(b, fv.Index(j), opts)
			}
			b.WriteByte(']')
			continue
		case "opt":
			if isNone(fv) {
				continue
			}
		}
		if opts.omitLoad && fv.Type() == exprContextType && fv.Interface().(ExprContextTy) == Load {
			continue
		}
		sep()
		b.WriteString(name)
		b.WriteByte('=')
		dumpValue(b, fv, opts)
	}
	if opts.attrs {
		if l, ok := n.(interface{ GetLoc() *Loc }); ok {
			loc := l.GetLoc()
			for _, a := range [...]struct {
				name string
				v    int
			}{{"lineno", loc.Lineno}, {"col_offset", loc.ColOffset}, {"end_lineno", loc.EndLineno}, {"end_col_offset", loc.EndColOffset}} {
				sep()
				b.WriteString(a.name)
				b.WriteByte('=')
				b.WriteString(strconv.Itoa(a.v))
			}
		}
	}
	b.WriteByte(')')
}

// isNone tells whether the value of an optional field is None.
func isNone(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Interface, reflect.Pointer:
		return v.IsNil()
	case reflect.String:
		return v.Len() == 0 // an optional identifier
	}
	return false
}

// ReprConstant returns repr() of a constant value.
func ReprConstant(c ConstantValue) string {
	switch x := c.(type) {
	case nil, NoneType:
		return "None"
	case EllipsisType:
		return "Ellipsis"
	case bool:
		if x {
			return "True"
		}
		return "False"
	case *big.Int:
		return x.String()
	case float64:
		return pyfmt.Repr(x)
	case complex128:
		return pyfmt.ComplexRepr(real(x), imag(x))
	case Str:
		return ReprStr(string(x))
	case Bytes:
		return ReprBytes(string(x))
	case ConstTuple:
		var b strings.Builder
		b.WriteByte('(')
		for i, e := range x {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(ReprConstant(e))
		}
		if len(x) == 1 {
			b.WriteByte(',')
		}
		b.WriteByte(')')
		return b.String()
	case ConstFrozenSet:
		if len(x) == 0 {
			return "frozenset()"
		}
		var b strings.Builder
		b.WriteString("frozenset({")
		for i, e := range x {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(ReprConstant(e))
		}
		b.WriteString("})")
		return b.String()
	}
	panic(fmt.Sprintf("ast: not a constant: %T", c))
}

const hexdigits = "0123456789abcdef"

// ReprStr returns repr() of the str s (generalized UTF-8), as unicode_repr in
// Objects/unicodeobject.c builds it.
func ReprStr(s string) string {
	squote, dquote := false, false
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\'':
			squote = true
		case '"':
			dquote = true
		}
	}
	quote := byte('\'')
	if squote && !dquote {
		quote = '"'
	}
	b := make([]byte, 0, len(s)+2)
	b = append(b, quote)
	for len(s) > 0 {
		ch, size := gutf8.DecodeRuneInString(s)
		s = s[size:]
		switch {
		case ch == rune(quote) || ch == '\\':
			b = append(b, '\\', byte(ch))
		case ch == '\t':
			b = append(b, '\\', 't')
		case ch == '\n':
			b = append(b, '\\', 'n')
		case ch == '\r':
			b = append(b, '\\', 'r')
		case ch < ' ' || ch == 0x7f:
			b = append(b, '\\', 'x', hexdigits[ch>>4&0xf], hexdigits[ch&0xf])
		case ch < 0x7f:
			b = append(b, byte(ch))
		case IsPrintable(ch) && !gutf8.IsSurrogate(ch):
			b = gutf8.AppendRune(b, ch)
		case ch <= 0xff:
			b = append(b, '\\', 'x', hexdigits[ch>>4&0xf], hexdigits[ch&0xf])
		case ch <= 0xffff:
			b = append(b, '\\', 'u', hexdigits[ch>>12&0xf], hexdigits[ch>>8&0xf], hexdigits[ch>>4&0xf], hexdigits[ch&0xf])
		default:
			b = append(b, '\\', 'U')
			for sh := 28; sh >= 0; sh -= 4 {
				b = append(b, hexdigits[ch>>sh&0xf])
			}
		}
	}
	b = append(b, quote)
	return string(b)
}

// ReprBytes returns repr() of the bytes s, as PyBytes_Repr(s, 1) builds it.
func ReprBytes(s string) string {
	squote, dquote := false, false
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\'':
			squote = true
		case '"':
			dquote = true
		}
	}
	quote := byte('\'')
	if squote && !dquote {
		quote = '"'
	}
	b := make([]byte, 0, len(s)+3)
	b = append(b, 'b', quote)
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == quote || c == '\\':
			b = append(b, '\\', c)
		case c == '\t':
			b = append(b, '\\', 't')
		case c == '\n':
			b = append(b, '\\', 'n')
		case c == '\r':
			b = append(b, '\\', 'r')
		case c < ' ' || c >= 0x7f:
			b = append(b, '\\', 'x', hexdigits[c>>4], hexdigits[c&0xf])
		default:
			b = append(b, c)
		}
	}
	b = append(b, quote)
	return string(b)
}

var _ = stringerType
var _ = bigIntType
