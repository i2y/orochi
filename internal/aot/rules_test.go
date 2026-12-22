package aot

import (
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

// TestRules checks the table of the rules: each accepted operation has a
// rule, each rule an emitter (but the one of LoadAttr, which only says why
// it is not compiled), and an operation that no rule compiles is refused
// with a reason.
func TestRules(t *testing.T) {
	for i, rules := range rulesOf {
		op := bytecode.Op(i)
		if acceptedOp[op] && len(rules) == 0 {
			t.Errorf("no rule for the accepted operation %s", op)
		}
		if !acceptedOp[op] && len(rules) > 0 && op != bytecode.OpLoadAttr {
			t.Errorf("a rule for %s, which is not in AcceptedOps", op)
		}
		for _, r := range rules {
			if r.infer == nil || r.emit == nil && op != bytecode.OpLoadAttr {
				t.Errorf("a rule for %s without its half", op)
			}
		}
	}
}
