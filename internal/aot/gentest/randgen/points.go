package randgen

import (
	"fmt"
	"strings"
)

// pointHelpers writes a class of small objects, whose methods make others, one
// that derives from it, and functions that compute with them: with objects that
// nothing else gets, that have two names, that change, or that go elsewhere.
func (g *programGen) pointHelpers() {
	r := g.r
	third, typed := r.chance(40), r.chance(75)
	g.line("class Pt:")
	g.line("    def __init__(self, x, y):")
	g.line("        self.x = x")
	if third {
		g.line("        self.n = %s", []string{"0", "x + y", "x * 2.0"}[r.intn(3)])
	}
	g.line("        self.y = y")
	g.line("    def __repr__(self) -> str:")
	g.line("        return f'{type(self).__name__}({self.x}, {self.y})'")
	method := func(name, args, body string) {
		if typed {
			args = strings.NewReplacer(" o", " o: 'Pt'", " k", " k: float").Replace(args)
		}
		g.line("    def %s(%s):", name, args)
		for _, l := range strings.Split(body, "; ") {
			g.line("        %s", l)
		}
	}
	method("plus", "self, o", "return Pt(self.x + o.x, self.y + o.y)")
	method("minus", "self, o", []string{"return Pt(self.x - o.x, self.y - o.y)", "d = Pt(self.x, self.y); d.x = d.x - o.x; d.y -= o.y; return d"}[r.intn(2)])
	method("times", "self, k", []string{"return Pt(self.x * k, self.y * k)", "return self.plus(Pt(k, k))", "if k > 2.0:;     return Pt(k, self.y); return Pt(self.x, k)"}[r.intn(3)])
	method("dot", "self, o", "return self.x * o.x + self.y * o.y")
	method("norm", "self", []string{"return self.dot(self)", "return self.x + self.y", "return self.minus(self).dot(self)"}[r.intn(3)])
	method("half", "self", []string{"v = Pt(self.x, self.y); if v.x > 1.0:;     v.x = v.x / 2.0; return v", "return self", "return self.times(0.5)"}[r.intn(3)])
	method("move", "self, k", []string{"self.x = self.x + k", "self.x, self.y = self.y, self.x", "self.y = k"}[r.intn(3)])
	method("__add__", "self, o", "return Pt(self.x + o.x, self.y + o.y)")
	g.line("")
	g.line("class Sub(Pt):")
	if r.chance(50) {
		method("dot", "self, o", "return self.x - o.y")
	}
	method("half", "self", "return Sub(self.y, self.x)")
	g.line("")
	g.line("KEPT = []")
	g.line("")
	for i := range 3 {
		g.points = append(g.points, fmt.Sprintf("points%d", i))
		g.pointFunction(g.points[i], r.chance(75))
	}
}

