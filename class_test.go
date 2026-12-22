package orochi

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/stdlib"
)

// classPoint is the Go value of the classes of the tests: a point with a
// name, a coordinate and ordered tags.
type classPoint struct {
	name string
	x    int64
	tags []classTag
	// secret is a Python object that only the Go value refers to, which
	// gc.get_referents of an instance must not find.
	secret Object
}

type classTag struct{ key, value string }

func (p *classPoint) tag(key string) (int, bool) {
	for i, t := range p.tags {
		if t.key == key {
			return i, true
		}
	}
	return -1, false
}

// classTestKit holds the classes of the tests and the module geo, which has
// three of them as members.
type classTestKit struct {
	point   *Class[*classPoint] // geo.Point: attributes, methods, New, Repr
	tags    *Class[*classPoint] // geo.Tags: a mutable mapping of the tags
	roTags  *Class[*classPoint] // geo.ROTags: a read-only one
	setOnly *Class[*classPoint] // SetOnlyTags of geo: Set without Delete
	counter *Class[int]         // Counter: a class of another T, of no module
	module  *Module
}

func newClassTestKit() *classTestKit {
	k := &classTestKit{}
	tagKey := func(t *Thread, key Object) (string, bool, error) {
		s, err := t.String(key)
		if err != nil {
			// A key that is not a str is missing (KeyError(key)).
			var exc *Exception
			if errors.As(err, &exc) {
				return "", false, nil
			}
			return "", false, err
		}
		return s, true, nil
	}
	mapping := Mapping[*classPoint]{
		Get: func(t *Thread, p *classPoint, key Object) (Object, bool, error) {
			s, ok, err := tagKey(t, key)
			if !ok || err != nil {
				return Object{}, false, err
			}
			i, found := p.tag(s)
			if !found {
				return Object{}, false, nil
			}
			return t.NewStr(p.tags[i].value), true, nil
		},
		Len: func(t *Thread, p *classPoint) (int, error) { return len(p.tags), nil },
		Keys: func(t *Thread, p *classPoint) ([]Object, error) {
			keys := make([]Object, len(p.tags))
			for i, tag := range p.tags {
				keys[i] = t.NewStr(tag.key)
			}
			return keys, nil
		},
		Set: func(t *Thread, p *classPoint, key, value Object) error {
			s, err := t.String(key)
			if err != nil {
				return err
			}
			v, err := t.String(value)
			if err != nil {
				return err
			}
			if i, found := p.tag(s); found {
				p.tags[i].value = v
			} else {
				p.tags = append(p.tags, classTag{s, v})
			}
			return nil
		},
		Delete: func(t *Thread, p *classPoint, key Object) (bool, error) {
			s, ok, err := tagKey(t, key)
			if !ok || err != nil {
				return false, err
			}
			i, found := p.tag(s)
			if found {
				p.tags = append(p.tags[:i], p.tags[i+1:]...)
			}
			return found, nil
		},
	}
	k.tags = NewClass(ClassDef[*classPoint]{Name: "Tags", Doc: "The tags of a point.", Mapping: &mapping})
	ro := mapping
	ro.Set, ro.Delete = nil, nil
	k.roTags = NewClass(ClassDef[*classPoint]{Name: "ROTags", Module: "geo", Mapping: &ro})
	setOnly := mapping
	setOnly.Delete = nil
	k.setOnly = NewClass(ClassDef[*classPoint]{Name: "SetOnlyTags", Module: "geo", Mapping: &setOnly})
	k.counter = NewClass(ClassDef[int]{
		Name: "Counter",
		Attrs: map[string]Attr[int]{
			"value": {Get: func(t *Thread, v int) (Object, error) { return t.NewInt(int64(v)), nil }},
		},
	})

	k.point = NewClass(ClassDef[*classPoint]{
		Name: "Point",
		Doc:  "A point of the tests.",
		Attrs: map[string]Attr[*classPoint]{
			"name": {
				Get: func(t *Thread, p *classPoint) (Object, error) { return t.NewStr(p.name), nil },
				Set: func(t *Thread, p *classPoint, value Object) error {
					s, err := t.String(value)
					if err != nil {
						return err
					}
					p.name = s
					return nil
				},
				Doc: "The name of the point.",
			},
			"x": {Get: func(t *Thread, p *classPoint) (Object, error) { return t.NewInt(p.x), nil }},
			"tags": {Get: func(t *Thread, p *classPoint) (Object, error) {
				return k.tags.Bind(t, p)
			}},
			"ro_tags": {Get: func(t *Thread, p *classPoint) (Object, error) {
				return k.roTags.Bind(t, p)
			}},
		},
		Methods: map[string]Method[*classPoint]{
			"move": func(t *Thread, p *classPoint, args Args) (Object, error) {
				dx := int64(1)
				if args.Len() > 1 {
					return Object{}, args.typeError("move", "move() takes at most 1 positional argument")
				}
				if args.Len() == 1 {
					n, err := t.Int(args.Arg(0))
					if err != nil {
						return Object{}, err
					}
					dx = n
				}
				for _, name := range args.Keywords() {
					if name != "dx" {
						return Object{}, args.typeError("move", "move() got an unexpected keyword argument '"+name+"'")
					}
					v, _ := args.Keyword("dx")
					n, err := t.Int(v)
					if err != nil {
						return Object{}, err
					}
					dx = n
				}
				p.x += dx
				return t.NewInt(p.x), nil
			},
			"describe": func(t *Thread, p *classPoint, args Args) (Object, error) {
				return t.NewStr(fmt.Sprintf("%s at %d with %d positional and %d keyword arguments",
					p.name, p.x, args.Len(), args.KeywordCount())), nil
			},
		},
		New: func(t *Thread, args Args) (*classPoint, error) {
			p := &classPoint{}
			if args.KeywordCount() == 0 {
				if err := args.Unpack("Point", &p.name, &p.x); err != nil {
					return nil, err
				}
				return p, nil
			}
			for _, name := range args.Keywords() {
				v, _ := args.Keyword(name)
				var err error
				switch name {
				case "name":
					p.name, err = t.String(v)
				case "x":
					p.x, err = t.Int(v)
				default:
					err = args.typeError("Point", "Point() got an unexpected keyword argument '"+name+"'")
				}
				if err != nil {
					return nil, err
				}
			}
			return p, nil
		},
		Repr: func(t *Thread, p *classPoint) (string, error) {
			return fmt.Sprintf("Point(%q, %d)", p.name, p.x), nil
		},
	})
	k.module = NewModule("geo", Members{"Point": k.point, "Tags": k.tags, "ROTags": k.roTags})
	return k
}

// helpers returns the module classhelp: make() binds a new point named "p"
// at 0 with the tag a=1, in the thread of the call.
func (k *classTestKit) helpers() *Module {
	return NewModule("classhelp", Members{
		"make": Func("make", func(t *Thread, args Args) (Object, error) {
			return k.point.Bind(t, &classPoint{name: "p", tags: []classTag{{"a", "1"}}})
		}),
	})
}

// startClassInterpreter starts an interpreter with the modules of k.
func startClassInterpreter(t testing.TB, k *classTestKit) *testInterpreter {
	t.Helper()
	return startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{k.module, k.helpers()} })
}

// bindGlobal binds v with c and sets the global name of __main__ to it.
func bindGlobal[T any](th *Thread, c *Class[T], name string, v T) (Object, error) {
	obj, err := c.Bind(th, v)
	if err != nil {
		return Object{}, err
	}
	return obj, th.SetAttr(th.Main(), name, obj)
}

// runClass runs fn in one Run of it and fails the test with its error and
// the traceback of its exception.
func runClass(t *testing.T, it *testInterpreter, fn func(th *Thread) error) {
	t.Helper()
	if err := it.Run(context.Background(), fn); err != nil {
		var exc *Exception
		if errors.As(err, &exc) {
			t.Fatalf("%v\n%s", err, exc.Traceback)
		}
		t.Fatal(err)
	}
}

// classChecks is Python code that the tests run first: raises(f, *args)
// returns the type name and the message of what f(*args) raises.
const classChecks = `
def raises(f, *args):
    try:
        f(*args)
    except BaseException as e:
        return type(e).__name__, str(e)
    raise AssertionError('%r raised nothing' % (f,))
`

func TestClassAttributes(t *testing.T) {
	k := newClassTestKit()
	it := startClassInterpreter(t, k)
	defer closeTestInterpreter(t, it)
	p := &classPoint{name: "a", x: 3}
	runClass(t, it, func(th *Thread) error {
		if _, err := bindGlobal(th, k.point, "p", p); err != nil {
			return err
		}
		return th.Exec(classChecks + `
import geo
assert p.name == 'a'
p.name = 'b'
assert p.name == 'b'
assert p.x == 3
assert raises(setattr, p, 'x', 4) == ('AttributeError', "attribute 'x' of 'geo.Point' objects is not writable")
assert raises(delattr, p, 'x') == ('AttributeError', "attribute 'x' of 'geo.Point' objects is not writable")
assert raises(delattr, p, 'name') == ('AttributeError', "cannot delete attribute 'name' of 'geo.Point' objects")
assert raises(setattr, p, 'name', 5)[0] == 'TypeError'
assert raises(getattr, p, 'y') == ('AttributeError', "'geo.Point' object has no attribute 'y'")
assert raises(setattr, p, 'y', 1) == ('AttributeError',
    "'geo.Point' object has no attribute 'y' and no __dict__ for setting new attributes")
assert geo.Point.name.__doc__ == 'The name of the point.'
assert geo.Point.x.__doc__ is None
assert type(geo.Point.__dict__['name']).__name__ == 'getset_descriptor'
assert raises(geo.Point.name.__get__, p.tags) == ('TypeError',
    "descriptor 'name' for 'geo.Point' objects doesn't apply to a 'geo.Tags' object")
`)
	})
	if p.name != "b" || p.x != 3 {
		t.Fatalf("the Go value is %+v", p)
	}
}

