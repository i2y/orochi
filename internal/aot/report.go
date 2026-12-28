package aot

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/i2y/orochi/internal/bytecode"
)

// Reason is the code of a rejection.
type Reason string

// The reasons.
const (
	// Where the def is and what it is.
	ReasonNested    Reason = "nested"    // a def inside a function
	ReasonMethod    Reason = "method"    // a def inside a class body
	ReasonNotTop    Reason = "not-top"   // a def inside a compound statement of the module (if, try, ...)
	ReasonAsync     Reason = "async"     // async def
	ReasonDecorated Reason = "decorated" // a def with decorators
	ReasonGeneric   Reason = "generic"   // a def with type parameters
	ReasonReserved  Reason = "reserved"  // a def named __annotate__, as the compiler names annotation functions
	ReasonNoCode    Reason = "no-code"   // no single code object of the def was found
	ReasonGenerator Reason = "generator" // yield in the body
	ReasonClosure   Reason = "closure"   // cell or free variables
	ReasonTry       Reason = "try"       // an exception handler in the path of a function that never returns
	ReasonWith      Reason = "with"
	ReasonComp      Reason = "comprehension"
	ReasonClass     Reason = "class" // a class statement in the function

	// The signature.
	ReasonMissingAnnotation Reason = "missing-annotation"
	ReasonAnnotation        Reason = "annotation" // a parameter annotation other than the plain names int, float, bool

	// The instructions.
	ReasonContainer     Reason = "container" // lists, tuples, dicts, sets, subscripts, unpacking, in
	ReasonString        Reason = "string"    // a str or bytes constant, an f-string or a t-string
	ReasonAttribute     Reason = "attribute" // an attribute other than math.f or G.f in a call
	ReasonUnsupportedOp Reason = "unsupported-op"
	ReasonGlobalWrite   Reason = "global-write" // STORE_GLOBAL or DELETE_GLOBAL in the function
	ReasonConst         Reason = "const"        // a constant other than an int in int64, a float, a bool, None
	ReasonOperandTypes  Reason = "operand-types"
	ReasonMixedType     Reason = "mixed-type"   // a register read with values of two types
	ReasonMixedLocal    Reason = "mixed-local"  // a local that holds values of two types
	ReasonUnboundRead   Reason = "unbound-read" // a possibly unbound local read without a check
	ReasonWriteBack     Reason = "write-back"   // a live register without one type where the code may stop

	// The globals and the calls.
	ReasonGlobal         Reason = "global"           // a global that is not an accepted function, math or a supported builtin
	ReasonGlobalRebound  Reason = "global-rebound"   // a function name bound elsewhere in the module too
	ReasonShadowed       Reason = "shadowed-builtin" // a builtin name bound in the module
	ReasonMathBinding    Reason = "math-binding"     // math not bound by one `import math` of the module
	ReasonStarImport     Reason = "star-import"      // from m import * in the module
	ReasonCalleeRejected Reason = "callee-rejected"
	ReasonCallArgs       Reason = "call-args"   // argument count or types other than the callee's parameters
	ReasonMathAttr       Reason = "math-attr"   // an attribute of math other than an accepted function, or not called
	ReasonModuleAttr     Reason = "module-attr" // an attribute of a program module other than an accepted function
	ReasonBuiltinCall    Reason = "builtin-call"
	ReasonNew            Reason = "new"        // a call of a class that does more than to make an object and to call a compiled __init__
	ReasonCallShape      Reason = "call-shape" // a call whose callable or self slot is not of an accepted kind

	ReasonNotGenerated Reason = "not-generated" // the generator has no Go for it (NotGenerated)
)

// Verdict is the picker's judgement of one def of the module.
type Verdict struct {
	Name     string
	QualName string
	// Line is the line of the def statement.
	Line     int
	Accepted bool
	// Interpreted is the number of instructions of an accepted function that
	// the interpreter's own code does in the compiled function.
	Interpreted int
	// Reason, Message and At (the line of the construct that the reason
	// is about) explain a rejection, or why there are Interpreted ones.
	Reason  Reason
	Message string
	At      int
	// Func is the typed form of an accepted function.
	Func *Function
}

// Report is the picker's judgement of every def of a module, in the
// order of the defs in the source.
type Report struct {
	Filename string
	// Module is the module's code object as compiled.
	Module   *bytecode.Code
	Verdicts []*Verdict
	// Loops are the loops that are compiled on their own, of all the code
	// objects of the module, in the order of their code objects.
	Loops []*Loop
}

