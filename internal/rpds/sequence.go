package rpds

import (
	"fmt"

	"github.com/i2y/orochi/internal/pyo3"
	"github.com/i2y/orochi/internal/vm"
)

// node is an item of a linked list, which many collections can share.
type node struct {
	item Value
	next *node
}

// reversed returns the items of n from the last to the first.
func reversed(n *node) *node {
	var r *node
	for ; n != nil; n = n.next {
		r = &node{n.item, r}
	}
	return r
}

// sequence is a List, a Stack or a Queue: the items of front, and then those of
// back from its last to its first, which only a Queue has. front is empty only
// when the whole is.
type sequence struct {
	vm.Object
	front, back *node
	n           int
}

func newSequence(ts *TS, k kind, front, back *node, n int) Value {
	return vm.ValueOf(&sequence{Object: vm.Object{ObType: stateSlot.Get(ts).types[k]}, front: front, back: back, n: n})
}

func sequenceOf(v Value) *sequence { return vm.ObjectOf[sequence](v) }

// items returns a function that returns the next item, and NULL at the end.
func (s *sequence) items() func() Value {
	front, back := s.front, s.back
	return func() Value { return nextItem(&front, &back) }
}

func nextItem(front, back **node) Value {
	if *front == nil {
		if *front, *back = reversed(*back), nil; *front == nil {
			return vm.NULL
		}
	}
	v := (*front).item
	*front = (*front).next
	return v
}

type sequenceIter struct {
	vm.Object
	front, back *node
}

func sequenceIterSlots(t *vm.TypeObject) {
	t.TpIter = vm.PyObject_SelfIter
	t.TpIternext = func(_ *TS, self Value) Value {
		it := vm.ObjectOf[sequenceIter](self)
		return nextItem(&it.front, &it.back)
	}
}

// sequenceSlots sets what the three classes share. iterator is the class of the
// iterators.
func sequenceSlots(t *vm.TypeObject, k, iterator kind) {
	name := classes[k].name
	t.TpIter = func(ts *TS, self Value) Value {
		s := sequenceOf(self)
		return vm.ValueOf(&sequenceIter{Object: vm.Object{ObType: stateSlot.Get(ts).types[iterator]}, front: s.front, back: s.back})
	}
	t.OwnSlots().MpLength = func(_ *TS, self Value) int { return sequenceOf(self).n }
	t.TpRepr = func(ts *TS, self Value) Value {
		s := *sequenceOf(self)
		if k == stack { // the repr is what makes an equal one
			s.front = reversed(s.front)
		}
		return reprOf(ts, name+"([", "])", s.items(), vm.PyObject_Repr)
	}
	t.TpHash = func(ts *TS, self Value) vm.Py_hash_t {
		if vm.Py_EnterRecursiveCall(ts, " while hashing an object") < 0 {
			return -1
		}
		defer vm.Py_LeaveRecursiveCall(ts)
		s := sequenceOf(self)
		sum := uint64(s.n)
		next := s.items()
		for i, v := 0, next(); !v.IsNULL(); i, v = i+1, next() {
			if vm.X_Py_CheckVisit(ts) {
				return -1
			}
			h := vm.PyObject_Hash(ts, v)
			if h == -1 {
				notHashable(ts, fmt.Sprintf("Unhashable type at %d element in %s: ", i, name), v)
				return -1
			}
			sum = mix(sum + uint64(h))
		}
		return hashValue(sum)
	}
	t.TpRichcompare = func(ts *TS, a, b Value, op int) Value {
		if op != vm.Py_EQ && op != vm.Py_NE || !is(ts, b, k) {
			return vm.Py_NotImplemented
		}
		x, y := sequenceOf(a), sequenceOf(b)
		equal := x.n == y.n
		nextX, nextY := x.items(), y.items()
		for v := nextX(); equal && !v.IsNULL(); v = nextX() {
			if vm.X_Py_CheckVisit(ts) {
				return vm.NULL
			}
			c := vm.PyObject_RichCompareBool(ts, v, nextY(), vm.Py_EQ)
			if c < 0 {
				return vm.NULL
			}
			equal = c > 0
		}
		return vm.PyBool_FromLong(equal == (op == vm.Py_EQ))
	}
}

/* ----- List */