func TestClassMethods(t *testing.T) {
	k := newClassTestKit()
	it := startClassInterpreter(t, k)
	defer closeTestInterpreter(t, it)
	p := &classPoint{name: "a", x: 3}
	runClass(t, it, func(th *Thread) error {
		if _, err := bindGlobal(th, k.point, "p", p); err != nil {
			return err
		}
		return th.Exec(classChecks + `
import geo
assert p.move() == 4
assert p.move(2) == 6
assert p.move(dx=-1) == 5
m = p.move
assert m(1) == 6
assert geo.Point.move(p, 1) == 7
assert p.describe(1, 2, k=3) == 'a at 7 with 2 positional and 1 keyword arguments', p.describe(1, 2, k=3)
assert p.describe() == 'a at 7 with 0 positional and 0 keyword arguments'
assert raises(p.move, 1, 2) == ('TypeError', 'move() takes at most 1 positional argument')
assert raises(lambda: p.move(q=1)) == ('TypeError', "move() got an unexpected keyword argument 'q'")
assert raises(p.move, 'x')[0] == 'TypeError'
assert type(geo.Point.__dict__['move']).__name__ == 'method_descriptor'
assert geo.Point.move.__doc__ == 'move(...)\n\nHost method implemented in Go.'
assert geo.Point.move.__qualname__ == 'Point.move', geo.Point.move.__qualname__
assert raises(geo.Point.move, p.tags)[0] == 'TypeError'
`)
	})
	if p.x != 7 {
		t.Fatalf("the Go value is %+v", p)
	}
}

func TestClassMapping(t *testing.T) {
	k := newClassTestKit()
	it := startClassInterpreter(t, k)
	defer closeTestInterpreter(t, it)
	p := &classPoint{name: "a", tags: []classTag{{"a", "1"}}}
	runClass(t, it, func(th *Thread) error {
		if _, err := bindGlobal(th, k.point, "p", p); err != nil {
			return err
		}
		if _, err := bindGlobal(th, k.setOnly, "s", p); err != nil {
			return err
		}
		return th.Exec(classChecks + `
t = p.tags
assert t['a'] == '1'
assert len(t) == 1
assert 'a' in t and 'b' not in t and 1 not in t
t['b'] = '2'
assert len(t) == 2 and t['b'] == '2'
t['a'] = 'one'
assert list(t) == ['a', 'b'] and [k for k in t] == ['a', 'b']
del t['a']
assert list(t) == ['b']
assert raises(lambda: t['a']) == ('KeyError', "'a'")
e = None
try:
    t[(1, 2)]
except KeyError as exc:
    e = exc
assert e.args == ((1, 2),)
def delete(key):
    del t[key]
assert raises(delete, 'zz') == ('KeyError', "'zz'")
assert raises(t.__setitem__, 'c', 3)[0] == 'TypeError'
assert bool(t) and len(t) == 1
assert raises(hash, t) == ('TypeError', "unhashable type: 'geo.Tags'")
match t:
    case {'b': v}:
        assert v == '2'
    case _:
        raise AssertionError('no match')

r = p.ro_tags
assert r['b'] == '2' and len(r) == 1 and 'b' in r and list(r) == ['b']
def ro_set():
    r['b'] = 'x'
def ro_del():
    del r['b']
assert raises(ro_set) == ('TypeError', "'geo.ROTags' object does not support item assignment")
assert raises(ro_del) == ('TypeError', "'geo.ROTags' object does not support item deletion")

s['c'] = '3'
assert s['c'] == '3'
def so_del():
    del s['c']
assert raises(so_del) == ('TypeError', "'geo.SetOnlyTags' object does not support item deletion")
`)
	})
	want := []classTag{{"b", "2"}, {"c", "3"}}
	if fmt.Sprint(p.tags) != fmt.Sprint(want) {
		t.Fatalf("the tags are %v, want %v", p.tags, want)
	}
}

func TestClassMappingMixins(t *testing.T) {
	k := newClassTestKit()
	it := startClassInterpreter(t, k)
	defer closeTestInterpreter(t, it)
	p := &classPoint{name: "a", tags: []classTag{{"a", "1"}}}
	runClass(t, it, func(th *Thread) error {
		if _, err := bindGlobal(th, k.point, "p", p); err != nil {
			return err
		}
		return th.Exec(classChecks + `
import collections.abc, geo
t = p.tags
assert t.get('a') == '1' and t.get('zz') is None and t.get('zz', 'd') == 'd'
assert list(t.keys()) == ['a'] and list(t.values()) == ['1'] and list(t.items()) == [('a', '1')]
assert 'a' in t.keys() and ('a', '1') in t.items() and '1' in t.values()
t.update({'b': '2'}, c='3')
t.update([('d', '4')])
assert dict(t) == {'a': '1', 'b': '2', 'c': '3', 'd': '4'}, dict(t)
assert {**t} == dict(t)
assert t.setdefault('a', 'x') == '1'
assert t.setdefault('e', '5') == '5' and t['e'] == '5'
assert t.pop('e') == '5' and 'e' not in t
assert t.pop('e', 'gone') == 'gone'
assert raises(t.pop, 'e') == ('KeyError', "'e'")
assert t.popitem() == ('a', '1')
assert t == {'b': '2', 'c': '3', 'd': '4'}
assert {'b': '2', 'c': '3', 'd': '4'} == t
assert t != {'b': '2'} and not (t == {'b': '2'})
assert t == p.tags and t != 1
t.clear()
assert len(t) == 0 and dict(t) == {} and t == {}

r = p.ro_tags
assert r.get('a') is None and list(r.keys()) == [] and r == {}
for name in ('pop', 'popitem', 'clear', 'update', 'setdefault'):
    assert not hasattr(r, name), name
for name in ('get', 'keys', 'items', 'values', '__eq__'):
    assert geo.Tags.__dict__[name] is collections.abc.Mapping.__dict__[name], name
for name in ('pop', 'popitem', 'clear', 'update', 'setdefault'):
    assert geo.Tags.__dict__[name] is collections.abc.MutableMapping.__dict__[name], name
`)
	})
	if len(p.tags) != 0 {
		t.Fatalf("the tags are %v", p.tags)
	}
}

func TestClassMappingIteration(t *testing.T) {
	k := newClassTestKit()
	it := startClassInterpreter(t, k)
	defer closeTestInterpreter(t, it)
	p := &classPoint{name: "a", tags: []classTag{{"a", "1"}, {"b", "2"}, {"c", "3"}}}
	runClass(t, it, func(th *Thread) error {
		if _, err := bindGlobal(th, k.point, "p", p); err != nil {
			return err
		}
		return th.Exec(classChecks + `
t = p.tags
i = iter(t)
assert iter(i) is i
assert next(i) == 'a'
t['d'] = '4'
assert raises(next, i) == ('RuntimeError', 'Tags changed size during iteration')
del t['d']
# The error stays, as a dict iterator's does.
assert raises(next, i) == ('RuntimeError', 'Tags changed size during iteration')

def delete_while_iterating():
    for key in t:
        del t[key]
assert raises(delete_while_iterating) == ('RuntimeError', 'Tags changed size during iteration')
assert list(t) == ['b', 'c']

# A list of the keys does not mind.
for key in list(t):
    del t[key]
assert len(t) == 0 and list(t) == []

# Changes of values keep the size.
t['a'], t['b'] = '1', '2'
for key in t:
    t[key] += '!'
assert dict(t) == {'a': '1!', 'b': '2!'}

# The iterator goes over the snapshot of the keys that iter() took.
i = iter(t)
del t['a']
t['z'] = '9'
assert list(i) == ['a', 'b']
assert list(i) == []
`)
	})
}

func TestClassMappingABC(t *testing.T) {
	k := newClassTestKit()
	it := startClassInterpreter(t, k)
	defer closeTestInterpreter(t, it)
	p := &classPoint{name: "a", tags: []classTag{{"a", "1"}}}
	runClass(t, it, func(th *Thread) error {
		if _, err := bindGlobal(th, k.point, "p", p); err != nil {
			return err
		}
		if _, err := bindGlobal(th, k.setOnly, "s", p); err != nil {
			return err
		}
		return th.Exec(`
import collections.abc as abc, geo
assert isinstance(p.tags, abc.Mapping) and isinstance(p.tags, abc.MutableMapping)
assert issubclass(geo.Tags, abc.MutableMapping) and issubclass(geo.Tags, abc.Collection)
assert isinstance(p.tags, abc.Iterable) and isinstance(p.tags, abc.Sized) and isinstance(p.tags, abc.Container)
assert not isinstance(p.tags, abc.Hashable) and not isinstance(p.tags, dict)
assert isinstance(p.ro_tags, abc.Mapping) and not isinstance(p.ro_tags, abc.MutableMapping)
assert isinstance(s, abc.Mapping) and not isinstance(s, abc.MutableMapping)
assert not isinstance(p, abc.Mapping) and not isinstance(p, abc.Iterable)
match p:
    case {}:
        raise AssertionError('a point matched a mapping pattern')
`)
	})
}

func TestClassNewAndRepr(t *testing.T) {
	k := newClassTestKit()
	it := startClassInterpreter(t, k)
	defer closeTestInterpreter(t, it)
	var q Object
	runClass(t, it, func(th *Thread) error {
		if err := th.Exec(classChecks + `
import geo
q = geo.Point('q', 9)
assert repr(q) == 'Point("q", 9)' and str(q) == repr(q) and f'{q}' == repr(q)
assert q.name == 'q' and q.x == 9 and type(q) is geo.Point and isinstance(q, geo.Point)
assert geo.Point.__new__(geo.Point, 'r', 1).name == 'r'
assert geo.Point(name='k', x=2).x == 2 and geo.Point(x=3, name='j').name == 'j'
assert raises(lambda: geo.Point(z=1)) == ('TypeError', "Point() got an unexpected keyword argument 'z'")
assert raises(geo.Point, 'q')[0] == 'TypeError'
assert raises(geo.Point.__new__, geo.Tags, 'q', 1)[0] == 'TypeError'
assert raises(geo.Point.__new__, int, 'q', 1)[0] == 'TypeError'
assert '__new__' in geo.Point.__dict__ and '__repr__' in geo.Point.__dict__
assert '__new__' not in geo.Tags.__dict__ and '__repr__' not in geo.Tags.__dict__
assert repr(q.tags).startswith('<geo.Tags object at 0x')
`); err != nil {
			return err
		}
		var err error
		if q, err = th.Attr(th.Main(), "q"); err != nil {
			return err
		}
		v, ok := k.point.Value(th, q)
		if !ok || v.name != "q" || v.x != 9 {
			return fmt.Errorf("Value of q is %+v, %v", v, ok)
		}
		return nil
	})
	// New binds as Bind does: in the Run of the call.
	runClass(t, it, func(th *Thread) error {
		if _, ok := k.point.Value(th, q); ok {
			return errors.New("q is bound after the Run that made it")
		}
		return th.Exec(classChecks + `
assert raises(lambda: q.name) == ('ReferenceError', "'geo.Point' object is no longer bound to a Go value")
assert raises(repr, q) == ('ReferenceError', "'geo.Point' object is no longer bound to a Go value")
`)
	})
}

