//go:build darwin || linux

package orochi

import (
	"context"
	"testing"
)

// TestGetReferentsOfTwoInterpreters checks that the objects of one
// interpreter are not among those that gc.get_referents reaches in another,
// also when that one runs in a sandbox.
func TestGetReferentsOfTwoInterpreters(t *testing.T) {
	one := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, one)
	two := startTestInterpreter(t, func(o *Options) { o.Sandbox = &Sandbox{Read: []string{testLib(t)}} })
	defer closeTestInterpreter(t, two)
	const walk = `
import builtins, gc, pyexpat, sys
import xml.etree.ElementTree as E
def walk(*roots):
    todo, seen = list(roots), {}
    while todo:
        x = todo.pop()
        if id(x) not in seen:
            seen[id(x)] = x
            todo += gc.get_referents(x)
    return seen.values()
def found(name, *roots):
    return sum(type(x).__name__ == name for x in walk(pyexpat.ParserCreate(), E.XMLParser(), *roots))
`
	for _, test := range []struct {
		it          *testInterpreter
		class, that string
	}{{one, "OfOne", "OfTwo"}, {two, "OfTwo", "OfOne"}} {
		if err := test.it.Exec(context.Background(), walk+"class "+test.class+": pass\nkeep = ["+test.class+"()]\n"); err != nil {
			t.Fatal(tracebackOf(err))
		}
	}
	for _, test := range []struct {
		it          *testInterpreter
		class, that string
	}{{one, "OfOne", "OfTwo"}, {two, "OfTwo", "OfOne"}} {
		expr := "str((len(gc.get_referents(pyexpat.ParserCreate())) < 30, len(gc.get_referents(E.XMLParser())) < 30, " +
			"found('" + test.that + "'), found('" + test.that + "', sys, builtins, keep), found('" + test.class + "', keep)))"
		if got := evalString(t, test.it, expr); got != "(True, True, 0, 0, 1)" {
			t.Errorf("%s: %s = %s", test.class, expr, got)
		}
	}
}
