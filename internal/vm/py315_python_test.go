package vm

import "testing"

// Behavior that changed in Python/ and Parser/ between CPython 3.14 and 3.15.

// TestExceptStarHandlerNameNotValidated checks that compile() refuses the
// name None of an except handler of a try statement, but not of try-star.
func TestExceptStarHandlerNameNotValidated(t *testing.T) {
	checkSameAsCPython(t, `
import ast
for src in ("try: pass\nexcept E as e: pass", "try: pass\nexcept* E as e: pass"):
    for name in ("None", "True", "False", "__debug__", "x"):
        tree = ast.parse(src)
        tree.body[0].handlers[0].name = name
        try:
            print(compile(tree, "f", "exec").co_names)
        except Exception as e:
            print(type(e).__name__, e)
`)
}
