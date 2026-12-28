package aot

import (
	"bytes"
	"cmp"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file moves the code that hardly ever runs out of the functions with a
// frame and the loops, as exit does it for frameless ones: that which writes the
// state to the frame where the interpreter goes on, or where other code can look
// at it. A function stays below the size from which on the Go compiler inlines
// next to nothing into it. So a function that is bigger has fewer calls in place
// (gen_inline.go).

// bigFunction is a bit less than the size from which on a function is big for the
// Go compiler (inlineBigFunctionNodes of cmd/compile), as goNodes counts.
const bigFunction = 4900

// goNodes returns about how many nodes the Go compiler has for the statements.
func goNodes(code string) int {
	f, err := parser.ParseFile(token.NewFileSet(), "", "package p\nfunc _() {\n"+code+"}\n", parser.SkipObjectResolution)
	if err != nil {
		return 0 // formatGo says it
	}
	n := 0
	ast.Inspect(f.Decls[0], func(x ast.Node) bool {
		if x != nil {
			n++
		}
		if s, ok := x.(*ast.SelectorExpr); ok {
			if id, ok := s.X.(*ast.Ident); ok && id.Name == "aotrt" {
				n -= 2 // one name
			}
		}
		return true
	})
	return n
}

// tooBig returns the calls that have to be calls so that the code is not too big
// for the Go compiler: first those that run least often, by the loops and the
// conditions around them, of these the ones without an object that the code need
// not make (gen_unmade.go), and then the ones that cost most. When that is not
// enough, they all are.
func (fg *funcGen) tooBig() []int {
	if len(fg.costs) == 0 {
		return nil
	}
	// A variable has its declaration and an assignment (writeCode).
	size := goNodes(fg.head.String()+fg.body.String()+fg.tail.String()) + 6*len(fg.vars)
	if size <= bigFunction {
		return nil
	}
	around := func(pc int) (loops, conditions int) {
		for at := range fg.co.Instrs {
			for _, s := range fg.succs[at] {
				if s <= pc && pc <= at {
					loops++
				} else if at < pc && pc < s && len(fg.succs[at]) > 1 {
					conditions++
				}
			}
		}
		return loops, conditions
	}
	calls := slices.SortedFunc(maps.Keys(fg.costs), func(a, b int) int {
		inA, ifA := around(a)
		inB, ifB := around(b)
		return cmp.Or(inA-inB, ifB-ifA, fg.countUnmade(a)-fg.countUnmade(b), fg.costs[b]-fg.costs[a], b-a)
	})
	for i, pc := range calls {
		if size -= fg.costs[pc]; size <= bigFunction {
			return calls[:i+1]
		}
	}
	return calls
}

var (
	blockLabel = regexp.MustCompile(`^(\w+):$`)
	assigns    = regexp.MustCompile(`(?m)^\s*(\w+(?:, \w+)*) = `)
)

// stopsAt returns the instruction before which the interpreter goes on where the
// code stops before the instruction q: the first of those that lead to q and only
// compute something, when the registers that it needs still have their values.
// The interpreter computes that again. Most stops of an expression are one so,
// and have none of its temporaries.
func (fg *funcGen) stopsAt(q int) int {
	if fg.stopHomes == nil {
		fg.findStopHomes()
	}
	return fg.stopHomes[q]
}

func (fg *funcGen) findStopHomes() {
	fg.stopHomes = make([]int, len(fg.co.Instrs))
	start := 0
	for q := range fg.co.Instrs {
		fg.stopHomes[q] = q
		if q == 0 || fg.labels[q] || !fg.reach[q] || !fg.repeats(q-1) {
			start = q
			continue
		}
		var written []int32
		for p := q - 1; p >= start; p-- {
			_, writes := bytecode.RegEffects(fg.co, fg.co.Instrs[p])
			written = append(written, writes...)
			if slices.ContainsFunc(written, func(r int32) bool { return int(r) < fg.nloc }) {
				break
			}
			if !slices.ContainsFunc(fg.fn.Instrs[p].Live, func(r int32) bool { return containsReg(written, r) }) {
				fg.stopHomes[q] = p
			}
		}
	}
}

// repeats reports whether the interpreter can do the instruction pc again after
// the code has done it, and gets the same.
func (fg *funcGen) repeats(pc int) bool {
	in, ti := fg.co.Instrs[pc], fg.fn.Instrs[pc]
	if !fg.reach[pc] || ti.info.Class != opTyped || ti.rule == nil || ti.info.Flushes || ti.info.NewNames || ti.info.NoNext || !slices.Contains(fg.succs[pc], pc+1) ||
		fg.fn.folded.home(pc) != pc || fg.fn.folded.home(pc+1) != pc+1 {
		return false
	}
	if c := ti.Call; c != nil {
		return !fg.framed() && (c.Kind == CallMath || c.Kind == CallBuiltin && smallCalls[c.Name])
	}
	return ti.info.Call == nil && (smallOps[in.Op] || in.Op == bytecode.OpLoadMethod)
}

// moveOut makes functions of the blocks after the code: of a block that ends in
// a return and jumps nowhere, or else of the statements at its start that write
// the state.
func (fg *funcGen) moveOut() {
	result := "aotrt.Value"
	if fg.loop != nil {
		result = "int"
	}
	var out bytes.Buffer
	label, block := "", []string{}
	end := func() {
		if label != "" {
			out.WriteString(label + ":\n")
		}
		out.WriteString(fg.blockOutside(label, block, result))
		block = block[:0]
	}
	depth := 0
	for _, line := range strings.SplitAfter(fg.tail.String(), "\n") {
		if m := blockLabel.FindStringSubmatch(strings.TrimSuffix(line, "\n")); m != nil && depth == 0 {
			end()
			label = m[1]
			continue
		}
		block = append(block, line)
		depth += braces(line)
	}
	end()
	fg.tail = out
}

// braces returns how many more blocks a line of the code opens than it closes.
func braces(line string) int {
	if i := strings.Index(line, " // "); i >= 0 {
		line = line[:i]
	}
	n := 0
	if strings.HasSuffix(strings.TrimSuffix(line, "\n"), "{") {
		n++
	}
	if strings.HasPrefix(strings.TrimSpace(line), "}") {
		n--
	}
	return n
}

// blockOutside returns the code of the block at label, whose lines are given,
// with a call of a function for what can be in one.
func (fg *funcGen) blockOutside(label string, lines []string, result string) string {
	var stmts []string
	depth := 0
	for i, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if depth == 0 {
			stmts = append(stmts, "")
		}
		stmts[len(stmts)-1] += lines[i]
		depth += braces(line)
	}
	leaves := func(s string) bool { return strings.Contains(s, "goto ") || strings.Contains(s, "return ") }
	n := slices.IndexFunc(stmts, leaves)
	if label == "" || n < 2 {
		return strings.Join(stmts, "")
	}
	if last := stmts[n]; n == len(stmts)-1 && strings.HasPrefix(last, "return ") {
		return "return " + fg.outside("aotStop_"+fg.gf.id+"_"+label, strings.Join(stmts, ""), result) + "\n"
	}
	// What the function assigns its caller does not see.
	n = slices.IndexFunc(stmts, func(s string) bool {
		if leaves(s) || strings.HasPrefix(s, "switch ") {
			return true
		}
		for _, m := range assigns.FindAllStringSubmatch(s, -1) {
			for _, name := range strings.Split(m[1], ", ") {
				if fg.vars[name] != "" || fg.params[name] {
					return true
				}
			}
		}
		return false
	})
	if n < 3 {
		return strings.Join(stmts, "")
	}
	return fg.outside("aotState_"+fg.gf.id+"_"+label, strings.Join(stmts[:n], ""), "") + "\n" + strings.Join(stmts[n:], "")
}