func TestClassBindingEndsWithRun(t *testing.T) {
	k := newClassTestKit()
	it := startClassInterpreter(t, k)
	defer closeTestInterpreter(t, it)
	p := &classPoint{name: "a", tags: []classTag{{"a", "1"}}}
	var kept, keptTags Object
	runClass(t, it, func(th *Thread) error {
		var err error
		if kept, err = bindGlobal(th, k.point, "p", p); err != nil {
			return err
		}
		if err := th.Exec(`
t = p.tags
i = iter(t)
m = p.move
assert p.name == 'a' and t['a'] == '1'
`); err != nil {
			return err
		}
		keptTags, err = th.Attr(th.Main(), "t")
		return err
	})
	runClass(t, it, func(th *Thread) error {
		if v, ok := k.point.Value(th, kept); ok || v != nil {
			return fmt.Errorf("Value after the Run is %v, %v", v, ok)
		}
		if _, ok := k.tags.Value(th, keptTags); ok {
			return errors.New("the tags are bound after the Run")
		}
		if err := k.point.Release(th, kept); err != nil {
			return fmt.Errorf("Release after the end: %v", err)
		}
		if err := th.Exec(classChecks + `
import geo
point = ('ReferenceError', "'geo.Point' object is no longer bound to a Go value")
tags = ('ReferenceError', "'geo.Tags' object is no longer bound to a Go value")
assert raises(lambda: p.name) == point
assert raises(setattr, p, 'name', 'b') == point
assert raises(delattr, p, 'name') == point
assert raises(lambda: p.x) == point
assert raises(p.move) == point
assert raises(m, 1) == point
assert raises(repr, p) == point
assert raises(lambda: p.tags) == point
assert raises(lambda: t['a']) == tags
assert raises(t.__setitem__, 'a', '2') == tags
assert raises(t.__delitem__, 'a') == tags
assert raises(len, t) == tags
assert raises(lambda: 'a' in t) == tags
assert raises(t.get, 'a') == tags
assert raises(list, t) == tags
assert raises(dict, t) == tags
assert raises(iter, t) == tags
assert raises(next, i) == tags
assert raises(lambda: t == {}) == tags
assert raises(t.pop, 'a') == tags
assert raises(t.update, {'b': '2'}) == tags
# What does not reach the Go value still works.
assert type(p) is geo.Point and isinstance(p, geo.Point) and 'move' in dir(p)
`); err != nil {
			return err
		}
		// The Go value is the host's again, and may be bound anew.
		if _, err := bindGlobal(th, k.point, "p2", p); err != nil {
			return err
		}
		return th.Exec(`
assert p2.name == 'a' and p2.tags['a'] == '1'
`)
	})
	if p.name != "a" || len(p.tags) != 1 {
		t.Fatalf("the Go value is %+v", p)
	}
}

func TestClassRelease(t *testing.T) {
	k := newClassTestKit()
	it := startClassInterpreter(t, k)
	defer closeTestInterpreter(t, it)
	other := startClassInterpreter(t, k)
	defer closeTestInterpreter(t, other)
	var foreign Object
	runClass(t, other, func(th *Thread) error {
		var err error
		foreign, err = k.point.Bind(th, &classPoint{name: "f"})
		return err
	})

	p := &classPoint{name: "a", tags: []classTag{{"a", "1"}}}
	runClass(t, it, func(th *Thread) error {
		obj, err := bindGlobal(th, k.point, "p", p)
		if err != nil {
			return err
		}
		if err := th.Exec("t = p.tags\nassert p.name == 'a'"); err != nil {
			return err
		}
		// A binding of the value that the host made, which is not chained
		// to p.
		if _, err := bindGlobal(th, k.tags, "own", p); err != nil {
			return err
		}
		if v, ok := k.point.Value(th, obj); !ok || v != p {
			return fmt.Errorf("Value is %v, %v", v, ok)
		}
		if err := k.point.Release(th, obj); err != nil {
			return err
		}
		if v, ok := k.point.Value(th, obj); ok || v != nil {
			return fmt.Errorf("Value after Release is %v, %v", v, ok)
		}
		if err := k.point.Release(th, obj); err != nil {
			return fmt.Errorf("the second Release: %v", err)
		}
		// Release drops the instance's reference to the value.
		if inst := vm.ObjectOf[instance[*classPoint]](obj.value); inst.value != nil || !inst.released || inst.parent != nil {
			return fmt.Errorf("the released instance still refers to %v", inst.value)
		}
		// Release of anything else is an error.
		tags, err := th.Attr(th.Main(), "t")
		if err != nil {
			return err
		}
		if err := k.point.Release(th, tags); err == nil {
			return errors.New("Release of a Tags instance with the Point class succeeded")
		}
		if err := k.point.Release(th, th.NewInt(1)); err == nil {
			return errors.New("Release of an int succeeded")
		}
		if err := k.point.Release(th, Object{}); err == nil {
			return errors.New("Release of the zero Object succeeded")
		}
		if err := k.point.Release(th, foreign); err == nil {
			return errors.New("Release of an object of another interpreter succeeded")
		}
		if _, ok := k.point.Value(th, foreign); ok {
			return errors.New("Value of an object of another interpreter succeeded")
		}
		// The view of p, t, ends with it; the binding of the host stays.
		return th.Exec(classChecks + `
assert raises(lambda: p.name) == ('ReferenceError', "'geo.Point' object is no longer bound to a Go value")
assert raises(lambda: t['a']) == ('ReferenceError', "'geo.Tags' object is no longer bound to a Go value")
assert own['a'] == '1'
`)
	})
	runClass(t, other, func(th *Thread) error {
		if _, ok := k.point.Value(th, foreign); ok {
			return errors.New("the object of the other interpreter is bound after its Run")
		}
		return nil
	})
}

// TestClassCheck checks that a class takes only its own instances: the
// others, even those of a class of the same T, are not bound to its values.
func TestClassCheck(t *testing.T) {
	k := newClassTestKit()
	it := startClassInterpreter(t, k)
	defer closeTestInterpreter(t, it)
	p := &classPoint{name: "a", tags: []classTag{{"a", "1"}}}
	runClass(t, it, func(th *Thread) error {
		tags, err := k.tags.Bind(th, p)
		if err != nil {
			return err
		}
		ro, err := k.roTags.Bind(th, p)
		if err != nil {
			return err
		}
		counter, err := k.counter.Bind(th, 7)
		if err != nil {
			return err
		}
		if err := k.point.Release(th, tags); err == nil {
			return errors.New("Point.Release of a Tags instance succeeded")
		}
		if _, ok := k.point.Value(th, tags); ok {
			return errors.New("Point.Value of a Tags instance succeeded")
		}
		if err := k.point.Release(th, counter); err == nil {
			return errors.New("Point.Release of a Counter instance succeeded")
		}
		if _, ok := k.point.Value(th, counter); ok {
			return errors.New("Point.Value of a Counter instance succeeded")
		}
		if v, ok := k.counter.Value(th, counter); !ok || v != 7 {
			return fmt.Errorf("Counter.Value is %v, %v", v, ok)
		}
		if _, ok := k.counter.Value(th, tags); ok {
			return errors.New("Counter.Value of a Tags instance succeeded")
		}
		// The slots of a class refuse the instances of another, which
		// the descriptors never pass them.
		typ, err := k.tags.Type(th)
		if err != nil {
			return err
		}
		tagsType := vm.AsType(typ.value)
		for _, obj := range []Object{ro, counter} {
			if v := tagsType.MpSubscript(th.ts, obj.value, th.NewStr("a").value); !v.IsNULL() {
				return fmt.Errorf("the mp_subscript of Tags gave a value for an instance of %s", vm.Py_TYPE(obj.value).TpName)
			}
			if err := th.pyError(); !strings.Contains(err.Error(), "ReferenceError") {
				return fmt.Errorf("the mp_subscript of Tags raised %v", err)
			}
		}
		return nil
	})
}

// TestClassPythonThread checks the bindings of a Python thread, which end
// with the thread and not with the Run that started it.
func TestClassPythonThread(t *testing.T) {
	k := newClassTestKit()
	it := startClassInterpreter(t, k)
	defer closeTestInterpreter(t, it)
	runClass(t, it, func(th *Thread) error {
		if _, err := bindGlobal(th, k.point, "p", &classPoint{name: "run"}); err != nil {
			return err
		}
		return th.Exec(classChecks + `
import threading, classhelp, geo
results = []
go = threading.Event()
def worker(kept):
    global theirs, made
    theirs = classhelp.make()
    made = geo.Point('t', 1)
    go.wait()
    # The Run that bound kept has returned; the thread's bindings stay.
    results.append(raises(lambda: kept.name))
    results.append((theirs.name, made.name, theirs.tags['a']))
worker_thread = threading.Thread(target=worker, args=(p,))
worker_thread.start()
`)
	})
	runClass(t, it, func(th *Thread) error {
		if err := th.Exec(`
go.set()
worker_thread.join()
point = ('ReferenceError', "'geo.Point' object is no longer bound to a Go value")
assert results == [point, ('p', 't', '1')], results
# The thread has ended, and its bindings with it.
assert raises(lambda: theirs.name) == point
assert raises(lambda: made.name) == point
`); err != nil {
			return err
		}
		theirs, err := th.Attr(th.Main(), "theirs")
		if err != nil {
			return err
		}
		if _, ok := k.point.Value(th, theirs); ok {
			return errors.New("the thread's binding is bound after the thread ended")
		}
		return nil
	})
}

