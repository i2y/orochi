package orochi

import (
	"fmt"
	"sort"
	"strings"
	"sync/atomic"
	"unsafe"

	"github.com/i2y/orochi/internal/vm"
)

// A Class is a Python type whose instances refer to Go values of type T,
// without converting them: Python code reaches the value only through what
// the class declares. Make one with NewClass, and instances with Bind.
//
// A binding ends when the Run that made it returns, or at Release. A
// binding made in a Python thread (by a host function that a thread
// started by Python code calls) ends when that thread ends, and one made in
// an Execute of an Executor at the end of the Execute, after the Execute has
// described its exception and flushed its output. After its end, every
// use of the instance by Python code that would reach the Go value raises
// ReferenceError, as a dead weak proxy does; Value reports false and
// Release does nothing. The end does not drop the instance's reference to
// the value, which Release does.
//
// A Bind with the Thread of a function of a class (an attribute's Get or
// Set, a method, a function of the Mapping, or Repr) binds the new instance
// to the instance whose function it is, its parent: an attribute's Get that
// binds a view of the value, say, binds the view to the instance that it
// came from. The binding of such a child ends when its parent's ends, for
// any of the parent's reasons (the end of the parent's scope, its Release,
// or the end of its own parent's binding), and at its own Release, which
// ends neither its parent nor the other children. So a Python thread that
// gets a view cannot keep it bound after the end of the instance that it
// came from. A child refers to its parent, which stays in memory while the
// child does. A Bind in New, where there is no instance yet, binds in the
// scope of the thread of the call, and so does a Bind in a host function,
// even one that Python code calls from inside a function of a class.
//
// The instances of a class with ClassDef.Owned own their values, as an object
// of a type written in C owns its own: neither the end of a Run, a thread or
// an Execute ends their binding, nor that of an instance in whose function
// they were made. Release alone does. The class of an extension module, whose
// objects Python code makes and keeps, is one: a Counter that New makes, say.
// The collector frees the value with the instance; a value with a resource
// that must be given back needs a method for that, such as close, which can
// call Release. What the functions of such a class bind of other classes,
// without Owned, is chained to the instance as above.
//
// The functions of the class run with the GIL held, on the goroutine of the
// Python thread that uses the instance, which may not be the goroutine of
// the Run that bound it. The Go code of the host must not change the value
// without the GIL while it is bound: it changes it with a Thread of the
// interpreter (in a Run or a host function), or after the binding's end.
// The exception is a value with locks of its own, which every function of
// the class takes that uses what the locks guard. The works of AsyncMethods,
// which run without the GIL on goroutines of their own, need such a value
// unless they only read what nothing changes (see AsyncMethod).
//
// What Python code sees is what the class declares. The type's dict holds
// the attributes (getset descriptors), the methods (method descriptors) and
// the asynchronous methods (coroutine functions), each in name order,
// __module__ and __doc__, __new__ only with New and __repr__ only with Repr;
// a mapping class adds its slots, __hash__ (None)
// and the mixin methods of collections.abc.Mapping, or of MutableMapping
// when Set and Delete are both set, as collections.abc has them when the
// interpreter makes the type, and is a virtual subclass of that ABC.
// The instances have no __dict__ and no weak references. The type cannot
// be subclassed, is immutable (so __class__ assignment is refused), and
// cannot be instantiated by Python code without New. gc.get_referents of an
// instance gives its type alone. copy and pickle refuse instances with
// TypeError, as CPython refuses objects of C types that do not support
// pickling; as for those (re.Match, say), pickle protocols 0 and 1 write an
// instance of a class without New as a reference to the class alone, which
// loading refuses.
//
// Each interpreter that uses a Class gets its own type for it at the first
// use: Bind, Type, or the import of a host module that has the class as a
// member. Interpreters may use one Class at once. Like a Module, a Class is
// meant to be made once, in a package variable say: each one takes a slot
// in every interpreter that uses classes.
type Class[T any] struct {
	def     ClassDef[T]
	attrs   []string // the names of def.Attrs, sorted
	methods []string // the names of def.Methods, sorted
	// asyncMethods are the names of def.AsyncMethods, sorted.
	asyncMethods []string
	signatures   classSignatures
	// id is the index of the class's type in each interpreter
	// (classTypes).
	id int
	// layout is the layout of the instances, an instance[T], in every
	// type of the class. Its host data is the class (vm.HostTypeData).
	layout *vm.Layout
}