func listSlots(t *vm.TypeObject) {
	sequenceSlots(t, list, listIterator)
	t.TpNew = arrayNew(list, func(ts *TS, items Value) Value {
		if is(ts, items, list) {
			s := sequenceOf(items)
			return newSequence(ts, list, s.front, nil, s.n)
		}
		backwards := vm.PyObject_CallOneArg(ts, vm.TypeValue(&vm.PyReversed_Type), items)
		if backwards.IsNULL() {
			return vm.NULL
		}
		var front *node
		n := 0
		if !each(ts, backwards, func(v Value) bool { front = &node{v, front}; n++; return true }) {
			return vm.NULL
		}
		return newSequence(ts, list, front, nil, n)
	})
	rest := func(ts *TS, s *sequence) Value {
		if s.n == 0 {
			return newSequence(ts, list, nil, nil, 0)
		}
		return newSequence(ts, list, s.front.next, nil, s.n-1)
	}
	const empty = "empty list has no first element"
	t.TpMethods = []vm.PyMethodDef{
		pyo3.NoArgs("__reduce__", func(_ *TS, self Value) Value {
			var items []Value
			next := sequenceOf(self).items()
			for v := next(); !v.IsNULL(); v = next() {
				items = append(items, v)
			}
			return reduced(self, items)
		}),
		pyo3.NoArgs("__reversed__", func(ts *TS, self Value) Value {
			s := sequenceOf(self)
			return newSequence(ts, list, reversed(s.front), nil, s.n)
		}),
		oneArg(list, "push_front", "other", func(ts *TS, self, v Value) Value {
			s := sequenceOf(self)
			return newSequence(ts, list, &node{v, s.front}, nil, s.n+1)
		}),
		pyo3.NoArgs("drop_first", func(ts *TS, self Value) Value {
			if sequenceOf(self).n == 0 {
				return setError(ts, vm.PyExc_IndexError, empty)
			}
			return rest(ts, sequenceOf(self))
		}),
	}
	t.TpGetset = []vm.PyGetSetDef{
		{Name: "first", Get: func(ts *TS, self Value, _ any) Value {
			if sequenceOf(self).n == 0 {
				return setError(ts, vm.PyExc_IndexError, empty)
			}
			return sequenceOf(self).front.item
		}},
		{Name: "rest", Get: func(ts *TS, self Value, _ any) Value { return rest(ts, sequenceOf(self)) }},
	}
}

/* ----- Stack */

func stackSlots(t *vm.TypeObject) {
	sequenceSlots(t, stack, stackIterator)
	t.TpNew = arrayNew(stack, func(ts *TS, items Value) Value {
		var front *node
		n := 0
		if !each(ts, items, func(v Value) bool { front = &node{v, front}; n++; return true }) {
			return vm.NULL
		}
		return newSequence(ts, stack, front, nil, n)
	})
	t.TpMethods = []vm.PyMethodDef{
		pyo3.NoArgs("peek", func(ts *TS, self Value) Value {
			if sequenceOf(self).n == 0 {
				return setError(ts, vm.PyExc_IndexError, "peeked an empty stack")
			}
			return sequenceOf(self).front.item
		}),
		pyo3.NoArgs("pop", func(ts *TS, self Value) Value {
			s := sequenceOf(self)
			if s.n == 0 {
				return setError(ts, vm.PyExc_IndexError, "popped an empty stack")
			}
			return newSequence(ts, stack, s.front.next, nil, s.n-1)
		}),
		oneArg(stack, "push", "other", func(ts *TS, self, v Value) Value {
			s := sequenceOf(self)
			return newSequence(ts, stack, &node{v, s.front}, nil, s.n+1)
		}),
	}
}

/* ----- Queue */

// enqueue adds v at the end of the items of front and back.
func enqueue(front, back **node, v Value) {
	if *front == nil {
		*front = &node{v, nil}
	} else {
		*back = &node{v, *back}
	}
}

func queueSlots(t *vm.TypeObject) {
	sequenceSlots(t, queue, queueIterator)
	t.TpNew = arrayNew(queue, func(ts *TS, items Value) Value {
		var front, back *node
		n := 0
		if !each(ts, items, func(v Value) bool { enqueue(&front, &back, v); n++; return true }) {
			return vm.NULL
		}
		return newSequence(ts, queue, front, back, n)
	})
	t.TpMethods = []vm.PyMethodDef{
		oneArg(queue, "enqueue", "value", func(ts *TS, self, v Value) Value {
			s := sequenceOf(self)
			front, back := s.front, s.back
			enqueue(&front, &back, v)
			return newSequence(ts, queue, front, back, s.n+1)
		}),
		pyo3.NoArgs("dequeue", func(ts *TS, self Value) Value {
			s := sequenceOf(self)
			if s.n == 0 {
				return setError(ts, vm.PyExc_IndexError, "dequeued an empty queue")
			}
			front, back := s.front.next, s.back
			if front == nil {
				front, back = reversed(back), nil
			}
			return newSequence(ts, queue, front, back, s.n-1)
		}),
		pyo3.NoArgs("peek", func(ts *TS, self Value) Value {
			if sequenceOf(self).n == 0 {
				return setError(ts, vm.PyExc_IndexError, "peeked an empty queue")
			}
			return sequenceOf(self).front.item
		}),
		pyo3.NoArgs("is_empty", func(_ *TS, self Value) Value { return vm.PyBool_FromLong(sequenceOf(self).n == 0) }),
	}
}
