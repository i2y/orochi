package compiler

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/cpytest"
)

func parseWithCPython(t testing.TB, src, mode string) ast.ModTy {
	t.Helper()
	req := map[string]any{"source": hex.EncodeToString([]byte(src)), "filename": "<test>", "mode": mode}
	in, _ := json.Marshal(req)
	cmd := cpytest.Command(t, "-c", cpytest.ASTJSON)
	cmd.Stdin = bytes.NewReader(append(in, '\n'))
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var r struct {
		Tree  json.RawMessage `json:"tree"`
		Error any             `json:"error"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(out), &r); err != nil {
		t.Fatalf("%v: %q", err, out)
	}
	if r.Error != nil {
		t.Fatalf("CPython rejected source: %v", r.Error)
	}
	n, err := ast.FromJSON(r.Tree)
	if err != nil {
		t.Fatal(err)
	}
	return n.(ast.ModTy)
}

func TestSmokeCompile(t *testing.T) {
	for _, src := range []string{
		"x = 1\n",
		"x = 1\ny = x + 2\n",
		"def f(a, b=2, *args, c=3, **kw):\n    return a + b\n",
		"class C:\n    x = 1\n    def m(self):\n        return self.x\n",
		"if x:\n    y = 1\nelse:\n    y = 2\n",
		"for x in [1, 2]:\n    y = x\n",
		"while x:\n    break\n",
		"try:\n    x\nexcept Exception as e:\n    y = e\n",
		"with open('x') as f:\n    pass\n",
		"g = (x for x in y)\n",
	} {
		mod := parseWithCPython(t, src, "exec")
		co, ex := Compile(mod, "<test>", "exec", nil, 0, []byte(src), nil)
		if ex != nil {
			t.Errorf("%q: %s: %s", src, ex.Type, ex.Msg)
			continue
		}
		if err := bytecode.Validate(co); err != nil {
			t.Errorf("%q: %v", src, err)
		}
		t.Logf("%q:\n%s", src, co.Disassemble())
	}
}

// TestTupleConstantsWithFloats checks that tuple constants which differ only
// in their float items stay distinct constants (constKey once keyed every
// float item by the outer constant).
func TestTupleConstantsWithFloats(t *testing.T) {
	mod := parseWithCPython(t, "x = {(0.0,): 1, (2.5,): 2, (0j,): 3, (2.5j,): 4}\n", "exec")
	co, ex := Compile(mod, "<test>", "exec", nil, 0, nil, nil)
	if ex != nil {
		t.Fatalf("%s: %s", ex.Type, ex.Msg)
	}
	var got []string
	for _, c := range co.Consts {
		if c.Kind == bytecode.ConstTuple && len(c.Items) == 1 {
			it := c.Items[0]
			switch it.Kind {
			case bytecode.ConstFloat:
				got = append(got, fmt.Sprintf("(%g,)", it.Float))
			case bytecode.ConstComplex:
				got = append(got, fmt.Sprintf("(%gj,)", it.Imag))
			}
		}
	}
	if want := "[(0,) (2.5,) (0j,) (2.5j,)]"; fmt.Sprint(got) != want {
		t.Errorf("tuple constants = %v, want %s", got, want)
	}
}
