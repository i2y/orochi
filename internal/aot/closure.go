package aot

import (
	"bytes"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// This file writes the closures of the generated code: the names that
// frameless code depends on (aotrt/closure.go), which the code that enters it
// checks. Each name is a package variable, aotG_<n>, and each function that
// enters frameless code has a list of names, aotK_<id>.

// globalVar is a name that frameless code depends on.
type globalVar struct {
	index int
	of    *globalVar // the module or class whose attribute it is, the function whose default it is, or nil
}

func (v *globalVar) name() string { return "aotG_" + strconv.Itoa(v.index) }

// value returns the Go of what v holds, for code whose closure has v.
func (v *globalVar) value() string { return "aotrt.GlobalValue(ts, &" + v.name() + ")" }

// global returns the variable of the aotrt.Global that has the given fields,
// and Of when of is not nil.
func (g *generator) global(of *globalVar, fields ...string) *globalVar {
	if of != nil {
		fields = append(slices.Clone(fields), "Of: &"+of.name())
	}
	key := strings.Join(fields, ", ")
	v := g.globals[key]
	if v == nil {
		v = &globalVar{index: len(g.globals), of: of}
		g.globals[key] = v
		fmt.Fprintf(&g.names, "\t%s = aotrt.Global{%s}\n", v.name(), key)
	}
	return v
}

// staticVar returns the variable of the name that s says in the function gf.
func (g *generator) staticVar(gf *genFunc, s static) (*globalVar, error) {
	if s.konst > 0 {
		return g.constantVar(gf, s.konst-1), nil
	}
	x := s.global
	name, path := "Name: "+strconv.Quote(x.Name), "Path: "+strconv.Quote(gf.mod.Path)
	var of *globalVar
	if s.attr != "" {
		var err error
		if of, err = g.staticVar(gf, static{global: x}); err != nil {
			return nil, err
		}
		name, path = "Name: "+strconv.Quote(s.attr), ""
	}
	global := func(kind string, more ...string) (*globalVar, error) {
		fields := []string{"Kind: aotrt." + kind}
		if path != "" {
			fields = append(fields, path)
		}
		return g.global(of, append(append(fields, name), more...)...), nil
	}
	switch fn := s.fn(); {
	case s.attr != "" && x.Kind == GlobalMath:
		if mathFuncs[s.attr] == nil {
			return nil, fmt.Errorf("the attribute math.%s", s.attr)
		}
		return global("GlobalMath", "Math: "+mathConst(s.attr))
	case s.attr != "" || x.Kind == GlobalFunc:
		callee := g.byFunc[fn]
		if callee == nil {
			return nil, fmt.Errorf("%s is not a function of the program", strings.TrimSuffix(x.Name+"."+s.attr, "."))
		}
		return global("GlobalFunc", "Func: &"+callee.funcVar())
	case x.Kind == GlobalMath || x.Kind == GlobalModule:
		return global("GlobalModule")
	case x.Kind == GlobalClass:
		return global("GlobalClass")
	case x.Kind == GlobalBuiltin:
		return global("GlobalBuiltin", "Builtin: "+builtinConst(x.Name))
	}
	return nil, fmt.Errorf("the global %s of kind %s", x.Name, x.Kind)
}

// builtinConst is the aotrt constant of the builtin name.
func builtinConst(name string) string {
	return "aotrt.Builtin" + strings.ToUpper(name[:1]) + name[1:]
}

// constantVar returns the variable of the constant i of the code of gf.
func (g *generator) constantVar(gf *genFunc, i int) *globalVar {
	return g.global(nil, "Kind: aotrt.GlobalConst", "Func: &"+gf.funcVar(), "Index: "+strconv.Itoa(i))
}

// need adds v to the names that the code of gf depends on.
func (gf *genFunc) need(v *globalVar) *globalVar {
	if !slices.Contains(gf.needs, v) {
		gf.needs = append(gf.needs, v)
	}
	return v
}

// closure returns the names of the closure of gf: those that its code depends
// on, and the ones of the frameless functions that it calls. A name stands
// after the module or class that has it, and the names of a file after a
// function of that file.
func (g *generator) closure(gf *genFunc) []*globalVar {
	var list []*globalVar
	seen := map[*globalVar]bool{}
	var add func(v *globalVar)
	add = func(v *globalVar) {
		if seen[v] {
			return
		}
		if v.of != nil {
			add(v.of)
		}
		seen[v] = true
		list = append(list, v)
	}
	visited := map[*genFunc]bool{}
	var visit func(gf *genFunc)
	visit = func(gf *genFunc) {
		if visited[gf] {
			return
		}
		visited[gf] = true
		for _, v := range gf.needs {
			add(v)
		}
		for _, callee := range gf.calls {
			visit(callee)
		}
	}
	visit(gf)
	return list
}

// asksObjects reports whether the code of gf, or of a frameless function that it
// calls by name, asks objects for functions. A check of a closure makes these
// ready (aotrt/attr.go).
func (g *generator) asksObjects(gf *genFunc) bool {
	seen := map[*genFunc]bool{}
	var asks func(gf *genFunc) bool
	asks = func(gf *genFunc) bool {
		if seen[gf] {
			return false
		}
		seen[gf] = true
		return gf.asks || slices.ContainsFunc(gf.calls, asks)
	}
	return asks(gf)
}

// addClosure declares and registers the closure of gf, and reports whether it
// needs one. All the functions are generated.
func (g *generator) addClosure(gf *genFunc) bool {
	list := g.closure(gf)
	if len(list) == 0 && !g.asksObjects(gf) {
		return false
	}
	gf.checked = true
	names := make([]string, len(list))
	for i, v := range list {
		names[i] = "&" + v.name()
	}
	fmt.Fprintf(&g.closures, "\t%s = aotrt.Closure{Path: %s, Globals: []*aotrt.Global{%s}}\n", gf.closure(), strconv.Quote(gf.mod.Path), strings.Join(names, ", "))
	fmt.Fprintf(&g.inits, "\taotrt.RegisterClosure(&%s)\n", gf.closure())
	return true
}

// writeClosures writes the variables of the names and of the closures.
func (g *generator) writeClosures(b *bytes.Buffer) {
	if g.closures.Len() == 0 {
		return
	}
	b.WriteString("// The names that frameless code depends on, and for each function that enters\n// such code the names that it needs.\nvar (\n")
	b.Write(g.names.Bytes())
	b.WriteString("\n")
	b.Write(g.closures.Bytes())
	b.WriteString(")\n\n")
}
