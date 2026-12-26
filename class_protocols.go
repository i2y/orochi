package orochi

import (
	"fmt"
	"unsafe"

	"github.com/i2y/orochi/internal/vm"
)

// NotImplemented is Python's NotImplemented, which an Operator returns for an
// operand that it does not take.
var NotImplemented = Object{value: vm.Py_NotImplemented}

// Sequence makes the instances of a Class sequences: v[i], v[a:b:c], len(v), "in",
// iteration, reversed, the methods index and count, and the sequence patterns of
// match. The functions get an index i with 0 <= i < Len: a negative index of the
// program counts from the end, and one that is out of range raises IndexError,
// before they are called.
//
// A slice is a list of its items. Assignment without Set and del without Delete
// raise TypeError. An assignment to a slice, which must have as many items as the
// slice, calls Set for each, and del of a slice calls Delete for each index, from
// the highest on; an error of one leaves what the calls before it did.
//
// An iterator calls Len and Item at each step, until the index is not less than
// Len. ClassDef.Iter can give a faster one.
type Sequence[T any] struct {
	Len    func(t *Thread, v T) (int, error)               // required
	Item   func(t *Thread, v T, i int) (Object, error)     // required
	Set    func(t *Thread, v T, i int, value Object) error // nil: read-only
	Delete func(t *Thread, v T, i int) error               // nil: no del
}

// Operator is an operator of the instances of a Class (ClassDef.Operators). v is
// the instance and other the other operand, any object. reflected says that v is
// the right operand, as in 2 * v: Python code gets there when the left operand
// does not know v. An operator that does not take other returns NotImplemented and
// no error: Python then asks the other operand, and raises TypeError when that does
// not know v either.
//
// For an operator with one operand, other is the invalid Object{}.
type Operator[T any] func(t *Thread, v T, other Object, reflected bool) (Object, error)

// Self returns the instance whose function t is for: in a function of a class, but
// New, the object that Python code uses. A method returns it to let calls be
// chained, and an operator such as "+=" when it has changed the value. In every
// other function it returns the invalid Object{}.
func (t *Thread) Self() Object {
	t.check()
	if t.bindParent == nil {
		return Object{}
	}
	return t.wrap(t.bindParent.object())
}

// ClassOf returns the class whose function t is for, or nil when t is not for a
// function of a class of values of type T. The functions of a class need it to make
// another instance, or to look at the value of an operand: they cannot name the
// variable that the class is being assigned to, which Go refuses as an
// initialization cycle.
func ClassOf[T any](t *Thread) *Class[T] {
	t.check()
	var class any
	if t.bindParent != nil {
		class = vm.HostTypeData(vm.Py_TYPE(t.bindParent.object()))
	} else if t.rest != nil {
		class = t.rest.class
	}
	c, _ := class.(*Class[T])
	return c
}

// object returns the instance that b is the binding of: its field binding comes
// right after the Object that it starts with.
func (b *binding) object() vm.Value {
	return vm.ValueOf((*vm.Object)(unsafe.Add(unsafe.Pointer(b), -int(unsafe.Offsetof(instance[struct{}]{}.binding)))))
}

type (
	binaryFunc = func(ts *vm.ThreadState, a, b vm.Value) vm.Value
	unaryFunc  = func(ts *vm.ThreadState, v vm.Value) vm.Value
)

