package vm

import "testing"

const surfacePrelude = `
def show(path, o):
    print(path, type(o).__name__, repr(getattr(o, '__doc__', None)), getattr(o, '__text_signature__', None))
`

func TestPy315PickleDocsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, surfacePrelude+`
import _pickle, inspect, pickle
for name in ('dump', 'dumps', 'load', 'loads', 'Pickler', 'Unpickler'):
    show(name, getattr(_pickle, name))
    print(inspect.signature(getattr(pickle, name)))
for tp in (_pickle.Pickler, _pickle.Unpickler):
    for name in ('dump', 'clear_memo', 'load', 'find_class', 'persistent_id', 'persistent_load', '__init__', '__sizeof__'):
        if name in vars(tp): show(tp.__name__ + '.' + name, vars(tp)[name])
`)
}

func TestPy315QueueDocsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, surfacePrelude+`
import _queue, inspect
show('SimpleQueue', _queue.SimpleQueue)
print(inspect.signature(_queue.SimpleQueue))
`)
}

// The slots that the PyType_Spec of a type gives are in the dict of the
// type also when they are the ones of object, and a tp_new that it does not
// give is not.
func TestPy315SpecSlotsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, surfacePrelude+`
import _collections, _elementtree, _functools, _io, _operator, _sqlite3, _struct
for tp in (_collections.deque, _collections.defaultdict, _collections._deque_iterator, _collections._deque_reverse_iterator,
           _elementtree.Element, _functools.partial, _io._IOBase, _io.IncrementalNewlineDecoder, _operator.itemgetter,
           _operator.attrgetter, _operator.methodcaller, _sqlite3.Connection, _sqlite3.Cursor, _sqlite3.PrepareProtocol,
           _struct.Struct):
    print(tp)
    for name in ('__getattribute__', '__setattr__', '__delattr__', '__new__', '__init__', '__hash__', '__iter__', '__repr__'):
        if name in vars(tp): show(name, vars(tp)[name])
        print(name, name in vars(tp), getattr(tp, name, 0) == getattr(object, name, None))
class P(_functools.partial): pass
p = P(int); p.x = 1; _functools.partial.__setattr__(p, 'y', 2); _functools.partial.__delattr__(p, 'x')
print(vars(p), _functools.partial.__getattribute__(p, 'y'))
class N(_io._IOBase): pass
print(type(N()), type(_io._IOBase()), _collections.deque.__getattribute__(_collections.deque([1], 5), 'maxlen'))
`)
}