// ClassDef declares a Class.
type ClassDef[T any] struct {
	Name   string // __name__ and __qualname__; required
	Module string // __module__; the module that has the class as a member, if empty
	Doc    string

	Attrs   map[string]Attr[T]   // attributes
	Methods map[string]Method[T] // methods
	Mapping *Mapping[T]          // if set, instances are mappings

	// AsyncMethods are the methods that Python code awaits.
	AsyncMethods map[string]AsyncMethod[T]

	// New, if set, lets Python code make instances: Name(args...). The new
	// value is bound in the scope of the thread of the call, as a Bind in
	// New binds: New does not chain (see Class).
	New func(t *Thread, args Args) (T, error)
	// Owned makes the instances own their values: their binding ends at
	// Release alone, not with the Run or the thread that made them, nor with
	// another instance (see Class). It is for values that belong to Python
	// code, not to the host: any thread of the interpreter may use one, at any
	// time, as long as Python code keeps the instance.
	Owned bool
	// Repr, if set, is repr() of an instance.
	Repr func(t *Thread, v T) (string, error)

	// Sequence, if set, makes the instances sequences.
	Sequence *Sequence[T]
	// Next makes the instances iterators: it returns the next item, or false when
	// there is none. Iter makes them iterable: it returns an iterator, such as an
	// instance of a class with Next. A class with Next needs no Iter.
	Iter func(t *Thread, v T) (Object, error)
	Next func(t *Thread, v T) (item Object, ok bool, err error)
	// Equal is == and != of two instances. Compare orders two instances: its result
	// is negative, 0 or positive, as that of cmp.Compare, and it is ==
	// and != too when Equal is not set. An instance is equal to no other object;
	// Operators can compare with those. Hash is hash(), which must be the same for equal
	// instances. An instance of a class with a comparison but without Hash cannot be a
	// key of a dict.
	Equal   func(t *Thread, v, other T) (bool, error)
	Compare func(t *Thread, v, other T) (int, error)
	Hash    func(t *Thread, v T) (uint64, error)
	// Call makes the instances callable. Its name in Signatures is "__call__".
	Call Method[T]
	// Exit makes the instances context managers: the with statement calls Enter, whose
	// result is the target of its "as", or the instance itself without Enter, and at
	// its end Exit, with the exception that ended the block, or None. A true result
	// says that the exception is handled. A context manager that waits lets the other
	// threads run with Thread.Detach.
	Enter func(t *Thread, v T) (Object, error)
	Exit  func(t *Thread, v T, exc Object) (handled bool, err error)
	// Operators are the operators of the instances, by name:
	//   - with two operands: + - * @ / // % ** divmod << >> & | ^, and += and so on,
	//     which change the instance and return Thread.Self; without one, += uses +;
	//   - comparisons: == != < <= > >=, for operands that Equal and Compare do not take;
	//     != is the contrary of == when it is not there;
	//   - in, whose other operand is the object on its left;
	//   - with one operand: neg pos abs invert (~) bool len int float index.
	Operators map[string]Operator[T]
	// Buffer gives the memory of an instance to memoryview and to everything that
	// takes a bytes-like object: a Buffer of NewBuffer, whose items they read, and
	// write if it is writable, without a copy. They keep the memory after the end of
	// the binding, so only a class with Owned can have it. Python code can use the
	// memory whenever it runs, so Go code must not do so without the GIL, and after an
	// append that moves the items the memoryviews that exist have the old ones.
	Buffer func(t *Thread, v T) (*Buffer, error)

	// Signatures declares the parameters of methods and asynchronous methods, by
	// name, and those of New as "__new__": each is what stands in the parentheses of
	// the def of Python, without self (or cls), as HostFunction.Signature says. The
	// Args of the method then hold a value for each parameter. Docs has the __doc__
	// of methods and asynchronous methods, by name.
	Signatures map[string]string
	Docs       map[string]string
}

// Attr is an attribute of the instances of a Class: a getset descriptor.
// Without Set it is read-only, and del raises AttributeError either way.
type Attr[T any] struct {
	Get func(t *Thread, v T) (Object, error)
	Set func(t *Thread, v T, value Object) error // nil: read-only
	Doc string
}

// Method is a method of the instances of a Class: a method descriptor whose
// arguments come as a host function's do.
type Method[T any] func(t *Thread, v T, args Args) (Object, error)

// AsyncMethod is a method of the instances of a Class that Python code
// awaits: a coroutine function, as if `async def` had made it in the body of
// the class. It is to a Method what AsyncFunc is to Func.
//
// It is called when the coroutine first runs, in the thread of the event loop,
// with the GIL. It takes what the work needs out of args and returns the work,
// which runs on a goroutine of its own, without the GIL, while the event loop
// runs other tasks; an error is the exception of the await. It should not
// block. AsyncFunc says how an await is cancelled, and what becomes of a panic.
//
// v is the instance's value. The function itself, and an AsyncResult that its
// work returns, may use it as a Method does. The work may use it only as far
// as v allows use by several goroutines at once, with locks of its own say:
// while it runs, Python code can use the instance in other tasks and threads,
// and call this method again.
//
// The binding of the instance is checked when the coroutine first runs, so the
// await raises ReferenceError when it has ended by then, though the call that
// made the coroutine came before. An end of the binding while the work runs,
// by Release say, neither cancels the ctx of the work nor changes its result.
// So what the work uses must stay usable until the work returns, not only
// until the binding ends.
//
// A Bind with the Thread of the function or of its AsyncResult binds the new
// instance to the instance whose method it is (see Class). When the binding of
// that one has ended before the AsyncResult is called, the binding of the new
// instance has ended too: the await returns it, and its use raises
// ReferenceError.
type AsyncMethod[T any] func(t *Thread, v T, args Args) (AsyncWork, error)

