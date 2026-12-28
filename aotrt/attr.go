package aotrt

import "github.com/i2y/orochi/internal/vm"

// Attributes, methods and instances.
//
// A Site is a place in compiled code that looks at one object, with the list
// of what the code wants to know of it: where attributes are, which compiled
// function a method is, whether it is an instance of a class. The View that
// a site has for an object is the answer for all objects of its type and
// with its attributes, whatever they are. It has to be asked for again after
// anything that can run Python code or add an attribute to an object, and at
// each other object:
//
//	views := ts.AOTViews() // the views of all sites, once in the function
//	...
//	v := aotrt.ViewHit(views, &aotSite_3, r0)
//	if v == nil {
//		v = aotrt.FindView(ts, &aotSite_3, r0)
//	}
//	values := v.Values(r0)
//
//	x := v.Load(values, 0) // the attribute that member 0 asks for
//	if x.O == nil {
//		if x, ok = aotrt.LoadMember(ts, &aotSite_3, v, 0, r0); !ok {
//			// The interpreter has to load it.
//		}
//	}
//	if !v.Store(values, 1, x) && !aotrt.StoreMember(ts, &aotSite_3, v, 1, r0, x) {
//		// The interpreter has to store it. Where StoreMember did, the
//		// views and their values are to be asked for again.
//	}
//	switch v.Which(2) {
//	case 0: // a call of Funcs[0]
//	case 1: // a call of Funcs[1]
//	default: // the interpreter has to look the method up
//	}
//
// All these run no Python code and raise nothing. A member that names a class
// has an answer only when the closure of the code names it too, as a
// GlobalClass, and was checked. The functions of members need not be in the
// closure: Which has no answer for a function object that a site meets for the
// first time, and the next check of a closure, whichever it is, looks up what
// the function needs (Func.Closure). So the code that enters frameless code
// with such a site checks its closure also when that is empty.
//
// Code with a frame can run Python code between the load of a method and its
// call. It holds the function object:
//
//	r3 = v.Method(2) // NULL: the interpreter has to look the method up
//	...
//	if !checked || !aotrt.Ready(ts, r3, &aotF_7) {
//		if !aotrt.MakeReady(ts, f, &aotK_1, r3, &aotF_7) {
//			// The interpreter makes the call.
//		}
//		checked = true
//	}
//	r, st = aotFast_7(ts, room-1, ...)

// SiteMember is one question of a Site.
type SiteMember = vm.AOTMember

// The kinds of SiteMember, with the fields that each uses besides Kind.
const (
	// MemberLoad: the value of the attribute Name (View.Load, LoadMember).
	MemberLoad = vm.AOTMemberLoad
	// MemberStore: a store of the attribute Name (View.Store, StoreMember,
	// Fields).
	MemberStore = vm.AOTMemberStore
	// MemberMethod: which of Funcs a call obj.Name(...) calls with obj as the
	// first argument (View.Which: its index, or 1<<16 - 1 for none).
	MemberMethod = vm.AOTMemberMethod
	// MemberStatic: the same for a static method, called without the object,
	// and MemberClass for a class method, whose first argument is the type of
	// the object.
	MemberStatic = vm.AOTMemberStatic
	MemberClass  = vm.AOTMemberClass
	// MemberOperator: the same for the special method Name of an operator whose
	// operand the object is, and MemberReflected for that of the right operand
	// after an object of a builtin type.
	MemberOperator  = vm.AOTMemberOperator
	MemberReflected = vm.AOTMemberReflected
	// MemberGetter: which of Funcs is the getter of the property Name.
	MemberGetter = vm.AOTMemberGetter
	// MemberSuper: which of Funcs super().Name(...) calls in the method In
	// when the object is its first argument (View.Super, with the results of
	// Which). All of a site are for one method.
	MemberSuper = vm.AOTMemberSuper
	// MemberSuperOf: which of Funcs super(class, object).Name(...) calls, for the
	// class that the global Class is.
	MemberSuperOf = vm.AOTMemberSuperOf
	// MemberIsInstance: whether isinstance(obj, class) holds for the class
	// that the global Class is (View.Which: 1, 0, or 1<<16 - 1 for unknown).
	MemberIsInstance = vm.AOTMemberIsInstance
)

// Site is a place in compiled code that looks at an object. It is a package
// variable of the generated code, registered with RegisterSite.
type Site = vm.AOTSite

// View is what a Site knows of an object. Its methods Values, Load, Store,
// Which, Super and Method are described above.
type View = vm.AOTView

// Ready reports whether code with a frame may call the frameless code of f for
// the function v, the method that it has loaded. Its closure was checked, and
// no Python code ran since.
func Ready(ts *Thread, v Value, f *Func) bool { return vm.AOTReady(ts, v, f) }

