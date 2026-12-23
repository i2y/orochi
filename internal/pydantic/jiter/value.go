package jiter

// This file translates jiter's src/value.rs.

import (
	"math"
	"math/big"
	"sync"
	"unsafe"
)

// Value is a value of the text. The strings of a tree are views of the text
// where they have no escapes.
type Value struct {
	// p and n are the parts of the string of a Str or BigInt, of the
	// []Value of an Array or of the []Member of an Object; n is the value of
	// a Bool, Int or Float.
	p     unsafe.Pointer
	n     uint64
	kind  Kind
	ascii bool
}

// Member is a key of an object with its value. The members of an object are
// all that the text has, in its order: a key can be there more than once.
type Member struct {
	Key   string
	Value Value
}

// Kind returns the type of the value.
func (v *Value) Kind() Kind { return v.kind }

// Bool returns the value of a Bool.
func (v *Value) Bool() bool { return v.kind == Bool && v.n != 0 }

// Int returns the value of an Int.
func (v *Value) Int() int64 {
	if v.kind != Int {
		return 0
	}
	return int64(v.n)
}

// Float returns the value of a Float.
func (v *Value) Float() float64 {
	if v.kind != Float {
		return 0
	}
	return math.Float64frombits(v.n)
}

// Str returns the value of a Str.
func (v *Value) Str() string {
	if v.kind != Str {
		return ""
	}
	return unsafe.String((*byte)(v.p), int(v.n))
}

// ASCII reports whether the bytes of a Str are known to be below 0x80.
func (v *Value) ASCII() bool { return v.ascii }

// BigIntText returns the digits of a BigInt, with a minus sign for a
// negative one.
func (v *Value) BigIntText() string {
	if v.kind != BigInt {
		return ""
	}
	return unsafe.String((*byte)(v.p), int(v.n))
}

// BigInt returns the value of a BigInt.
func (v *Value) BigInt() *big.Int {
	if v.kind != BigInt {
		return new(big.Int)
	}
	return bigFromText(v.BigIntText())
}

// Array returns the items of an Array. They must not be changed.
func (v *Value) Array() []Value {
	if v.kind != Array {
		return nil
	}
	return unsafe.Slice((*Value)(v.p), int(v.n))
}

// Object returns the members of an Object. They must not be changed.
func (v *Value) Object() []Member {
	if v.kind != Object {
		return nil
	}
	return unsafe.Slice((*Member)(v.p), int(v.n))
}

// NullValue returns the value null.
func NullValue() Value { return Value{} }

// BoolValue returns the value b.
func BoolValue(b bool) Value {
	v := Value{kind: Bool}
	if b {
		v.n = 1
	}
	return v
}

// IntValue returns the value i.
func IntValue(i int64) Value { return Value{kind: Int, n: uint64(i)} }

// FloatValue returns the value f.
func FloatValue(f float64) Value { return Value{kind: Float, n: math.Float64bits(f)} }

// StrValue returns the value s.
func StrValue(s string) Value {
	return Value{kind: Str, p: unsafe.Pointer(unsafe.StringData(s)), n: uint64(len(s))}
}

// ArrayValue returns an array that shares items.
func ArrayValue(items []Value) Value {
	return Value{kind: Array, p: unsafe.Pointer(unsafe.SliceData(items)), n: uint64(len(items))}
}

// ObjectValue returns an object that shares members.
func ObjectValue(members []Member) Value {
	return Value{kind: Object, p: unsafe.Pointer(unsafe.SliceData(members)), n: uint64(len(members))}
}

func numberValue(n Number) Value {
	if n.Kind == BigInt {
		return Value{kind: BigInt, p: unsafe.Pointer(unsafe.SliceData(n.text)), n: uint64(len(n.text))}
	}
	return Value{kind: n.Kind, n: n.bits}
}

// Config has the options of Parse.
type Config struct {
	AllowInfNan bool
	Partial     PartialMode
	// Interrupt, if not nil, is called now and then in a long text; the
	// parse ends with the error Interrupted when it returns true.
	Interrupt func() bool
}

// Parse returns the value of data, a whole JSON text. The tree refers to
// data, which must not change as long as the tree is in use.
func Parse(data []byte, cfg Config) (Value, *Error) {
	b := builders.Get().(*builder)
	b.p.Reset(data)
	b.p.AllowInfNan, b.p.Partial, b.p.Interrupt = cfg.AllowInfNan, cfg.Partial, cfg.Interrupt
	b.values.next, b.members.next = len(data)/64, len(data)/64
	v, err := b.parse()
	b.release()
	if err != nil {
		return Value{}, err
	}
	return v, nil
}

var builders = sync.Pool{New: func() any { return new(builder) }}

// builder makes a tree. Every array of the text shares one stack of values,
// every object one stack of members. They close in the order in which they
// opened, so the contents of the one being parsed are always the top of the
// stack; closing it copies them out into memory of exactly the right size.
type builder struct {
	p       Parser
	values  stack[Value]
	members stack[Member]
}