// Mapping makes the instances of a Class mappings. A missing key (found
// false) raises KeyError(key); assignment without Set, and del without
// Delete, raise TypeError, as for a mappingproxy. "in" calls Get. An
// iterator goes over a snapshot of Keys that iter() takes, and raises
// RuntimeError when Len changes from the snapshot's length, as a dict's
// iterator does when the dict changes size.
type Mapping[T any] struct {
	Get    func(t *Thread, v T, key Object) (value Object, found bool, err error) // required
	Len    func(t *Thread, v T) (int, error)                                      // required
	Keys   func(t *Thread, v T) ([]Object, error)                                 // required: the keys, in order
	Set    func(t *Thread, v T, key, value Object) error                          // nil: read-only
	Delete func(t *Thread, v T, key Object) (found bool, err error)               // nil: no del
}

// instance is the struct of an instance of a Class[T]: one allocation for
// Bind, of the root of a tree of chained instances too.
type instance[T any] struct {
	vm.Object
	binding // at the same offset for every T (binding.object)
	value   T
	// tree is the record of the instance's tree when the instance is its
	// root (binding.root is then &tree), unused otherwise.
	tree rootBinding
}

// rootBinding is the record that the instances of a tree share: the root,
// which a Bind outside the functions of a class bound in the host scope of
// a thread state, and the instances chained to it, each of which a Bind in
// a function of its parent's class bound (see Class.Bind).
type rootBinding struct {
	// scope is the scope of the root's binding.
	scope *vm.HostScope
	// gen counts the Releases in the tree: a check's cache holds within
	// one gen. Another tree's Release leaves it alone.
	gen uint64
}

// binding is the binding of an instance. Its fields, and those of its
// tree's record, are read and written only with the GIL of the
// interpreter held, as every use of an instance is, so they are plain
// fields.
type binding struct {
	// root is the record of the instance's tree, nil when the instance
	// was never bound.
	root *rootBinding
	// parent is the binding of the instance's parent: nil for a root, and
	// after the end of the binding is known (released).
	parent *binding
	// cacheGen and cacheAlive are what the last check found of the
	// parent's binding (whether it has not ended), which holds while
	// cacheGen is root.gen.
	cacheGen   uint64
	cacheAlive bool
	// released is set by Release, and by a check that finds the binding
	// ended, after which every check is O(1).
	released bool
}

// countParentHops makes parentHops count the looks at the binding of a
// parent: one at the Bind of a child, and one for each step up of a check.
// For the tests of the cost of a chain.
var (
	countParentHops atomic.Bool
	parentHops      atomic.Int64
)

func parentHop() {
	if countParentHops.Load() {
		parentHops.Add(1)
	}
}

// bindRoot binds b, the binding of an instance whose tree record is tree,
// as the root of its tree, in the host scope of ts.
func (b *binding) bindRoot(tree *rootBinding, ts *vm.ThreadState) {
	tree.scope = vm.PyThreadState_HostScope(ts)
	b.root = tree
}

// bindChild binds b to parent, in parent's tree. It does not take the
// parent for bound: Python code that the parent's function called may have
// released it, and then b is born ended.
func (b *binding) bindChild(parent *binding) {
	b.root, b.parent = parent.root, parent
	parentHop()
	alive := parent.bound()
	b.cacheGen, b.cacheAlive = b.root.gen, alive
	if !alive {
		b.released, b.parent = true, nil
	}
}

// release ends the binding b, and the bindings below it: the next check of
// each instance of the tree looks at its parent again.
func (b *binding) release() {
	b.released, b.parent = true, nil
	b.root.gen++
}

// bound reports whether the binding b has not ended: the instance was
// bound and not released, the scope of its tree has not ended, and its
// parent, if it has one, is bound. A check is O(1), but the first check of
// a child after a Release in its tree: it goes up to the first instance
// whose answer is known (a released one, the root, or one that a check
// found bound since that Release), and gives that answer to the instances
// on the way, so that each instance goes up once for each Release. It goes
// up in a loop, which a chain of any length cannot overflow.
func (b *binding) bound() bool {
	r := b.root
	if r == nil || b.released || r.scope.Ended() {
		return false
	}
	if b.parent == nil {
		return true
	}
	if b.cacheGen == r.gen {
		return b.cacheAlive
	}
	alive := true
	end := b.parent
	for {
		parentHop()
		if end.released {
			alive = false
			break
		}
		if end.parent == nil {
			// The root, which is bound: its scope has not ended.
			break
		}
		if end.cacheGen == r.gen {
			alive = end.cacheAlive
			break
		}
		end = end.parent
	}
	for x := b; x != end; {
		next := x.parent
		x.cacheGen, x.cacheAlive = r.gen, alive
		if !alive {
			x.released, x.parent = true, nil
		}
		x = next
	}
	return alive
}

