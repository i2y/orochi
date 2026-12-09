package symtable_test

import "testing"

func TestSmokeDifferential(t *testing.T) {
	cases := []oracleCase{
		{Name: "simple", Source: "x=1\ndef f(a):\n  return a+x\n"},
		{Name: "lambda", Source: "x=lambda a=1,*b,**c: a\n"},
		{Name: "listcomp", Source: "x=[i+j for i in z for j in q if i]\n"},
		{Name: "genexpr", Source: "x=(i for i in z)\n"},
		{Name: "class", Source: "class A(B, metaclass=M):\n  x=1\n  def f(self):\n    return x\n"},
		{Name: "super", Source: "class A:\n  def f(self):\n    return super().f()\n"},
		{Name: "closure", Source: "def f():\n  x=1\n  def g():\n    return x\n  return g\n"},
		{Name: "nonlocal", Source: "def f():\n  x=1\n  def g():\n    nonlocal x\n    x=2\n"},
		{Name: "global", Source: "def f():\n  global x\n  x=2\n"},
		{Name: "ann", Source: "x: int = 1\ndef f(a: A) -> R: pass\n"},
		{Name: "typeparams", Source: "def f[T: int, *Ts, **P](x: T) -> T: pass\nclass C[T]: pass\ntype X[T] = list[T]\n"},
		{Name: "walrus", Source: "x=[(y:=i) for i in range(3)]\n"},
		{Name: "match", Source: "match x:\n  case [a, *b] if a:\n    y=a\n"},
		{Name: "future", Source: "from __future__ import annotations\ndef f(x: y) -> z: pass\n"},
		{Name: "errglobal", Source: "def f():\n  x=1\n  global x\n"},
		{Name: "errnonlocal", Source: "def f():\n  nonlocal x\n"},
		{Name: "classfreeorder", Source: "def outer():\n  DSTDIFF = DSTOFFSET = 1\n  class C:\n    def utcoffset(self): return DSTOFFSET\n    def dst(self): return DSTDIFF\n    def tzname(self): return 'x'\n"},
		{Name: "errcomp", Source: "class A:\n  x=[(y:=i) for i in range(3)]\n"},
	}
	var failures int
	runOracle(t, "symtable-smoke.jsonl", cases, func(i int, r *oracleReply) {
		c := cases[i]
		if r.ParseError != nil {
			t.Errorf("%s: unexpected parse error %+v", c.Name, r.ParseError)
			return
		}
		_, diff := buildAndCompare(t, c, r)
		if diff != "" {
			failures++
			t.Errorf("%s:\n%s", c.Name, diff)
		}
	})
	t.Logf("%d cases, %d mismatches", len(cases), failures)
}
