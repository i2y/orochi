package compiler

import "testing"

// TestControlFlowCompiles covers the register-valid exceptional and async
// shapes whose execution semantics do not always have identical co_lines
// metadata yet. Compile performs Validate on every nested code object.
func TestControlFlowCompiles(t *testing.T) {
	cases := []string{
		"def f():\n    try:\n        return 1\n    finally:\n        x = 2\n",
		"def f():\n    for x in y:\n        try:\n            break\n        finally:\n            z = 1\n",
		"def f():\n    try:\n        x\n    except Exception as e:\n        return e\n",
		"def f():\n    try:\n        x\n    except* Exception as e:\n        y = e\n",
		"def f():\n    with a as x, b as y:\n        return x\n",
		"async def f():\n    async with a as x:\n        return x\n",
		"async def f():\n    async for x in y:\n        break\n",
		"async def f():\n    return [x async for x in y]\n",
		"async def f():\n    return (x async for x in y)\n",
		"def f():\n    yield 1\n    x = yield from y\n",
		"async def f():\n    yield 1\n",
		"match x:\n    case 1:\n        y = 1\n    case _:\n        y = 2\n",
		"match x:\n    case [a, *b]:\n        y = a\n",
		"match x:\n    case {'a': a}:\n        y = a\n",
		"match x:\n    case C(x=a, y=2) if a:\n        y = a\n",
	}
	for _, src := range cases {
		_, mod := oracleOne(t, src, "exec")
		if _, ex := Compile(mod, "<test>", "exec", nil, 0, []byte(src), nil); ex != nil {
			t.Errorf("%q: %s: %s", src, ex.Type, ex.Msg)
		}
	}
}