// classCount numbers the classes (Class.id).
var classCount atomic.Int64

// classTypes are the types of the classes in an interpreter, by Class.id.
type classTypes struct{ types []*vm.TypeObject }

// classTypesSlot holds the classTypes of each interpreter, so that a
// subinterpreter has types of its own.
var classTypesSlot = vm.NewInterpSlot[classTypes]()

// NewClass makes a Class from def. It panics on an invalid def, as
// NewModule and Func do: a Name that is not a Python identifier; an
// attribute or method name that is not one, or that is a special name
// (__x__), which the class's own slots take; a name that is in more than one
// of Attrs, Methods and AsyncMethods; an attribute without Get or a nil
// method; a Mapping without Get, Len or Keys; a Sequence without Len or Item; an
// operator that does not exist; protocols that do not go together, such as a Buffer
// without Owned; a signature that is not valid, or one or a doc of a method that the
// class does not have. NewClass copies the maps.
func NewClass[T any](def ClassDef[T]) *Class[T] {
	if !isIdentifier(def.Name) {
		panic(fmt.Sprintf("orochi: NewClass name %q is not a Python identifier", def.Name))
	}
	c := &Class[T]{def: def}
	c.def.Attrs = make(map[string]Attr[T], len(def.Attrs))
	for name, a := range def.Attrs {
		checkClassMember(def.Name, "attribute", name)
		if a.Get == nil {
			panic(fmt.Sprintf("orochi: NewClass %s: attribute %s has no Get", def.Name, name))
		}
		c.def.Attrs[name] = a
		c.attrs = append(c.attrs, name)
	}
	c.def.Methods = make(map[string]Method[T], len(def.Methods))
	for name, m := range def.Methods {
		checkClassMember(def.Name, "method", name)
		if m == nil {
			panic(fmt.Sprintf("orochi: NewClass %s: method %s is nil", def.Name, name))
		}
		if _, ok := def.Attrs[name]; ok {
			panic(fmt.Sprintf("orochi: NewClass %s: %s is both an attribute and a method", def.Name, name))
		}
		c.def.Methods[name] = m
		c.methods = append(c.methods, name)
	}
	c.def.AsyncMethods = make(map[string]AsyncMethod[T], len(def.AsyncMethods))
	for name, m := range def.AsyncMethods {
		checkClassMember(def.Name, "async method", name)
		if m == nil {
			panic(fmt.Sprintf("orochi: NewClass %s: async method %s is nil", def.Name, name))
		}
		if _, ok := def.Attrs[name]; ok {
			panic(fmt.Sprintf("orochi: NewClass %s: %s is both an attribute and an async method", def.Name, name))
		}
		if _, ok := def.Methods[name]; ok {
			panic(fmt.Sprintf("orochi: NewClass %s: %s is both a method and an async method", def.Name, name))
		}
		c.def.AsyncMethods[name] = m
		c.asyncMethods = append(c.asyncMethods, name)
	}
	sort.Strings(c.attrs)
	sort.Strings(c.methods)
	sort.Strings(c.asyncMethods)
	if def.Mapping != nil {
		m := *def.Mapping
		if m.Get == nil || m.Len == nil || m.Keys == nil {
			panic(fmt.Sprintf("orochi: NewClass %s: a Mapping needs Get, Len and Keys", def.Name))
		}
		c.def.Mapping = &m
	}
	c.signatures = newClassSignatures(def.Name, def.Signatures, def.Docs, func(name string) bool {
		return def.Methods[name] != nil || def.AsyncMethods[name] != nil || name == "__call__" && def.Call != nil
	}, def.New != nil)
	c.checkProtocols()
	c.id = int(classCount.Add(1) - 1)
	c.layout = vm.NewHostLayout[instance[T]](c)
	return c
}

func checkClassMember(class, what, name string) {
	if !isIdentifier(name) {
		panic(fmt.Sprintf("orochi: NewClass %s: %s name %q is not a Python identifier", class, what, name))
	}
	if len(name) > 4 && strings.HasPrefix(name, "__") && strings.HasSuffix(name, "__") {
		panic(fmt.Sprintf("orochi: NewClass %s: %s name %s is a special name, which the class's slots take", class, what, name))
	}
}

