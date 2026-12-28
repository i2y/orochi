package randgen

import (
	"fmt"
	"strings"
)

// wideInts writes arithmetic whose ints leave the int64s: before a remainder or
// a mask, as in hashes and random numbers, and in loops in which they grow.
func (g *programGen) wideInts() bool {
	r := g.r
	n := 2 + r.intn(3)
	names := make([]string, n)
	starts := []string{"0", "1", "-1", "255", "2463534242", "4611686018427387904", "9223372036854775807", "-9223372036854775808",
		"0xcbf29ce484222325", "0xFFFFFFFFFFFFFFFF", "1 << 64", "-(3 ** 50)"}
	for i := range names {
		names[i] = g.fresh("w")
		e := starts[r.intn(len(starts))]
		if r.chance(40) {
			e = g.value(tInt, 1)
		} else if r.chance(3) {
			e = []string{"1.5", "True"}[r.intn(2)]
		}
		g.line("%s = %s", names[i], e)
	}
	name := func() string { return names[r.intn(n)] }
	constants := []string{"3", "31", "255", "-7", "0x100000001b3", "6364136223846793005", "0x9E3779B97F4A7C15", "0xBF58476D1CE4E5B9"}
	var term func(d int) string
	term = func(d int) string {
		if d == 0 || r.chance(25) {
			if r.chance(30) {
				return constants[r.intn(len(constants))]
			}
			return name()
		}
		switch r.intn(8) {
		case 0:
			return fmt.Sprintf("(%s >> %d)", term(d-1), r.intn(66))
		case 1:
			return fmt.Sprintf("(%s << %d)", term(d-1), r.intn(66))
		}
		return fmt.Sprintf("(%s %s %s)", term(d-1), []string{"+", "-", "*", "*", "^", "|", "&"}[r.intn(7)], term(d-1))
	}
	ends := []string{"& 0xFFFFFFFF", "& 0x7FFFFFFFFFFFFFFF", "& 0xFFFFFFFFFFFFFFFF", "& 0xFFFFFFFFFFFFFFFF", "& 0xFFFF", "& 0x1FFFFFFFFFFFFFFFFF",
		"% 2305843009213693951", "% 1000000007", "% 9223372036854775783", "% -97"}
	statement := func() {
		x := name()
		switch e := term(1 + r.intn(3)); r.intn(6) {
		case 0:
			g.line("%s %s= %s", x, []string{"^", "+", "*", "|"}[r.intn(4)], term(1))
			g.line("%s = %s %s", x, x, ends[r.intn(len(ends))])
		case 1:
			g.line("%s, %s = %s, (%s) %s", x, name(), name(), e, ends[r.intn(len(ends))])
		default:
			g.line("%s = (%s) %s", x, e, ends[r.intn(len(ends))])
		}
	}
	loop := r.chance(70)
	turns := 1
	if loop {
		turns = 3 + r.intn(60)
		g.line("for %s in range(%d):", g.fresh("i"), turns)
		g.ind++
	}
	for range 1 + r.intn(4) {
		statement()
	}
	if loop && r.chance(30) {
		// These grow for as long as the loop runs.
		g.line("%s", []string{
			fmt.Sprintf("%s, %s = %s, %s + %s", names[0], names[1], names[1], names[0], names[1]),
			fmt.Sprintf("%s = %s * 3 + 1", names[0], names[0]),
			fmt.Sprintf("%s *= %s | 1", names[0], names[1]),
		}[r.intn(3)])
	}
	if loop {
		g.ind--
	}
	// What the rest of the program computes with is an int64.
	v := g.fresh("v")
	g.define(v, tInt, fmt.Sprintf("(%s) %% 1000003", strings.Join(names, " ^ ")))
	g.cost += turns * g.mult
	return true
}
