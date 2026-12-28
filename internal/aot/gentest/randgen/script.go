package randgen

import (
	"fmt"
	"math/bits"
	"strings"
)

// A Feature is a part of Python that the programs of Script may use.
type Feature uint32

const (
	Calls          Feature = 1 << iota // functions that call each other, to a depth of 5
	Recursion                          // functions that call themselves or each other in a circle
	ModuleLoops                        // loops in the code of the module
	Unannotated                        // parameters without annotations
	WrongTypes                         // annotations that do not hold, arguments of other types
	Lists                              // lists of numbers and strings, items, methods, slices
	MixedItems                         // lists that hold an item of another type
	Nested                             // lists of lists, tuples, lists of objects
	Exceptions                         // raise, try, except, else, finally, with
	Globals                            // globals that functions read and write
	Rebinding                          // functions, methods and constants that are replaced
	Classes                            // classes, attributes, methods that override, operators
	Dicts                              // dicts and sets
	Strings                            // strings, f-strings
	Keywords                           // defaults and keyword arguments
	Closures                           // nested functions, nonlocal, lambda
	Generators                         // generator functions and expressions
	Comprehensions                     // list, dict and set comprehensions
	Frames                             // calls that read or write the locals of the callers' frames
	Limits                             // calls near the recursion limit
	Emits                              // output in the middle of functions
	FloatDetails                       // what differs from CPython by design: the last digit of functions of math, the identity of NaNs
	Idioms                             // statements that belong together: loops over lists of tuples, counting in a dict, closures of one variable, ...
	HardLoops                          // loops that end in every way, whose variables change their type or are deleted, with operands of any type
	Views                              // loops with globals that other code reads and writes: globals(), the module, exec, functions
	Tools                              // special methods that turn a trace function or the events of a tool on and off
	numFeatures            = iota

	AllFeatures Feature = 1<<numFeatures - 1
	// NumericFeatures are those of programs whose functions are all numeric.
	NumericFeatures = Calls | Recursion | ModuleLoops | Exceptions | Globals | Limits | FloatDetails
)

var featureNames = [numFeatures]string{"calls", "recursion", "moduleloops", "unannotated", "wrongtypes", "lists", "mixeditems",
	"nested", "exceptions", "globals", "rebinding", "classes", "dicts", "strings", "keywords", "closures", "generators",
	"comprehensions", "frames", "limits", "emits", "floatdetails", "idioms", "hardloops", "views", "tools"}

// String returns the names of the features of f, separated by commas.
func (f Feature) String() string {
	var names []string
	for i, name := range featureNames {
		if f&(1<<i) != 0 {
			names = append(names, name)
		}
	}
	return strings.Join(names, ",")
}

// ParseFeatures returns the features that a list like "calls,lists" names;
// "all" and "numeric" name sets, and a name after a minus sign is taken out.
func ParseFeatures(list string) (Feature, error) {
	var f Feature
names:
	for _, name := range strings.Split(list, ",") {
		bare, out := strings.CutPrefix(name, "-")
		var bit Feature
		switch bare {
		case "":
			continue
		case "all":
			bit = AllFeatures
		case "numeric":
			bit = NumericFeatures
		default:
			for i, n := range featureNames {
				if n == bare {
					bit = 1 << i
				}
			}
			if bit == 0 {
				return 0, fmt.Errorf("no feature %q (%s, all, numeric)", bare, AllFeatures)
			}
		}
		if out {
			f &^= bit
			continue names
		}
		f |= bit
	}
	return f, nil
}

// FeaturesOf returns the features that the program of seed uses of allowed: a
// random part of them, so that programs of few features, which are compiled
// whole, are as frequent as those that mix everything.
func FeaturesOf(seed uint64, allowed Feature) Feature {
	r := newRNG(seed ^ 0x5bf0_3635)
	percent := []int{25, 50, 75, 100}[r.intn(4)]
	var f Feature
	for i := range numFeatures {
		if r.chance(percent) {
			f |= 1 << i
		}
	}
	f &= allowed
	if f&(Nested|MixedItems) != 0 {
		f |= Lists & allowed
	}
	return f
}

type kind uint8

const (
	kInt kind = iota
	kFloat
	kBool
	kStr
	kList
	kTuple
	kDict
	kSet
	kObj
	kOpt // an object or None
	kNone
)

// typ is the type that the generator expects of a value; the features
// WrongTypes and MixedItems make values that have another.
type typ struct {
	k     kind
	elem  *typ
	key   *typ
	elems []*typ // of a tuple
	cls   *class
}

var (
	tInt   = &typ{k: kInt}
	tFloat = &typ{k: kFloat}
	tBool  = &typ{k: kBool}
	tStr   = &typ{k: kStr}
	tNone  = &typ{k: kNone}
)

func same(a, b *typ) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil || a.k != b.k || a.cls != b.cls || len(a.elems) != len(b.elems) || !same(a.elem, b.elem) || !same(a.key, b.key) {
		return false
	}
	for i := range a.elems {
		if !same(a.elems[i], b.elems[i]) {
			return false
		}
	}
	return true
}

// String returns the annotation of t.
func (t *typ) String() string {
	switch t.k {
	case kInt:
		return "int"
	case kFloat:
		return "float"
	case kBool:
		return "bool"
	case kStr:
		return "str"
	case kList:
		return "list[" + t.elem.String() + "]"
	case kSet:
		return "set[" + t.elem.String() + "]"
	case kDict:
		return "dict[" + t.key.String() + ", " + t.elem.String() + "]"
	case kTuple:
		var parts []string
		for _, e := range t.elems {
			parts = append(parts, e.String())
		}
		return "tuple[" + strings.Join(parts, ", ") + "]"
	case kObj:
		return "'" + t.cls.name + "'"
	case kOpt:
		return "'" + t.cls.name + " | None'"
	}
	return "None"
}

type binding struct {
	name  string
	t     *typ
	fixed bool // not assigned: a loop's counter, a recursion's depth
}

type param struct {
	name string
	t    *typ
	def  string // the default, or ""
	kwo  bool
}

type function struct {
	name      string
	params    []param
	ret       *typ
	cost      int
	recursive bool // params[0] is the depth
	depth     int  // the largest depth that calls may pass
	generator bool
}

type field struct {
	name string
	t    *typ
}

type class struct {
	name    string
	base    *class
	fields  []field // with those of the base
	methods []*function
	op      bool // has __add__ and __lt__
	data    bool // a dataclass
}

func (c *class) isA(b *class) bool {
	for ; c != nil; c = c.base {
		if c == b {
			return true
		}
	}
	return false
}

// programGen is the state of the generation of a program.
type programGen struct {
	r    *rng
	feat Feature
	b    *strings.Builder
	ind  int

	funcs   []*function
	classes []*class
	globals []binding
	leaves  [][2]*function // two functions that may be exchanged
	several []*function    // functions whose results have several types
	holders []*holder
	ticks   bool     // the function writes the global of loopHelpers
	points  []string // the functions of pointHelpers

	// Of the function being generated.
	fn      *function // nil: the module
	self    *class
	vars    []binding
	locals  []*function     // nested functions
	written map[string]bool // globals that it assigns
	mult    int             // how often the current statement runs in a call
	cost    int
	limit   int // of cost
	loops   int
	noStep  int // > 0 where break and continue may not stand
	selfs   int // calls of itself
	grew    bool
	serial  int
	inExpr  int
}

// Script returns the source of the program of seed, which uses some of the
// features of allowed. It imports the module rt (Runtime), prints all it
// computes, ends by itself after about 100,000 steps and has no output that
// depends on the time, on addresses or on the interpreter.
func Script(seed uint64, allowed Feature) string {
	g := &programGen{r: newRNG(seed), feat: FeaturesOf(seed, allowed), b: &strings.Builder{}, mult: 1, limit: 20000}
	return g.program(seed)
}

func (g *programGen) has(f Feature) bool { return g.feat&f != 0 }

func (g *programGen) line(format string, args ...any) {
	g.b.WriteString(strings.Repeat("    ", g.ind))
	fmt.Fprintf(g.b, format, args...)
	g.b.WriteByte('\n')
}

func (g *programGen) fresh(prefix string) string {
	g.serial++
	return fmt.Sprintf("%s%d", prefix, g.serial)
}