// Bind returns a new instance of c that refers to v. With the Thread of a
// Run or of a host function, it binds the instance in the scope of t:
// until the Run of t returns (or the Python thread of t ends, or the
// Execute of t), or until Release. With the Thread of a function of a
// class, but New, it chains: it binds the instance to the instance whose
// function it is, until the end of that instance's binding, or until
// Release (see Class). An instance of a class with ClassDef.Owned is bound
// until Release, whatever t is. It makes c's type in t's interpreter on the first
// use.
func (c *Class[T]) Bind(t *Thread, v T) (Object, error) {
	t.check()
	if c == nil {
		return Object{}, fmt.Errorf("orochi: Bind of a nil Class")
	}
	typ, err := c.typeOf(t)
	if err != nil {
		return Object{}, err
	}
	return t.wrap(c.bind(t.ts, typ, v, t.bindParent)), nil
}

// ownedScope is the scope of the instances of the classes with Owned. It never
// ends.
var ownedScope vm.HostScope

// bind returns a new instance of typ, a type of c, that refers to v: bound
// to parent when parent is not nil, else in the host scope of ts.
func (c *Class[T]) bind(ts *vm.ThreadState, typ *vm.TypeObject, v T, parent *binding) vm.Value {
	inst := &instance[T]{value: v}
	inst.ObType = typ
	if c.def.Owned {
		inst.tree.scope = &ownedScope
		inst.root = &inst.tree
	} else if parent != nil {
		inst.bindChild(parent)
	} else {
		inst.bindRoot(&inst.tree, ts)
	}
	return vm.ValueOf(inst)
}

// Release ends the binding of obj, an instance of c, and those of the
// instances chained to it, and drops obj's reference to the Go value:
// Python code that uses obj, or an instance chained to it, then gets
// ReferenceError. It does not end the binding of obj's parent, nor those
// of the other children of the parent. After the end of the binding,
// Release does nothing. It returns an error when obj is not an instance of
// c.
func (c *Class[T]) Release(t *Thread, obj Object) error {
	t.check()
	if c == nil {
		return fmt.Errorf("orochi: Release of a nil Class")
	}
	if err := t.checkObject(obj); err != nil {
		return err
	}
	inst := c.of(obj.value)
	if inst == nil {
		return fmt.Errorf("orochi: Release of an object that is not a %s instance", c.def.Name)
	}
	if !inst.bound() {
		return nil
	}
	var zero T
	inst.value = zero
	inst.release()
	return nil
}

// Value returns the Go value of obj, and true, when obj is an instance of c
// whose binding has not ended; otherwise the zero T and false.
func (c *Class[T]) Value(t *Thread, obj Object) (T, bool) {
	t.check()
	var zero T
	if t.checkObject(obj) != nil {
		return zero, false
	}
	inst := c.live(obj.value)
	if inst == nil {
		return zero, false
	}
	return inst.value, true
}

// Type returns the type of c in the interpreter of t, which it makes on the
// first use, for isinstance and the like.
func (c *Class[T]) Type(t *Thread) (Object, error) {
	t.check()
	if c == nil {
		return Object{}, fmt.Errorf("orochi: Type of a nil Class")
	}
	typ, err := c.typeOf(t)
	if err != nil {
		return Object{}, err
	}
	return t.wrap(vm.TypeValue(typ)), nil
}

// memberType is the value of c as a member of a host module: its type in
// the interpreter of t.
func (c *Class[T]) memberType(t *Thread) (vm.Value, error) {
	if c == nil {
		return vm.NULL, fmt.Errorf("nil class")
	}
	typ, err := c.typeOf(t)
	if err != nil {
		return vm.NULL, err
	}
	return vm.TypeValue(typ), nil
}

// classMember is a *Class[T] as a member of a host module (Members).
type classMember interface {
	memberType(t *Thread) (vm.Value, error)
}

// of returns obj as an instance of c's types, or nil when obj is not one.
// The class check: obj's type must be one that c made, which the type says
// without a look at obj's struct; only then is obj an instance[T]. A zero
// instance, which c did not bind, has no binding: bound is false.
func (c *Class[T]) of(obj vm.Value) *instance[T] {
	if obj.IsNULL() {
		return nil
	}
	if k, ok := vm.HostTypeData(vm.Py_TYPE(obj)).(*Class[T]); !ok || k != c {
		return nil
	}
	return vm.ObjectOf[instance[T]](obj)
}

// live returns obj as a bound instance of c, or nil when it is not one: it
// is not an instance of c's types (the class check), or c did not bind it
// or its binding has ended (the binding check). Every function of the type
// calls it before it calls the class's.
func (c *Class[T]) live(obj vm.Value) *instance[T] {
	inst := c.of(obj)
	if inst == nil || !inst.bound() {
		return nil
	}
	return inst
}