func TestClassExecutor(t *testing.T) {
	k := newClassTestKit()
	e := newTestExecutor(t, ExecOptions{})
	var made []Object
	p := &classPoint{name: "e", tags: []classTag{{"a", "1"}}}
	makePoint := Func("make_point", func(th *Thread, args Args) (Object, error) {
		obj, err := k.point.Bind(th, p)
		made = append(made, obj)
		return obj, err
	})
	ctx := context.Background()
	if err, _ := e.interp.runMain(ctx, e.grace, 0, false, func(th *Thread) error {
		main := th.Main()
		fn := th.wrap(th.interp.makeHostFunction(th.ts, main.value, makePoint))
		return th.SetAttr(main, "make_point", fn)
	}); err != nil {
		t.Fatal(err)
	}
	// The interpreter of the Executor has no module with the class: its
	// type is of builtins.
	res := execute(t, e, "p = make_point()\np.move(2)\np")
	checkStop(t, res, StopFinished, "")
	if res.Value != `Point("e", 2)` {
		t.Fatalf("the value is %q: %s", res.Value, resultJSON(res))
	}
	// The binding ended with the Execute.
	res = execute(t, e, "p.name")
	checkStop(t, res, StopException, "ReferenceError")
	if res.Exception.Message != "'Point' object is no longer bound to a Go value" {
		t.Fatalf("the exception is %s", resultJSON(res))
	}
	res = execute(t, e, "q = make_point()\nq.name")
	checkStop(t, res, StopFinished, "")
	if res.Value != "'e'" {
		t.Fatalf("the value is %q", res.Value)
	}
	if err, _ := e.interp.runMain(ctx, e.grace, 0, false, func(th *Thread) error {
		for i, obj := range made {
			if _, ok := k.point.Value(th, obj); ok {
				return fmt.Errorf("the point of Execute %d is bound after it", i+1)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(made) != 2 || p.x != 2 {
		t.Fatalf("made %d points; the Go value is %+v", len(made), p)
	}
}

func TestClassCallbackErrors(t *testing.T) {
	other := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, other)
	var foreign Object
	runClass(t, other, func(th *Thread) error {
		foreign = th.NewStr("foreign")
		return nil
	})
	valueError := func(t *Thread, msg string) error {
		cls, err := t.Eval("ValueError")
		if err != nil {
			return err
		}
		return t.Raise(cls, msg)
	}
	failing := NewClass(ClassDef[*classPoint]{
		Name: "Failing",
		Attrs: map[string]Attr[*classPoint]{
			"plain":   {Get: func(t *Thread, p *classPoint) (Object, error) { return Object{}, errors.New("plain failure") }},
			"exc":     {Get: func(t *Thread, p *classPoint) (Object, error) { return Object{}, valueError(t, "bad value") }},
			"invalid": {Get: func(t *Thread, p *classPoint) (Object, error) { return Object{}, nil }},
			"foreign": {Get: func(t *Thread, p *classPoint) (Object, error) { return foreign, nil }},
			"settable": {
				Get: func(t *Thread, p *classPoint) (Object, error) { return t.NewStr(p.name), nil },
				Set: func(t *Thread, p *classPoint, value Object) error { return errors.New("set failure") },
			},
		},
		Methods: map[string]Method[*classPoint]{
			"fail": func(t *Thread, p *classPoint, args Args) (Object, error) {
				if args.Len() == 0 {
					return Object{}, errors.New("method failure")
				}
				return Object{}, valueError(t, "method value")
			},
		},
		Mapping: &Mapping[*classPoint]{
			Get: func(t *Thread, p *classPoint, key Object) (Object, bool, error) {
				return Object{}, false, errors.New("get failure")
			},
			Len: func(t *Thread, p *classPoint) (int, error) {
				if p.x < 0 {
					return int(p.x), nil
				}
				return 0, errors.New("len failure")
			},
			Keys: func(t *Thread, p *classPoint) ([]Object, error) {
				if p.x < 0 {
					return []Object{{}}, nil
				}
				return nil, valueError(t, "keys value")
			},
		},
		New: func(t *Thread, args Args) (*classPoint, error) { return nil, errors.New("new failure") },
		Repr: func(t *Thread, p *classPoint) (string, error) {
			return "", errors.New("repr failure")
		},
	})
	it := startTestInterpreter(t, func(o *Options) {
		o.Modules = []*Module{NewModule("failing", Members{"Failing": failing})}
	})
	defer closeTestInterpreter(t, it)
	runClass(t, it, func(th *Thread) error {
		if _, err := bindGlobal(th, failing, "f", &classPoint{name: "f"}); err != nil {
			return err
		}
		if _, err := bindGlobal(th, failing, "g", &classPoint{name: "g", x: -1}); err != nil {
			return err
		}
		if err := th.Exec(classChecks + `
import failing
assert raises(lambda: f.plain) == ('RuntimeError', 'plain failure')
assert raises(lambda: f.exc) == ('ValueError', 'bad value')
assert raises(lambda: f.invalid) == ('RuntimeError',
    'failing.Failing.invalid getter returned an invalid object without an error')
assert raises(lambda: f.foreign) == ('RuntimeError',
    'failing.Failing.foreign getter returned an object of another interpreter')
assert f.settable == 'f'
assert raises(setattr, f, 'settable', 'x') == ('RuntimeError', 'set failure')
assert raises(f.fail) == ('RuntimeError', 'method failure')
assert raises(f.fail, 1) == ('ValueError', 'method value')
assert raises(repr, f) == ('RuntimeError', 'repr failure')
assert raises(lambda: f['a']) == ('RuntimeError', 'get failure')
assert raises(lambda: 'a' in f) == ('RuntimeError', 'get failure')
assert raises(f.get, 'a') == ('RuntimeError', 'get failure')
assert raises(len, f) == ('RuntimeError', 'len failure')
assert raises(iter, f) == ('ValueError', 'keys value')
assert raises(len, g) == ('RuntimeError', 'failing.Failing Len returned a negative length')
assert raises(iter, g) == ('RuntimeError',
    'failing.Failing Keys returned an invalid object without an error')
assert raises(failing.Failing) == ('RuntimeError', 'new failure')
`); err != nil {
			return err
		}
		// The exception of a callback leaves the Run as itself.
		_, err := th.Eval("f.exc")
		var exc *Exception
		if !errors.As(err, &exc) || exc.Type != "ValueError" || exc.Message != "bad value" {
			return fmt.Errorf("f.exc gave %v", err)
		}
		return nil
	})
}

func TestClassSandbox(t *testing.T) {
	k := newClassTestKit()
	it := startClassInterpreter(t, k)
	defer closeTestInterpreter(t, it)
	runClass(t, it, func(th *Thread) error {
		secret, err := th.NewList(th.NewStr("secret"))
		if err != nil {
			return err
		}
		p := &classPoint{name: "a", tags: []classTag{{"key", "tagvalue"}}, secret: secret}
		if _, err := bindGlobal(th, k.point, "p", p); err != nil {
			return err
		}
		if _, err := bindGlobal(th, k.setOnly, "s", p); err != nil {
			return err
		}
		if err := th.SetAttr(th.Main(), "secret", secret); err != nil {
			return err
		}
		// Instances made around New, as object.__new__ would make them:
		// they are not bound.
		pointType, err := k.point.Type(th)
		if err != nil {
			return err
		}
		tagsType, err := k.tags.Type(th)
		if err != nil {
			return err
		}
		for name, typ := range map[string]Object{"zp": pointType, "zt": tagsType} {
			zero := vm.PyType_GenericAlloc(th.ts, vm.AsType(typ.value), 0)
			if zero.IsNULL() {
				return th.pyError()
			}
			obj := th.wrap(zero)
			if _, ok := k.point.Value(th, obj); ok {
				return fmt.Errorf("Value of %s succeeded", name)
			}
			if err := th.SetAttr(th.Main(), name, obj); err != nil {
				return err
			}
		}
		return th.Exec(classChecks + `
import copy, copyreg, gc, geo, pickle, weakref

# The type's dict and dir() hold what the class declares.
assert sorted(geo.Point.__dict__) == ['__doc__', '__module__', '__new__', '__repr__',
    'describe', 'move', 'name', 'ro_tags', 'tags', 'x'], sorted(geo.Point.__dict__)
mapping = ['__contains__', '__doc__', '__eq__', '__getitem__', '__hash__', '__iter__', '__len__',
    '__module__', 'get', 'items', 'keys', 'values']
assert sorted(geo.ROTags.__dict__) == mapping, sorted(geo.ROTags.__dict__)
assert sorted(type(s).__dict__) == sorted(mapping + ['__delitem__', '__setitem__']), sorted(type(s).__dict__)
assert sorted(geo.Tags.__dict__) == sorted(mapping + ['__delitem__', '__setitem__',
    '_MutableMapping__marker', 'clear', 'pop', 'popitem', 'setdefault', 'update']), sorted(geo.Tags.__dict__)
assert set(dir(p)) == set(dir(object)) | {'__module__', 'describe', 'move', 'name', 'ro_tags', 'tags', 'x'}
assert set(dir(p.ro_tags)) == set(dir(object)) | set(mapping)
assert geo.Tags.__hash__ is None and geo.Point.__hash__ is object.__hash__
assert geo.Point.__doc__ == 'A point of the tests.' and geo.ROTags.__doc__ is None
assert geo.Point.__module__ == 'geo' and geo.Point.__qualname__ == 'Point' and geo.Point.__name__ == 'Point'
assert geo.Point.__bases__ == (object,) and geo.Point.__mro__ == (geo.Point, object)

# No __dict__ and no weak references.
assert raises(lambda: p.__dict__) == ('AttributeError', "'geo.Point' object has no attribute '__dict__'")
assert raises(vars, p)[0] == 'TypeError'
assert raises(weakref.ref, p) == ('TypeError', "cannot create weak reference to 'geo.Point' object")
assert raises(weakref.ref, p.tags) == ('TypeError', "cannot create weak reference to 'geo.Tags' object")

# No subclasses.
def subclass(base):
    class S(base):
        pass
assert raises(subclass, geo.Point) == ('TypeError', "type 'geo.Point' is not an acceptable base type")
assert raises(subclass, geo.Tags) == ('TypeError', "type 'geo.Tags' is not an acceptable base type")
assert raises(type, 'S', (geo.Point,), {}) == ('TypeError', "type 'geo.Point' is not an acceptable base type")

# Immutable: the type, and the class of the instances.
assert raises(setattr, geo.Point, 'name', 1) == ('TypeError', "cannot set 'name' attribute of immutable type 'geo.Point'")
assert raises(setattr, geo.Point, 'extra', 1) == ('TypeError', "cannot set 'extra' attribute of immutable type 'geo.Point'")
# As in CPython, the message of a deletion says set.
assert raises(delattr, geo.Point, 'move') == ('TypeError', "cannot set 'move' attribute of immutable type 'geo.Point'")
assert raises(setattr, geo.Tags, '__getitem__', None)[0] == 'TypeError'
class X:
    pass
class Y:
    __slots__ = ('a', 'b')
immutable = ('TypeError', '__class__ assignment only supported for mutable types or ModuleType subclasses')
for cls in (X, Y, geo.Tags, geo.ROTags, object):
    assert raises(setattr, p, '__class__', cls) == immutable, cls
for obj in (X(), Y()):
    assert raises(setattr, obj, '__class__', geo.Point) == immutable, obj
assert type(p) is geo.Point

# No instances without New, and none around it.
assert raises(geo.Tags) == ('TypeError', "cannot create 'geo.Tags' instances")
assert raises(object.__new__, geo.Tags) == ('TypeError', "cannot create 'geo.Tags' instances")
assert raises(object.__new__, geo.Point) == ('TypeError', 'object.__new__(geo.Point) is not safe, use geo.Point.__new__()')
assert raises(copyreg._reconstructor, geo.Tags, object, None) == ('TypeError', "cannot create 'geo.Tags' instances")
assert raises(type(iter(p.tags))) == ('TypeError', "cannot create 'mapping_iterator' instances")

# The instances that the host makes around New are not bound.
point = ('ReferenceError', "'geo.Point' object is no longer bound to a Go value")
tags = ('ReferenceError', "'geo.Tags' object is no longer bound to a Go value")
assert raises(lambda: zp.name) == point
assert raises(setattr, zp, 'name', 'b') == point
assert raises(zp.move) == point
assert raises(repr, zp) == point
assert raises(lambda: zt['a']) == tags
assert raises(zt.__setitem__, 'a', '1') == tags
assert raises(len, zt) == tags
assert raises(iter, zt) == tags
assert raises(lambda: 'a' in zt) == tags

# The referents of an instance are its type alone.
assert gc.is_tracked(p)
assert gc.get_referents(p) == [geo.Point], sorted({type(r).__name__ for r in gc.get_referents(p)})
assert not any(r is secret for r in gc.get_referents(p))
assert gc.get_referents(p.tags) == [geo.Tags], sorted({type(r).__name__ for r in gc.get_referents(p.tags)})
assert gc.get_referents(zp) == [geo.Point]

# No pickling and no copying.
for proto in range(2, pickle.HIGHEST_PROTOCOL + 1):
    assert raises(pickle.dumps, p, proto) == ('TypeError', "cannot pickle 'geo.Point' object"), proto
    assert raises(pickle.dumps, p.tags, proto) == ('TypeError', "cannot pickle 'geo.Tags' object"), proto
for proto in (0, 1):
    assert raises(pickle.dumps, p, proto) == ('TypeError', "cannot pickle 'Point' object"), proto
    # As for the types of CPython that cannot be instantiated, such as
    # re.Match, protocols 0 and 1 write the class without the state, and
    # loading fails.
    data = pickle.dumps(p.tags, proto)
    assert b'Tags' in data and b'tagvalue' not in data and b'key' not in data, data
    assert raises(pickle.loads, data) == ('TypeError', "cannot create 'geo.Tags' instances")
for f in (copy.copy, copy.deepcopy):
    assert raises(f, p) == ('TypeError', "cannot pickle 'geo.Point' object")
    assert raises(f, p.tags) == ('TypeError', "cannot pickle 'geo.Tags' object")
assert raises(pickle.dumps, iter(p.tags))[0] == 'TypeError'
`)
	})
}

// TestClassModuleMember checks a class as a member of host modules: the
// modules have its type, and the first of them names its __module__.
func TestClassModuleMember(t *testing.T) {
	k := newClassTestKit()
	lone := NewClass(ClassDef[int]{Name: "Lone"})
	geo2 := NewModule("geo2", Members{"Point": k.point, "Counter": k.counter})
	it := startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{k.module, geo2} })
	defer closeTestInterpreter(t, it)
	runClass(t, it, func(th *Thread) error {
		// The type is made at the first use, here before the import.
		for name, c := range map[string]interface {
			Type(*Thread) (Object, error)
		}{"P": k.point, "C": k.counter, "L": lone} {
			typ, err := c.Type(th)
			if err != nil {
				return err
			}
			if err := th.SetAttr(th.Main(), name, typ); err != nil {
				return err
			}
		}
		var none *Class[int]
		if _, err := none.Bind(th, 1); err == nil {
			return errors.New("Bind of a nil Class succeeded")
		}
		if _, err := none.Type(th); err == nil {
			return errors.New("Type of a nil Class succeeded")
		}
		if err := none.Release(th, th.NewInt(1)); err == nil {
			return errors.New("Release of a nil Class succeeded")
		}
		if _, ok := none.Value(th, th.NewInt(1)); ok {
			return errors.New("Value of a nil Class succeeded")
		}
		return th.Exec(`
import geo, geo2
assert geo.Point is P and geo2.Point is P
assert P.__module__ == 'geo' and repr(P) == "<class 'geo.Point'>"
assert geo2.Counter is C and C.__module__ == 'geo2' and repr(C) == "<class 'geo2.Counter'>"
assert L.__module__ == 'builtins' and repr(L) == "<class 'Lone'>" and L.__qualname__ == 'Lone'
assert geo.ROTags.__module__ == 'geo' and not hasattr(geo, 'SetOnlyTags')
`)
	})
}

func TestClassNewClassPanics(t *testing.T) {
	get := func(t *Thread, v int) (Object, error) { return t.NewInt(int64(v)), nil }
	method := func(t *Thread, v int, args Args) (Object, error) { return t.NewInt(int64(v)), nil }
	length := func(t *Thread, v int) (int, error) { return 0, nil }
	item := func(t *Thread, v int, key Object) (Object, bool, error) { return Object{}, false, nil }
	for name, def := range map[string]ClassDef[int]{
		"no name":                          {},
		"a name that is not an identifier": {Name: "a-b"},
		"an attribute name that is not an identifier": {Name: "C", Attrs: map[string]Attr[int]{"1x": {Get: get}}},
		"a special attribute name":                    {Name: "C", Attrs: map[string]Attr[int]{"__len__": {Get: get}}},
		"a special method name":                       {Name: "C", Methods: map[string]Method[int]{"__getitem__": method}},
		"an attribute without Get":                    {Name: "C", Attrs: map[string]Attr[int]{"x": {}}},
		"a nil method":                                {Name: "C", Methods: map[string]Method[int]{"m": nil}},
		"an attribute that is also a method": {Name: "C", Attrs: map[string]Attr[int]{"x": {Get: get}},
			Methods: map[string]Method[int]{"x": method}},
		"a mapping without Keys": {Name: "C", Mapping: &Mapping[int]{Get: item, Len: length}},
		"a mapping without Get":  {Name: "C", Mapping: &Mapping[int]{Len: length}},
	} {
		assertPanics(t, "NewClass with "+name, func() { NewClass(def) })
	}
	// Private names are not special.
	NewClass(ClassDef[int]{Name: "C", Attrs: map[string]Attr[int]{"_x": {Get: get}, "__x": {Get: get}},
		Methods: map[string]Method[int]{"__m": method}})
}

// TestClassConcurrentRuns runs Runs that bind, on several goroutines and
// in two interpreters at once, for the race detector.
func TestClassConcurrentRuns(t *testing.T) {
	k := newClassTestKit()
	const goroutines, runs = 4, 25
	var interps []*testInterpreter
	for range 2 {
		it := startClassInterpreter(t, k)
		defer closeTestInterpreter(t, it)
		runClass(t, it, func(th *Thread) error {
			return th.Exec(`
def step(cur, old, n):
    t = cur.tags
    t['n'] = str(n)
    assert cur.move() == n + 1
    assert dict(t) == {'a': '1', 'n': str(n)}
    if old is not None:
        try:
            old.name
        except ReferenceError:
            pass
        else:
            raise AssertionError("the point of the previous Run is bound")
    return cur
`)
		})
		interps = append(interps, it)
	}
	var wg sync.WaitGroup
	errs := make(chan error, goroutines*len(interps))
	for _, it := range interps {
		for g := range goroutines {
			wg.Add(1)
			go func() {
				defer wg.Done()
				var old Object
				for n := range runs {
					p := &classPoint{name: fmt.Sprint(g), x: int64(n), tags: []classTag{{"a", "1"}}}
					err := it.Run(context.Background(), func(th *Thread) error {
						if old.valid() {
							if _, ok := k.point.Value(th, old); ok {
								return errors.New("the point of the previous Run is bound")
							}
						}
						obj, err := k.point.Bind(th, p)
						if err != nil {
							return err
						}
						step, err := th.Attr(th.Main(), "step")
						if err != nil {
							return err
						}
						prev := old
						if !prev.valid() {
							prev = th.wrap(vm.Py_None)
						}
						if _, err := th.Call(step, obj, prev, th.NewInt(int64(n))); err != nil {
							return err
						}
						old = obj
						return nil
					})
					if err == nil && (p.x != int64(n)+1 || len(p.tags) != 2) {
						err = fmt.Errorf("the Go value is %+v", p)
					}
					if err != nil {
						errs <- err
						return
					}
				}
			}()
		}
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

// chainNode is the Go value of the tests of chaining: a node of a tree.
type chainNode struct {
	name string
	kids []*chainNode
}

// chainKit holds the classes of the tests of chaining, and the module
// chain, which has them as members, with the host functions make(name),
// which binds a new node in the thread of its call, and release(node).
type chainKit struct {
	// node is chain.Node. first, kid(i) and the mapping's items are views
	// of the kids. Each of its other functions binds a view of the first
	// kid with the Thread of its call, and keeps it in made under the
	// function's name: the Set of slot, the Len, Keys, Set and Delete of
	// the mapping, Repr, and New. spawn(name) calls Node(name) from Go,
	// call(f) calls f, and after(f) calls f and returns a view of the
	// first kid.
	node *Class[*chainNode]
	// link is chain.Link, a class of another T: next is a view of the
	// next int, and i the int.
	link   *Class[int]
	made   map[string]Object
	module *Module
}

func newChainKit() *chainKit {
	k := &chainKit{made: map[string]Object{}}
	kid := func(t *Thread, n *chainNode, i int) (Object, error) {
		if i < 0 || i >= len(n.kids) {
			return Object{}, fmt.Errorf("%s has no kid %d", n.name, i)
		}
		return k.node.Bind(t, n.kids[i])
	}
	keep := func(t *Thread, what string, n *chainNode) error {
		obj, err := kid(t, n, 0)
		if err != nil {
			return err
		}
		k.made[what] = obj
		return nil
	}
	k.node = NewClass(ClassDef[*chainNode]{
		Name: "Node",
		Attrs: map[string]Attr[*chainNode]{
			"name":  {Get: func(t *Thread, n *chainNode) (Object, error) { return t.NewStr(n.name), nil }},
			"first": {Get: func(t *Thread, n *chainNode) (Object, error) { return kid(t, n, 0) }},
			"slot": {
				Get: func(t *Thread, n *chainNode) (Object, error) { return t.wrap(vm.Py_None), nil },
				Set: func(t *Thread, n *chainNode, _ Object) error { return keep(t, "attr set", n) },
			},
		},
		Methods: map[string]Method[*chainNode]{
			"kid": func(t *Thread, n *chainNode, args Args) (Object, error) {
				var i int64
				if err := args.Unpack("kid", &i); err != nil {
					return Object{}, err
				}
				return kid(t, n, int(i))
			},
			"spawn": func(t *Thread, n *chainNode, args Args) (Object, error) {
				typ, err := k.node.Type(t)
				if err != nil {
					return Object{}, err
				}
				return t.Call(typ, args.Arg(0))
			},
			"call": func(t *Thread, n *chainNode, args Args) (Object, error) {
				return t.Call(args.Arg(0))
			},
			"after": func(t *Thread, n *chainNode, args Args) (Object, error) {
				if _, err := t.Call(args.Arg(0)); err != nil {
					return Object{}, err
				}
				return kid(t, n, 0)
			},
		},
		Mapping: &Mapping[*chainNode]{
			Get: func(t *Thread, n *chainNode, key Object) (Object, bool, error) {
				s, err := t.String(key)
				if err != nil {
					return Object{}, false, nil
				}
				for i, c := range n.kids {
					if c.name == s {
						obj, err := kid(t, n, i)
						return obj, err == nil, err
					}
				}
				return Object{}, false, nil
			},
			Len: func(t *Thread, n *chainNode) (int, error) { return len(n.kids), keep(t, "mapping len", n) },
			Keys: func(t *Thread, n *chainNode) ([]Object, error) {
				keys := make([]Object, len(n.kids))
				for i, c := range n.kids {
					keys[i] = t.NewStr(c.name)
				}
				return keys, keep(t, "mapping keys", n)
			},
			Set:    func(t *Thread, n *chainNode, _, _ Object) error { return keep(t, "mapping set", n) },
			Delete: func(t *Thread, n *chainNode, _ Object) (bool, error) { return true, keep(t, "mapping delete", n) },
		},
		New: func(t *Thread, args Args) (*chainNode, error) {
			var name string
			if err := args.Unpack("Node", &name); err != nil {
				return nil, err
			}
			n := &chainNode{name: name, kids: []*chainNode{{name: name + ".a"}}}
			return n, keep(t, "new", n)
		},
		Repr: func(t *Thread, n *chainNode) (string, error) { return "Node(" + n.name + ")", keep(t, "repr", n) },
	})
	k.link = NewClass(ClassDef[int]{
		Name: "Link",
		Attrs: map[string]Attr[int]{
			"i":    {Get: func(t *Thread, v int) (Object, error) { return t.NewInt(int64(v)), nil }},
			"next": {Get: func(t *Thread, v int) (Object, error) { return k.link.Bind(t, v+1) }},
		},
	})
	k.module = NewModule("chain", Members{
		"Node": k.node,
		"Link": k.link,
		"make": Func("make", func(t *Thread, args Args) (Object, error) {
			var name string
			if err := args.Unpack("make", &name); err != nil {
				return Object{}, err
			}
			return k.node.Bind(t, &chainNode{name: name})
		}),
		"release": Func("release", func(t *Thread, args Args) (Object, error) {
			return t.wrap(vm.Py_None), k.node.Release(t, args.Arg(0))
		}),
	})
	return k
}

// unboundNode is what a use of an ended chain.Node raises, as raises gives
// it.
const unboundNode = `('ReferenceError', "'chain.Node' object is no longer bound to a Go value")`

func startChainInterpreter(t testing.TB, k *chainKit) *testInterpreter {
	t.Helper()
	return startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{k.module} })
}

// boundNames returns the names of the globals of __main__ that are bound
// instances of c, of those in names.
func boundNames[T any](th *Thread, c *Class[T], names ...string) ([]string, error) {
	var bound []string
	for _, name := range names {
		obj, err := th.Attr(th.Main(), name)
		if err != nil {
			return nil, err
		}
		if _, ok := c.Value(th, obj); ok {
			bound = append(bound, name)
		}
	}
	return bound, nil
}

// TestClassChainFunctions checks that a Bind in each kind of function of a
// class chains, to the instance whose function it is, so that it ends at
// that instance's Release; and that a Bind in New does not.
func TestClassChainFunctions(t *testing.T) {
	k := newChainKit()
	it := startChainInterpreter(t, k)
	defer closeTestInterpreter(t, it)
	tree := &chainNode{name: "r", kids: []*chainNode{{name: "a"}, {name: "b"}}}
	runClass(t, it, func(th *Thread) error {
		r, err := bindGlobal(th, k.node, "r", tree)
		if err != nil {
			return err
		}
		if err := th.Exec(`
import chain
views = {'attr get': r.first, 'method': r.kid(1), 'mapping get': r['b']}
r.slot = 1
assert len(r) == 2 and list(r) == ['a', 'b']
r['c'] = 1
del r['a']
assert repr(r) == 'Node(r)'
made = chain.Node('n')
`); err != nil {
			return err
		}
		views, err := th.Attr(th.Main(), "views")
		if err != nil {
			return err
		}
		for _, name := range []string{"attr get", "method", "mapping get"} {
			if k.made[name], err = th.Item(views, th.NewStr(name)); err != nil {
				return err
			}
		}
		names := []string{"attr get", "attr set", "method", "mapping get", "mapping len", "mapping keys",
			"mapping set", "mapping delete", "repr", "new"}
		for _, name := range names {
			obj, ok := k.made[name]
			if !ok {
				return fmt.Errorf("no Bind in %s", name)
			}
			if _, ok := k.node.Value(th, obj); !ok {
				return fmt.Errorf("the Bind in %s is not bound", name)
			}
		}
		if err := k.node.Release(th, r); err != nil {
			return err
		}
		for _, name := range names {
			_, ok := k.node.Value(th, k.made[name])
			switch {
			case name == "new" && !ok:
				return errors.New("the Bind in New ended at the Release of another instance")
			case name != "new" && ok:
				return fmt.Errorf("the Bind in %s is bound after the Release of its parent", name)
			}
		}
		return nil
	})
}

// TestClassChainRelease checks that the Release of an instance ends its
// views, and the views of its views.
func TestClassChainRelease(t *testing.T) {
	k := newChainKit()
	it := startChainInterpreter(t, k)
	defer closeTestInterpreter(t, it)
	tree := &chainNode{name: "r", kids: []*chainNode{{name: "a", kids: []*chainNode{{name: "aa"}}}, {name: "b"}}}
	m := newMetric()
	runClass(t, it, func(th *Thread) error {
		r, err := bindGlobal(th, k.node, "r", tree)
		if err != nil {
			return err
		}
		mo, err := bindGlobal(th, metricClass, "m", m)
		if err != nil {
			return err
		}
		if err := th.Exec(`
v = r.first
w = v.first
x = r['b']
f = m.fields
tg = m.tags
assert (v.name, w.name, x.name, f['used'], tg['host']) == ('a', 'aa', 'b', 12.5, 'WEB01')
`); err != nil {
			return err
		}
		if err := k.node.Release(th, r); err != nil {
			return err
		}
		if err := metricClass.Release(th, mo); err != nil {
			return err
		}
		if err := th.Exec(classChecks + `
node = ` + unboundNode + `
for o in (r, v, w, x):
    assert raises(lambda: o.name) == node
    assert raises(o.kid, 0) == node
fields = ('ReferenceError', "'telegraf.Fields' object is no longer bound to a Go value")
assert raises(lambda: f['used']) == fields
assert raises(f.__setitem__, 'used', 1.0) == fields
assert raises(lambda: tg['host']) == ('ReferenceError', "'telegraf.Tags' object is no longer bound to a Go value")
`); err != nil {
			return err
		}
		for _, check := range []func() ([]string, error){
			func() ([]string, error) { return boundNames(th, k.node, "v", "w", "x") },
			func() ([]string, error) { return boundNames(th, metricFieldsClass, "f") },
			func() ([]string, error) { return boundNames(th, metricTagsClass, "tg") },
		} {
			if bound, err := check(); err != nil || bound != nil {
				return fmt.Errorf("bound after the Release of their parent: %v, %v", bound, err)
			}
		}
		return nil
	})
	if used, _ := m.getField("used"); used != 12.5 {
		t.Fatalf("used is %v", used)
	}
}

// TestClassChainReleaseView checks that the Release of a view ends it and
// the views below it, and neither its parent nor its siblings.
func TestClassChainReleaseView(t *testing.T) {
	k := newChainKit()
	it := startChainInterpreter(t, k)
	defer closeTestInterpreter(t, it)
	tree := &chainNode{name: "r", kids: []*chainNode{{name: "a", kids: []*chainNode{{name: "aa"}}}, {name: "b"}}}
	runClass(t, it, func(th *Thread) error {
		if _, err := bindGlobal(th, k.node, "r", tree); err != nil {
			return err
		}
		// s is a sibling of v, and s2 one of the same node.
		if err := th.Exec("v = r.first\nw = v.first\ns = r.kid(1)\ns2 = r.kid(0)"); err != nil {
			return err
		}
		v, err := th.Attr(th.Main(), "v")
		if err != nil {
			return err
		}
		if err := k.node.Release(th, v); err != nil {
			return err
		}
		if err := th.Exec(classChecks + `
node = ` + unboundNode + `
assert raises(lambda: v.name) == node and raises(lambda: w.name) == node
assert (r.name, s.name, s2.name, s2.first.name, r.first.name) == ('r', 'b', 'a', 'aa', 'a')
`); err != nil {
			return err
		}
		bound, err := boundNames(th, k.node, "r", "v", "w", "s", "s2")
		if err != nil {
			return err
		}
		if !slices.Equal(bound, []string{"r", "s", "s2"}) {
			return fmt.Errorf("bound after the Release of v: %v", bound)
		}
		return nil
	})
}

// TestClassChainNew checks that a Bind in New does not chain, as there is
// no instance yet, even when New runs inside a function of an instance
// (spawn calls Node from Go): the instance that New makes, and what New
// binds, are bound in the thread of the call. So they stay at the Release
// of another instance, and end with the Run.
func TestClassChainNew(t *testing.T) {
	k := newChainKit()
	it := startChainInterpreter(t, k)
	defer closeTestInterpreter(t, it)
	tree := &chainNode{name: "r", kids: []*chainNode{{name: "a"}}}
	runClass(t, it, func(th *Thread) error {
		r, err := bindGlobal(th, k.node, "r", tree)
		if err != nil {
			return err
		}
		if err := th.Exec("import chain\nn = chain.Node('n')"); err != nil {
			return err
		}
		if err := th.SetAttr(th.Main(), "in_n", k.made["new"]); err != nil {
			return err
		}
		if err := th.Exec("p = r.spawn('p')\nassert type(p) is chain.Node"); err != nil {
			return err
		}
		if err := th.SetAttr(th.Main(), "in_p", k.made["new"]); err != nil {
			return err
		}
		n, err := th.Attr(th.Main(), "n")
		if err != nil {
			return err
		}
		if err := k.node.Release(th, n); err != nil {
			return err
		}
		if err := k.node.Release(th, r); err != nil {
			return err
		}
		bound, err := boundNames(th, k.node, "in_n", "p", "in_p")
		if err != nil {
			return err
		}
		if len(bound) != 3 {
			return fmt.Errorf("after the Release of n and r, only %v are bound", bound)
		}
		return th.Exec("assert (in_n.name, p.name, p.first.name, in_p.name) == ('n.a', 'p', 'p.a', 'p.a')")
	})
	runClass(t, it, func(th *Thread) error {
		bound, err := boundNames(th, k.node, "in_n", "p", "in_p")
		if err != nil {
			return err
		}
		if bound != nil {
			return fmt.Errorf("bound after their Run: %v", bound)
		}
		return th.Exec(classChecks + "assert raises(lambda: p.name) == " + unboundNode)
	})
}

// TestClassChainHostFunction checks that a Bind in a host function does
// not chain, even when Python code calls the function from inside a
// function of a class (call calls f from Go).
func TestClassChainHostFunction(t *testing.T) {
	k := newChainKit()
	it := startChainInterpreter(t, k)
	defer closeTestInterpreter(t, it)
	tree := &chainNode{name: "r", kids: []*chainNode{{name: "a"}}}
	runClass(t, it, func(th *Thread) error {
		r, err := bindGlobal(th, k.node, "r", tree)
		if err != nil {
			return err
		}
		if err := th.Exec("import chain\nh = r.call(lambda: chain.make('h'))"); err != nil {
			return err
		}
		if err := k.node.Release(th, r); err != nil {
			return err
		}
		if bound, err := boundNames(th, k.node, "h"); err != nil || bound == nil {
			return fmt.Errorf("h ended at the Release of r (%v)", err)
		}
		return th.Exec("assert h.name == 'h'")
	})
	runClass(t, it, func(th *Thread) error {
		if bound, err := boundNames(th, k.node, "h"); err != nil || bound != nil {
			return fmt.Errorf("h is bound after its Run (%v)", err)
		}
		return nil
	})
}

// TestClassChainBornEnded checks that a Bind in a function of a class does
// not take the instance for bound: when Python code that the function
// called has released it, the new view is born ended.
func TestClassChainBornEnded(t *testing.T) {
	k := newChainKit()
	it := startChainInterpreter(t, k)
	defer closeTestInterpreter(t, it)
	tree := &chainNode{name: "r", kids: []*chainNode{{name: "a"}}}
	runClass(t, it, func(th *Thread) error {
		if _, err := bindGlobal(th, k.node, "r", tree); err != nil {
			return err
		}
		if err := th.Exec(classChecks + `
import chain
assert r.after(lambda: None).name == 'a'
v = r.after(lambda: chain.release(r))
node = ` + unboundNode + `
assert raises(lambda: v.name) == node and raises(lambda: r.name) == node
`); err != nil {
			return err
		}
		if bound, err := boundNames(th, k.node, "v"); err != nil || bound != nil {
			return fmt.Errorf("the view of a released instance is bound (%v)", err)
		}
		return nil
	})
}

// TestClassChainPythonThread checks that a view that a Python thread takes
// of an instance of a Run ends with the Run, though the thread goes on.
func TestClassChainPythonThread(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	m := newMetric()
	runClass(t, it, func(th *Thread) error {
		if _, err := bindGlobal(th, metricClass, "m", m); err != nil {
			return err
		}
		return th.Exec(classChecks + `
import threading
taken, go = threading.Event(), threading.Event()
results = []
def worker():
    global view
    view = m.fields
    results.append(view['used'])
    taken.set()
    go.wait()
    # The Run that bound m has returned.
    results.append(raises(lambda: view['used']))
    results.append(raises(view.__setitem__, 'used', 1.0))
worker_thread = threading.Thread(target=worker)
worker_thread.start()
taken.wait()
`)
	})
	runClass(t, it, func(th *Thread) error {
		if err := th.Exec(`
go.set()
worker_thread.join()
fields = ('ReferenceError', "'telegraf.Fields' object is no longer bound to a Go value")
assert results == [12.5, fields, fields], results
`); err != nil {
			return err
		}
		if bound, err := boundNames(th, metricFieldsClass, "view"); err != nil || bound != nil {
			return fmt.Errorf("the view of the thread is bound after the Run (%v)", err)
		}
		return nil
	})
	if used, _ := m.getField("used"); used != 12.5 {
		t.Fatalf("the thread changed the metric after the Run: used is %v", used)
	}
}

// TestClassChainCost checks that the checks of chained instances are O(1):
// a traversal of a chain of N views (n = n.next) looks at about N parents,
// not N²/2; a Release in the middle of the chain ends every later view and
// no earlier one, at a cost of about N looks again; and the Releases in
// another tree leave the caches of the chain alone.
func TestClassChainCost(t *testing.T) {
	const n = 100_000
	k := newChainKit()
	it := startChainInterpreter(t, k)
	defer closeTestInterpreter(t, it)
	countParentHops.Store(true)
	defer countParentHops.Store(false)
	runClass(t, it, func(th *Thread) error {
		if _, err := bindGlobal(th, k.link, "head", 0); err != nil {
			return err
		}
		if err := th.Exec("n = head\nnodes = [head]"); err != nil {
			return err
		}
		// The traversal goes in steps, so that a cost of N²/2 shows at
		// the first.
		start := parentHops.Load()
		for done := 1000; done <= n; done += 1000 {
			if err := th.Exec("for _ in range(1000):\n    n = n.next\n    nodes.append(n)"); err != nil {
				return err
			}
			if hops := parentHops.Load() - start; hops > 2*int64(done) {
				return fmt.Errorf("a traversal of %d views looked at %d parents", done, hops)
			}
		}
		// Each Bind of a view looks at its parent: the counter counts.
		hops := parentHops.Load() - start
		if hops < n {
			return fmt.Errorf("a traversal of %d views looked at %d parents, fewer than the Binds", n, hops)
		}
		t.Logf("the traversal of %d views looked at %d parents", n, hops)
		if err := th.Exec(fmt.Sprintf("assert n.i == %d and len(nodes) == %d", n, n+1)); err != nil {
			return err
		}

		nodes, err := th.Attr(th.Main(), "nodes")
		if err != nil {
			return err
		}
		mid, err := th.Item(nodes, th.NewInt(n/2))
		if err != nil {
			return err
		}
		start = parentHops.Load()
		if err := k.link.Release(th, mid); err != nil {
			return err
		}
		if err := th.Exec(fmt.Sprintf(`
def alive(x):
    try:
        x.i
        return True
    except ReferenceError:
        return False
states = [alive(x) for x in nodes]
assert states == [True] * %d + [False] * %d, (states.count(True), states.count(False))
`, n/2, n/2+1)); err != nil {
			return err
		}
		if hops = parentHops.Load() - start; hops > 2*n {
			return fmt.Errorf("the checks after a Release in the middle looked at %d parents", hops)
		}
		t.Logf("the checks of the %d views after a Release in the middle looked at %d parents", n+1, hops)

		last, err := th.Item(nodes, th.NewInt(n/2-1))
		if err != nil {
			return err
		}
		start = parentHops.Load()
		for range 100 {
			other, err := k.link.Bind(th, 0)
			if err != nil {
				return err
			}
			view, err := th.Attr(other, "next")
			if err != nil {
				return err
			}
			if err := k.link.Release(th, view); err != nil {
				return err
			}
			if _, ok := k.link.Value(th, last); !ok {
				return errors.New("the last bound view of the chain ended at a Release in another tree")
			}
		}
		if hops = parentHops.Load() - start; hops > 1000 {
			return fmt.Errorf("100 Releases in another tree made the checks of the chain look at %d parents", hops)
		}
		t.Logf("100 Binds and Releases of views in another tree, and a check of the chain after each, looked at %d parents", hops)
		return nil
	})
}

// classExecEnv marks the options of the Executors of the tests of Class:
// the set-up of their sessions (executorTestSetup) gives their code
// make_point(name, x), which binds a point of execPointClass, in either
// backend.
const classExecEnv = "OROCHI_TEST_CLASS=1"

// execPointClass is the class of make_point. It is of no module, so its
// type is of builtins.
var execPointClass = NewClass(ClassDef[*classPoint]{
	Name: "Point",
	Attrs: map[string]Attr[*classPoint]{
		"name": {Get: func(t *Thread, p *classPoint) (Object, error) { return t.NewStr(p.name), nil }},
	},
	Repr: func(t *Thread, p *classPoint) (string, error) { return fmt.Sprintf("Point(%q, %d)", p.name, p.x), nil },
})

func init() {
	executorTestSetup = func(t *Thread, opts *ExecOptions) error {
		if !slices.Contains(opts.Env, classExecEnv) {
			return nil
		}
		makePoint := Func("make_point", func(t *Thread, args Args) (Object, error) {
			p := &classPoint{}
			if err := args.Unpack("make_point", &p.name, &p.x); err != nil {
				return Object{}, err
			}
			return execPointClass.Bind(t, p)
		})
		main := t.Main()
		return t.SetAttr(main, "make_point", t.wrap(t.interp.makeHostFunction(t.ts, main.value, makePoint)))
	}
}

// TestClassExecutorDescribe checks that the bindings of a cell end after
// the description of its exception, whose str() may use them, and before
// the next Execute, in both backends.
func TestClassExecutorDescribe(t *testing.T) {
	forBackends(t, func(t *testing.T, mk mkExec) {
		e := mk(t, ExecOptions{Env: []string{classExecEnv}})
		res := execute(t, e, "p = make_point('e', 1)\nraise ValueError(p)")
		checkStop(t, res, StopException, "ValueError")
		want := `Point("e", 1)`
		if res.Exception.Message != want || !strings.HasSuffix(strings.TrimRight(res.Exception.Traceback, "\n"), "\nValueError: "+want) {
			t.Fatalf("the exception is described as\n%s", resultJSON(res))
		}
		res = execute(t, e, "p.name")
		checkStop(t, res, StopException, "ReferenceError")
		if res.Exception.Message != "'Point' object is no longer bound to a Go value" {
			t.Fatalf("the exception is\n%s", resultJSON(res))
		}
		res = execute(t, e, "q = make_point('q', 2)\nq")
		checkStop(t, res, StopFinished, "")
		if res.Value != `Point("q", 2)` {
			t.Fatalf("the value is\n%s", resultJSON(res))
		}
	})
}

// The benchmarks of Class against conversion, on the metric of bind-bench,
// with one Run for every metric: BenchmarkClassBind is bind-bench's
// BenchmarkInRunBind, and BenchmarkClassConvert its BenchmarkInRunConvert.

// metric is modelled on Telegraf's metric (metric/metric.go): the tags
// sorted by key, the fields in the order of their addition, with values of
// int64, float64, bool or string.
type metric struct {
	name   string
	tags   []*metricTag
	fields []*metricField
	tm     time.Time
}

type metricTag struct{ key, value string }

type metricField struct {
	key   string
	value any
}

func newMetric() *metric {
	m := &metric{name: "mem", tm: time.Unix(0, 1700000000000000000)}
	m.addTag("host", "WEB01")
	m.addTag("dc", "tokyo")
	m.addField("used", 12.5)
	m.addField("total", 64.0)
	m.addField("free", 51.5)
	m.addField("n", int64(3))
	return m
}

func (m *metric) getTag(key string) (string, bool) {
	for _, t := range m.tags {
		if t.key == key {
			return t.value, true
		}
	}
	return "", false
}

// addTag sets the tag key, keeping the tags sorted by key, as Telegraf's
// AddTag does.
func (m *metric) addTag(key, value string) {
	i, found := slices.BinarySearchFunc(m.tags, key, func(t *metricTag, key string) int { return strings.Compare(t.key, key) })
	if found {
		m.tags[i].value = value
		return
	}
	m.tags = slices.Insert(m.tags, i, &metricTag{key, value})
}

func (m *metric) removeTag(key string) {
	m.tags = slices.DeleteFunc(m.tags, func(t *metricTag) bool { return t.key == key })
}

func (m *metric) getField(key string) (any, bool) {
	for _, f := range m.fields {
		if f.key == key {
			return f.value, true
		}
	}
	return nil, false
}

// addField sets the field key, an int64, a float64, a bool or a string.
func (m *metric) addField(key string, value any) {
	for _, f := range m.fields {
		if f.key == key {
			f.value = value
			return
		}
	}
	m.fields = append(m.fields, &metricField{key, value})
}

func (m *metric) removeField(key string) {
	m.fields = slices.DeleteFunc(m.fields, func(f *metricField) bool { return f.key == key })
}

// metricMap is m as the dict of bind-bench's conversion: name, tags, fields
// and time.
func metricMap(m *metric) map[string]any {
	tags := make(map[string]any, len(m.tags))
	for _, t := range m.tags {
		tags[t.key] = t.value
	}
	fields := make(map[string]any, len(m.fields))
	for _, f := range m.fields {
		fields[f.key] = f.value
	}
	return map[string]any{"name": m.name, "tags": tags, "fields": fields, "time": m.tm.UnixNano()}
}

// metricKey returns key as a string, and false when it is not a str: a
// missing key.
func metricKey(t *Thread, key Object) (string, bool) {
	s, err := t.String(key)
	return s, err == nil
}

var (
	metricTagsClass = NewClass(ClassDef[*metric]{
		Name:   "Tags",
		Module: "telegraf",
		Mapping: &Mapping[*metric]{
			Get: func(t *Thread, m *metric, k Object) (Object, bool, error) {
				s, ok := metricKey(t, k)
				if !ok {
					return Object{}, false, nil
				}
				v, ok := m.getTag(s)
				if !ok {
					return Object{}, false, nil
				}
				return t.NewStr(v), true, nil
			},
			Len: func(t *Thread, m *metric) (int, error) { return len(m.tags), nil },
			Keys: func(t *Thread, m *metric) ([]Object, error) {
				keys := make([]Object, len(m.tags))
				for i, tag := range m.tags {
					keys[i] = t.NewStr(tag.key)
				}
				return keys, nil
			},
			Set: func(t *Thread, m *metric, k, value Object) error {
				s, err := t.String(k)
				if err != nil {
					return err
				}
				v, err := t.String(value)
				if err != nil {
					return err
				}
				m.addTag(s, v)
				return nil
			},
			Delete: func(t *Thread, m *metric, k Object) (bool, error) {
				s, ok := metricKey(t, k)
				if !ok {
					return false, nil
				}
				if _, ok := m.getTag(s); !ok {
					return false, nil
				}
				m.removeTag(s)
				return true, nil
			},
		},
	})

	metricFieldsClass = NewClass(ClassDef[*metric]{
		Name:   "Fields",
		Module: "telegraf",
		Mapping: &Mapping[*metric]{
			Get: func(t *Thread, m *metric, k Object) (Object, bool, error) {
				s, ok := metricKey(t, k)
				if !ok {
					return Object{}, false, nil
				}
				v, ok := m.getField(s)
				if !ok {
					return Object{}, false, nil
				}
				switch v := v.(type) {
				case int64:
					return t.NewInt(v), true, nil
				case string:
					return t.NewStr(v), true, nil
				}
				obj, err := t.FromGo(v) // float64 and bool
				return obj, err == nil, err
			},
			Len: func(t *Thread, m *metric) (int, error) { return len(m.fields), nil },
			Keys: func(t *Thread, m *metric) ([]Object, error) {
				keys := make([]Object, len(m.fields))
				for i, f := range m.fields {
					keys[i] = t.NewStr(f.key)
				}
				return keys, nil
			},
			Set: func(t *Thread, m *metric, k, value Object) error {
				s, err := t.String(k)
				if err != nil {
					return err
				}
				var v any
				if err := t.ToGo(value, &v); err != nil {
					return err
				}
				switch v.(type) {
				case int64, float64, bool, string:
				default:
					return fmt.Errorf("a field is an int, a float, a bool or a str, not %T", v)
				}
				m.addField(s, v)
				return nil
			},
			Delete: func(t *Thread, m *metric, k Object) (bool, error) {
				s, ok := metricKey(t, k)
				if !ok {
					return false, nil
				}
				if _, ok := m.getField(s); !ok {
					return false, nil
				}
				m.removeField(s)
				return true, nil
			},
		},
	})

	metricClass = NewClass(ClassDef[*metric]{
		Name:   "Metric",
		Module: "telegraf",
		Attrs: map[string]Attr[*metric]{
			"name": {
				Get: func(t *Thread, m *metric) (Object, error) { return t.NewStr(m.name), nil },
				Set: func(t *Thread, m *metric, value Object) error {
					s, err := t.String(value)
					if err != nil {
						return err
					}
					m.name = s
					return nil
				},
			},
			"time": {
				Get: func(t *Thread, m *metric) (Object, error) { return t.NewInt(m.tm.UnixNano()), nil },
				Set: func(t *Thread, m *metric, value Object) error {
					n, err := t.Int(value)
					if err != nil {
						return err
					}
					m.tm = time.Unix(0, n)
					return nil
				},
			},
			"tags":   {Get: func(t *Thread, m *metric) (Object, error) { return metricTagsClass.Bind(t, m) }},
			"fields": {Get: func(t *Thread, m *metric) (Object, error) { return metricFieldsClass.Bind(t, m) }},
		},
	})
)

// metricBindScript is bind-bench's bindScript, and metricConvertScript its
// script, which does the same to the dict of a metric.
const (
	metricBindScript = `
def apply(metric):
    f = metric.fields
    f['ratio'] = f['used'] / f['total']
    t = metric.tags
    t['host'] = t['host'].lower()
    return metric
`
	metricConvertScript = `
def apply(metric):
    f = metric['fields']
    f['ratio'] = f['used'] / f['total']
    t = metric['tags']
    t['host'] = t['host'].lower()
    return metric
`
)

// metricBenchInterp returns the interpreter of the benchmarks, as
// bind-bench makes it.
func metricBenchInterp(b *testing.B) *Interpreter {
	in, err := New(Options{Stdlib: stdlib.FS})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { in.Close() })
	return in
}