// MakeReady checks the closure k, as CheckFrame does, and what f needs, and
// reports whether the frameless code of f may be called for v now.
func MakeReady(ts *Thread, fr *Frame, k *Closure, v Value, f *Func) bool {
	return vm.AOTMakeReady(ts, fr, k, v, f)
}

// CheckMethod is Check for the entry of f, whose code asks for methods of
// super(): these are those of the class of the function fn itself, which is made
// ready as the methods are.
func CheckMethod(ts *Thread, fn *Function, k *Closure, f *Func) bool {
	return vm.AOTCheckMethod(ts, fn, k, f)
}

// FuncValue is the function fn as an object. Code with a frame that asks for
// methods of super() makes its own function ready with it (Ready, MakeReady).
func FuncValue(fn *Function) Value { return vm.AOTFuncValue(fn) }

// MethodValue is the function object that frameless code calls f for, after a
// view has answered with f: the callable of a record.
func MethodValue(ts *Thread, f *Func) Value { return vm.AOTMethodValue(ts, f) }

// MethodFunc is MethodValue as a function, for the defaults of a call.
func MethodFunc(ts *Thread, f *Func) *Function { return vm.AOTMethodFunc(ts, f) }

// RegisterSite registers s, in an init function. A site has at most 16
// members.
func RegisterSite(s *Site) { vm.AOTRegisterSite(s) }

// ViewHit returns the view of the site s when the one that it had last is
// one of obj, or nil.
func ViewHit(views []*View, s *Site, obj Value) *View { return vm.AOTViewHit(views, s, obj) }

// FindView returns the view of the site s for obj where ViewHit has found
// none. It is never nil: a view may have no answers.
func FindView(ts *Thread, s *Site, obj Value) *View { return vm.AOTFindView(ts, s, obj) }

// LoadMember returns the attribute that the member k of s asks for where the
// view v of obj had none (View.Load returned the zero Value). ok is false
// when the interpreter has to load it.
func LoadMember(ts *Thread, s *Site, v *View, k uint8, obj Value) (x Value, ok bool) {
	return vm.AOTLoadMember(ts, s, v, k, obj)
}

// StoreMember stores x into the attribute that the member k of s asks for,
// where the view v of obj did not (View.Store returned false). It returns
// false when the interpreter has to store it; nothing happened then.
func StoreMember(ts *Thread, s *Site, v *View, k uint8, obj, x Value) bool {
	return vm.AOTStoreMember(ts, s, v, k, obj, x)
}

// Shape is the shape of the attributes of an object.
type Shape = vm.AOTShape

// Fields returns where the values go that the members of s, each a MemberStore,
// add to obj, in their order, and the shape of obj after them, for FieldsDone. A
// is an array of as many Values as s has members. No code may look at obj before
// FieldsDone. The shape is nil when the code has to do the stores one after the
// other (StoreField), and to call FieldsLearn after them.
func Fields[A any](ts *Thread, s *Site, obj Value) (*A, *Shape) {
	p, all := vm.AOTFields(ts, s, obj)
	return (*A)(p), all
}

// FieldsDone gives obj the attributes whose values were written: those of Fields
// but for the last left ones, those after a stop. The views of obj are not good
// any more.
func FieldsDone(obj Value, all *Shape, left int) { vm.AOTFieldsDone(obj, all, left) }

// StoreField does the store of the member k of s. It returns false when the
// interpreter has to do it; nothing happened then.
func StoreField(ts *Thread, s *Site, k uint8, obj, x Value) bool {
	return vm.AOTStoreField(ts, s, k, obj, x)
}

// FieldsLearn looks whether the stores of all the members of s have each added
// an attribute to obj, so that Fields can say so the next time.
func FieldsLearn(ts *Thread, s *Site, obj Value) { vm.AOTFieldsLearn(ts, s, obj) }

// NewSite is a call of a class in compiled code: Class is the global that it
// is, Init the compiled function of its __init__, or nil for a class that has
// none and is called without arguments, and Values how many attributes the
// object is expected to get. The closure of the code names Class. __init__ is
// made ready as the methods are (see above).
type NewSite = vm.AOTNewSite

// RegisterNew registers s, in an init function.
func RegisterNew(s *NewSite) { vm.AOTRegisterNew(s) }

// New returns a new object of the class of s, as the call of the class makes
// it before __init__ runs, or the zero Value when the interpreter has to make
// the call (the class has a __new__, a metaclass or an abstract method). The
// code calls __init__ with it next; where that leaves, the record of the call
// has the object (Rec.Init).
func New(ts *Thread, s *NewSite) Value { return vm.AOTNew(ts, s) }

// NewFields is New and Fields in one, for a class whose __init__ does nothing but
// give its object the attributes of the members of run, in their order: the code
// writes the values to the array at once. It returns nil when the code has to
// call New and __init__, as the first time.
func NewFields[A any](ts *Thread, s *NewSite, run *Site) (Value, *A) {
	return vm.AOTNewFields[A](ts, s, run)
}