// stackKeep is how many items a stack keeps memory for between two parses:
// 192 KiB of values, 320 KiB of members. The collector takes them back when
// nothing is parsed for a while.
const stackKeep = 1 << 13

// chunkMax is the size of the blocks that small arrays and objects are cut
// from, in items.
const chunkMax = 128

type stack[T any] struct {
	items []T
	// chunk is what is left of the current block, next the size of the next.
	chunk []T
	next  int
}

// take removes the items from base on and returns a copy of them, or the
// memory of the stack itself when nothing else is on it and it is too large
// to keep.
func (s *stack[T]) take(base int) []T {
	top := s.items[base:]
	n := len(top)
	if base == 0 && cap(top) > stackKeep && n >= cap(top)/2 {
		s.items = nil
		return top[:n:n]
	}
	var out []T
	switch {
	case n <= len(s.chunk):
		out, s.chunk = s.chunk[:n:n], s.chunk[n:]
	case n < s.next/4:
		size := min(s.next, chunkMax)
		if n > size/4 {
			out = make([]T, n)
			break
		}
		chunk := make([]T, size)
		out, s.chunk = chunk[:n:n], chunk[n:]
	default:
		out = make([]T, n)
	}
	copy(out, top)
	clear(top)
	s.items = s.items[:base]
	return out
}

func (s *stack[T]) release() {
	s.chunk = nil
	if cap(s.items) > stackKeep {
		s.items = nil
		return
	}
	clear(s.items)
	s.items = s.items[:0]
}

// release returns the memory of the builder for the next parse.
func (b *builder) release() {
	b.values.release()
	b.members.release()
	b.p.Reset(nil)
	if cap(b.p.tape) > tapeKeep {
		b.p.tape = nil
	}
	builders.Put(b)
}

func (b *builder) parse() (Value, *Error) {
	peek, err := b.p.Peek()
	if err != nil {
		return Value{}, err
	}
	v, err := b.takeValue(peek, 0)
	if err != nil {
		return Value{}, err
	}
	if !b.p.Partial.IsActive() {
		if err := b.p.Finish(); err != nil {
			return Value{}, err
		}
	}
	return v, nil
}

// takeValue takes the next value, whose first byte is peek and which lies in
// depth arrays and objects.
func (b *builder) takeValue(peek Peek, depth int) (Value, *Error) {
	p := &b.p
	switch peek {
	case '"':
		s, err := p.ConsumeString()
		if err != nil {
			return Value{}, err
		}
		v := StrValue(s.Text())
		v.ascii = s.ASCII
		return v, nil
	case '{':
		return b.takeObject(depth)
	case '[':
		return b.takeArray(depth)
	case 't':
		return Value{kind: Bool, n: 1}, p.ConsumeTrue()
	case 'f':
		return Value{kind: Bool}, p.ConsumeFalse()
	case 'n':
		return Value{}, p.ConsumeNull()
	}
	n, err := p.ConsumeNumber(peek)
	if err != nil {
		return Value{}, err
	}
	return numberValue(n), nil
}

func (b *builder) takeArray(depth int) (Value, *Error) {
	p := &b.p
	peek, err := p.ArrayFirst()
	if err != nil && !p.Partial.allows(err) {
		return Value{}, err
	}
	if peek == None {
		return Value{kind: Array}, nil
	}
	if depth >= RecursionLimit {
		return Value{}, jsonErr(RecursionLimitExceeded, p.Index)
	}
	base := len(b.values.items)
	for peek != None {
		var v Value
		v, err = b.takeValue(peek, depth+1)
		if err != nil {
			break
		}
		b.values.items = append(b.values.items, v)
		peek, err = p.ArrayStep()
	}
	if err != nil && !p.Partial.allows(err) {
		return Value{}, err
	}
	return ArrayValue(b.values.take(base)), nil
}

func (b *builder) takeObject(depth int) (Value, *Error) {
	p := &b.p
	key, ok, err := p.ObjectFirst()
	base := len(b.members.items)
	for first := true; ok && err == nil; first = false {
		name := key.Text()
		var peek Peek
		peek, err = p.Peek()
		if err != nil {
			break
		}
		if first && depth >= RecursionLimit {
			return Value{}, jsonErr(RecursionLimitExceeded, p.Index)
		}
		var v Value
		v, err = b.takeValue(peek, depth+1)
		if err != nil {
			break
		}
		b.members.items = append(b.members.items, Member{Key: name, Value: v})
		key, ok, err = p.ObjectStep()
	}
	if err != nil && !p.Partial.allows(err) {
		return Value{}, err
	}
	if len(b.members.items) == base {
		return Value{kind: Object}, nil
	}
	return ObjectValue(b.members.take(base)), nil
}