// binarySlots are the slots of the operators with two operands, by their name in
// ClassDef.Operators.
var binarySlots = map[string]func(s *vm.TypeSlots, f binaryFunc){
	"+":      func(s *vm.TypeSlots, f binaryFunc) { s.NbAdd = f },
	"-":      func(s *vm.TypeSlots, f binaryFunc) { s.NbSubtract = f },
	"*":      func(s *vm.TypeSlots, f binaryFunc) { s.NbMultiply = f },
	"@":      func(s *vm.TypeSlots, f binaryFunc) { s.NbMatrixMultiply = f },
	"/":      func(s *vm.TypeSlots, f binaryFunc) { s.NbTrueDivide = f },
	"//":     func(s *vm.TypeSlots, f binaryFunc) { s.NbFloorDivide = f },
	"%":      func(s *vm.TypeSlots, f binaryFunc) { s.NbRemainder = f },
	"divmod": func(s *vm.TypeSlots, f binaryFunc) { s.NbDivmod = f },
	"<<":     func(s *vm.TypeSlots, f binaryFunc) { s.NbLshift = f },
	">>":     func(s *vm.TypeSlots, f binaryFunc) { s.NbRshift = f },
	"&":      func(s *vm.TypeSlots, f binaryFunc) { s.NbAnd = f },
	"|":      func(s *vm.TypeSlots, f binaryFunc) { s.NbOr = f },
	"^":      func(s *vm.TypeSlots, f binaryFunc) { s.NbXor = f },
	"**": func(s *vm.TypeSlots, f binaryFunc) {
		s.NbPower = func(ts *vm.ThreadState, a, b, mod vm.Value) vm.Value {
			if !vm.Is(mod, vm.Py_None) {
				return vm.Py_NotImplemented // pow() with three arguments
			}
			return f(ts, a, b)
		}
	},
	"+=": func(s *vm.TypeSlots, f binaryFunc) { s.NbInplaceAdd = f },
	"-=": func(s *vm.TypeSlots, f binaryFunc) { s.NbInplaceSubtract = f },
	"*=": func(s *vm.TypeSlots, f binaryFunc) { s.NbInplaceMultiply = f },
	"@=": func(s *vm.TypeSlots, f binaryFunc) {
		s.NbInplaceMatrixMultiply = f
	},
	"/=":  func(s *vm.TypeSlots, f binaryFunc) { s.NbInplaceTrueDivide = f },
	"//=": func(s *vm.TypeSlots, f binaryFunc) { s.NbInplaceFloorDivide = f },
	"%=":  func(s *vm.TypeSlots, f binaryFunc) { s.NbInplaceRemainder = f },
	"<<=": func(s *vm.TypeSlots, f binaryFunc) { s.NbInplaceLshift = f },
	">>=": func(s *vm.TypeSlots, f binaryFunc) { s.NbInplaceRshift = f },
	"&=":  func(s *vm.TypeSlots, f binaryFunc) { s.NbInplaceAnd = f },
	"|=":  func(s *vm.TypeSlots, f binaryFunc) { s.NbInplaceOr = f },
	"^=":  func(s *vm.TypeSlots, f binaryFunc) { s.NbInplaceXor = f },
}

// unarySlots are those of the operators with one operand.
var unarySlots = map[string]func(s *vm.TypeSlots, f unaryFunc){
	"neg":    func(s *vm.TypeSlots, f unaryFunc) { s.NbNegative = f },
	"pos":    func(s *vm.TypeSlots, f unaryFunc) { s.NbPositive = f },
	"abs":    func(s *vm.TypeSlots, f unaryFunc) { s.NbAbsolute = f },
	"invert": func(s *vm.TypeSlots, f unaryFunc) { s.NbInvert = f },
	"int":    func(s *vm.TypeSlots, f unaryFunc) { s.NbInt = f },
	"float":  func(s *vm.TypeSlots, f unaryFunc) { s.NbFloat = f },
	"index":  func(s *vm.TypeSlots, f unaryFunc) { s.NbIndex = f },
}

// comparisons are the operators of tp_richcompare, by their number.
var comparisons = [...]string{vm.Py_LT: "<", vm.Py_LE: "<=", vm.Py_EQ: "==", vm.Py_NE: "!=", vm.Py_GT: ">", vm.Py_GE: ">="}

// checkProtocols panics when the protocols of the class do not go together, and
// copies the map of the operators.
func (c *Class[T]) checkProtocols() {
	def := &c.def
	invalid := func(format string, args ...any) {
		panic(fmt.Sprintf("orochi: NewClass %s: ", def.Name) + fmt.Sprintf(format, args...))
	}
	if s := def.Sequence; s != nil {
		if s.Len == nil || s.Item == nil {
			invalid("a Sequence needs Len and Item")
		}
		if def.Mapping != nil {
			invalid("it is both a Mapping and a Sequence")
		}
		copied := *s
		def.Sequence = &copied
	}
	if def.Mapping != nil && (def.Iter != nil || def.Next != nil) {
		invalid("a Mapping has an iterator already: it takes neither Iter nor Next")
	}
	if def.Enter != nil && def.Exit == nil {
		invalid("Enter needs Exit")
	}
	if def.Buffer != nil && !def.Owned {
		invalid("Buffer needs Owned, as memoryviews keep the memory after the end of a binding")
	}
	operators := make(map[string]Operator[T], len(def.Operators))
	for name, op := range def.Operators {
		if op == nil {
			invalid("operator %s is nil", name)
		}
		switch {
		case binarySlots[name] != nil, unarySlots[name] != nil, name == "bool":
		case name == "len":
			if def.Mapping != nil || def.Sequence != nil {
				invalid("operator len is that of the Mapping or Sequence")
			}
		case name == "in":
			if def.Mapping != nil {
				invalid("operator in is that of the Mapping")
			}
		case name == "==" || name == "!=":
			if def.Equal != nil {
				invalid("operator %s is that of Equal", name)
			}
		case name == "<" || name == "<=" || name == ">" || name == ">=":
			if def.Compare != nil {
				invalid("operator %s is that of Compare", name)
			}
		default:
			invalid("there is no operator %q", name)
		}
		operators[name] = op
	}
	def.Operators = operators
}

