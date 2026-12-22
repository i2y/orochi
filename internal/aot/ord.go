package aot

import (
	"strings"

	"github.com/i2y/orochi/internal/bytecode"
)

// ord(c) of a str. This file is also the example of an operation that is
// added in a file of its own (gen.go): the line of ordRules in rules.go, the
// name in Builtins (ops.go), and the function aotrt.Ord with the builtin's
// number are all that it needs elsewhere.
//
// What the interpreter does (the Call of a builtin of one argument,
// builtin_ord): of a str of one character, its code point, an int; of a str of
// another length, TypeError. It runs no Python code for an exact str, and
// nothing has happened when it raises. So the compiled code computes the
// first case, and stops before the Call in the second, which the interpreter
// then runs. A bytes and a bytearray are not compiled: the rule refuses all
// but a str.

var ordRules = []rule{{ops(bytecode.OpCall), inferOrd, emitOrd}}

func inferOrd(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if callee := st.typ(in.B); callee.Kind != KindBuiltin || callee.Name != "ord" {
		// No refusal: the rules after this one look at the call.
		return opInfo{}, false
	}
	_, args, ok := st.call(in)
	if !ok {
		return opInfo{}, false
	}
	if len(args) != 1 || args[0].Kind != KindStr {
		return st.refuse(ReasonBuiltinCall, "%s: only ord of a str is accepted", callText("ord", args))
	}
	call := &Call{Kind: CallBuiltin, Name: "ord", Args: args, Result: TypeInt}
	return callInfo(in, call, append(styleStops(callO), StopBuiltinError)), true
}

func emitOrd(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	c := int(in.B) + 2 // the register of the argument
	fg.builtinCall(pc, in, "Ord", callO, func() {
		x := fg.temp("int64")
		fg.line("%s, %s = aotrt.Ord(%s)", x, fg.scratch("ok"), fg.data(pc, c))
		fg.stopIf(StopBuiltinError, "!ok", pc)
		fg.assign(int(in.A), KindInt, x)
	})
	return nil
}

// callText is the call of the function name with arguments of the types
// args, for a message.
func callText(name string, args []Type) string {
	parts := make([]string, len(args))
	for i, t := range args {
		parts[i] = t.String()
	}
	return name + "(" + strings.Join(parts, ", ") + ")"
}
