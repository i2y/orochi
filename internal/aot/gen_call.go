package aot

import (
	"fmt"
	"strings"

	"github.com/i2y/orochi/internal/bytecode"
)

// emitKwNames writes the LoadConst of the names of a CallKw, which reads them
// only where the call goes on in the interpreter or makes a dict of them.
func emitKwNames(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	if !fg.framed() {
		return fmt.Errorf("the names of keyword arguments in code without a frame")
	}
	fg.assign(int(in.A), KindTuple, fmt.Sprintf("aotrt.Const(f, %d)", in.B))
	return nil
}

// callArgs writes what the arguments of the call at pc of callee need, and
// returns the Go expressions of the parameters. The callee is in the variable
// callee, and nothing of the call has happened: a default of another type than
// the parameter's (StopDefault) stops before the call.
func (fg *funcGen) callArgs(pc int, in bytecode.Instr, call *Call, callee *Function) ([]string, error) {
	first := int(in.B) + 2
	sources := call.Params
	if sources == nil {
		if len(call.Args) != len(callee.Params) {
			return nil, fmt.Errorf("%d arguments for %d parameters", len(call.Args), len(callee.Params))
		}
		sources = make([]ArgSource, len(call.Args))
		for i := range sources {
			sources[i].Arg = i
		}
	}
	if len(sources) != len(callee.Params) {
		return nil, fmt.Errorf("%d values for %d parameters", len(sources), len(callee.Params))
	}
	exprs := make([]string, len(sources))
	for i, s := range sources {
		p := callee.Params[i]
		switch s.Kind {
		case SourceArg:
			switch t := fg.slot(pc, first+s.Arg).Type; {
			case !passes(t, p):
				return nil, fmt.Errorf("argument %d is %s for a parameter %s", s.Arg, t, p)
			case p.Kind.IsAny():
				exprs[i] = fg.box(pc, first+s.Arg)
			default:
				exprs[i] = fg.data(pc, first+s.Arg)
			}
		case SourceDefault, SourceKwDefault:
			get := fmt.Sprintf("aotrt.Default(callee, %d)", i)
			if s.Kind == SourceKwDefault {
				get = fmt.Sprintf("aotrt.KwDefault(ts, callee, %d)", i)
			}
			if p.Kind.IsAny() {
				x := fg.temp("aotrt.Value")
				fg.line("%s = %s", x, get)
				fg.stopIf(StopDefault, x+".IsNULL()", pc)
				exprs[i] = x
			} else {
				// A NULL is of no kind.
				exprs[i] = fg.unbox(StopDefault, pc, p, get)
			}
		case SourceRest:
			items := make([]string, len(s.Rest))
			for j, arg := range s.Rest {
				items[j] = fg.box(pc, first+arg)
			}
			exprs[i] = "aotrt.BuildTuple(" + strings.Join(items, ", ") + ")"
		case SourceKwRest:
			items := []string{"ts"}
			npos := len(call.Args) - call.Keywords
			for _, arg := range s.Rest {
				names := fg.regVar(first+len(call.Args), KindTuple)
				items = append(items, fmt.Sprintf("aotrt.TupleAt(%s, %d)", names, arg-npos), fg.box(pc, first+arg))
			}
			exprs[i] = "aotrt.KwDict(" + strings.Join(items, ", ") + ")"
		}
	}
	return exprs, nil
}