// protocols are the functions of a class for its type in one interpreter.
type protocols[T any] struct {
	c       *Class[T]
	i       *Interpreter
	tpName  string
	unbound func(*vm.ThreadState) // raises the ReferenceError of an ended binding
}

// with calls f with the value of self, an instance of the class, and the Thread of
// the call. It returns what f does, or bad with an exception set: when the binding
// of self has ended, or when f returns an error, that of what.
func with[T, R any](p *protocols[T], ts *vm.ThreadState, self vm.Value, what string, bad R, f func(t *Thread, v T) (R, error)) R {
	inst := p.c.live(self)
	if inst == nil {
		p.unbound(ts)
		return bad
	}
	t := p.i.callbackThread(ts, &inst.binding)
	defer t.leave()
	res, err := f(t, inst.value)
	vm.PyThreadState_HostReturn(ts)
	if err != nil {
		t.raiseHostError(err, p.tpName+what)
		return bad
	}
	return res
}

// object is with for a function whose result is an object.
func (p *protocols[T]) object(ts *vm.ThreadState, self vm.Value, what string, f func(t *Thread, v T) (Object, error)) vm.Value {
	return with(p, ts, self, what, vm.NULL, func(t *Thread, v T) (vm.Value, error) {
		obj, err := f(t, v)
		if err != nil {
			return vm.NULL, err
		}
		if !obj.valid() {
			return vm.NULL, fmt.Errorf("%s returned an invalid object without an error", p.tpName+what)
		}
		if obj.owner != nil && obj.owner != t.interp {
			return vm.NULL, fmt.Errorf("%s returned an object of another interpreter", p.tpName+what)
		}
		return obj.value, nil
	})
}

// length is with for a function that returns a length.
func (p *protocols[T]) length(ts *vm.ThreadState, self vm.Value, what string, f func(t *Thread, v T) (int, error)) int {
	return with(p, ts, self, what, -1, func(t *Thread, v T) (int, error) { return p.checkLen(t, v, what, f) })
}

func (p *protocols[T]) checkLen(t *Thread, v T, what string, f func(t *Thread, v T) (int, error)) (int, error) {
	n, err := f(t, v)
	if err == nil && n < 0 {
		err = fmt.Errorf("%s returned a negative length", p.tpName+what)
	}
	return n, err
}

// addProtocols adds the protocols of the class but Mapping to spec, the spec of its
// type in i.
func (c *Class[T]) addProtocols(i *Interpreter, spec *vm.HostTypeSpec, tpName string, unbound func(*vm.ThreadState)) {
	p := &protocols[T]{c: c, i: i, tpName: tpName, unbound: unbound}
	def := &c.def
	if def.Sequence != nil {
		spec.Sequence = true
	}
	if def.Sequence != nil || len(def.Operators) != 0 {
		spec.Slots = p.slots
	}
	if def.Equal != nil || def.Compare != nil {
		spec.Richcompare = p.richcompare
	}
	for _, name := range comparisons {
		if def.Operators[name] != nil {
			spec.Richcompare = p.richcompare
		}
	}
	if hash := def.Hash; hash != nil {
		spec.Hash = func(ts *vm.ThreadState, self vm.Value) vm.Py_hash_t {
			return with(p, ts, self, " Hash", -1, func(t *Thread, v T) (vm.Py_hash_t, error) {
				h, err := hash(t, v)
				if int64(h) == -1 {
					h-- // -1 is the error
				}
				return int64(h), err
			})
		}
	}
	if iter := def.Iter; iter != nil {
		spec.Iter = func(ts *vm.ThreadState, self vm.Value) vm.Value { return p.object(ts, self, " Iter", iter) }
	}
	if next := def.Next; next != nil {
		spec.Iternext = func(ts *vm.ThreadState, self vm.Value) vm.Value {
			ended := false
			res := p.object(ts, self, " Next", func(t *Thread, v T) (Object, error) {
				obj, ok, err := next(t, v)
				if err == nil && !ok {
					ended = true
					return None, nil
				}
				return obj, err
			})
			if ended {
				return vm.NULL // without an exception
			}
			return res
		}
	}
	if call := def.Call; call != nil {
		sig := c.signatures.signature(def.Name, "__call__")
		spec.Call = func(ts *vm.ThreadState, self vm.Value, args []vm.Value, kwnames *vm.TupleObject) vm.Value {
			return p.method(ts, self, " Call", sig, call, args, kwnames)
		}
		if params := c.signatures.params["__call__"]; params != nil {
			// inspect.signature reads it from the instance.
			spec.Attrs = append(spec.Attrs, vm.HostTypeAttr{Name: "__text_signature__", Value: vm.PyUnicode_FromString(params.Text())})
		}
	}
	if def.Buffer != nil {
		spec.Buffer = p.buffer
	}
	if def.Exit != nil {
		p.addContextManager(spec)
	}
}