// Plan is an object that the code has not made: its class and its shape. The code
// has the values of its attributes.
type Plan = vm.AOTPlan

// NewPlan is NewFields for an object that the code need not make. It returns nil
// where NewFields does, and when a finalizer waits for the object.
func NewPlan(ts *Thread, s *NewSite, run *Site) *Plan { return vm.AOTNewPlan(ts, s, run) }

// Make makes the object of p with the values of its attributes.
func Make[A any](p *Plan, values *A) Value { return vm.AOTMake(p, values) }

// PlanView is ViewHit for the object of p. It returns nil for no p.
func PlanView(views []*View, s *Site, p *Plan) *View { return vm.AOTPlanView(views, s, p) }

// FindPlanView is FindView for the object of p, which has values, or for obj when
// p is nil.
func FindPlanView(ts *Thread, s *Site, p *Plan, obj Value, values []Value) *View {
	return vm.AOTFindPlanView(ts, s, p, obj, values)
}

// NewInit is the function object of the __init__ that New finds for s, for code
// with a frame that calls one that has a frame too, or nil when the interpreter
// has to make the call. While no Python code runs, New has an object then.
func NewInit(ts *Thread, s *NewSite) *Function { return vm.AOTNewInit(ts, s) }

// InitResult is the result of the call of a class whose __init__, called with
// the new object obj, returned r: obj, or the zero Value with the exception of
// __init__ or the TypeError for an r that is not None.
func InitResult(ts *Thread, obj, r Value) Value { return vm.AOTInitResult(ts, obj, r) }

// NewData returns a new object of the class of s, a data class, whose fields
// (NewSite.Fields) have the values xs, in the order of the parameters of its
// __init__ and NULL (NoValue) for a default. It is NULL when the interpreter has
// to make the call. room is that of the code (Room for code with a frame).
func NewData(ts *Thread, s *NewSite, room int, xs ...Value) Value {
	return vm.AOTNewData(ts, s, room, xs...)
}

// NoValue is NULL.
func NoValue() Value { return vm.NULL }

// SuperInit returns what super().__init__ is in the method f for its first
// argument self, when all that a call of it does is to keep the arguments of an
// exception: InitException does that then. It is NULL otherwise. f has to be a
// function that the closure names.
func SuperInit(ts *Thread, f *Func, self Value) Value { return vm.AOTSuperInit(ts, f, self) }

// InitException is BaseException.__init__(self, *args).
func InitException(self Value, args ...Value) { vm.AOTInitException(self, args...) }

// Operators of instances. Code calls the method of a + b, -a or a == b, which a
// view found (MemberOperator), as it calls another method, where PlainRight and
// MayOperate allow it. A frameless method never returns NotImplemented, it stops
// before the return. For a method with a frame, and where a frameless one has
// stopped, code with a frame writes
//
//	aotrt.EnterOperator(ts, aotrt.OpAdd)
//	r = aotrt.OperatorResult(ts, aotrt.OpAdd, a, b, body(ts, callee, a, b))
//
// and frameless code tells the record of the call (Rec.Operator).

// PlainRight reports whether the method of the left operand a goes first: the
// class of b is no subclass of that of a.
func PlainRight(a, b Value) bool { return vm.AOTPlainRight(a, b) }

// MayOperate reports whether code with room for room calls (Room for code with a
// frame) can call the method of an operator, for which the interpreter counts the
// C recursion as well.
func MayOperate(ts *Thread, room int) bool { return vm.AOTMayOperate(ts, room) }

// EnterOperator counts the C recursion that the interpreter counts before the
// method of the operator op runs.
func EnterOperator(ts *Thread, op Op) { vm.AOTEnterOperator(ts, op) }

// OperatorResult ends EnterOperator, and returns the result of the operator op of
// a and b, whose method returned r: r itself, or, when that is NotImplemented,
// what the interpreter does then. It is NULL when an exception is set.
func OperatorResult(ts *Thread, op Op, a, b, r Value) Value {
	return vm.AOTOperatorResult(ts, op, a, b, r)
}

// IsNotImplemented reports whether v is NotImplemented.
func IsNotImplemented(v Value) bool { return vm.AOTIsNotImplemented(v) }

// exportBodies calls the methods that the generated code calls and that Go is to inline there. The export data of a package has the
// body of a function of another package only when the package itself inlined it, and the generated code imports aotrt alone.
func exportBodies(ts *Thread, obj Value) uint16 {
	v := ts.AOTViews()[0]
	values := v.Values(obj)
	if x := v.Load(values, 0); x.IsNULL() || !v.Store(values, 0, x) || v.Method(0).IsNULL() {
		return v.Super(0)
	}
	return v.Which(0)
}

var _ = exportBodies