// typeOf returns c's type in the interpreter of t, which it makes on the
// first use.
func (c *Class[T]) typeOf(t *Thread) (*vm.TypeObject, error) {
	ts := t.ts
	if ct := classTypesSlot.Get(ts); ct != nil && c.id < len(ct.types) {
		if typ := ct.types[c.id]; typ != nil {
			return typ, nil
		}
	}
	spec := c.spec(t.interp)
	if !c.addAsyncMethods(t, spec) {
		return nil, t.pyError()
	}
	typ := vm.PyType_FromHostSpec(ts, spec)
	if typ == nil {
		return nil, t.pyError()
	}
	ct := classTypesSlot.Get(ts)
	if ct == nil {
		ct = &classTypes{}
		classTypesSlot.Set(ts, ct)
	}
	if c.id >= len(ct.types) {
		ct.types = append(ct.types, make([]*vm.TypeObject, c.id+1-len(ct.types))...)
	}
	if prev := ct.types[c.id]; prev != nil {
		// The Python code that the making of typ ran (the registration
		// with collections.abc) made one first.
		return prev, nil
	}
	ct.types[c.id] = typ
	return typ, nil
}

// moduleName returns the __module__ of c's types in i: ClassDef.Module,
// else the name of the first host module of i that has c as a member, else
// "builtins".
func (c *Class[T]) moduleName(i *Interpreter) string {
	if c.def.Module != "" {
		return c.def.Module
	}
	for _, m := range i.modules {
		for _, x := range m.members {
			if k, ok := x.(*Class[T]); ok && k == c {
				return m.name
			}
		}
	}
	return "builtins"
}

// callbackThread returns the Thread of a call of a function of a class on
// ts: of the instance whose binding is parent, which a Bind with the Thread
// chains to, or of no instance (New) when parent is nil. The caller defers its
// leave.
func (i *Interpreter) callbackThread(ts *vm.ThreadState, parent *binding) *Thread {
	t := &Thread{interp: i, ts: ts, bindParent: parent}
	t.enter()
	i.enterGreenlet(vm.PyThreadState_GreenletHost(ts), t)
	return t
}

// callbackResult returns the value of obj, what a function of a class
// returned, or NULL with RuntimeError raised when obj is invalid or of
// another interpreter.
func (t *Thread) callbackResult(obj Object, what string) vm.Value {
	if !obj.valid() {
		t.setException(t.interp.runtimeError, what+" returned an invalid object without an error")
		return vm.NULL
	}
	if obj.owner != nil && obj.owner != t.interp {
		t.setException(t.interp.runtimeError, what+" returned an object of another interpreter")
		return vm.NULL
	}
	return obj.value
}