// method calls m, a Method of the class or its Call, for self.
func (p *protocols[T]) method(ts *vm.ThreadState, self vm.Value, what string, sig *vm.HostSignature, m Method[T], args []vm.Value, kwnames *vm.TupleObject) vm.Value {
	inst := p.c.live(self)
	if inst == nil {
		p.unbound(ts)
		return vm.NULL
	}
	t := p.i.callbackThread(ts, &inst.binding)
	defer t.leave()
	a, ok := bindArgs(t, sig, self, args, kwnames)
	if !ok {
		return vm.NULL
	}
	res, err := m(t, inst.value, a)
	vm.PyThreadState_HostReturn(ts)
	if err != nil {
		t.raiseHostError(err, p.tpName+what)
		return vm.NULL
	}
	return t.callbackResult(res, p.tpName+what)
}

// enterParams and exitParams are the parameters of __enter__ and __exit__.
var enterParams, exitParams = parseSignature("__enter__", ""), parseSignature("__exit__", "exc_type, exc_value, traceback, /")

// addContextManager adds the methods of the with statement.
func (p *protocols[T]) addContextManager(spec *vm.HostTypeSpec) {
	enter, exit := p.c.def.Enter, p.c.def.Exit
	if enter == nil {
		enter = func(t *Thread, _ T) (Object, error) { return t.Self(), nil }
	}
	add := func(name, what, doc string, params *vm.HostParams, m Method[T]) {
		sig := vm.NewHostSignature(params, name, p.c.def.Name+"."+name, "self")
		spec.Methods = append(spec.Methods, vm.PyMethodDef{
			MlName: name, MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS, MlDoc: params.Doc(name, "$self", doc),
			MlMeth: vm.MethFastcallKw(func(ts *vm.ThreadState, self vm.Value, args []vm.Value, kwnames *vm.TupleObject) vm.Value {
				return p.method(ts, self, what, sig, m, args, kwnames)
			}),
		})
	}
	add("__enter__", " Enter", "Enter the runtime context of a with statement.", enterParams,
		func(t *Thread, v T, _ Args) (Object, error) { return enter(t, v) })
	add("__exit__", " Exit", "Leave the runtime context of a with statement.", exitParams,
		func(t *Thread, v T, args Args) (Object, error) {
			handled, err := exit(t, v, args.Arg(1))
			return t.NewBool(handled), err
		})
}

