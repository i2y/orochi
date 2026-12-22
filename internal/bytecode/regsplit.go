package bytecode

// maxSplitNodes is the limit of the table of splitRanges: two entries for each
// temporary at each instruction, of 4 bytes.
const maxSplitNodes = 4 << 20

// rangeSplitter finds the independent live ranges of the temporaries of a code.
// The compiler gives the register of a finished operand to a later one, so one
// temporary can be the third operand of a dict display and then the first of a
// call. The operands of an instruction are contiguous, and with one number for
// both uses the two runs would tie all their registers together.
type rangeSplitter struct {
	co            *Code
	locals, nvirt int
	in, out       [][]uint64
	parent        []int32 // of the node, plus one; 0 for a root
}

// node is the value of the temporary v before the instruction at pc, or after
// it.
func (s *rangeSplitter) node(pc int, after bool, v int32) int32 {
	n := 2 * pc
	if after {
		n++
	}
	return int32(n*s.nvirt) + v
}

func (s *rangeSplitter) find(x int32) int32 {
	for s.parent[x] != 0 {
		p := s.parent[x] - 1
		if pp := s.parent[p]; pp != 0 {
			s.parent[x] = pp
		}
		x = p
	}
	return x
}

func (s *rangeSplitter) union(x, y int32) {
	if x, y = s.find(x), s.find(y); x != y {
		s.parent[y] = x + 1
	}
}

// at returns the live range of the operand v of the instruction at pc: the one
// before it if there is one, which is also that of a write then (join).
func (s *rangeSplitter) at(pc int, v int32) int32 {
	return s.find(s.node(pc, !hasBit(s.in[pc], v), v))
}

// join makes one live range of the values that must have the same register.
func (s *rangeSplitter) join() {
	succ, hsucc := flowEdges(s.co, false)
	handlerDefs := handlerEntries(s.co, s.locals, s.locals)
	for pc, ins := range s.co.Instrs {
		eachBit(s.out[pc], func(v int32) {
			for _, q := range succ[pc] {
				if hasBit(s.in[q], v) {
					s.union(s.node(pc, true, v), s.node(q, false, v))
				}
			}
			if hasBit(s.in[pc], v) {
				s.union(s.node(pc, false, v), s.node(pc, true, v))
			}
		})
		// A handler sees the value from before an instruction that raises.
		for _, q := range hsucc[pc] {
			eachBit(s.in[q], func(v int32) {
				if !hasBit(handlerDefs[q], v) {
					s.union(s.node(pc, false, v), s.node(q, false, v))
					s.union(s.node(pc, true, v), s.node(q, false, v))
				}
			})
		}
		// A write over a live value stays one, such as the LOAD_NULL that ends
		// the range of a loop's iterator (loopBodies).
		for _, r := range regEffectsOf(s.co, ins).write {
			if v := r - int32(s.locals); v >= 0 && int(v) < s.nvirt && hasBit(s.in[pc], v) {
				s.union(s.node(pc, false, v), s.node(pc, true, v))
			}
		}
	}
}

// splitRanges gives each independent live range of the temporaries of co a
// register of its own, in runs that are contiguous where an instruction needs
// it. in and out are the liveness of co. It reports whether it did; if not, co
// is unchanged.
func splitRanges(co *Code, locals int, in, out [][]uint64) bool {
	n, nvirt := len(co.Instrs), co.NRegs
	if 2*n*nvirt > maxSplitNodes {
		return false
	}
	s := &rangeSplitter{co: co, locals: locals, nvirt: nvirt, in: in, out: out, parent: make([]int32, 2*n*nvirt)}
	s.join()

	// The runs tie ranges together: a group has at most one range for each
	// original temporary, as ranges of the same one are joined.
	type group struct {
		ranges map[int32]int32 // by the original temporary
		low    int32
		high   int32
	}
	groups := map[int32]*group{} // by the range
	groupOf := func(root, v int32) *group {
		g := groups[root]
		if g == nil {
			g = &group{ranges: map[int32]int32{v: root}, low: v, high: v}
			groups[root] = g
		}
		return g
	}
	runs := make([][]int32, 0, n) // the nodes of each run
	add := func(base, count int32, node func(v int32) int32) {
		var run []int32
		for i := int32(0); i < count; i++ {
			run = append(run, node(base-int32(locals)+i))
		}
		runs = append(runs, run)
	}
	for pc, ins := range co.Instrs {
		if !instrRuns(locals, locals+nvirt, ins, func(base, count int32) {
			add(base, count, func(v int32) int32 { return s.node(pc, !hasBit(in[pc], v), v) })
		}) {
			return false
		}
	}
	for _, h := range co.Handlers {
		if h.Lasti {
			add(h.Reg, 2, func(v int32) int32 { return s.node(int(h.Target), false, v) })
		}
	}
	for changed := true; changed; {
		// Joining two ranges can bring a range into two groups.
		changed = false
		clear(groups)
		for _, run := range runs {
			var g *group
			for _, x := range run {
				v := x % int32(nvirt)
				o := groupOf(s.find(x), v)
				if g == nil {
					g = o
				}
				if o == g {
					continue
				}
				if len(o.ranges) > len(g.ranges) {
					g, o = o, g
				}
				for v, root := range o.ranges {
					if have, ok := g.ranges[v]; ok && have != root {
						s.union(have, root)
						changed = true
					} else {
						g.ranges[v] = root
					}
					groups[root] = g
				}
				g.low, g.high = min(g.low, o.low), max(g.high, o.high)
			}
		}
	}

	// Number the groups in the order of their first use.
	number := map[*group]int32{}
	next := int32(0)
	rename := func(root, v int32) int32 {
		g := groupOf(root, v)
		base, ok := number[g]
		if !ok {
			base = next
			number[g] = base
			next += g.high - g.low + 1
		}
		return int32(locals) + base + v - g.low
	}
	instrs := append([]Instr(nil), co.Instrs...)
	for pc := range instrs {
		ins := &instrs[pc]
		kinds := OperandKinds[ins.Op]
		for i, field := range []*int32{&ins.A, &ins.B, &ins.C} {
			if kinds[i] != OperandReg && kinds[i] != OperandRegOpt {
				continue
			}
			if v := *field - int32(locals); v >= 0 && int(v) < nvirt {
				*field = rename(s.at(pc, v), v)
			}
		}
	}
	handlers := append(co.Handlers[:0:0], co.Handlers...)
	for i := range handlers {
		h := &handlers[i]
		if v := h.Reg - int32(locals); v >= 0 && int(v) < nvirt {
			h.Reg = rename(s.find(s.node(int(h.Target), false, v)), v)
		}
	}
	if next > MaxCompactRegisters {
		return false
	}
	co.Instrs, co.Handlers, co.NRegs = instrs, handlers, int(next)
	return true
}
