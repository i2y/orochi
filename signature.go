package orochi

import (
	"fmt"
	"slices"

	"github.com/i2y/orochi/internal/vm"
)

// Signature returns a function like f whose parameters are declared as in a def of
// Python: params is what stands in its parentheses, such as
//
//	lat1, lon1, lat2, lon2, /, *, radius=6371000.0
//
// Python code then calls the function as it calls that def, with keyword arguments
// and default values, gets the same TypeError when the arguments do not fit, and
// sees the parameters in help and inspect.signature.
//
// The Go function gets one value for each parameter, in the order of the
// declaration, whichever way the call gave it: the Args hold them as positional
// arguments and have no keywords, so that Args.Unpack takes them all, and the
// parameters of a function of FuncOf are those of the declaration in order.
//
// A default value is a literal: a number, a str, bytes, None, True, False or a
// tuple of literals. For another default, declare None and look for it in the
// function, with a pointer as the parameter of a function of FuncOf.
//
// Signature panics when params is not valid, has *args, **kwargs or annotations,
// or does not have as many parameters as the function of FuncOf or AsyncFuncOf.
func (f *HostFunction) Signature(params string) *HostFunction {
	p := parseSignature("Signature of "+f.name, params)
	if r := f.reflected; r != nil {
		if r.rest != nil {
			panic(fmt.Sprintf("orochi: Signature of %s: the Go function is variadic", f.name))
		}
		if n := len(p.Names()); n != len(r.params) {
			panic(fmt.Sprintf("orochi: Signature of %s declares %d parameters, but the Go function has %d", f.name, n, len(r.params)))
		}
	}
	g := *f
	g.params = p
	return &g
}

// Doc returns a function like f with the __doc__ text.
func (f *HostFunction) Doc(text string) *HostFunction {
	g := *f
	g.doc = text
	return &g
}

func parseSignature(what, params string) *vm.HostParams {
	p, err := vm.ParseHostParams(params)
	if err != nil {
		panic(fmt.Sprintf("orochi: %s: %q: %v", what, params, err))
	}
	return p
}

// hostDoc is the doc of a function of the host without one.
const (
	hostFunctionDoc = "Host function implemented in Go."
	hostMethodDoc   = "Host method implemented in Go."
)

// functionDoc returns the doc of a PyMethodDef: that of the function name with the
// declared parameters p, or nil, and the text doc, or "" for the default standard.
// self is the first parameter as Argument Clinic writes it.
func functionDoc(p *vm.HostParams, name, self, doc, standard string) string {
	switch {
	case p != nil && doc == "":
		return p.Doc(name, self, standard)
	case p != nil:
		return p.Doc(name, self, doc)
	case doc == "":
		return name + "(...)\n\n" + standard
	}
	return doc
}

// bindArgs returns the Args of a call whose arguments are values and kwnames. With
// a sig they are the values of its parameters; it returns false with an exception
// set when the arguments do not fit.
func bindArgs(t *Thread, sig *vm.HostSignature, self vm.Value, values []vm.Value, kwnames *vm.TupleObject) (Args, bool) {
	if sig != nil {
		var ok bool
		if values, ok = sig.Bind(t.ts, self, values, kwnames); !ok {
			return Args{}, false
		}
		kwnames = nil
	}
	return Args{thread: t, values: values, kwnames: kwnames}, true
}

// classSignatures are the declared parameters and the docs of the methods of a
// class, by name.
type classSignatures struct {
	params map[string]*vm.HostParams
	docs   map[string]string
}

// newClassSignatures checks and copies ClassDef.Signatures and ClassDef.Docs of the
// class name, whose methods has says. constructor says that the class has New.
func newClassSignatures(name string, signatures, docs map[string]string, has func(method string) bool, constructor bool) classSignatures {
	c := classSignatures{params: make(map[string]*vm.HostParams, len(signatures)), docs: make(map[string]string, len(docs))}
	for method, params := range signatures {
		self := "self"
		if method == "__new__" {
			if self = "cls"; !constructor {
				panic(fmt.Sprintf("orochi: NewClass %s: Signatures has __new__, but the class has no New", name))
			}
		} else if !has(method) {
			panic(fmt.Sprintf("orochi: NewClass %s: Signatures has %s, which is no method", name, method))
		}
		p := parseSignature(fmt.Sprintf("NewClass %s: signature of %s", name, method), params)
		if slices.Contains(p.Names(), self) {
			panic(fmt.Sprintf("orochi: NewClass %s: signature of %s: %s is not one of the declared parameters", name, method, self))
		}
		c.params[method] = p
	}
	for method, doc := range docs {
		if !has(method) || method == "__call__" {
			panic(fmt.Sprintf("orochi: NewClass %s: Docs has %s, which is no method", name, method))
		}
		c.docs[method] = doc
	}
	return c
}

// signature returns the HostSignature of the method of the class with the
// qualified name class, or nil when its parameters are not declared.
func (c *classSignatures) signature(class, method string) *vm.HostSignature {
	p := c.params[method]
	if p == nil {
		return nil
	}
	self := "self"
	if method == "__new__" {
		self = "cls"
	}
	return vm.NewHostSignature(p, method, class+"."+method, self)
}