// pointFunction writes the function name of two points and a number, which says
// so when it is typed.
func (g *programGen) pointFunction(name string, typed bool) {
	r := g.r
	points, numbers := []string{"p", "q"}, []string{"k", "total"}
	pick := func(of []string) string { return of[r.intn(len(of))] }
	var point, number func(d int) string
	point = func(d int) string {
		if d == 0 || r.chance(20) {
			return pick(points)
		}
		switch r.intn(9) {
		case 0, 1:
			return fmt.Sprintf("%s.plus(%s)", point(d-1), point(d-1))
		case 2, 3:
			return fmt.Sprintf("%s.minus(%s)", point(d-1), point(d-1))
		case 4:
			return fmt.Sprintf("%s.times(%s)", point(d-1), number(d-1))
		case 5:
			return fmt.Sprintf("%s.half()", point(d-1))
		case 6:
			return fmt.Sprintf("(%s + %s)", point(d-1), point(d-1))
		}
		return fmt.Sprintf("Pt(%s, %s)", number(d-1), number(d-1))
	}
	number = func(d int) string {
		if d == 0 || r.chance(15) {
			return pick(append(numbers, "0.5", "2.0", "-1.0"))
		}
		switch r.intn(7) {
		case 0:
			return fmt.Sprintf("%s.dot(%s)", point(d-1), point(d-1))
		case 1:
			return fmt.Sprintf("%s.norm()", point(d-1))
		case 2:
			return fmt.Sprintf("(%s - %s)", number(d-1), number(d-1))
		}
		return pick(points) + []string{".x", ".y"}[r.intn(2)]
	}
	if typed {
		g.line("def %s(p: Pt, q: Pt, k: float):", name)
	} else {
		g.line("def %s(p, q, k):", name)
	}
	g.ind++
	g.line("total = 0.0")
	loops := 0
	var statements func(n, depth int)
	statements = func(n, depth int) {
		for range n {
			switch c := r.intn(16); {
			case c < 5 || len(points) == 2:
				v := fmt.Sprintf("v%d", r.intn(4))
				g.line("%s = %s", v, point(1+r.intn(3)))
				if depth == 0 && !strings.Contains(strings.Join(points, " "), v) {
					points = append(points, v)
				} else if depth > 0 {
					g.line("total += %s.x", v)
				}
			case c < 8:
				g.line("total += %s", number(1+r.intn(3)))
			case c == 8:
				g.line("%s.%s = %s", pick(points), []string{"x", "y"}[r.intn(2)], number(1))
			case c == 9:
				g.line("%s.move(%s)", pick(points), number(1))
			case c == 10:
				g.line("%s = %s", pick(points), pick(points))
			case c == 11:
				g.line("if %s is %s:", pick(points), pick(points))
				g.line("    total += 1.0")
			case c == 12 && depth < 2:
				g.line("if %s > %s:", number(1), number(0))
				g.ind++
				statements(1+r.intn(2), depth+1)
				g.ind--
			case c == 13 && depth < 2 && loops < 2:
				loops++
				g.line("for i%d in range(%d):", loops, r.intn(5))
				g.ind++
				statements(1+r.intn(3), depth+1)
				g.ind--
			case c == 14 && r.chance(50):
				g.line("KEPT.append(%s)", pick(points))
			case c == 15 && r.chance(50):
				g.line("if total > %d.0:", r.intn(50))
				g.line("    return %s", []string{pick(points), "total"}[r.intn(2)])
			default:
				g.line("total = total + %s.x * %s.y", pick(points), pick(points))
			}
		}
	}
	statements(2+r.intn(6), 0)
	g.line("return %s", []string{"total", "total", pick(points)}[r.intn(3)])
	g.ind--
	g.line("")
}

// pointIdiom calls one of the functions of pointHelpers, a few times with other
// arguments.
func (g *programGen) pointIdiom() bool {
	r := g.r
	if len(g.points) == 0 {
		return false
	}
	value := func() string {
		return []string{"1.0", "2.5", "-3.0", "0.0", "1.5", "4.0", "1", "2"}[r.intn(8-2*r.intn(2))]
	}
	a, b := g.fresh("a"), g.fresh("b")
	class := func() string { return []string{"Pt", "Pt", "Pt", "Sub"}[r.intn(4)] }
	g.line("%s, %s = %s(%s, %s), %s(%s, %s)", a, b, class(), value(), value(), class(), value(), value())
	if r.chance(10) {
		g.line("%s.%s = %s", a, []string{"x", "y", "z"}[r.intn(3)], []string{"None", "'s'", "7"}[r.intn(3)])
	}
	if r.chance(15) {
		b = a
	}
	f, i := g.points[r.intn(len(g.points))], g.fresh("i")
	g.line("for %s in range(%d):", i, 1+r.intn(4))
	g.line("    try:")
	g.line("        emit(%s(%s, %s, %s), %s, %s)", f, a, b, []string{i, value(), i + " * 0.5"}[r.intn(3)], a, b)
	g.line("    except (TypeError, AttributeError, ZeroDivisionError) as e:")
	g.line("        emit(str(e))")
	g.line("emit(len(KEPT), KEPT[-3:])")
	g.line("KEPT.clear()")
	g.cost += 200 * g.mult
	return true
}
