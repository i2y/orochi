package randgen

import "fmt"

// dequeIdiom writes a deque and a loop that takes items off it and adds
// others, a window over the last items, or a queue of tuples.
func (g *programGen) dequeIdiom() bool {
	r := g.r
	t := g.number()
	d, i, out := g.fresh("q"), g.fresh("i"), g.fresh("v")
	n := 1 + r.intn(9)
	if r.chance(25) {
		n = 60 + r.intn(80) // more than the items of a block
	}
	most := ""
	if r.chance(30) {
		most = fmt.Sprintf("%d", r.intn(70))
	}
	items := fmt.Sprintf("[%s, %s]", g.item(t), g.item(t))
	if t.k == kInt && r.chance(50) {
		items = fmt.Sprintf("range(%d)", r.intn(100))
	}
	switch {
	case most == "" && r.chance(40):
		g.line("%s = deque()", d)
	case most == "":
		g.line("%s = deque(%s)", d, items)
	case r.chance(40):
		g.line("%s = deque(maxlen=%s)", d, most)
	default:
		g.line("%s = deque(%s, %s%s)", d, items, []string{"", "maxlen="}[r.intn(2)], most)
	}
	g.define(out, tInt, "0")
	g.line("for %s in range(%d):", i, n)
	g.ind++
	for range 1 + r.intn(4) {
		x := g.value(t, 1)
		if t.k == kInt && r.chance(40) {
			x = i
		}
		take := []string{"pop", "popleft"}[r.intn(2)]
		switch r.intn(12) {
		case 0, 1, 2:
			g.line("%s.append(%s)", d, x)
		case 3:
			g.line("%s.appendleft(%s)", d, x)
		case 4, 5:
			g.line("if %s:", d)
			g.line("    %s.%s()", d, take)
		case 6:
			g.line("if len(%s) > %d:", d, r.intn(5))
			g.line("    %s.append(%s.%s())", d, d, take)
		case 7:
			g.line("%s.rotate(%d)", d, r.intn(9)-4)
		case 8:
			g.line("%s.extend%s((%s, %s))", d, []string{"", "left"}[r.intn(2)], x, g.item(t))
		case 9:
			g.line("if %s and %s[%d] == %s[-1]:", d, d, r.intn(2)-1, d)
			g.line("    %s += 1", out)
		case 10:
			g.line("if len(%s) > 2:", d)
			g.line("    %s[%d], %s[%s %% 2] = %s, %s[-1]", d, r.intn(4)-2, d, i, x, d)
		case 11:
			g.line("%s.reverse()", d)
		}
	}
	g.ind--
	e, x := g.fresh("q"), g.fresh("x")
	switch r.intn(5) {
	case 0:
		g.line("%s = %s.copy()", e, d)
		g.line("while %s:", e)
		g.line("    %s = %s.popleft()", x, e)
		g.line("    %s += %s == %s", out, x, g.value(t, 1))
		g.line("%s += %s != %s", out, d, e)
	case 1:
		g.line("for %s in %s:", x, d)
		g.line("    %s += %s > %s", out, x, g.value(t, 1))
	case 2:
		g.line("%s = deque([(%s, %s)])", e, g.item(t), g.item(tInt))
		g.line("while %s and len(%s) < 9:", e, e)
		g.line("    %s, %s = %s.popleft()", x, i, e)
		g.line("    %s.append((%s, %s))", e, i, x)
		g.line("    if %s > 5:", out)
		g.line("        break")
		g.line("    %s += 1", out)
	case 3:
		g.line("%s += %s == deque(%s)", out, d, d)
	}
	g.line("emit(%s, len(%s), %s)", out, d, d)
	g.cost += n * g.mult * 4
	return true
}