func (g *programGen) program(seed uint64) string {
	r := g.r
	g.line("# seed %d: %s", seed, g.feat)
	g.line("import math")
	g.line("from collections import deque")
	if g.has(Classes) {
		g.line("from dataclasses import dataclass")
	}
	g.line("from rt import NAN, Boom, Manager, emit, limited, oops, peek, poke, pure, replaced, switch")
	g.line("")
	if g.has(Globals) {
		for range 2 + r.intn(3) {
			t := g.randType(0)
			name := g.fresh("G")
			g.line("%s = %s", name, g.constant(t))
			g.globals = append(g.globals, binding{name, t, r.chance(40)})
		}
	}
	if g.has(Classes) && g.has(Idioms) {
		g.context()
	}
	if g.has(Classes) {
		for range 1 + r.intn(3) {
			g.class()
		}
	}
	if g.has(Rebinding) {
		g.leafPair()
	}
	if g.has(HardLoops) {
		g.loopHelpers()
	}
	if g.has(Idioms) {
		g.line("LOG = []")
		g.line("")
		for range 1 + r.intn(2) {
			g.severalTypes()
		}
		if r.chance(60) {
			g.pointHelpers()
		}
	}
	n := 2 + r.intn(3)
	if g.has(Calls) {
		n = 3 + r.intn(5)
	}
	for range n {
		if g.has(Recursion) && r.chance(30) {
			g.recursion()
		} else {
			g.funcs = append(g.funcs, g.function(g.signature("f"), nil))
		}
	}
	if g.has(Generators) {
		g.generator()
	}
	if r.chance(30) {
		n := 3 + r.intn(9)
		g.line("def steady() -> int:")
		g.line("    s = 0")
		g.line("    for i in range(%d):", n)
		g.line("        s += i * %d", n)
		g.line("    return s")
		g.line("")
		g.line("pure(steady)")
	}
	g.main()
	if g.has(Idioms) {
		g.showLog()
	}
	return g.b.String()
}

// randType returns a type of the program's features; d is the nesting.
func (g *programGen) randType(d int) *typ {
	r := g.r
	for range 6 {
		switch r.intn(16) {
		case 0, 1, 2, 3:
			return tInt
		case 4, 5, 6:
			return tFloat
		case 7:
			return tBool
		case 8:
			if g.has(Strings) {
				return tStr
			}
		case 9, 10:
			if g.has(Lists) && (d == 0 || g.has(Nested) && d == 1) {
				return &typ{k: kList, elem: g.randType(d + 1)}
			}
		case 11:
			if g.has(Nested) && d <= 1 {
				t := &typ{k: kTuple}
				for range 2 + r.intn(2) {
					t.elems = append(t.elems, g.randType(2))
				}
				return t
			}
		case 12:
			if g.has(Dicts) && d <= 1 {
				if r.chance(25) {
					return &typ{k: kSet, elem: g.keyType()}
				}
				return &typ{k: kDict, key: g.keyType(), elem: g.randType(max(1, d+1))}
			}
		case 13, 14:
			if len(g.classes) != 0 && d <= 1 {
				t := &typ{k: kObj, cls: g.classes[r.intn(len(g.classes))]}
				if r.chance(15) {
					t.k = kOpt
				}
				return t
			}
		}
	}
	return tInt
}

// wrongType returns a type for a value in the place of one of type t. A list
// or a string is never in the place of a number: a product would fill the
// memory.
func (g *programGen) wrongType(t *typ) *typ {
	if t.k <= kBool {
		return []*typ{tInt, tFloat, tBool, tNone, {k: kSet, elem: tInt}}[g.r.intn(5)]
	}
	return g.randType(1)
}

func (g *programGen) keyType() *typ {
	if g.has(Strings) && g.r.chance(50) {
		return tStr
	}
	return tInt
}

// signature makes a function without a body.
func (g *programGen) signature(prefix string) *function {
	r := g.r
	f := &function{name: g.fresh(prefix), ret: g.randType(0)}
	for i := range 1 + r.intn(4) {
		f.params = append(f.params, param{name: fmt.Sprintf("p%d", i), t: g.randType(0)})
	}
	g.defaults(f)
	return f
}

func (g *programGen) defaults(f *function) {
	if !g.has(Keywords) || !g.r.chance(60) {
		return
	}
	first := 1 + g.r.intn(len(f.params))
	for i := first; i < len(f.params); i++ {
		p := &f.params[i]
		if p.t.k <= kStr || p.t.k == kOpt {
			p.def = g.constant(p.t)
			p.kwo = i > first && f.params[i-1].kwo || g.r.chance(20)
		} else if f.params[i-1].def != "" {
			p.kwo = true
		}
	}
	// A keyword-only parameter makes those after it keyword-only.
	for i := 1; i < len(f.params); i++ {
		if f.params[i-1].kwo {
			f.params[i].kwo = true
		}
	}
}

// function writes the def of f; g.fn and the scope are saved, so that it can
// be a nested one. start writes the first statements of the body.
func (g *programGen) function(f *function, start func()) *function {
	r := g.r
	saved := *g
	g.fn, g.b, g.mult, g.cost, g.loops, g.noStep, g.selfs = f, &strings.Builder{}, 1, 1, 0, 0, 0
	g.limit = 1500
	g.vars, g.locals, g.written = nil, nil, map[string]bool{}
	for i, p := range f.params {
		g.vars = append(g.vars, binding{p.name, p.t, f.recursive && i == 0})
	}
	if g.self != nil {
		g.vars = append(g.vars, binding{"self", &typ{k: kObj, cls: g.self}, true})
	}
	g.ind++
	g.ticks = false
	if start != nil {
		start()
	}
	if g.has(HardLoops) && r.chance(35) {
		// Only the loops of the function are compiled.
		g.line("import sys as system")
	}
	for range 1 + r.intn(2) {
		g.newVar()
	}
	g.block(2+r.intn(5), 0)
	if f.generator {
		g.line("yield %s", g.expr(f.ret, 2))
	} else {
		g.line("return %s", g.expr(f.ret, 2))
	}
	body := g.b.String()
	f.cost = g.cost + 1
	if f.recursive {
		// Two calls of itself: at most 2**depth.
		if g.selfs > 1 {
			f.depth = 7
			f.cost *= 1 << 7
		} else {
			f.depth = 25
			f.cost *= 25
		}
	}
	written, ticks := g.written, g.ticks
	serial, rec := g.serial, g.funcs
	*g = saved
	g.serial, g.funcs = serial, rec
	g.header(f)
	g.ind++
	var names []string
	for _, v := range g.globals {
		if written[v.name] {
			names = append(names, v.name)
		}
	}
	if ticks {
		names = append(names, "TICKS")
	}
	if len(names) != 0 {
		g.line("global %s", strings.Join(names, ", "))
	}
	g.ind--
	g.b.WriteString(body)
	if g.ind == 0 {
		g.line("")
	}
	return f
}

func (g *programGen) header(f *function) {
	var parts []string
	if g.self != nil && f.name != "" && !strings.HasPrefix(f.name, "h") {
		parts = append(parts, "self")
	}
	star := false
	for _, p := range f.params {
		if p.kwo && !star {
			parts = append(parts, "*")
			star = true
		}
		s := p.name
		note := p.t.String()
		if g.has(WrongTypes) && g.r.chance(8) {
			note = g.randType(1).String()
		}
		if !(g.has(Unannotated) && g.r.chance(50)) {
			s += ": " + note
			if p.def != "" {
				s += " = " + p.def
			}
		} else if p.def != "" {
			s += "=" + p.def
		}
		parts = append(parts, s)
	}
	ret := ""
	if !f.generator && !(g.has(Unannotated) && g.r.chance(50)) {
		ret = " -> " + f.ret.String()
	}
	g.line("def %s(%s)%s:", f.name, strings.Join(parts, ", "), ret)
}

// recursion writes a function that calls itself, or two that call each other.
func (g *programGen) recursion() {
	mk := func() *function {
		f := g.signature("r")
		f.params[0].t = tInt
		f.recursive = true
		return f
	}
	a := mk()
	base := func(f *function) func() {
		return func() {
			// Also true for a NaN and for what is not a number.
			g.line("if not %s > 0:", f.params[0].name)
			g.ind++
			g.line("return %s", g.expr(f.ret, 1))
			g.ind--
		}
	}
	if g.r.chance(70) {
		g.funcs = append(g.funcs, g.function(a, base(a)))
		return
	}
	// a calls b by its statement and b calls a, once each.
	b := mk()
	b.ret = a.ret
	step := func(f, other *function) func() {
		return func() {
			base(f)()
			v := g.fresh("v")
			g.line("%s = %s", v, g.wrapped(f.ret, g.callWith(other, f.params[0].name+" - 1", 1)))
			g.vars = append(g.vars, binding{v, f.ret, false})
			g.selfs = 99 // no other recursion
		}
	}
	g.function(a, step(a, b))
	g.function(b, step(b, a))
	a.depth, b.depth = 25, 25
	a.cost, b.cost = 25*60, 25*60
	g.funcs = append(g.funcs, a, b)
}