// slots sets the slots of the sequence and of the operators.
func (p *protocols[T]) slots(s *vm.TypeSlots) {
	if p.c.def.Sequence != nil {
		p.sequence(s, p.c.def.Sequence)
	}
	for name, op := range p.c.def.Operators {
		what := " operator " + name
		// one calls an operator with one operand, or with an operand other that
		// cannot be the left one.
		one := func(ts *vm.ThreadState, self, other vm.Value) vm.Value {
			return p.object(ts, self, what, func(t *Thread, v T) (Object, error) {
				if other.IsNULL() {
					return op(t, v, Object{}, false)
				}
				return op(t, v, t.wrap(other), false)
			})
		}
		switch {
		case binarySlots[name] != nil:
			binarySlots[name](s, func(ts *vm.ThreadState, a, b vm.Value) vm.Value {
				self, other, reflected := a, b, false
				if p.c.of(a) == nil {
					if p.c.of(b) == nil {
						return vm.Py_NotImplemented
					}
					self, other, reflected = b, a, true
				}
				return p.object(ts, self, what, func(t *Thread, v T) (Object, error) { return op(t, v, t.wrap(other), reflected) })
			})
		case unarySlots[name] != nil:
			unarySlots[name](s, func(ts *vm.ThreadState, self vm.Value) vm.Value { return one(ts, self, vm.NULL) })
		case name == "bool":
			s.NbBool = func(ts *vm.ThreadState, self vm.Value) int { return p.truth(ts, one(ts, self, vm.NULL)) }
		case name == "in":
			s.SqContains = func(ts *vm.ThreadState, self, x vm.Value) int { return p.truth(ts, one(ts, self, x)) }
		case name == "len":
			length := func(ts *vm.ThreadState, self vm.Value) int {
				return p.length(ts, self, what, func(t *Thread, v T) (int, error) {
					obj, err := op(t, v, Object{}, false)
					if err != nil {
						return -1, err
					}
					n, err := t.Int(obj)
					return int(n), err
				})
			}
			s.SqLength, s.MpLength = length, length
		}
	}
}

// truth returns the truth of res, what an operator returned, or -1 with an exception
// set.
func (p *protocols[T]) truth(ts *vm.ThreadState, res vm.Value) int {
	if res.IsNULL() {
		return -1
	}
	return vm.PyObject_IsTrue(ts, res)
}

// richcompare is tp_richcompare: op is one of comparisons.
func (p *protocols[T]) richcompare(ts *vm.ThreadState, self, other vm.Value, op int) vm.Value {
	def := &p.c.def
	name := comparisons[op]
	f, negate := def.Operators[name], false
	if f == nil && op == vm.Py_NE {
		// As object.__ne__ does for a class with __eq__ alone.
		f, negate = def.Operators["=="], true
	}
	if f != nil {
		res := p.object(ts, self, " operator "+name, func(t *Thread, v T) (Object, error) { return f(t, v, t.wrap(other), false) })
		if !negate || res.IsNULL() || vm.Is(res, vm.Py_NotImplemented) {
			return res
		}
		is := vm.PyObject_IsTrue(ts, res)
		if is < 0 {
			return vm.NULL
		}
		return vm.PyBool_FromLong(is == 0)
	}
	equality := op == vm.Py_EQ || op == vm.Py_NE
	if def.Compare == nil && !(equality && def.Equal != nil) {
		return vm.Py_NotImplemented
	}
	o := p.c.of(other)
	if o == nil {
		return vm.Py_NotImplemented
	}
	if !o.bound() {
		p.unbound(ts)
		return vm.NULL
	}
	return with(p, ts, self, " comparison", vm.NULL, func(t *Thread, v T) (vm.Value, error) {
		if equality && def.Equal != nil {
			is, err := def.Equal(t, v, o.value)
			return vm.PyBool_FromLong(is == (op == vm.Py_EQ)), err
		}
		n, err := def.Compare(t, v, o.value)
		var is bool
		switch op {
		case vm.Py_LT:
			is = n < 0
		case vm.Py_LE:
			is = n <= 0
		case vm.Py_EQ:
			is = n == 0
		case vm.Py_NE:
			is = n != 0
		case vm.Py_GT:
			is = n > 0
		case vm.Py_GE:
			is = n >= 0
		}
		return vm.PyBool_FromLong(is), err
	})
}