// spec returns the spec of c's type in i: the descriptors and slots, each
// of which checks its instance (live) before it calls the class's function
// with a Thread of the call.
func (c *Class[T]) spec(i *Interpreter) *vm.HostTypeSpec {
	module := c.moduleName(i)
	tpName := c.def.Name
	if module != "builtins" {
		tpName = module + "." + c.def.Name
	}
	raiseUnbound := unboundError(tpName)
	spec := &vm.HostTypeSpec{
		Name:      c.def.Name,
		Module:    module,
		Doc:       c.def.Doc,
		Basicsize: int(unsafe.Sizeof(instance[T]{})),
		Layout:    c.layout,
	}

	for _, name := range c.attrs {
		a := c.def.Attrs[name]
		get, set := a.Get, a.Set
		getWhat, setWhat := tpName+"."+name+" getter", tpName+"."+name+" setter"
		def := vm.PyGetSetDef{Name: name, Doc: a.Doc}
		def.Get = func(ts *vm.ThreadState, obj vm.Value, _ any) vm.Value {
			inst := c.live(obj)
			if inst == nil {
				raiseUnbound(ts)
				return vm.NULL
			}
			t := i.callbackThread(ts, &inst.binding)
			defer t.leave()
			res, err := get(t, inst.value)
			vm.PyThreadState_HostReturn(ts)
			if err != nil {
				t.raiseHostError(err, getWhat)
				return vm.NULL
			}
			return t.callbackResult(res, getWhat)
		}
		if set != nil {
			deleted := fmt.Sprintf("cannot delete attribute '%s' of '%s' objects", name, tpName)
			def.Set = func(ts *vm.ThreadState, obj, value vm.Value, _ any) int {
				inst := c.live(obj)
				if inst == nil {
					raiseUnbound(ts)
					return -1
				}
				if value.IsNULL() {
					vm.PyErr_SetString(ts, vm.PyExc_AttributeError, deleted)
					return -1
				}
				t := i.callbackThread(ts, &inst.binding)
				defer t.leave()
				err := set(t, inst.value, t.wrap(value))
				vm.PyThreadState_HostReturn(ts)
				if err != nil {
					t.raiseHostError(err, setWhat)
					return -1
				}
				return 0
			}
		}
		spec.Getset = append(spec.Getset, def)
	}

	for _, name := range c.methods {
		m := c.def.Methods[name]
		what := tpName + "." + name
		sig := c.signatures.signature(c.def.Name, name)
		spec.Methods = append(spec.Methods, vm.PyMethodDef{
			MlName:  name,
			MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS,
			MlDoc:   functionDoc(c.signatures.params[name], name, "$self", c.signatures.docs[name], hostMethodDoc),
			MlMeth: vm.MethFastcallKw(func(ts *vm.ThreadState, self vm.Value, args []vm.Value, kwnames *vm.TupleObject) vm.Value {
				inst := c.live(self)
				if inst == nil {
					raiseUnbound(ts)
					return vm.NULL
				}
				t := i.callbackThread(ts, &inst.binding)
				defer t.leave()
				a, ok := bindArgs(t, sig, self, args, kwnames)
				if !ok {
					return vm.NULL
				}
				res, err := m(t, inst.value, a)
				vm.PyThreadState_HostReturn(ts)
				if err != nil {
					t.raiseHostError(err, what)
					return vm.NULL
				}
				return t.callbackResult(res, what)
			}),
		})
	}

	if m := c.def.Mapping; m != nil {
		spec.Mapping = c.mappingSpec(i, m, tpName, raiseUnbound)
	}

	c.addProtocols(i, spec, tpName, raiseUnbound)

	if repr := c.def.Repr; repr != nil {
		what := tpName + " Repr"
		spec.Repr = func(ts *vm.ThreadState, self vm.Value) vm.Value {
			inst := c.live(self)
			if inst == nil {
				raiseUnbound(ts)
				return vm.NULL
			}
			t := i.callbackThread(ts, &inst.binding)
			defer t.leave()
			s, err := repr(t, inst.value)
			vm.PyThreadState_HostReturn(ts)
			if err != nil {
				t.raiseHostError(err, what)
				return vm.NULL
			}
			return vm.PyUnicode_FromString(s)
		}
	}

	if newFn := c.def.New; newFn != nil {
		what := tpName + " New"
		sig := c.signatures.signature(c.def.Name, "__new__")
		if sig != nil {
			spec.Doc = c.signatures.params["__new__"].Doc(c.def.Name, "", c.def.Doc)
		}
		spec.New = func(ts *vm.ThreadState, subtype *vm.TypeObject, args *vm.TupleObject, kwds *vm.DictObject) vm.Value {
			// The class check: the types of c have no subclasses.
			if k, _ := vm.HostTypeData(subtype).(*Class[T]); k != c {
				vm.PyErr_SetString(ts, vm.PyExc_TypeError, fmt.Sprintf("%s.__new__(%s): not a type of the class", tpName, subtype.TpName))
				return vm.NULL
			}
			t := i.callbackThread(ts, nil)
			defer t.leave()
			t.more().class = c
			a := tupleDictArgs(t, args, kwds)
			a, ok := bindArgs(t, sig, vm.TypeValue(subtype), a.values, a.kwnames)
			if !ok {
				return vm.NULL
			}
			v, err := newFn(t, a)
			vm.PyThreadState_HostReturn(ts)
			if err != nil {
				t.raiseHostError(err, what)
				return vm.NULL
			}
			return c.bind(ts, subtype, v, nil)
		}
	}
	return spec
}

// unboundError returns the function that raises the ReferenceError of an
// instance of the type tpName whose binding has ended.
func unboundError(tpName string) func(ts *vm.ThreadState) {
	unbound := fmt.Sprintf("'%s' object is no longer bound to a Go value", tpName)
	return func(ts *vm.ThreadState) { vm.PyErr_SetString(ts, vm.PyExc_ReferenceError, unbound) }
}

// addAsyncMethods adds the coroutine functions of the asynchronous methods to
// spec, the spec of c's type in the interpreter of t. It returns false with an
// exception set.
//
// They are Python functions, which, unlike a method descriptor, do not check
// the type of their first argument, and whose parts Python code can reach. So
// the check is in the Go function that begins the call.
func (c *Class[T]) addAsyncMethods(t *Thread, spec *vm.HostTypeSpec) bool {
	tpName := spec.Name
	if spec.Module != "builtins" {
		tpName = spec.Module + "." + spec.Name
	}
	raiseUnbound := unboundError(tpName)
	for _, name := range c.asyncMethods {
		m := c.def.AsyncMethods[name]
		fn := t.interp.makeAsyncFunction(t.ts, &asyncFunction{
			name: name, qualname: c.def.Name + "." + name, module: spec.Module,
			doc: c.signatures.docs[name], params: c.signatures.params[name],
			what: tpName + "." + name,
			method: func(ts *vm.ThreadState, self vm.Value) (func(*Thread, Args) (AsyncWork, error), *binding, bool) {
				inst := c.of(self)
				if inst == nil {
					// As a method descriptor says it.
					vm.PyErr_SetString(ts, vm.PyExc_TypeError, fmt.Sprintf(
						"descriptor '%s' for '%.100s' objects doesn't apply to a '%.100s' object", name, tpName, vm.Py_TYPE(self).TpName))
					return nil, nil, false
				}
				if !inst.bound() {
					raiseUnbound(ts)
					return nil, nil, false
				}
				return func(t *Thread, args Args) (AsyncWork, error) { return m(t, inst.value, args) }, &inst.binding, true
			},
		})
		if fn.IsNULL() {
			return false
		}
		spec.Attrs = append(spec.Attrs, vm.HostTypeAttr{Name: name, Value: fn})
	}
	return true
}