func (g *programGen) leafPair() {
	a := g.signature("leaf")
	for i := range a.params {
		a.params[i].def, a.params[i].kwo = "", false
	}
	b := &function{name: g.fresh("leaf"), params: a.params, ret: a.ret}
	feat := g.feat
	g.feat &^= Calls | Recursion
	g.function(a, nil)
	g.function(b, nil)
	g.feat = feat
	g.leaves = append(g.leaves, [2]*function{a, b})
	g.funcs = append(g.funcs, a, b)
	g.line("def swap():")
	g.ind++
	g.line("global %s, %s", a.name, b.name)
	g.line("%s, %s = %s, %s", a.name, b.name, b.name, a.name)
	g.ind--
	g.line("")
}

func (g *programGen) generator() {
	f := g.signature("gen")
	f.generator = true
	g.funcs = append(g.funcs, g.function(f, func() {
		v := g.fresh("i")
		g.line("for %s in range(%d):", v, 2+g.r.intn(8))
		g.vars = append(g.vars, binding{v, tInt, true})
		g.inLoop(8, func() {
			g.block(1+g.r.intn(2), 1)
			g.line("yield %s", g.expr(f.ret, 1))
		})
		g.vars = g.vars[:len(g.vars)-1]
	}))
}

func (g *programGen) class() {
	r := g.r
	c := &class{name: g.fresh("C"), op: r.chance(35), data: r.chance(25)}
	own := 1 + r.intn(3)
	if n := len(g.classes); n != 0 && !g.classes[n-1].data && !c.data && r.chance(60) {
		c.base = g.classes[n-1]
		c.fields = append(c.fields, c.base.fields...)
		c.op = c.op || c.base.op
		own = r.intn(3)
	}
	for range own {
		t := g.randType(1)
		if r.chance(10) {
			t = &typ{k: kOpt, cls: c}
		}
		c.fields = append(c.fields, field{g.fresh("a"), t})
	}
	inherited := len(c.fields) - own
	base := ""
	if c.base != nil {
		base = "(" + c.base.name + ")"
	}
	if c.data {
		g.line("@dataclass")
	}
	g.line("class %s%s:", c.name, base)
	g.ind++
	switch {
	case c.data:
		for _, f := range c.fields {
			g.line("%s: %s", f.name, f.t)
		}
	default:
		if r.chance(30) && (c.base == nil || own != 0) {
			var names []string
			for _, f := range c.fields[inherited:] {
				names = append(names, fmt.Sprintf("%q", f.name))
			}
			g.line("__slots__ = (%s,)", strings.Join(names, ", "))
		}
		if own != 0 || c.base == nil {
			parts := []string{"self"}
			for _, f := range c.fields {
				if g.has(Unannotated) && r.chance(50) {
					parts = append(parts, f.name)
				} else {
					parts = append(parts, f.name+": "+f.t.String())
				}
			}
			g.line("def __init__(%s) -> None:", strings.Join(parts, ", "))
			g.ind++
			if c.base != nil {
				var args []string
				for _, f := range c.base.fields {
					args = append(args, f.name)
				}
				g.line("super().__init__(%s)", strings.Join(args, ", "))
			}
			for _, f := range c.fields[inherited:] {
				if g.has(Idioms) && g.has(Exceptions) && f.t.k <= kFloat && r.chance(25) {
					g.line("if %s > %s:", f.name, []string{"3", "20", "0.5"}[r.intn(3)])
					g.line("    raise Boom(%q, %s)", f.name, f.name)
				}
				switch {
				case g.has(Idioms) && f.t.k == kList && r.chance(20):
					// An empty display, whose items come later.
					g.line("self.%s = []", f.name)
					g.line("self.%s.extend(%s)", f.name, f.name)
				case g.has(Idioms) && f.t.k == kDict && r.chance(20):
					g.line("self.%s = {}", f.name)
					g.line("self.%s.update(%s)", f.name, f.name)
				default:
					g.line("self.%s = %s", f.name, f.name)
				}
			}
			g.ind--
		}
	}
	if g.has(Idioms) && !c.data && c.base == nil {
		// Formatted containers show their objects, and no address then.
		g.line("def __repr__(self) -> str:")
		g.line("    return '<%s>'", c.name)
	}
	g.classes = append(g.classes, c)
	g.self = c
	if c.base != nil {
		// Overrides, with the signature of the base's method.
		for _, m := range c.base.methods {
			if r.chance(60) {
				o := &function{name: m.name, params: m.params, ret: m.ret}
				g.function(o, nil)
				m.cost = max(m.cost, o.cost)
				c.methods = append(c.methods, o)
			}
		}
	}
	for range 1 + r.intn(2) {
		m := g.signature("m")
		c.methods = append(c.methods, g.function(m, nil))
	}
	if c.op && (c.base == nil || !c.base.op) {
		self := &typ{k: kObj, cls: c}
		add := &function{name: "__add__", params: []param{{name: "other", t: self}}, ret: self}
		lt := &function{name: "__lt__", params: []param{{name: "other", t: self}}, ret: tBool}
		g.function(add, nil)
		g.function(lt, nil)
	}
	g.self = nil
	g.ind--
	g.line("")
}

// methodsOf returns the methods that an object of c has.
func (c *class) allMethods() []*function {
	var out []*function
	seen := map[string]bool{}
	for ; c != nil; c = c.base {
		for _, m := range c.methods {
			if !seen[m.name] {
				seen[m.name] = true
				out = append(out, m)
			}
		}
	}
	return out
}

// Statements.

func (g *programGen) newVar() {
	t := g.randType(0)
	name := g.fresh("v")
	g.line("%s = %s", name, g.wrapped(t, g.expr(t, 2)))
	g.cost += g.mult
	g.vars = append(g.vars, binding{name, t, false})
}

// inLoop runs body as the block of a loop that runs n times.
func (g *programGen) inLoop(n int, body func()) {
	mult, vars, noStep := g.mult, len(g.vars), g.noStep
	g.mult *= n
	g.loops++
	g.ind++
	g.noStep = 0
	body()
	g.ind--
	g.loops--
	g.mult, g.vars, g.noStep = mult, g.vars[:min(vars, len(g.vars))], noStep
}

func (g *programGen) nested(n, depth int) {
	vars := len(g.vars)
	g.ind++
	g.block(n, depth)
	g.ind--
	if !g.r.chance(6) {
		// Else a variable that may be unbound stays visible.
		g.vars = g.vars[:vars]
	}
}

func (g *programGen) block(n, depth int) {
	for range n {
		g.statement(depth)
	}
}

// assignables are the variables that a statement may assign.
func (g *programGen) assignables() []binding {
	var out []binding
	for _, v := range g.vars {
		if !v.fixed {
			out = append(out, v)
		}
	}
	if g.has(Globals) {
		for _, v := range g.globals {
			if !v.fixed {
				out = append(out, v)
			}
		}
	}
	return out
}

func (g *programGen) note(v binding) {
	if g.written != nil {
		g.written[v.name] = true
	}
}

