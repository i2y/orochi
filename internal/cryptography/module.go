// Package cryptography is the compiled part of cryptography 46.0.3 in Go: the
// module cryptography.hazmat.bindings._rust, which the original has in Rust
// over OpenSSL, and the Python files of the package. A program has it when it
// imports the package github.com/i2y/orochi/cryptography, as the orochi
// command does.
//
// The module is written from the package's type stubs and from what the
// original answers, not from its Rust sources. The programs in testdata
// compare the two.
//
// The primitives are those of Go's standard library, and nothing here
// calculates with a secret number: a math/big.Int that holds one only carries
// it between Python, crypto/rsa and an encoding.
//
// How this differs from the original:
//   - The module has the hashes but SM3, HMAC, HKDF, AESGCM, and RSA. The
//     other classes and functions that the Python files name are there and
//     raise UnsupportedAlgorithm (unsupported.go), as the original does for
//     what its OpenSSL does not have.
//   - RSA is what crypto/rsa takes: no operation with a key of less than 1024
//     bits or with a public exponent of more than 31 bits, no PSS whose MGF1
//     hash is another than the message's or whose salt is empty, no new key
//     with the exponent 3. Such calls raise UnsupportedAlgorithm.
//   - HKDF with an algorithm object whose digest_size is not that of the hash
//     takes the size of the hash. The original cuts the hash or panics.
//   - unsafe_skip_rsa_key_validation skips nothing: crypto/rsa checks each key.
//   - A buffer that is not contiguous raises BufferError. The original takes
//     the first bytes of its memory, which are not the buffer's.
//   - The text after "Details:" in the errors of a malformed key is shorter.
package cryptography

import (
	"github.com/i2y/orochi/internal/vm"
)

// Value is a reference to a Python object, and TS the thread state that every
// function that can run Python code takes first.
type (
	Value = vm.Value
	TS    = vm.ThreadState
)

const (
	packageVersion = "46.0.3"
	moduleName     = "cryptography.hazmat.bindings._rust"
)

func init() {
	vm.AppendEmbeddedExtension(moduleName, func(ts *TS) Value {
		return vm.PyModule_FromDef(ts, &moduleDef)
	})
}

var moduleDef = vm.PyModuleDef{
	MName: moduleName,
	MSlots: []vm.PyModuleDef_Slot{
		{Slot: vm.Py_mod_multiple_interpreters, Value: vm.Py_MOD_PER_INTERPRETER_GIL_SUPPORTED},
		{Slot: vm.Py_mod_gil, Value: vm.Py_MOD_GIL_NOT_USED},
	},
	MExec: moduleExec,
}

// moduleState is the state of the module in one interpreter.
type moduleState struct {
	classes map[*classSpec]*vm.TypeObject
	reasons map[string]Value // the members of _Reasons
}

var stateSlot = vm.NewInterpSlot[moduleState]()

// classSpec says how to make a class.
type classSpec struct {
	// in is the submodule that has the class, such as "openssl.rsa"; "" is
	// the module itself.
	in, name string
	// module is __module__, or "" for the module that has the class.
	module string
	// layout is the layout of the instances.
	layout    *vm.Layout
	basicsize int
	// slots sets the slots and the tables of t. Python code cannot call a
	// class without a TpNew.
	slots func(t *vm.TypeObject)
	// textSignature is __text_signature__ of a class with a TpNew.
	textSignature string
	// ready, when it is not nil, runs once the class is there.
	ready func(ts *TS, st *moduleState, t *vm.TypeObject) bool
}

// classSpecs are the classes and functionDefs the functions, by submodule, in
// the order in which the init functions of the files add them.
var (
	classSpecs   []*classSpec
	functionDefs = map[string][]*vm.PyMethodDef{}
)

func addClass(spec *classSpec) *classSpec {
	classSpecs = append(classSpecs, spec)
	return spec
}

func addFunction(in string, sig *signature, f func(ts *TS, args []Value) Value) {
	functionDefs[in] = append(functionDefs[in], method(sig, func(ts *TS, _ Value, args []Value) Value { return f(ts, args) }))
}