// mappingSpec returns the mapping protocol of c's type in i.
func (c *Class[T]) mappingSpec(i *Interpreter, m *Mapping[T], tpName string, raiseUnbound func(*vm.ThreadState)) *vm.HostMapping {
	getWhat, lenWhat, keysWhat := tpName+" Get", tpName+" Len", tpName+" Keys"
	hm := &vm.HostMapping{
		Get: func(ts *vm.ThreadState, self, key vm.Value) (vm.Value, int) {
			inst := c.live(self)
			if inst == nil {
				raiseUnbound(ts)
				return vm.NULL, -1
			}
			t := i.callbackThread(ts, &inst.binding)
			defer t.leave()
			res, found, err := m.Get(t, inst.value, t.wrap(key))
			vm.PyThreadState_HostReturn(ts)
			if err != nil {
				t.raiseHostError(err, getWhat)
				return vm.NULL, -1
			}
			if !found {
				return vm.NULL, 0
			}
			v := t.callbackResult(res, getWhat)
			if v.IsNULL() {
				return vm.NULL, -1
			}
			return v, 1
		},
		Len: func(ts *vm.ThreadState, self vm.Value) int {
			inst := c.live(self)
			if inst == nil {
				raiseUnbound(ts)
				return -1
			}
			t := i.callbackThread(ts, &inst.binding)
			defer t.leave()
			n, err := m.Len(t, inst.value)
			vm.PyThreadState_HostReturn(ts)
			if err != nil {
				t.raiseHostError(err, lenWhat)
				return -1
			}
			if n < 0 {
				t.setException(i.runtimeError, lenWhat+" returned a negative length")
				return -1
			}
			return n
		},
		Keys: func(ts *vm.ThreadState, self vm.Value) ([]vm.Value, bool) {
			inst := c.live(self)
			if inst == nil {
				raiseUnbound(ts)
				return nil, false
			}
			t := i.callbackThread(ts, &inst.binding)
			defer t.leave()
			keys, err := m.Keys(t, inst.value)
			vm.PyThreadState_HostReturn(ts)
			if err != nil {
				t.raiseHostError(err, keysWhat)
				return nil, false
			}
			values := make([]vm.Value, len(keys))
			for j, key := range keys {
				if values[j] = t.callbackResult(key, keysWhat); values[j].IsNULL() {
					return nil, false
				}
			}
			return values, true
		},
	}
	if set := m.Set; set != nil {
		what := tpName + " Set"
		hm.Set = func(ts *vm.ThreadState, self, key, value vm.Value) int {
			inst := c.live(self)
			if inst == nil {
				raiseUnbound(ts)
				return -1
			}
			t := i.callbackThread(ts, &inst.binding)
			defer t.leave()
			err := set(t, inst.value, t.wrap(key), t.wrap(value))
			vm.PyThreadState_HostReturn(ts)
			if err != nil {
				t.raiseHostError(err, what)
				return -1
			}
			return 0
		}
	}
	if del := m.Delete; del != nil {
		what := tpName + " Delete"
		hm.Delete = func(ts *vm.ThreadState, self, key vm.Value) int {
			inst := c.live(self)
			if inst == nil {
				raiseUnbound(ts)
				return -1
			}
			t := i.callbackThread(ts, &inst.binding)
			defer t.leave()
			found, err := del(t, inst.value, t.wrap(key))
			vm.PyThreadState_HostReturn(ts)
			if err != nil {
				t.raiseHostError(err, what)
				return -1
			}
			if !found {
				return 0
			}
			return 1
		}
	}
	return hm
}

// tupleDictArgs returns the arguments of a call of tp_new, a tuple and a
// dict, in the vectorcall layout of Args.
func tupleDictArgs(t *Thread, args *vm.TupleObject, kwds *vm.DictObject) Args {
	var values []vm.Value
	if args != nil {
		values = make([]vm.Value, vm.PyTuple_GET_SIZE(args))
		for j := range values {
			values[j] = vm.PyTuple_GET_ITEM(args, j)
		}
	}
	var kwnames *vm.TupleObject
	if kwds != nil && vm.PyDict_GET_SIZE(kwds) != 0 {
		kwnames = vm.PyTuple_New(vm.PyDict_GET_SIZE(kwds))
		var pos, j int
		var key, value vm.Value
		for vm.PyDict_Next(vm.ValueOf(kwds), &pos, &key, &value) {
			vm.PyTuple_SET_ITEM(kwnames, j, key)
			values = append(values, value)
			j++
		}
	}
	return Args{thread: t, values: values, kwnames: kwnames}
}