func (g *programGen) statement(depth int) {
	r := g.r
	g.cost += g.mult
	if g.has(Idioms) && r.chance(20) && g.idiom(depth) {
		return
	}
	if g.has(HardLoops) && r.chance(20) && g.loopCase(depth) {
		return
	}
	for range 8 {
		switch r.intn(40) {
		case 0, 1, 2, 3, 4, 5, 6:
			vars := g.assignables()
			if len(vars) == 0 {
				g.newVar()
				return
			}
			v := vars[r.intn(len(vars))]
			g.note(v)
			g.line("%s = %s", v.name, g.wrapped(v.t, g.expr(v.t, 3)))
			return
		case 7, 8, 9, 10:
			vars := g.assignables()
			if len(vars) == 0 {
				continue
			}
			v := vars[r.intn(len(vars))]
			if v.t.k != kInt && v.t.k != kFloat {
				continue
			}
			g.note(v)
			g.augmented(v.name, v.t)
			return
		case 11:
			g.newVar()
			return
		case 12, 13, 14, 15:
			if depth >= 3 {
				continue
			}
			g.ifStatement(depth)
			return
		case 16, 17, 18, 19:
			if depth >= 3 || g.loops >= 3 || g.mult > 300 {
				continue
			}
			g.loop(depth)
			return
		case 20, 21:
			if g.loops == 0 || g.noStep > 0 || depth == 0 {
				continue
			}
			g.line("if %s:", g.expr(tBool, 2))
			g.ind++
			g.line("%s", []string{"break", "continue"}[r.intn(2)])
			g.ind--
			return
		case 22:
			if g.fn == nil || g.fn.generator || depth == 0 {
				continue
			}
			g.line("if %s:", g.expr(tBool, 2))
			g.ind++
			g.line("return %s", g.expr(g.fn.ret, 2))
			g.ind--
			return
		case 23, 24, 25, 26:
			if g.store() {
				return
			}
		case 27, 28:
			if !g.has(Exceptions) || depth >= 3 {
				continue
			}
			g.try(depth)
			return
		case 29:
			if !g.has(Exceptions) {
				continue
			}
			g.line("if %s:", g.expr(tBool, 2))
			g.ind++
			g.line("raise %s(%s)", []string{"Boom", "ValueError", "KeyError", "ZeroDivisionError"}[r.intn(4)], g.expr(tInt, 1))
			g.ind--
			return
		case 30, 31:
			if call := g.call(nil, 2); call != "" {
				g.line("%s", call)
				return
			}
		case 32:
			if g.has(Emits) && g.mult <= 20 {
				g.line("emit(%s)", g.expr(g.randType(0), 1))
				return
			}
		case 33:
			if !g.has(Frames) || g.mult > 20 {
				continue
			}
			if vars := g.pokable(); len(vars) != 0 && r.chance(50) {
				v := vars[r.intn(len(vars))]
				t := v.t
				if g.has(WrongTypes) && r.chance(20) {
					t = tFloat
				}
				g.line("poke(%q, %s)", v.name, g.constant(t))
				return
			}
			g.line("peek()")
			return
		case 34:
			if len(g.leaves) == 0 {
				continue
			}
			g.line("swap()")
			return
		case 35:
			if g.has(Closures) && g.fn != nil && g.loops == 0 && len(g.locals) < 2 && g.self == nil {
				g.closure()
				return
			}
		case 36, 37:
			// Two targets.
			vars := g.assignables()
			if len(vars) < 2 {
				continue
			}
			a, b := vars[r.intn(len(vars))], vars[r.intn(len(vars))]
			g.note(a)
			g.note(b)
			g.line("%s, %s = %s, %s", a.name, b.name, g.wrapped(a.t, g.expr(a.t, 2)), g.wrapped(b.t, g.expr(b.t, 2)))
			return
		case 38:
			if v := g.anyOf(tFloat); v != "" && r.chance(50) {
				g.line("assert %s == %s or %s", v, v, g.expr(tBool, 1))
				return
			}
		case 39:
			if g.has(Exceptions) && depth < 3 {
				g.line("with Manager(%s):", []string{"False", "False", "True"}[r.intn(3)])
				g.noStepped(func() { g.nested(1+r.intn(2), depth+1) })
				return
			}
		}
	}
	g.line("pass")
}

// noStepped runs f where a break would leave a with or a try statement half
// of the time: both forms are wanted.
func (g *programGen) noStepped(f func()) {
	if g.r.chance(50) {
		g.noStep++
		f()
		g.noStep--
		return
	}
	f()
}

func (g *programGen) pokable() []binding {
	var out []binding
	for _, v := range g.vars {
		if !v.fixed && (v.t.k <= kStr) {
			out = append(out, v)
		}
	}
	if g.fn == nil {
		return nil
	}
	return out
}

func (g *programGen) augmented(target string, t *typ) {
	r := g.r
	if t.k == kInt {
		switch r.intn(8) {
		case 0:
			g.line("%s = (%s * %s) %% %s", target, target, g.expr(tInt, 2), g.modulus())
		case 1:
			g.line("%s //= %s", target, g.divisor(1))
		case 2:
			g.line("%s ^= %s", target, g.wrapped(tInt, g.expr(tInt, 2)))
		case 3:
			g.line("%s -= %s", target, g.wrapped(tInt, g.expr(tInt, 2)))
		case 4:
			g.line("%s %%= %s", target, g.divisor(1))
		default:
			g.line("%s += %s", target, g.wrapped(tInt, g.expr(tInt, 2)))
		}
		return
	}
	g.line("%s %s= %s", target, []string{"+", "+", "-", "*", "/"}[r.intn(5)], g.expr([]*typ{tFloat, tFloat, tInt}[r.intn(3)], 2))
}

func (g *programGen) ifStatement(depth int) {
	r := g.r
	g.line("if %s:", g.expr(tBool, 3))
	g.nested(1+r.intn(2), depth+1)
	if r.chance(25) {
		g.line("elif %s:", g.expr(tBool, 2))
		g.nested(1, depth+1)
	}
	if r.chance(50) {
		g.line("else:")
		g.nested(1+r.intn(2), depth+1)
	}
}

func (g *programGen) loop(depth int) {
	r := g.r
	n := 1 + r.intn(9)
	body := 1 + r.intn(3)
	name := g.fresh("i")
	run := func(n int, vars ...binding) {
		g.vars = append(g.vars, vars...)
		g.inLoop(n, func() { g.block(body, depth+1) })
		g.vars = g.vars[:len(g.vars)-len(vars)]
		if r.chance(12) {
			g.line("else:")
			g.nested(1, depth+1)
		}
	}
	for range 5 {
		switch r.intn(10) {
		case 0, 1, 2:
			switch r.intn(5) {
			case 0:
				g.line("for %s in range(%d, %d, %d):", name, n, -r.intn(5), -1-r.intn(3))
				n += 5
			case 1:
				g.line("for %s in range(%s, %d):", name, g.small(4), n+3)
				n += 6
			case 2:
				g.line("for %s in range(%s):", name, g.small(n+1))
			default:
				g.line("for %s in range(%d):", name, n)
			}
			run(n, binding{name, tInt, r.chance(80)})
			return
		case 3, 4:
			g.line("%s = 0", name)
			g.line("while %s < %d:", name, n)
			g.vars = append(g.vars, binding{name, tInt, true})
			g.ind++
			g.line("%s += 1", name)
			g.ind--
			g.vars = g.vars[:len(g.vars)-1]
			run(n, binding{name, tInt, true})
			return
		case 5, 6:
			xs := g.varOf(kList)
			if xs == nil {
				continue
			}
			// The list may change while it is read: append keeps it short.
			if r.chance(30) {
				index := g.fresh("i")
				g.line("for %s, %s in enumerate(%s):", index, name, xs.name)
				run(12, binding{index, tInt, true}, binding{name, xs.t.elem, true})
				return
			}
			g.line("for %s in %s:", name, xs.name)
			run(12, binding{name, xs.t.elem, r.chance(70)})
			return
		case 7:
			d := g.varOf(kDict)
			if d == nil {
				continue
			}
			if r.chance(50) {
				value := g.fresh("i")
				g.line("for %s, %s in %s.items():", name, value, d.name)
				run(8, binding{name, d.t.key, true}, binding{value, d.t.elem, true})
				return
			}
			g.line("for %s in %s:", name, d.name)
			run(8, binding{name, d.t.key, true})
			return
		case 8:
			if s := g.varOf(kStr); s != nil {
				g.line("for %s in %s:", name, s.name)
				run(10, binding{name, tStr, true})
				return
			}
		case 9:
			for _, f := range g.funcs {
				if f.generator && g.mult*(f.cost+20) < g.limit-g.cost {
					g.cost += g.mult * f.cost
					g.line("for %s in %s:", name, g.callWith(f, "", 1))
					run(9, binding{name, f.ret, true})
					return
				}
			}
		}
	}
	g.line("for %s in range(%d):", name, n)
	run(n, binding{name, tInt, true})
}