// Accepted returns the typed forms of the accepted functions, in source
// order.
func (r *Report) Accepted() []*Function {
	var out []*Function
	for _, v := range r.Verdicts {
		if v.Accepted {
			out = append(out, v.Func)
		}
	}
	return out
}

// Verdict returns the verdict of the def whose qualname is qualname (the
// first one when several defs have it), or nil.
func (r *Report) Verdict(qualname string) *Verdict {
	for _, v := range r.Verdicts {
		if v.QualName == qualname {
			return v
		}
	}
	return nil
}

// Format writes the report: a line per def, with the accepted functions'
// signatures, globals and stops, and the rejected ones' reasons. A function
// that is compiled without a frame of the interpreter is "frameless", and one
// whose compiled code the interpreter does not call is "small". The
// loops that can be compiled on their own follow their function, those of the
// module's code and of lambdas the last def: the interpreter enters them in a
// function that is rejected too.
func (r *Report) Format(w io.Writer) {
	accepted := 0
	for _, v := range r.Verdicts {
		if v.Accepted {
			accepted++
		}
	}
	fmt.Fprintf(w, "%s: %d functions, %d accepted\n", r.Filename, len(r.Verdicts), accepted)
	shown := map[string]bool{}
	loops := func(name string) {
		if shown[name] {
			return
		}
		shown[name] = true
		for _, l := range r.Loops {
			if l.Key.QualName == name {
				l.format(w, r.Filename)
			}
		}
	}
	defer func() {
		for _, l := range r.Loops {
			loops(l.Key.QualName)
		}
	}()
	for _, v := range r.Verdicts {
		if !v.Accepted {
			fmt.Fprintf(w, "%s:%d: %s: rejected [%s] line %d: %s\n", r.Filename, v.Line, v.QualName, v.Reason, v.At, v.Message)
			loops(v.QualName)
			continue
		}
		f := v.Func
		accepted := "accepted"
		if f.Frameless {
			accepted += ", frameless"
		}
		fmt.Fprintf(w, "%s:%d: %s: %s %s", r.Filename, v.Line, v.QualName, accepted, f.Signature())
		if len(f.Globals) > 0 {
			names := make([]string, len(f.Globals))
			for i, g := range f.Globals {
				names[i] = g.Name
				if (g.Kind == GlobalMath || g.Kind == GlobalModule) && len(g.Attrs) > 0 {
					names[i] += "." + strings.Join(g.Attrs, ",")
				}
				if g.Kind == GlobalMathFunc {
					names[i] = "math." + g.Attrs[0]
				}
			}
			fmt.Fprintf(w, "; reads %s", strings.Join(names, " "))
		}
		stops := f.NumStops()
		if len(stops) > 0 {
			kinds := make([]StopKind, 0, len(stops))
			for k := range stops {
				kinds = append(kinds, k)
			}
			sort.Slice(kinds, func(i, j int) bool { return kinds[i] < kinds[j] })
			parts := make([]string, len(kinds))
			for i, k := range kinds {
				parts[i] = fmt.Sprintf("%s %d", k, stops[k])
			}
			fmt.Fprintf(w, "; stops: %s", strings.Join(parts, ", "))
		}
		if v.Interpreted > 0 {
			fmt.Fprintf(w, "; interpreted: %d, [%s] line %d: %s", v.Interpreted, v.Reason, v.At, v.Message)
		}
		if f.small() {
			fmt.Fprint(w, "; small: only compiled code calls it")
		}
		fmt.Fprintln(w)
		loops(v.QualName)
	}
}

// format writes the line of a loop.
func (l *Loop) format(w io.Writer, file string) {
	typed, generic := 0, 0
	for pc := range l.Func.Instrs {
		switch ti := l.Func.Instrs[pc]; {
		case !ti.Reachable || ti.info.Class == opLeave:
		case ti.info.Class == opGeneric && ti.rule == nil:
			generic++
		default:
			typed++
		}
	}
	what := "compiled"
	if !l.Worth {
		what = "left to the interpreter, too little of it is typed"
	}
	fmt.Fprintf(w, "%s:%d: %s: loop %s: %d instructions typed, %d generic", file, l.Line, l.Key.QualName, what, typed, generic)
	if l.Wide != nil {
		fmt.Fprint(w, "; a second time for ints past int64")
	}
	fmt.Fprintln(w)
}

// String returns the report as Format writes it.
func (r *Report) String() string {
	var b strings.Builder
	r.Format(&b)
	return b.String()
}
