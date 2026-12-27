package aot

import (
	"fmt"
	"slices"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file has the rule of the attribute that a property of a class of the
// program computes: a call of its getter, whose function is compiled. The object
// is asked which function that is (vm.AOTMemberGetter).

var getterRules = []rule{
	{ops(bytecode.OpLoadAttr), inferGetter, emitGetter},
}

// getter returns the getters that the attribute name of the instances of c and of
// the classes that derive from it has, or nil where it is anything else than a
// property in one of them.
func (t *classTable) getter(c *class, name string) *boundMethod {
	defs := c.methods(name)
	if len(defs) == 0 || len(defs) > maxOverrides || slices.ContainsFunc(c.family, func(k *class) bool {
		x := k.attrs[name]
		return x != nil && (x.property || x.value.Kind != KindNever)
	}) {
		return nil
	}
	m := &boundMethod{class: c, name: name}
	for _, d := range defs {
		list := d.decorators()
		if len(list) != 1 || d.cand == nil || d.cand.code.Flags&(coGenerator|coIterableCoroutine|coCoroutine|coAsyncGenerator) != 0 {
			return nil
		}
		owner := c.owner(d)
		if x, ok := owner.scope.symbol(list[0]); !ok || x.name != "builtins.property" {
			return nil
		}
		m.refs = append(m.refs, owner.ref(d))
	}
	return m
}

func inferGetter(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	c, object, done := st.object(in.B)
	if c == nil || done {
		return opInfo{}, false // the next rule
	}
	m := c.table.getter(c, st.name(in.C))
	if m == nil {
		return opInfo{}, false
	}
	self := st.typ(in.B)
	if self.Kind == KindOptional {
		self = *self.Elem
	}
	info, ok := st.callFuncs(in, &Call{Kind: CallMethod}, m, []Type{self}, nil, StopMethod, StopCallee)
	if !ok {
		return opInfo{}, false
	}
	if in.A != in.B {
		info.NextIs = append(info.NextIs, object.NextIs...)
	}
	info.Data = m
	return info, true
}

// emitGetter writes the call of a getter: the question for it and the call, as
// those of a method.
func emitGetter(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	m := info.Data.(*boundMethod)
	choice := methodChoice{fns: fg.g.callFuncs(m), regs: []int{int(in.B)}}
	v, k := fg.member(pc, int(in.B), fmt.Sprintf("{Kind: aotrt.MemberGetter, Name: %q, Funcs: %s}", m.name, funcList(choice.fns)))
	fg.gf.asks = true
	fg.choose(pc, v, k, &choice)
	return fg.callChoice(pc, in, fg.fn.Instrs[pc].Call, choice)
}