// sequence sets the slots of the sequence q.
func (p *protocols[T]) sequence(s *vm.TypeSlots, q *Sequence[T]) {
	length := func(ts *vm.ThreadState, self vm.Value) int { return p.length(ts, self, " Len", q.Len) }
	s.SqLength, s.MpLength = length, length
	// item is self[i]; the caller has added the length to a negative index.
	item := func(t *Thread, v T, i, n int) (Object, error) {
		if i < 0 || i >= n {
			return Object{}, IndexError.Errorf("%s index out of range", p.c.def.Name)
		}
		return q.Item(t, v, i)
	}
	s.SqItem = func(ts *vm.ThreadState, self vm.Value, i int) vm.Value {
		return p.object(ts, self, " Item", func(t *Thread, v T) (Object, error) {
			n, err := p.checkLen(t, v, " Len", q.Len)
			if err != nil {
				return Object{}, err
			}
			return item(t, v, i, n)
		})
	}
	s.MpSubscript = func(ts *vm.ThreadState, self, key vm.Value) vm.Value {
		return p.object(ts, self, " Item", func(t *Thread, v T) (Object, error) {
			x, err := p.indexes(t, v, q, key)
			if err != nil {
				return Object{}, err
			}
			if !x.slice {
				return item(t, v, x.start, x.length)
			}
			var items []vm.Value // Len can say any number
			for k := range x.count {
				if err := t.checkItem(); err != nil {
					return Object{}, err
				}
				obj, err := q.Item(t, v, x.start+k*x.step)
				if err != nil {
					return Object{}, err
				}
				if err := t.checkObject(obj); err != nil {
					return Object{}, err
				}
				items = append(items, obj.value)
			}
			return t.wrap(vm.PyList_Pack(items...)), nil
		})
	}
	if q.Set == nil && q.Delete == nil {
		return
	}
	s.MpAssSubscript = func(ts *vm.ThreadState, self, key, value vm.Value) int {
		if value.IsNULL() && q.Delete == nil || !value.IsNULL() && q.Set == nil {
			verb := "assignment"
			if value.IsNULL() {
				verb = "deletion"
			}
			vm.PyErr_SetString(ts, vm.PyExc_TypeError, fmt.Sprintf("'%.200s' object does not support item %s", p.tpName, verb))
			return -1
		}
		what := " Set"
		if value.IsNULL() {
			what = " Delete"
		}
		return with(p, ts, self, what, -1, func(t *Thread, v T) (int, error) {
			// The items are those of before the first call.
			var items []vm.Value
			if vm.PySlice_Check(key) && !value.IsNULL() {
				fast := vm.PySequence_Fast(ts, value, "must assign iterable to a slice")
				if fast.IsNULL() {
					return -1, t.pyError()
				}
				items = append(items, vm.PySequence_Fast_ITEMS(fast)...)
			}
			x, err := p.indexes(t, v, q, key)
			switch {
			case err != nil:
				return -1, err
			case !x.slice && (x.start < 0 || x.start >= x.length):
				return -1, IndexError.Errorf("%s assignment index out of range", p.c.def.Name)
			case !x.slice && value.IsNULL():
				return 0, q.Delete(t, v, x.start)
			case !x.slice:
				return 0, q.Set(t, v, x.start, t.wrap(value))
			case value.IsNULL():
				if x.step > 0 {
					x.start, x.step = x.start+(x.count-1)*x.step, -x.step
				}
			case len(items) != x.count:
				return -1, ValueError.Errorf("attempt to assign sequence of size %d to slice of size %d", len(items), x.count)
			}
			for k := range x.count {
				if err := t.checkItem(); err != nil {
					return -1, err
				}
				if i := x.start + k*x.step; value.IsNULL() {
					err = q.Delete(t, v, i)
				} else {
					err = q.Set(t, v, i, t.wrap(items[k]))
				}
				if err != nil {
					return -1, err
				}
			}
			return 0, nil
		})
	}
}

// sequenceIndexes are the indexes that the key of a subscript of a sequence names.
type sequenceIndexes struct {
	length int
	// start is the index, or with slice the first of count indexes, step apart.
	start, step, count int
	slice              bool
}

// indexes returns the indexes of key in the sequence q of v.
func (p *protocols[T]) indexes(t *Thread, v T, q *Sequence[T], key vm.Value) (x sequenceIndexes, err error) {
	var stop int
	switch {
	case vm.PyIndex_Check(key):
		x.start = vm.PyNumber_AsSsize_t(t.ts, key, vm.PyExc_IndexError)
		if x.start == -1 && vm.PyErr_Occurred(t.ts) != nil {
			return x, t.pyError()
		}
	case vm.PySlice_Check(key):
		if x.slice = true; vm.PySlice_Unpack(t.ts, key, &x.start, &stop, &x.step) < 0 {
			return x, t.pyError()
		}
	default:
		return x, TypeError.Errorf("%s indices must be integers or slices, not %.200s", p.c.def.Name, vm.Py_TYPE(key).TpName)
	}
	// After the code of the key, which can change the sequence.
	if x.length, err = p.checkLen(t, v, " Len", q.Len); err != nil {
		return x, err
	}
	if x.slice {
		x.count = vm.PySlice_AdjustIndices(x.length, &x.start, &stop, x.step)
	} else if x.start < 0 {
		x.start += x.length
	}
	return x, nil
}