func (g *programGen) try(depth int) {
	r := g.r
	g.line("try:")
	g.noStepped(func() { g.nested(1+r.intn(2), depth+1) })
	handlers := r.intn(3)
	names := []string{"ZeroDivisionError", "(IndexError, KeyError)", "TypeError", "Boom", "OverflowError", "ArithmeticError", "ValueError"}
	for range handlers {
		g.line("except %s:", names[r.intn(len(names))])
		g.nested(1, depth+1)
	}
	if handlers == 0 || r.chance(40) {
		if r.chance(60) {
			g.line("except Exception as e:")
			g.ind++
			switch {
			case g.has(Emits) && g.mult <= 20:
				g.line("oops(e)")
			case r.chance(20):
				g.line("raise")
			default:
				g.line("pass")
			}
			g.ind--
			g.nested(1, depth+1)
		} else if handlers == 0 {
			g.line("finally:")
			g.nested(1, depth+1)
			return
		}
	}
	if handlers != 0 && r.chance(25) {
		g.line("else:")
		g.nested(1, depth+1)
	}
	if handlers != 0 && r.chance(25) {
		g.line("finally:")
		g.nested(1, depth+1)
	}
}

// store writes a statement that changes a container or an object.
func (g *programGen) store() bool {
	r := g.r
	switch r.intn(4) {
	case 0, 1:
		xs := g.varOf(kList)
		if xs == nil {
			break
		}
		e := xs.t.elem
		item := func() string { return g.wrapped(e, g.item(e)) }
		switch r.intn(12) {
		case 0, 1, 2:
			g.line("%s[%s] = %s", xs.name, g.index(xs.name), item())
		case 3, 4:
			if e.k == kInt || e.k == kFloat {
				g.augmented(xs.name+"["+g.index(xs.name)+"]", e)
			} else {
				g.line("%s[%s] = %s", xs.name, g.index(xs.name), item())
			}
		case 5, 6, 7:
			g.line("if len(%s) < 20:", xs.name)
			g.ind++
			g.line("%s.append(%s)", xs.name, item())
			g.ind--
		case 8:
			g.line("%s.pop(%s)", xs.name, []string{"", "0", "-1", "2"}[r.intn(4)])
		case 9:
			if e.k <= kStr {
				g.line("%s.sort()", xs.name)
			} else {
				g.line("%s.reverse()", xs.name)
			}
		case 10:
			if g.has(Exceptions) {
				g.line("del %s[%s]", xs.name, g.index(xs.name))
			} else {
				g.line("%s[1:3] = [%s]", xs.name, item())
			}
		case 11:
			g.line("if len(%s) < 20:", xs.name)
			g.ind++
			g.line("%s[%d:%d] = %s[%d:%d]", xs.name, r.intn(3), 2+r.intn(3), xs.name, r.intn(3), 2+r.intn(3))
			g.ind--
		}
		return true
	case 2:
		if d := g.varOf(kDict); d != nil {
			e := d.t.elem
			switch {
			case r.chance(25) && (e.k == kInt || e.k == kFloat):
				g.line("%s[%s] += %s", d.name, g.key(d), g.wrapped(e, g.expr(e, 1)))
			case r.chance(20):
				g.line("%s.pop(%s, None)", d.name, g.key(d))
			case r.chance(10) && g.has(Exceptions):
				g.line("del %s[%s]", d.name, g.key(d))
			default:
				g.line("if len(%s) < 12:", d.name)
				g.ind++
				g.line("%s[%s] = %s", d.name, g.key(d), g.wrapped(e, g.expr(e, 2)))
				g.ind--
			}
			return true
		}
		if s := g.varOf(kSet); s != nil {
			g.line("if len(%s) < 12:", s.name)
			g.ind++
			g.line("%s.add(%s)", s.name, g.key(s))
			g.ind--
			return true
		}
	case 3:
		o := g.varOf(kObj)
		if o == nil || len(o.t.cls.fields) == 0 {
			break
		}
		f := o.t.cls.fields[r.intn(len(o.t.cls.fields))]
		target := o.name + "." + f.name
		if (f.t.k == kInt || f.t.k == kFloat) && r.chance(60) {
			g.augmented(target, f.t)
		} else {
			g.line("%s = %s", target, g.wrapped(f.t, g.expr(f.t, 2)))
		}
		return true
	}
	return false
}

// key returns a key for the dict or the set of v.
func (g *programGen) key(v *binding) string {
	t := v.t.key
	if t == nil {
		t = v.t.elem
	}
	if t.k == kInt && g.r.chance(70) {
		return g.small(12)
	}
	return g.wrapped(t, g.expr(t, 1))
}

// closure writes a nested function that reads the variables around it, and
// may write one of them.
func (g *programGen) closure() {
	r := g.r
	f := &function{name: g.fresh("h"), ret: g.randType(0), params: []param{{name: g.fresh("q"), t: g.randType(0)}}}
	outer := append([]binding(nil), g.vars...)
	target := ""
	if vars := g.assignables(); len(vars) != 0 && r.chance(40) {
		v := vars[r.intn(len(vars))]
		if v.t.k <= kFloat && !strings.HasPrefix(v.name, "G") {
			target = v.name
		}
	}
	if r.chance(30) {
		g.vars = append(g.vars, binding{f.params[0].name, f.params[0].t, true})
		g.line("%s = lambda %s: %s", f.name, f.params[0].name, g.expr(f.ret, 2))
		g.vars = g.vars[:len(g.vars)-1]
		f.cost = 40
	} else {
		if target != "" {
			for i := range outer {
				if outer[i].name == target {
					outer[i].fixed = true
				}
			}
		}
		g.function(f, func() {
			if target != "" {
				g.line("nonlocal %s", target)
				g.line("%s += %s", target, g.constant(tInt))
			}
			for _, v := range outer {
				v.fixed = true
				g.vars = append(g.vars, v)
			}
		})
	}
	g.locals = append(g.locals, f)
}

// Expressions.

var moduli = []string{"7", "101", "1000003", "2147483647", "(2**53 + 1)", "(2**63 - 1)", "2**70"}

func (g *programGen) modulus() string { return moduli[g.r.intn(len(moduli))] }

// wrapped returns the expression e of type t for a store: an int that may have
// grown is reduced, so that no loop makes numbers of millions of digits, and
// so are lists and strings.
func (g *programGen) wrapped(t *typ, e string) string {
	grew := g.grew
	g.grew = false
	if !grew {
		return e
	}
	switch t.k {
	case kInt:
		if g.loops == 0 && g.r.chance(40) && g.fn == nil {
			return e
		}
		return "(" + e + ") % " + g.modulus()
	case kStr:
		return "(" + e + ")[-20:]"
	case kList:
		return "(" + e + ")[:20]"
	}
	return e
}