// BenchmarkClassBind binds the metric, calls the script with it and
// releases it, for every metric, in one Run.
func BenchmarkClassBind(b *testing.B) {
	in := metricBenchInterp(b)
	m := newMetric()
	if err := in.Run(context.Background(), func(t *Thread) error {
		if err := t.Exec(metricBindScript); err != nil {
			return err
		}
		fn, err := t.Eval("apply")
		if err != nil {
			return err
		}
		b.ReportAllocs()
		for b.Loop() {
			obj, err := metricClass.Bind(t, m)
			if err != nil {
				return err
			}
			if _, err := t.Call(fn, obj); err != nil {
				return err
			}
			if err := metricClass.Release(t, obj); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		b.Fatal(err)
	}
	ratio, _ := m.getField("ratio")
	host, _ := m.getTag("host")
	if ratio != 12.5/64 || host != "web01" {
		b.Fatalf("ratio = %v, host = %q", ratio, host)
	}
}

// BenchmarkClassBindRun binds the metric and calls the script with it in a
// Run of its own, for every metric: the binding ends with the Run.
func BenchmarkClassBindRun(b *testing.B) {
	in := metricBenchInterp(b)
	ctx := context.Background()
	var fn Object
	if err := in.Run(ctx, func(t *Thread) error {
		if err := t.Exec(metricBindScript); err != nil {
			return err
		}
		var err error
		fn, err = t.Eval("apply")
		return err
	}); err != nil {
		b.Fatal(err)
	}
	m := newMetric()
	b.ReportAllocs()
	for b.Loop() {
		if err := in.Run(ctx, func(t *Thread) error {
			obj, err := metricClass.Bind(t, m)
			if err != nil {
				return err
			}
			_, err = t.Call(fn, obj)
			return err
		}); err != nil {
			b.Fatal(err)
		}
	}
	ratio, _ := m.getField("ratio")
	host, _ := m.getTag("host")
	if ratio != 12.5/64 || host != "web01" {
		b.Fatalf("ratio = %v, host = %q", ratio, host)
	}
}

// BenchmarkClassConvert converts the metric to a dict, calls the script
// with it and converts the result back, for every metric, in one Run.
func BenchmarkClassConvert(b *testing.B) {
	in := metricBenchInterp(b)
	m := metricMap(newMetric())
	var last map[string]any
	if err := in.Run(context.Background(), func(t *Thread) error {
		if err := t.Exec(metricConvertScript); err != nil {
			return err
		}
		fn, err := t.Eval("apply")
		if err != nil {
			return err
		}
		b.ReportAllocs()
		for b.Loop() {
			arg, err := t.FromGo(m)
			if err != nil {
				return err
			}
			res, err := t.Call(fn, arg)
			if err != nil {
				return err
			}
			var out map[string]any
			if err := t.ToGo(res, &out); err != nil {
				return err
			}
			last = out
		}
		return nil
	}); err != nil {
		b.Fatal(err)
	}
	fields, _ := last["fields"].(map[string]any)
	tags, _ := last["tags"].(map[string]any)
	if fields["ratio"] != 12.5/64 || tags["host"] != "web01" {
		b.Fatalf("ratio = %v, host = %v", fields["ratio"], tags["host"])
	}
}
