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
// All these run no Python code and raise nothing. Members that name
// functions or classes have an answer only when the closure of the code
// names them too and was checked: the functions as GlobalFunc, the classes
// as GlobalClass.

// SiteMember is one question of a Site.
type SiteMember = vm.AOTMember

// The kinds of SiteMember, with the fields that each uses besides Kind.
const (
	// MemberLoad: the value of the attribute Name (View.Load, LoadMember).
	MemberLoad = vm.AOTMemberLoad
	// MemberStore: a store of the attribute Name (View.Store, StoreMember,
	// StoreMembers).
	MemberStore = vm.AOTMemberStore
	// MemberMethod: which of Funcs a call obj.Name(...) calls with obj as the
	// first argument (View.Which: its index, or 1<<16 - 1 for none).
	MemberMethod = vm.AOTMemberMethod
	// MemberGetter: which of Funcs is the getter of the property Name.
	MemberGetter = vm.AOTMemberGetter
	// MemberSuper: which of Funcs super().Name(...) calls in the method In
	// when the object is its first argument (View.Super, with the results of
	// Which). All of a site are for one method.
	MemberSuper = vm.AOTMemberSuper
	// MemberIsInstance: whether isinstance(obj, class) holds for the class
	// that the global Class is (View.Which: 1, 0, or 1<<16 - 1 for unknown).
	MemberIsInstance = vm.AOTMemberIsInstance
)

// Site is a place in compiled code that looks at an object. It is a package
// variable of the generated code, registered with RegisterSite.
type Site = vm.AOTSite

// View is what a Site knows of an object. Its methods Values, Load, Store,
// Which and Super are described above.
type View = vm.AOTView

// RegisterSite registers s, in an init function. A site has at most 16
// members.
func RegisterSite(s *Site) { vm.AOTRegisterSite(s) }

// ViewHit returns the view of the site s when the one that it had last is
// one of obj, or nil.
func ViewHit(views []View, s *Site, obj Value) *View { return vm.AOTViewHit(views, s, obj) }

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

// StoreMembers does the stores of all the members of s, each a MemberStore,
// in their order with the values xs, and returns how many it did. When that
// is less than all, the interpreter has to go on at the next one.
func StoreMembers(ts *Thread, s *Site, obj Value, xs ...Value) int {
	return vm.AOTStoreMembers(ts, s, obj, xs...)
}

// NewSite is a call of a class in compiled code: Class is the global that it
// is, Init the compiled function of its __init__, or nil for a class that has
// none and is called without arguments, and Values how many attributes the
// object is expected to get. The closure of the code names Class, and
// __init__ as a GlobalFunc with Of = Class.
type NewSite = vm.AOTNewSite

// RegisterNew registers s, in an init function.
func RegisterNew(s *NewSite) { vm.AOTRegisterNew(s) }

// New returns a new object of the class of s, as the call of the class makes
// it before __init__ runs, or the zero Value when the interpreter has to make
// the call (the class has a __new__, a metaclass or an abstract method). The
// code calls __init__ with it next; where that leaves, the record of the call
// has the object (Rec.Init).
func New(ts *Thread, s *NewSite) Value { return vm.AOTNew(ts, s) }