// varOf returns a variable or a global of kind k, or nil.
func (g *programGen) varOf(k kind) *binding {
	var out []binding
	for _, v := range append(append([]binding(nil), g.vars...), g.globals...) {
		if v.t.k == k {
			out = append(out, v)
		}
		if g.has(Idioms) && v.t.k == kObj && k >= kList && k <= kSet {
			// A container that an attribute has.
			for _, f := range v.t.cls.fields {
				if f.t.k == k {
					out = append(out, binding{v.name + "." + f.name, f.t, true})
				}
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return &out[g.r.intn(len(out))]
}

// anyOf returns the name of a variable of type t, or an attribute, or "".
func (g *programGen) anyOf(t *typ) string {
	var out []string
	for _, v := range append(append([]binding(nil), g.vars...), g.globals...) {
		if same(v.t, t) {
			out = append(out, v.name, v.name)
		}
		if t.k == kObj && v.t.k == kObj && v.t.cls.isA(t.cls) {
			out = append(out, v.name)
		}
		if v.t.k == kObj {
			for _, f := range v.t.cls.fields {
				if same(f.t, t) {
					out = append(out, v.name+"."+f.name)
				}
			}
		}
		if v.t.k == kTuple {
			for i, e := range v.t.elems {
				if same(e, t) {
					out = append(out, fmt.Sprintf("%s[%d]", v.name, i))
				}
			}
		}
	}
	if len(out) == 0 {
		return ""
	}
	return out[g.r.intn(len(out))]
}

func (g *programGen) small(n int) string {
	return fmt.Sprintf("(abs(%s) %% %d)", g.expr(tInt, 1), n)
}

func (g *programGen) index(xs string) string {
	r := g.r
	switch r.intn(6) {
	case 0:
		return fmt.Sprintf("%d", r.intn(4))
	case 1:
		return fmt.Sprintf("-%d", 1+r.intn(3))
	case 2, 3:
		return fmt.Sprintf("(%s %% len(%s))", g.expr(tInt, 1), xs)
	}
	for _, v := range g.vars {
		if v.t.k == kInt && strings.HasPrefix(v.name, "i") {
			return v.name
		}
	}
	return g.small(3)
}

// divisor returns an int expression that is rarely zero.
func (g *programGen) divisor(d int) string {
	switch {
	case g.has(Exceptions) && g.r.chance(20):
		return g.expr(tInt, d)
	case g.r.chance(50):
		return fmt.Sprintf("(abs(%s) + 1)", g.expr(tInt, d))
	}
	return []string{"2", "3", "7", "-5", "10", "1000", "(2**31)"}[g.r.intn(7)]
}

// item returns an item for a list of t.
func (g *programGen) item(t *typ) string {
	if g.has(MixedItems) && g.r.chance(8) {
		return g.constant([]*typ{tInt, tFloat, tBool, tNone}[g.r.intn(4)])
	}
	return g.expr(t, 1)
}

// constant returns a value of type t without any operand of the program.
func (g *programGen) constant(t *typ) string {
	r := g.r
	switch t.k {
	case kInt:
		if r.chance(75) {
			return fmt.Sprintf("%d", r.intn(41)-10)
		}
		return g.constInt()
	case kFloat:
		if r.chance(75) {
			return floatCommon[r.intn(len(floatCommon))]
		}
		return []string{"0.0", "-0.0", "1e308", "5e-324", "1e309", "-1e309", "NAN"}[r.intn(7)]
	case kBool:
		return []string{"True", "False"}[r.intn(2)]
	case kStr:
		return []string{"''", "'a'", "'hello'", "'x y z'", "'12'", "'caf\\xe9'", "'\\u20ac\\U0001f600'", "'Zz'"}[r.intn(8)]
	case kList:
		var parts []string
		for range r.intn(6) {
			e := t.elem
			if g.has(MixedItems) && r.chance(6) {
				e = []*typ{tInt, tFloat, tBool, tNone}[r.intn(4)]
			}
			parts = append(parts, g.constant(e))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case kSet:
		var parts []string
		for range 1 + r.intn(4) {
			parts = append(parts, g.constant(t.elem))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case kDict:
		var parts []string
		for range r.intn(5) {
			parts = append(parts, g.constant(t.key)+": "+g.constant(t.elem))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case kTuple:
		var parts []string
		for _, e := range t.elems {
			parts = append(parts, g.constant(e))
		}
		return "(" + strings.Join(parts, ", ") + ")"
	case kOpt:
		if r.chance(50) || g.inExpr > 2 {
			return "None"
		}
		fallthrough
	case kObj:
		cls := t.cls
		if g.inExpr < 2 {
			// A field of a derived class may have the type of its base.
			cls = g.variantOf(cls)
		}
		var parts []string
		g.inExpr++
		for _, f := range cls.fields {
			if f.t.cls != nil && f.t.k == kOpt && g.inExpr > 1 {
				parts = append(parts, "None")
				continue
			}
			parts = append(parts, g.constant(f.t))
		}
		g.inExpr--
		return cls.name + "(" + strings.Join(parts, ", ") + ")"
	}
	return "None"
}

func (g *programGen) constInt() string {
	return (&funcGen{r: g.r}).constInt()
}

// variantOf returns c or a class that derives from it. The classes whose
// methods are being written have no objects made yet: any may be named.
func (g *programGen) variantOf(c *class) *class {
	if g.inExpr > 1 {
		return c
	}
	var out []*class
	for _, d := range g.classes {
		if d.isA(c) {
			out = append(out, d)
		}
	}
	return out[g.r.intn(len(out))]
}

// callWith returns a call of f. depth is the first argument of a recursive
// function, or "": then a small number.
func (g *programGen) callWith(f *function, depth string, d int) string {
	r := g.r
	var args []string
	keyword := false
	for i, p := range f.params {
		if f.recursive && i == 0 {
			if depth == "" {
				depth = g.small(f.depth + 1)
			}
			args = append(args, depth)
			continue
		}
		if p.def != "" && r.chance(40) {
			keyword = true
			continue
		}
		t := p.t
		if g.has(WrongTypes) && r.chance(4) {
			t = g.wrongType(t)
		}
		e := g.expr(t, d)
		if p.kwo || keyword || g.has(Keywords) && r.chance(15) {
			keyword = true
			e = p.name + "=" + e
		}
		args = append(args, e)
	}
	return f.name + "(" + strings.Join(args, ", ") + ")"
}

// call returns a call of a function or a method whose result has type t (nil:
// any), or "".
func (g *programGen) call(t *typ, d int) string {
	r := g.r
	room := func(f *function) bool { return g.mult*(f.cost+1) < g.limit-g.cost }
	type target struct {
		f      *function
		prefix string
	}
	var targets []target
	for _, f := range g.locals {
		if (t == nil || same(f.ret, t)) && room(f) {
			targets = append(targets, target{f, ""}, target{f, ""})
		}
	}
	if g.fn == nil || g.has(Calls) {
		for _, f := range g.funcs {
			if !f.generator && f != g.fn && (t == nil || same(f.ret, t)) && room(f) {
				targets = append(targets, target{f, ""})
			}
		}
	}
	for _, v := range g.vars {
		if v.t.k != kObj || v.t.cls == g.self {
			continue
		}
		for _, m := range v.t.cls.allMethods() {
			if (t == nil || same(m.ret, t)) && room(m) {
				targets = append(targets, target{m, v.name + "."})
			}
		}
	}
	if f := g.fn; f != nil && f.recursive && g.loops == 0 && g.selfs < 2 && (t == nil || same(f.ret, t)) && r.chance(60) {
		g.selfs++
		g.grew = true
		return g.ofItself(f.ret, g.callWith(f, f.params[0].name+[]string{" - 1", " - 1", " - 2", " // 2"}[r.intn(4)], d-1))
	}
	if len(targets) == 0 || d <= 0 {
		return ""
	}
	c := targets[r.intn(len(targets))]
	g.cost += g.mult * c.f.cost
	g.grew = true
	return c.prefix + g.callWith(c.f, "", d-1)
}

// expr returns an expression of type t.
func (g *programGen) expr(t *typ, d int) string {
	r := g.r
	if g.has(WrongTypes) && r.chance(1) {
		t = g.wrongType(t)
	}
	if d <= 0 || r.chance(20) {
		return g.leaf(t)
	}
	if r.chance(14) {
		if call := g.call(t, d); call != "" {
			return call
		}
	}
	if r.chance(4) {
		return "(" + g.expr(t, d-1) + " if " + g.expr(tBool, d-1) + " else " + g.expr(t, d-1) + ")"
	}
	for range 6 {
		e := ""
		switch t.k {
		case kInt:
			e = g.intOp(d - 1)
		case kFloat:
			e = g.floatOp(d - 1)
		case kBool:
			e = g.boolOp(d - 1)
		case kStr:
			e = g.strOp(d - 1)
		case kList:
			e = g.listOp(t, d-1)
		case kDict, kSet:
			e = g.dictOp(t, d-1)
		case kTuple:
			var parts []string
			for _, x := range t.elems {
				parts = append(parts, g.expr(x, d-1))
			}
			return "(" + strings.Join(parts, ", ") + ")"
		case kObj:
			e = g.objOp(t, d-1)
		default:
			return g.leaf(t)
		}
		if e != "" {
			return e
		}
	}
	return g.leaf(t)
}

// leaf returns a variable, an item or a constant of type t.
func (g *programGen) leaf(t *typ) string {
	r := g.r
	if r.chance(20) {
		// An item of a list or of a dict.
		for _, v := range g.vars {
			if v.t.k == kList && same(v.t.elem, t) && r.chance(60) {
				i := fmt.Sprintf("%d", r.intn(3))
				for _, w := range g.vars {
					if w.t.k == kInt && strings.HasPrefix(w.name, "i") && r.chance(60) {
						i = w.name
					}
				}
				if !g.has(Exceptions) {
					i += " % max(1, len(" + v.name + "))"
				}
				return v.name + "[" + i + "]"
			}
			if v.t.k == kDict && same(v.t.elem, t) && r.chance(60) {
				if t.k <= kStr && r.chance(70) {
					return fmt.Sprintf("%s.get(%s, %s)", v.name, g.constant(v.t.key), g.constant(t))
				}
				return fmt.Sprintf("%s[%s]", v.name, g.constant(v.t.key))
			}
		}
	}
	if r.chance(78) {
		if v := g.anyOf(t); v != "" {
			return v
		}
	}
	return g.constant(t)
}

func (g *programGen) intOp(d int) string {
	r := g.r
	switch r.intn(26) {
	case 0, 1, 2, 3, 4:
		return "(" + g.expr(tInt, d) + " + " + g.expr(tInt, d) + ")"
	case 5, 6:
		if r.chance(10) {
			g.grew = true
			return "(-9223372036854775800 - " + g.expr(tInt, d) + ")"
		}
		return "(" + g.expr(tInt, d) + " - " + g.expr(tInt, d) + ")"
	case 7, 8, 9:
		g.grew = true
		e := "(" + g.expr(tInt, d) + " * " + g.expr(tInt, d) + ")"
		g.grew = true
		return e
	case 10, 11:
		return "(" + g.expr(tInt, d) + " // " + g.divisor(d) + ")"
	case 12, 13:
		return "(" + g.expr(tInt, d) + " % " + g.divisor(d) + ")"
	case 14:
		return "(" + g.expr(tInt, d) + []string{" & ", " | ", " ^ "}[r.intn(3)] + g.expr(tInt, d) + ")"
	case 15:
		e := "(" + g.expr(tInt, d)
		if r.chance(50) {
			e += " << "
		} else {
			e += " >> "
		}
		if g.has(Exceptions) && r.chance(20) {
			e += "(" + g.expr(tInt, 0) + " % 9 - 1))"
		} else {
			e += "(" + g.expr(tInt, 0) + " & 15))"
		}
		g.grew = true
		return e
	case 16:
		e := "(" + g.expr(tInt, d) + " ** " + fmt.Sprintf("%d", r.intn(4)) + ")"
		g.grew = true
		return e
	case 17:
		return []string{"(-", "(~"}[r.intn(2)] + g.expr(tInt, d) + ")"
	case 18:
		return "abs(" + g.expr(tInt, d) + ")"
	case 19:
		return []string{"min(", "max("}[r.intn(2)] + g.expr(tInt, d) + ", " + g.expr(tInt, d) + ")"
	case 20:
		if g.has(Exceptions) {
			return []string{"int(", "math.floor(", "round("}[r.intn(3)] + g.expr(tFloat, d) + ")"
		}
	case 21:
		if xs := g.varOf(kList); xs != nil {
			if xs.t.elem.k == kInt && r.chance(50) {
				return []string{"sum(", "sum(", "len(", "max([0] + "}[r.intn(4)] + xs.name + ")"
			}
			return "len(" + xs.name + ")"
		}
	case 22:
		if s := g.varOf(kStr); s != nil {
			if r.chance(50) {
				return "len(" + s.name + ")"
			}
			if g.has(Exceptions) {
				return "ord(" + s.name + "[" + fmt.Sprint(r.intn(2)) + "])"
			}
		}
	case 23:
		if xs := g.varOf(kList); xs != nil && xs.t.elem.k == kInt && g.has(Generators) {
			return "sum(z * 2 for z in " + xs.name + " if z > " + g.leaf(tInt) + ")"
		}
	case 24:
		return "int(" + g.expr(tBool, d) + ")"
	case 25:
		if d := g.varOf(kDict); d != nil {
			return "len(" + d.name + ")"
		}
	}
	return ""
}

func (g *programGen) floatOp(d int) string {
	r := g.r
	num := func() string {
		if r.chance(30) {
			return g.expr(tInt, d)
		}
		return g.expr(tFloat, d)
	}
	switch r.intn(16) {
	case 0, 1, 2:
		return "(" + g.expr(tFloat, d) + " + " + num() + ")"
	case 3, 4:
		return "(" + num() + " - " + g.expr(tFloat, d) + ")"
	case 5, 6, 7:
		return "(" + g.expr(tFloat, d) + " * " + num() + ")"
	case 8, 9:
		if g.has(Exceptions) && r.chance(30) {
			return "(" + num() + " / " + num() + ")"
		}
		return "(" + num() + " / " + g.divisor(d) + ")"
	case 10:
		return "(" + g.expr(tFloat, d) + []string{" // ", " % "}[r.intn(2)] + []string{"2.5", "-0.75", "3"}[r.intn(3)] + ")"
	case 11:
		return "(-" + g.expr(tFloat, d) + ")"
	case 12:
		return []string{"abs(", "float("}[r.intn(2)] + num() + ")"
	case 13:
		if g.has(Exceptions) {
			f := "sqrt"
			if g.has(FloatDetails) {
				f = []string{"sqrt", "sin", "exp", "log", "atan"}[r.intn(5)]
			}
			return "math." + f + "(" + num() + ")"
		}
		return "math.sqrt(abs(" + num() + "))"
	case 14:
		return []string{"min(", "max("}[r.intn(2)] + g.expr(tFloat, d) + ", " + g.expr(tFloat, d) + ")"
	case 15:
		if xs := g.varOf(kList); xs != nil && xs.t.elem.k == kFloat {
			return "sum(" + xs.name + ")"
		}
	}
	return ""
}

func (g *programGen) boolOp(d int) string {
	r := g.r
	num := func() string {
		if r.chance(35) {
			return g.expr(tFloat, d)
		}
		return g.expr(tInt, d)
	}
	op := func() string { return []string{" < ", " <= ", " > ", " >= ", " == ", " != "}[r.intn(6)] }
	switch r.intn(16) {
	case 0, 1, 2, 3, 4, 5:
		return "(" + num() + op() + num() + ")"
	case 6:
		return "(" + num() + op() + num() + op() + num() + ")"
	case 7, 8:
		return "(" + g.expr(tBool, d) + []string{" and ", " or "}[r.intn(2)] + g.expr(tBool, d) + ")"
	case 9, 10:
		return "(not " + g.expr(tBool, d) + ")"
	case 11:
		return "bool(" + g.expr(g.randType(1), d) + ")"
	case 12:
		if xs := g.varOf(kList); xs != nil && xs.t.elem.k <= kStr && (xs.t.elem.k != kFloat || g.has(FloatDetails)) {
			return "(" + g.expr(xs.t.elem, 0) + []string{" in ", " not in "}[r.intn(2)] + xs.name + ")"
		}
	case 13:
		if s := g.varOf(kDict); s != nil {
			return "(" + g.expr(s.t.key, 0) + " in " + s.name + ")"
		}
		if s := g.varOf(kStr); s != nil {
			return "(" + s.name + op() + g.expr(tStr, d) + ")"
		}
	case 14:
		if o := g.varOf(kOpt); o != nil {
			return "(" + o.name + []string{" is None)", " is not None)"}[r.intn(2)]
		}
		if o := g.varOf(kObj); o != nil {
			return "isinstance(" + o.name + ", " + g.variantOf(o.t.cls).name + ")"
		}
	case 15:
		if o := g.varOf(kObj); o != nil && o.t.cls.op && g.mult < 5 {
			g.cost += 50
			return "(" + o.name + " < " + g.leaf(o.t) + ")"
		}
	}
	return ""
}

func (g *programGen) strOp(d int) string {
	r := g.r
	switch r.intn(11) {
	case 0, 1:
		e := "(" + g.expr(tStr, d) + " + " + g.expr(tStr, d) + ")"
		g.grew = true
		return e
	case 2:
		if g.has(Exceptions) {
			return g.leaf(tStr) + "[" + fmt.Sprint(r.intn(4)-1) + "]"
		}
	case 3:
		return g.leaf(tStr) + "[" + fmt.Sprint(r.intn(3)) + ":" + fmt.Sprint(r.intn(6)) + "]"
	case 4:
		return "str(" + g.expr(tInt, d) + ")"
	case 5, 6:
		spec := []string{"", ":5", ":>4", ":x", "!r:.30"}[r.intn(5)]
		return "f'" + []string{"", "a", "{{"}[r.intn(3)] + "{" + g.leaf(tInt) + spec + "}-{" + g.leaf(tFloat) + ":.3f}'"
	case 7:
		return g.leaf(tStr) + []string{".upper()", ".lower()", ".strip()", ".replace('l', 'L')", ".title()"}[r.intn(5)]
	case 8:
		if xs := g.varOf(kList); xs != nil && xs.t.elem.k == kStr {
			g.grew = true
			return "'" + []string{"", ",", " "}[r.intn(3)] + "'.join(" + xs.name + ")"
		}
	case 9:
		return "chr(97 + " + g.small(26) + ")"
	case 10:
		g.grew = true
		return "(" + g.leaf(tStr) + " * " + fmt.Sprint(r.intn(3)) + ")"
	}
	return ""
}

func (g *programGen) listOp(t *typ, d int) string {
	r := g.r
	switch r.intn(9) {
	case 0, 1:
		var parts []string
		for range r.intn(4) {
			parts = append(parts, g.wrapped(t.elem, g.item(t.elem)))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case 2:
		if xs := g.anyOf(t); xs != "" {
			return xs + "[" + []string{":", "1:", ":-1", "::2", "::-1", "1:3"}[r.intn(6)] + "]"
		}
	case 3:
		e := "(" + g.expr(t, d) + " + " + g.expr(t, d) + ")"
		g.grew = true
		return e
	case 4, 5:
		if !g.has(Comprehensions) {
			return ""
		}
		v := g.fresh("i")
		src := fmt.Sprintf("range(%d)", r.intn(7))
		vt := tInt
		if xs := g.varOf(kList); xs != nil && r.chance(60) {
			src, vt = xs.name, xs.t.elem
		}
		g.vars = append(g.vars, binding{v, vt, true})
		mult := g.mult
		g.mult *= 12
		g.loops++ // no recursion there
		grew := g.grew
		g.grew = false
		e := "[" + g.wrapped(t.elem, g.expr(t.elem, min(d, 1))) + " for " + v + " in " + src
		if r.chance(40) {
			e += " if " + g.expr(tBool, 1)
		}
		g.grew = grew
		g.loops--
		g.mult = mult
		g.vars = g.vars[:len(g.vars)-1]
		return e + "]"
	case 6:
		return "[" + g.wrapped(t.elem, g.expr(t.elem, 0)) + "] * " + g.small(6)
	case 7:
		if xs := g.anyOf(t); xs != "" && t.elem.k <= kStr {
			return "sorted(" + xs + ")"
		}
	case 8:
		if t.elem.k == kInt {
			return "list(range(" + g.small(8) + "))"
		}
	}
	return ""
}

func (g *programGen) dictOp(t *typ, d int) string {
	r := g.r
	if t.k == kDict && g.has(Comprehensions) && r.chance(40) && t.key.k == kInt {
		v := g.fresh("i")
		g.vars = append(g.vars, binding{v, tInt, true})
		grew := g.grew
		g.grew = false
		e := "{" + v + ": " + g.wrapped(t.elem, g.expr(t.elem, min(d, 1))) + fmt.Sprintf(" for %s in range(%d)}", v, r.intn(6))
		g.grew = grew
		g.vars = g.vars[:len(g.vars)-1]
		return e
	}
	if t.k == kDict && r.chance(50) {
		var parts []string
		for range r.intn(3) {
			parts = append(parts, g.wrapped(t.key, g.expr(t.key, 1))+": "+g.wrapped(t.elem, g.expr(t.elem, 1)))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return ""
}

func (g *programGen) objOp(t *typ, d int) string {
	r := g.r
	if t.cls.op && t.cls != g.self && r.chance(20) && g.mult < 5 {
		if o := g.anyOf(t); o != "" {
			g.cost += 100 * g.mult
			return "(" + o + " + " + g.leaf(t) + ")"
		}
	}
	cls := g.variantOf(t.cls)
	var parts []string
	g.inExpr++
	for _, f := range cls.fields {
		parts = append(parts, g.wrapped(f.t, g.expr(f.t, min(d, 1))))
	}
	g.inExpr--
	return cls.name + "(" + strings.Join(parts, ", ") + ")"
}

// The code of the module.

func (g *programGen) main() {
	r := g.r
	// Each function on some argument tuples, at a call site of its own.
	for _, f := range g.funcs {
		if f.generator {
			g.guarded(func() { g.line("emit(list(%s))", g.constantCall(f)) })
			continue
		}
		plain := true
		for _, p := range f.params {
			plain = plain && !p.kwo
		}
		switch {
		case plain && r.chance(60):
			g.tuples(f)
		case g.has(Limits) && r.chance(50):
			call := g.constantCall(f)
			args := strings.TrimSuffix(strings.TrimPrefix(call, f.name+"("), ")")
			for _, n := range []int{1, 2, 3, 5, 8, 14} {
				g.line("limited(%d, %s, %s)", n+r.intn(3), f.name, args)
			}
		default:
			for range 3 {
				g.guarded(func() { g.line("emit(%s)", g.constantCall(f)) })
			}
		}
		if len(g.leaves) != 0 && r.chance(30) {
			g.line("swap()")
		}
		if g.has(Rebinding) && len(g.globals) != 0 && r.chance(30) {
			v := g.globals[r.intn(len(g.globals))]
			t := v.t
			if t.k <= kFloat && r.chance(50) {
				t = []*typ{tInt, tFloat, tBool}[r.intn(3)]
			}
			g.line("%s = %s", v.name, g.constant(t))
		}
		if g.has(Rebinding) && len(g.classes) != 0 && r.chance(25) {
			c := g.classes[r.intn(len(g.classes))]
			if len(c.methods) != 0 {
				m := c.methods[r.intn(len(c.methods))]
				g.line("%s.%s = replaced(%s.%s)", c.name, m.name, c.name, m.name)
			}
		}
	}
	if g.has(ModuleLoops) && g.has(Views) {
		g.viewHelpers()
		for range 2 + r.intn(4) {
			g.viewLoop()
		}
	}
	if g.has(ModuleLoops) && g.has(Tools) {
		g.toolHelpers()
		for range 3 + r.intn(6) {
			g.toolLoop()
		}
	}
	if g.has(ModuleLoops) {
		n := 1 + r.intn(3)
		if g.has(HardLoops) {
			n += 3
		}
		for i := range n {
			g.cost = 0
			g.vars = nil
			body := func() {
				for range 1 + r.intn(3) {
					g.newVar()
				}
				if (!g.has(HardLoops) || !g.loopCase(0)) && (!g.has(Idioms) || !g.idiom(0)) {
					g.loop(0)
				}
				g.block(r.intn(3), 0)
				for _, v := range g.vars {
					g.line("emit(%s)", v.name)
				}
			}
			if i < n-1 || r.chance(70) {
				g.guarded(body)
			} else {
				body() // an exception ends the program
			}
			g.vars = nil
		}
	}
	if g.has(Closures) && g.has(Comprehensions) && g.has(Idioms) {
		g.hiddenHelpers()
		for range 2 + r.intn(4) {
			g.hiddenCell()
		}
	}
	for _, v := range g.globals {
		g.line("emit(%s)", v.name)
	}
}

func (g *programGen) guarded(body func()) {
	g.line("try:")
	g.ind++
	body()
	g.ind--
	g.line("except Exception as e:")
	g.ind++
	g.line("oops(e)")
	g.ind--
}

// constantCall is a call of f with constants.
func (g *programGen) constantCall(f *function) string {
	var args []string
	for i, a := range g.constants(f) {
		if f.params[i].kwo {
			a = f.params[i].name + "=" + a
		}
		args = append(args, a)
	}
	return f.name + "(" + strings.Join(args, ", ") + ")"
}

func (g *programGen) constants(f *function) []string {
	var args []string
	for i, p := range f.params {
		t := p.t
		switch {
		case f.recursive && i == 0:
			args = append(args, fmt.Sprintf("%d", g.r.intn(f.depth+1)))
			continue
		case g.has(WrongTypes) && g.r.chance(10):
			t = g.wrongType(t)
		}
		args = append(args, g.constant(t))
	}
	return args
}

func (g *programGen) tuples(f *function) {
	n := 2 + bits.Len(uint(g.r.intn(64)))
	var names []string
	for range f.params {
		names = append(names, g.fresh("x"))
	}
	g.line("for %s in [", strings.Join(names, ", ")+",")
	g.ind++
	for range n {
		g.line("(%s,),", strings.Join(g.constants(f), ", "))
	}
	g.ind--
	g.line("]:")
	g.ind++
	g.guarded(func() { g.line("emit(%s(%s))", f.name, strings.Join(names, ", ")) })
	for i, p := range f.params {
		if p.t.k >= kList && p.t.k != kTuple {
			g.line("emit(%s)", names[i])
		}
	}
	g.ind--
}