// submodules are the names of the submodules. The original has them as
// attributes only, not in sys.modules.
var submodules = []string{
	"asn1", "exceptions", "openssl", "_openssl",
	"openssl.aead", "openssl.ciphers", "openssl.cmac", "openssl.dh", "openssl.dsa", "openssl.ec",
	"openssl.ed25519", "openssl.ed448", "openssl.hashes", "openssl.hmac", "openssl.kdf", "openssl.keys",
	"openssl.poly1305", "openssl.rsa", "openssl.x25519", "openssl.x448",
}

func moduleExec(ts *TS, m Value) int {
	st := &moduleState{classes: map[*classSpec]*vm.TypeObject{}, reasons: map[string]Value{}}
	stateSlot.Set(ts, st)

	modules := map[string]Value{"": m}
	names := map[string][]Value{}
	add := func(in, name string, v Value) bool {
		names[in] = append(names[in], vm.PyUnicode_FromString(name))
		return vm.PyModule_AddObjectRef(ts, modules[in], name, v) == 0
	}
	for _, name := range submodules {
		parent, last := "", name
		for i := range name {
			if name[i] == '.' {
				parent, last = name[:i], name[i+1:]
			}
		}
		sub := vm.PyModule_New(ts, last)
		if sub.IsNULL() {
			return -1
		}
		modules[name] = sub
		if !add(parent, last, sub) {
			return -1
		}
	}
	for _, spec := range classSpecs {
		t := makeClass(ts, st, spec)
		if t == nil {
			return -1
		}
		st.classes[spec] = t
		if !add(spec.in, spec.name, vm.TypeValue(t)) {
			return -1
		}
	}
	for _, in := range append([]string{""}, submodules...) {
		for _, def := range functionDefs[in] {
			f := vm.PyCFunction_NewEx(def, modules[in], vm.PyUnicode_FromString(moduleName+suffix(in)))
			if f.IsNULL() || !add(in, def.MlName, f) {
				return -1
			}
		}
	}
	if !addOpenSSL(ts, st, add) {
		return -1
	}
	for in, module := range modules {
		if vm.PyModule_AddObjectRef(ts, module, "__all__", vm.PyList_FromSlice(names[in])) < 0 {
			return -1
		}
	}
	return 0
}

func suffix(in string) string {
	if in == "" {
		return ""
	}
	return "." + in
}

// makeClass makes the class of spec for the interpreter of ts, or returns nil
// with an exception set.
func makeClass(ts *TS, st *moduleState, spec *classSpec) *vm.TypeObject {
	module := spec.module
	if module == "" {
		module = moduleName + suffix(spec.in)
	}
	callable := false
	t := vm.PyType_FromTypeSpec(ts, vm.NULL, &vm.TypeSpec{
		Name:      module + "." + spec.name,
		Basicsize: spec.basicsize,
		Flags:     uint64(vm.Py_TPFLAGS_DEFAULT | vm.Py_TPFLAGS_HAVE_GC),
		Layout:    spec.layout,
		Slots: func(t *vm.TypeObject) {
			if spec.slots != nil {
				spec.slots(t)
			}
			callable = t.TpNew != nil
			if !callable {
				t.TpFlags |= vm.Py_TPFLAGS_DISALLOW_INSTANTIATION
			}
			if spec.textSignature != "" {
				t.TpDoc = spec.name + spec.textSignature + "\n--\n\n"
			}
		},
	}, nil)
	if t == nil {
		return nil
	}
	doc := vm.Py_None
	if callable {
		doc = vm.PyUnicode_FromString("")
	}
	if vm.PyObject_SetAttrString(ts, vm.TypeValue(t), "__doc__", doc) < 0 {
		return nil
	}
	if spec.ready != nil && !spec.ready(ts, st, t) {
		return nil
	}
	return t
}

// newObject returns a new instance of the class of spec, whose instances are
// a T, or NULL with an exception set.
func newObject[T any](ts *TS, spec *classSpec) (Value, *T) {
	v := vm.PyType_GenericAlloc(ts, stateSlot.Get(ts).classes[spec], 0)
	if v.IsNULL() {
		return vm.NULL, nil
	}
	return v, vm.ObjectOf[T](v)
}

// isExactly reports whether v is an instance of the class of spec, which has
// no subclasses.
func isExactly(ts *TS, v Value, spec *classSpec) bool {
	return vm.Py_TYPE(v) == stateSlot.Get(ts).classes[spec]
}
