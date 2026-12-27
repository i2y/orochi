package aot

import (
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

// TestGetterCalls checks which loads of a property are calls of its getter.
func TestGetterCalls(t *testing.T) {
	const class = "class C:\n    def __init__(self, v: int):\n        self.v = v\n"
	const f = "def f(c: C) -> int:\n    return c.p\n"
	for _, tt := range []struct {
		name, src string
		calls     int // the functions that the load can call
	}{
		{"property", class + "    @property\n    def p(self) -> int:\n        return self.v\n" + f, 1},
		{"override", class + "    @property\n    def p(self) -> int:\n        return self.v\nclass D(C):\n    @property\n    def p(self) -> int:\n        return 1\n" + f, 2},
		{"attribute-in-a-subclass", class + "    @property\n    def p(self) -> int:\n        return self.v\nclass D(C):\n    p = 3\n" + f, 0},
		{"method-in-a-subclass", class + "    @property\n    def p(self) -> int:\n        return self.v\nclass D(C):\n    def p(self) -> int:\n        return 1\n" + f, 0},
		{"another-decorator", "from functools import cached_property\n" + class + "    @cached_property\n    def p(self) -> int:\n        return self.v\n" + f, 0},
		{"generator", class + "    @property\n    def p(self):\n        yield self.v\n" + f, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			if fn := mustPick(t, tt.src).Verdict("f").Func; fn != nil {
				for pc, ti := range fn.Instrs {
					if fn.Code.Instrs[pc].Op == bytecode.OpLoadAttr && ti.Call != nil {
						calls += len(ti.Call.Callees())
					}
				}
			}
			if calls != tt.calls {
				t.Errorf("%d functions, want %d", calls, tt.calls)
			}
		})
	}
}
