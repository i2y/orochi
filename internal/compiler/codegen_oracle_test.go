package compiler

import (
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/cpytest"
)

// oracleCompare compiles src with orochi and with CPython and fails the
// test on any difference that diffOracle reports.
func oracleCompare(t *testing.T, src string) {
	t.Helper()
	or, mod := oracleOne(t, src, "exec")
	if or.Error != nil {
		t.Fatalf("CPython rejects: %+v", or.Error)
	}
	co, ex := Compile(mod, "<test>", "exec", nil, 0, []byte(src), nil)
	if ex != nil {
		t.Fatalf("compile error: %s: %s", ex.Type, ex.Msg)
	}
	if err := bytecode.Validate(co); err != nil {
		t.Fatal(err)
	}
	diffs := diffOracle("<module>", or.Codes[0], orochiOracleCode(co))
	if len(diffs) != 0 && oracleMatches315(t, src) {
		return
	}
	for _, d := range diffs {
		t.Log(d)
	}
	if len(diffs) != 0 {
		t.Errorf("%d oracle differences", len(diffs))
	}
}

// oracleMatches315 reports whether orochi compiles src exactly as the
// configured CPython 3.15 reference does. While the tree is ported to
// 3.15, code that 3.15 compiles differently on purpose, such as the
// qualnames of annotation scopes, differs from the 3.14 oracle's; a check
// accepts it when it matches the reference instead, and logs how it
// differs from the reference's otherwise.
func oracleMatches315(t *testing.T, src string) bool {
	t.Helper()
	if _, ok := cpytest.Lookup315(); !ok {
		return false
	}
	or, mod := oracleOneWith(t, src, "exec", cpytest.Command315)
	if or.Error != nil {
		t.Logf("CPython 3.15 rejects: %+v", or.Error)
		return false
	}
	co, ex := Compile(mod, "<test>", "exec", nil, 0, []byte(src), nil)
	if ex != nil {
		t.Logf("compile error with the tree of CPython 3.15: %s: %s", ex.Type, ex.Msg)
		return false
	}
	diffs := diffOracle("<module>", or.Codes[0], orochiOracleCode(co))
	for _, d := range diffs {
		t.Logf("against CPython 3.15: %s", d)
	}
	return len(diffs) == 0
}

// TestAddopNameOracle checks that the names of ADDOP_NAME instructions are
// mangled as codegen_addop_name mangles them: attributes loaded, stored and
// deleted, methods, super attributes and the names of imports, but not
// names ending in two underscores, dotted names or the attributes of
// codegen_import_as.
func TestAddopNameOracle(t *testing.T) {
	cases := map[string]string{
		"load":       "class R:\n    __x = 1\n    def m(self):\n        return self.__x\n",
		"store-del":  "class R:\n    def m(self, o):\n        o.__x = 1\n        o.__y += 2\n        del o.__x\n",
		"method":     "class R:\n    def m(self, o):\n        return o.__w.__v()\n",
		"super":      "class R:\n    def m(self):\n        return super().__x, super().__m(), super(R, self).__q\n",
		"import":     "class R:\n    import __imp\n    import __a.__b\n    import __c.__d as __e\n",
		"from":       "class R:\n    from __m import __n, __o as __p\n    from . import __r\n    from .__s import __t__\n",
		"dunder":     "class R:\n    def m(self, o):\n        o.__z__ = 3\n        return o.__len__()\n",
		"underscore": "class _:\n    def m(self):\n        return self.__x\nclass _K__:\n    def m(self):\n        return self.__x.__y\n",
		"nested":     "def f():\n    class In:\n        def m(self):\n            return self.__x\n    return In\n",
		"generic":    "class T[__U]:\n    def m(self, o: __U):\n        return self.__x, o.__y\n",
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) { oracleCompare(t, src) })
	}
}
