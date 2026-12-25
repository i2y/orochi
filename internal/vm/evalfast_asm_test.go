package vm

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// Machine-code regression test of evalFast (DESIGN.md, Execution: the
// calls of C functions).
//
// Go has no callee-saved registers, so every value that is live across a
// call is stored to the stack before it and loaded after it, and the
// allocator puts the store in the block that dominates all of the value's
// loads. evalFast's loop state (the frame, pc, regs, code and the
// instruction slice) is live across every call that evalFast makes. With
// all the calls in one case, that block is the case. A second call site in
// another case (a cold path of OpCallLen was enough) moves the stores to the
// dispatch of every instruction: about eight stack stores before the
// indirect jump of the opcode switch, which cost range_loop10 21% and
// call_f1 17%. Nothing in the Go source says so, and the benchmarks that
// notice are not in the test suite, so this test reads the machine code.
//
// It disassembles evalFast from the test binary itself (`go tool objdump`),
// builds the control-flow graph, and checks two things:
//
//   - the dispatch: for each indirect jump that evalFast reaches from its
//     entry (the jump table of the opcode switch), the instructions on the
//     paths that lead into it from the loop (not the function's entry, which
//     runs once, nor the label frames, where the instructions that change the
//     frame come back) hold no store to the stack;
//   - the calls: every call that can return (not a panic, the stack check or
//     the write barrier, which spill nothing) is made from the OpCallNative
//     case of ceval_fast.go, the one allowed region.
//
// It is skipped where the code differs: not amd64 or arm64, race, coverage,
// msan, asan and framestress builds, and builds without inlining (-N -l),
// and when the go tool is not there. The binary and architecture can be
// given by OROCHI_EVALFAST_BINARY and OROCHI_EVALFAST_GOARCH, to check the
// other architecture from one machine:
//
//	GOOS=linux GOARCH=amd64 go test -c -o /tmp/vm.test.amd64 ./internal/vm
//	OROCHI_EVALFAST_BINARY=/tmp/vm.test.amd64 OROCHI_EVALFAST_GOARCH=amd64 \
//	    go test -run TestEvalFastMachineCode ./internal/vm

// evalFastDispatchStoreBudget is the number of stack stores that the way into
// evalFast's dispatch may hold, by architecture.
//
// arm64 has registers for the whole loop state, so the dispatch holds none,
// and the eight stores that a second call site brings (a cold path of
// OpCallLen made them) are all there is to see. amd64 has fewer registers, and
// many cases reload what they need (23 to 87 loads of each slot): it stores the
// pc and its byte offset, the only values that every instruction changes. The
// frame, the three words of regs, code, and the pointer and length of the
// instruction slice were stored there too until the instructions that change
// them got a way back of their own (the label frames of evalFast). Fewer is
// better: the test reports it, and the budget should then be lowered.
var evalFastDispatchStoreBudget = map[string]int{"arm64": 0, "amd64": 2}

// evalFastFrameStoreBudget is the number of stack stores between the label
// frames and the loop, by architecture.
var evalFastFrameStoreBudget = map[string]int{"arm64": 1, "amd64": 7}

// evalFastFrameEdges is the largest number of jumps from the cases that may lead
// to a block for it to be the label frames, and not the way back of the other
// instructions.
const evalFastFrameEdges = 24

// evalFastCallRegion is the source of the only case of evalFast that may
// make calls: the first line of it, as ceval_fast.go spells it.
const evalFastCallRegion = "case bytecode.OpCallNative, bytecode.OpLoadAttrProperty, bytecode.OpEnterSpecial:"

// asmInsn is a disassembled instruction.
type asmInsn struct {
	addr uint64
	file string // base name of the source file
	line int
	text string // mnemonic and operands as `go tool objdump` prints them
	op   string
	args []string

	kind   asmKind
	target uint64 // of a direct branch, jump or call
	callee string // of a direct call
}

type asmKind int

const (
	asmPlain    asmKind = iota
	asmCondJump         // conditional branch: target and fall through
	asmJump             // direct unconditional jump
	asmIndirect         // jump through a register or a table
	asmCall             // call that returns
	asmNoReturn         // call that does not return, or a trap
	asmRet
)

func (i *asmInsn) String() string {
	return fmt.Sprintf("%s:%d\t%#x\t%s", i.file, i.line, i.addr, i.text)
}

// asmBlock is a basic block: insns[first:end].
type asmBlock struct {
	first, end int
	succ, pred []int
}

// splitOperands splits the operands of an instruction at the commas that
// are not inside parentheses.
func splitOperands(s string) []string {
	var out []string
	depth, start := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}
	if rest := strings.TrimSpace(s[start:]); rest != "" {
		out = append(out, rest)
	}
	return out
}

var (
	// callees whose calls do not return, or that spill nothing: the stack
	// check at the entry, a failed bounds check or conversion, and the
	// write barrier's buffer (a call with its own register convention).
	noReturnCallee = regexp.MustCompile(`^runtime\.(panic|goPanic|gopanic|throw|fatal|morestack|goexit)`)
	barrierCallee  = regexp.MustCompile(`^runtime\.(gcWriteBarrier\d*|wbZero|wbMove)$`)
	// inlinedHelper names small functions that the compiler always inlines
	// into evalFast; a call to one means inlining is off.
	inlinedHelper = regexp.MustCompile(`vm\.(instrAt|regLoad|regStore)$`)
	hexLiteral    = regexp.MustCompile(`^(0x[0-9a-fA-F]+|[0-9]+)$`)
	relativePC    = regexp.MustCompile(`^(-?[0-9]+)\(PC\)$`)

	arm64CondBranch = map[string]bool{
		"BEQ": true, "BNE": true, "BCS": true, "BHS": true, "BCC": true, "BLO": true, "BMI": true,
		"BPL": true, "BVS": true, "BVC": true, "BHI": true, "BLS": true, "BGE": true, "BLT": true,
		"BGT": true, "BLE": true, "CBZ": true, "CBNZ": true, "CBZW": true, "CBNZW": true,
		"TBZ": true, "TBNZ": true,
	}
)

// parseObjdump parses the output of `go tool objdump` for one function. The
// layout is `  file.go:line<TAB>0xaddr<TAB><TAB>hexbytes<TAB>text<TABs>`, the
// same on every architecture; the text differs.
func parseObjdump(out string, goarch string) ([]asmInsn, error) {
	var insns []asmInsn
	sc := bufio.NewScanner(strings.NewReader(out))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "TEXT ") || strings.TrimSpace(line) == "" {
			continue
		}
		var fields []string
		for _, f := range strings.Split(line, "\t") {
			if f = strings.TrimSpace(f); f != "" {
				fields = append(fields, f)
			}
		}
		if len(fields) < 4 {
			return nil, fmt.Errorf("unexpected objdump line %q", line)
		}
		addr, err := strconv.ParseUint(strings.TrimPrefix(fields[1], "0x"), 16, 64)
		if err != nil {
			return nil, fmt.Errorf("bad address in objdump line %q", line)
		}
		in := asmInsn{addr: addr, text: fields[3]}
		if c := strings.LastIndexByte(fields[0], ':'); c >= 0 {
			in.file = filepath.Base(fields[0][:c])
			in.line, _ = strconv.Atoi(fields[0][c+1:])
		}
		op, rest, _ := strings.Cut(in.text, " ")
		in.op, in.args = op, splitOperands(rest)
		classifyInsn(&in, goarch)
		insns = append(insns, in)
	}
	return insns, sc.Err()
}

// classifyInsn sets the control-flow kind, target and callee of in.
func classifyInsn(in *asmInsn, goarch string) {
	var last string
	if n := len(in.args); n > 0 {
		last = in.args[n-1]
	}
	// direct returns the target of a branch whose last operand is an address
	// (amd64) or a pc-relative offset in instructions (arm64).
	direct := func() (uint64, bool) {
		if goarch == "arm64" {
			if m := relativePC.FindStringSubmatch(last); m != nil {
				off, _ := strconv.Atoi(m[1])
				return uint64(int64(in.addr) + 4*int64(off)), true
			}
			return 0, false
		}
		if hexLiteral.MatchString(last) {
			a, err := strconv.ParseUint(last, 0, 64)
			return a, err == nil
		}
		return 0, false
	}
	switch goarch {
	case "amd64":
		switch {
		case in.op == "RET":
			in.kind = asmRet
		case in.op == "UD2" || in.op == "INT3":
			in.kind = asmNoReturn
		case in.op == "JMP" && strings.HasSuffix(last, "(SB)"):
			in.kind = asmRet // a tail jump to a function leaves this one
		case in.op == "JMP":
			if t, ok := direct(); ok {
				in.kind, in.target = asmJump, t
			} else {
				in.kind = asmIndirect
			}
		case strings.HasPrefix(in.op, "J"):
			if t, ok := direct(); ok {
				in.kind, in.target = asmCondJump, t
			}
		case in.op == "CALL":
			in.kind = asmCall
		}
	case "arm64":
		switch {
		case in.op == "RET":
			in.kind = asmRet
		case in.op == "UNDEF":
			in.kind = asmNoReturn
		case in.op == "JMP" && strings.HasSuffix(last, "(SB)"):
			in.kind = asmRet
		case in.op == "JMP":
			if t, ok := direct(); ok {
				in.kind, in.target = asmJump, t
			} else {
				in.kind = asmIndirect
			}
		case arm64CondBranch[in.op]:
			if t, ok := direct(); ok {
				in.kind, in.target = asmCondJump, t
			}
		case in.op == "CALL":
			in.kind = asmCall
		}
	}
	if in.kind == asmCall {
		if strings.HasSuffix(last, "(SB)") {
			in.callee = strings.TrimSuffix(last, "(SB)")
			if noReturnCallee.MatchString(in.callee) {
				in.kind = asmNoReturn
			}
		} else {
			in.callee = "<indirect: " + last + ">"
		}
	}
}

// isStackStore reports whether in writes to the stack frame: its last
// operand is memory addressed from the stack pointer (SP on amd64, RSP on
// arm64), and it is not a comparison. Loads, and instructions that only
// compute the address of a slot, have a register as the last operand.
func isStackStore(in *asmInsn, goarch string) bool {
	if len(in.args) == 0 {
		return false
	}
	sp := "(SP)"
	if goarch == "arm64" {
		sp = "(RSP)"
	}
	last := in.args[len(in.args)-1]
	if !strings.Contains(last, sp) {
		return false
	}
	for _, p := range []string{"CMP", "TEST", "BT", "UCOMI", "COMI", "PREFETCH", "LEA", "NOP", "JMP", "CALL", "CMN", "TST"} {
		if strings.HasPrefix(in.op, p) {
			return false
		}
	}
	return true
}

// buildBlocks splits insns into basic blocks and links them. The indirect
// jump has no successors (the targets of the jump table are not in the
// disassembly); the entry of each case has no predecessors.
func buildBlocks(insns []asmInsn) []asmBlock {
	leader := make([]bool, len(insns)+1)
	leader[0] = true
	index := make(map[uint64]int, len(insns))
	for i := range insns {
		index[insns[i].addr] = i
	}
	for i := range insns {
		switch insns[i].kind {
		case asmCondJump, asmJump, asmIndirect, asmRet, asmNoReturn:
			leader[i+1] = true
			if t, ok := index[insns[i].target]; ok && insns[i].kind != asmIndirect {
				leader[t] = true
			}
		}
	}
	var blocks []asmBlock
	blockOf := make([]int, len(insns))
	for i := 0; i < len(insns); {
		j := i + 1
		for j < len(insns) && !leader[j] {
			j++
		}
		for k := i; k < j; k++ {
			blockOf[k] = len(blocks)
		}
		blocks = append(blocks, asmBlock{first: i, end: j})
		i = j
	}
	link := func(from int, toInsn int) {
		to := blockOf[toInsn]
		blocks[from].succ = append(blocks[from].succ, to)
		blocks[to].pred = append(blocks[to].pred, from)
	}
	for b := range blocks {
		last := &insns[blocks[b].end-1]
		switch last.kind {
		case asmRet, asmNoReturn, asmIndirect:
		case asmJump:
			if t, ok := index[last.target]; ok {
				link(b, t)
			}
		case asmCondJump:
			if t, ok := index[last.target]; ok {
				link(b, t)
			}
			if blocks[b].end < len(insns) {
				link(b, blocks[b].end)
			}
		default:
			if blocks[b].end < len(insns) {
				link(b, blocks[b].end)
			}
		}
	}
	return blocks
}

// evalFastReport is what the checks found.
type evalFastReport struct {
	// dispatch lists the indirect jumps that evalFast reaches from its
	// entry, and for each the instructions that run on the paths from the
	// loop into it, which store to the stack.
	dispatch []dispatchJump
	// calls are the call sites that can return, with whether each is in the
	// allowed region.
	calls []callSite
}

type dispatchJump struct {
	jump   *asmInsn
	path   int // instructions on the paths from the loop into the jump
	stores []*asmInsn
	// frameStores are the stores that only the instructions that change the
	// frame run on their way into the jump.
	frameStores []*asmInsn
}

type callSite struct {
	insn    *asmInsn
	allowed bool
}

// analyzeEvalFast checks the instructions of evalFast. inRegion says
// whether a source line is in the one case that may make calls.
func analyzeEvalFast(insns []asmInsn, goarch string, inRegion func(file string, line int) bool) evalFastReport {
	blocks := buildBlocks(insns)
	var rep evalFastReport

	// R: the blocks reachable from the entry without going through a jump
	// table. The cases' bodies are not (only the table reaches their
	// entries); the code from the entry to the dispatch is.
	inR := make([]bool, len(blocks))
	stack := []int{0}
	inR[0] = true
	for len(stack) > 0 {
		b := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, s := range blocks[b].succ {
			if !inR[s] {
				inR[s] = true
				stack = append(stack, s)
			}
		}
	}
	// The loop's entries: blocks of R that something outside R jumps to,
	// which is a case's `continue` or `goto`. What the function's entry
	// runs once is not reachable from them.
	var loopEntries []int
	edges := map[int]int{} // the jumps from outside R, by entry
	for b := range blocks {
		// The first block is not one: the code after the stack check's
		// call to morestack jumps back to it, and nothing else does.
		if !inR[b] || b == 0 {
			continue
		}
		for _, p := range blocks[b].pred {
			if !inR[p] {
				edges[b]++
			}
		}
		if edges[b] != 0 {
			loopEntries = append(loopEntries, b)
		}
	}
	// reach returns the blocks of R that the entries lead to.
	reach := func(entries ...int) []bool {
		seen := make([]bool, len(blocks))
		stack := slices.Clone(entries)
		for _, b := range entries {
			seen[b] = true
		}
		for len(stack) > 0 {
			b := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			for _, s := range blocks[b].succ {
				if inR[s] && !seen[s] {
					seen[s] = true
					stack = append(stack, s)
				}
			}
		}
		return seen
	}
	// An entry that leads to another one is where the instructions come back
	// that change the frame, unless too many do.
	var last []int
	for _, b := range loopEntries {
		seen := reach(b)
		if edges[b] > evalFastFrameEdges || !slices.ContainsFunc(loopEntries, func(x int) bool { return x != b && seen[x] }) {
			last = append(last, b)
		}
	}
	fromLoop, fromFrames := reach(last...), reach(loopEntries...)
	for b := range blocks {
		if !inR[b] {
			continue
		}
		last := &insns[blocks[b].end-1]
		if last.kind != asmIndirect {
			continue
		}
		// The blocks of R on a path into this jump: backward from it.
		toJump := make([]bool, len(blocks))
		toJump[b] = true
		stack = append(stack[:0], b)
		for len(stack) > 0 {
			c := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			for _, p := range blocks[c].pred {
				if inR[p] && !toJump[p] {
					toJump[p] = true
					stack = append(stack, p)
				}
			}
		}
		d := dispatchJump{jump: last}
		for c := range blocks {
			if !(inR[c] && toJump[c] && fromFrames[c]) {
				continue
			}
			for i := blocks[c].first; i < blocks[c].end; i++ {
				if fromLoop[c] {
					d.path++
				}
				if isStackStore(&insns[i], goarch) {
					if fromLoop[c] {
						d.stores = append(d.stores, &insns[i])
					} else {
						d.frameStores = append(d.frameStores, &insns[i])
					}
				}
			}
		}
		sort.Slice(d.stores, func(i, j int) bool { return d.stores[i].addr < d.stores[j].addr })
		rep.dispatch = append(rep.dispatch, d)
	}
	for i := range insns {
		in := &insns[i]
		if in.kind != asmCall || barrierCallee.MatchString(in.callee) {
			continue
		}
		rep.calls = append(rep.calls, callSite{in, inRegion != nil && inRegion(in.file, in.line)})
	}
	return rep
}

// sourceRegion finds the lines of the case of ceval_fast.go that starts with
// header (up to the next case or default of the same indentation).
func sourceRegion(path, header string) (first, last int, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, 0, err
	}
	lines := strings.Split(string(data), "\n")
	for i, l := range lines {
		if strings.TrimSpace(l) != header {
			continue
		}
		indent := l[:len(l)-len(strings.TrimLeft(l, "\t"))]
		first, last = i+1, len(lines)
		for j := i + 1; j < len(lines); j++ {
			if strings.HasPrefix(lines[j], indent+"case ") || strings.HasPrefix(lines[j], indent+"default:") || strings.HasPrefix(lines[j], indent+"}") {
				last = j // the line before it is 1-based j
				break
			}
		}
		return first, last, nil
	}
	return 0, 0, fmt.Errorf("%s: no line %q", path, header)
}

// goTool returns the go command, or "" when there is none.
func goTool() string {
	if p, err := exec.LookPath("go"); err == nil {
		return p
	}
	p := filepath.Join(runtime.GOROOT(), "bin", "go")
	if runtime.GOOS == "windows" {
		p += ".exe"
	}
	if _, err := os.Stat(p); err == nil {
		return p
	}
	return ""
}

// objdumpEvalFast returns the disassembly of evalFast in binary, which is
// empty when binary has no symbol table.
func objdumpEvalFast(goCmd, binary string) (string, error) {
	out, err := exec.Command(goCmd, "tool", "objdump", "-s", `/internal/vm\.evalFast$`, binary).Output()
	return string(out), err
}

// disassembleEvalFast returns the disassembly of evalFast, from binary or,
// when that has no symbol table (go test links its binary with -s -w), from
// a test binary that `go test -c` builds from the same package, with the
// same tags: the compile is the same, and the build cache has it.
func disassembleEvalFast(t *testing.T, goCmd, binary string) (string, error) {
	out, err := objdumpEvalFast(goCmd, binary)
	if err != nil || strings.Contains(out, "\n") {
		return out, err
	}
	if os.Getenv("OROCHI_EVALFAST_BINARY") != "" {
		return "", fmt.Errorf("%s has no symbol for evalFast", binary)
	}
	if testing.Short() {
		return "", fmt.Errorf("the test binary has no symbol table and -short does not build another")
	}
	args := []string{"test", "-c", "-o", filepath.Join(t.TempDir(), "vm.test")}
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			if s.Key == "-tags" && s.Value != "" {
				args = append(args, "-tags", s.Value)
			}
		}
	}
	args = append(args, ".")
	if b, err := exec.Command(goCmd, args...).CombinedOutput(); err != nil {
		return "", fmt.Errorf("go %s: %v\n%s", strings.Join(args, " "), err, b)
	}
	return objdumpEvalFast(goCmd, args[3])
}

// asmSkipReason says why the machine code of this test binary is not the
// code to check, or "" when it is.
func asmSkipReason() string {
	if framestressBuild {
		return "framestress build: evalFast has its hooks"
	}
	if testing.CoverMode() != "" {
		return "coverage build: evalFast is instrumented"
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			switch s.Key {
			case "-race", "-msan", "-asan":
				if s.Value == "true" {
					return s.Key[1:] + " build: evalFast is instrumented"
				}
			}
		}
	}
	return ""
}

// TestEvalFastMachineCode checks the machine code of evalFast: no stack
// store on the way into the dispatch, and calls only from the OpCallNative
// case.
func TestEvalFastMachineCode(t *testing.T) {
	goarch, binary := runtime.GOARCH, os.Args[0]
	if b := os.Getenv("OROCHI_EVALFAST_BINARY"); b != "" {
		binary, goarch = b, os.Getenv("OROCHI_EVALFAST_GOARCH")
	} else if r := asmSkipReason(); r != "" {
		t.Skip(r)
	}
	if goarch != "amd64" && goarch != "arm64" {
		t.Skipf("no check for %q", goarch)
	}
	goCmd := goTool()
	if goCmd == "" {
		t.Skip("no go tool to disassemble with")
	}
	out, err := disassembleEvalFast(t, goCmd, binary)
	if err != nil {
		t.Skip(err)
	}
	insns, err := parseObjdump(out, goarch)
	if err != nil {
		t.Fatal(err)
	}
	if len(insns) < 1000 {
		t.Skipf("evalFast has %d instructions in %s: not the function to check", len(insns), binary)
	}
	for i := range insns {
		in := &insns[i]
		if in.kind == asmCall && inlinedHelper.MatchString(in.callee) {
			t.Skip("built without inlining (-gcflags=-N -l): evalFast is not the code to check")
		}
	}

	first, last, err := sourceRegion("ceval_fast.go", evalFastCallRegion)
	if err != nil {
		t.Fatalf("the allowed region of calls: %v (update evalFastCallRegion)", err)
	}
	rep := analyzeEvalFast(insns, goarch, func(file string, line int) bool {
		return file == "ceval_fast.go" && line >= first && line <= last
	})

	if len(rep.dispatch) == 0 {
		t.Fatalf("no indirect jump reachable from the entry of evalFast (%d instructions): the opcode switch is no longer a jump table; update this test", len(insns))
	}
	budget := evalFastDispatchStoreBudget[goarch]
	for _, d := range rep.dispatch {
		t.Logf("dispatch jump %s: %d instructions on the way in from the loop, %d stack stores (budget %d), and %d more after a change of the frame",
			d.jump, d.path, len(d.stores), budget, len(d.frameStores))
		if most := evalFastFrameStoreBudget[goarch]; len(d.frameStores) > most {
			t.Errorf("%d stack stores (budget %d) after a change of the frame: %v", len(d.frameStores), most, d.frameStores)
		}
		if len(d.stores) < budget {
			t.Logf("fewer stack stores than the budget of %d: lower evalFastDispatchStoreBudget[%q] to %d", budget, goarch, len(d.stores))
		}
		if len(d.stores) > budget {
			var b strings.Builder
			for _, s := range d.stores {
				fmt.Fprintf(&b, "\n\t%s", s)
			}
			t.Errorf("%d stack stores (budget %d) on the way into the dispatch jump %s, which every instruction runs through:%s\n"+
				"Go stores a value that is live across a call in the block that dominates its loads. A call in evalFast outside the\n"+
				"OpCallNative case (or more loop state than the registers hold) moves those stores to the dispatch. See DESIGN.md,\n"+
				"Execution, the calls of C functions: make every call from the OpCallNative case, or from a block that a goto reaches.",
				len(d.stores), budget, d.jump, b.String())
		}
	}
	nAllowed := 0
	for _, c := range rep.calls {
		if c.allowed {
			nAllowed++
			continue
		}
		t.Errorf("call to %s at %s is outside the OpCallNative case (ceval_fast.go:%d-%d): evalFast's calls must be made from that one region",
			c.insn.callee, c.insn, first, last)
	}
	if nAllowed == 0 {
		t.Errorf("no call from the OpCallNative case (ceval_fast.go:%d-%d) found: is the analysis still reading the right code?", first, last)
	}
	t.Logf("%d instructions on %s; %d calls that can return, in ceval_fast.go:%d-%d", len(insns), goarch, nAllowed, first, last)
}

// toyLine is a line of a made-up disassembly: a label, source position,
// and the text, where the operand of a branch is a label name.
type toyLine struct {
	label  string
	file   string
	line   int
	text   string
	branch string // label that the last operand names
}

// toyDump formats lines as `go tool objdump` prints them for goarch.
func toyDump(goarch string, lines []toyLine) string {
	addrs := map[string]uint64{}
	addr := uint64(0x1000)
	for _, l := range lines {
		if l.label != "" {
			addrs[l.label] = addr
		}
		addr += 4
	}
	var b strings.Builder
	b.WriteString("TEXT toy.evalFast(SB) /src/ceval_fast.go\n")
	addr = 0x1000
	for _, l := range lines {
		text := l.text
		if l.branch != "" {
			if goarch == "arm64" {
				text = fmt.Sprintf("%s %d(PC)", text, (int64(addrs[l.branch])-int64(addr))/4)
			} else {
				text = fmt.Sprintf("%s %#x", text, addrs[l.branch])
			}
		}
		fmt.Fprintf(&b, "  %s:%d\t%#x\t\t0000\t\t%s\t\t\t\n", l.file, l.line, addr, text)
		addr += 4
	}
	return b.String()
}

// toyEvalFast is a made-up evalFast: an entry, a loop head with a jump table,
// a case that only continues, a case with a call and a store of its own, a
// nested jump table in a case, and the stack check. head and entry add
// instructions to the loop head and the entry, frames to the place where a case
// that changes the frame comes back, call is the callee of the
// call in the call case, and callLine its source line.
func toyEvalFast(goarch string, entry, frames, head []string, callee string, callLine int) string {
	sp, store, load, jmp, ind, cond, call, ret := "RSP", "MOVD R3, %s", "MOVD %s, R4", "JMP", "JMP (R27)", "BHI", "CALL", "RET"
	if goarch == "amd64" {
		sp, store, load, ind, cond = "SP", "MOVQ AX, %s", "MOVQ %s, CX", "JMP 0(R11)(R9*8)", "JA"
	}
	slot := func(n int) string { return fmt.Sprintf("0x%x(%s)", 8*n, sp) }
	var l []toyLine
	add := func(label, file string, line int, text, branch string) {
		l = append(l, toyLine{label, file, line, text, branch})
	}
	add("", "ceval_fast.go", 22, "SUBQ $0x200, SP", "")
	if goarch == "amd64" {
		add("", "ceval_fast.go", 22, "JBE", "morestack")
	} else {
		add("", "ceval_fast.go", 22, "BLS", "morestack")
	}
	for _, e := range entry {
		add("", "ceval_fast.go", 30, e, "")
	}
	add("frames", "ceval_fast.go", 31, "ADD $1, R3, R3", "")
	for _, f := range frames {
		add("", "ceval_fast.go", 31, f, "")
	}
	add("head", "ceval_fast.go", 36, "MOVQ (R12), R9", "")
	add("", "ceval_fast.go", 37, "CMP $145, R9", "")
	add("", "ceval_fast.go", 37, cond, "default")
	for _, h := range head {
		add("", "ceval_fast.go", 32, h, "")
	}
	add("", "ceval_fast.go", 37, ind, "")
	add("nop", "ceval_fast.go", 40, "ADD $1, R2, R2", "")
	add("", "ceval_fast.go", 41, jmp, "head")
	add("return", "ceval_fast.go", 50, "ADD $1, R2, R2", "")
	add("", "ceval_fast.go", 51, jmp, "frames")
	add("callcase", "ceval_fast.go", 1543, fmt.Sprintf(store, slot(7)), "")
	add("", "ceval_fast.go", callLine, call+" "+callee+"(SB)", "")
	add("", "ceval_fast.go", 1590, fmt.Sprintf(load, slot(7)), "")
	add("", "ceval_fast.go", 1591, call+" runtime.gcWriteBarrier2(SB)", "")
	add("", "ceval_fast.go", 1592, jmp, "head")
	add("nested", "ceval_fast.go", 900, fmt.Sprintf(store, slot(9)), "")
	add("", "ceval_fast.go", 901, ind, "")
	add("default", "ceval_fast.go", 2061, call+" runtime.panicBounds(SB)", "")
	add("", "ceval_fast.go", 2062, ret, "")
	add("morestack", "ceval_fast.go", 22, call+" runtime.morestack_noctxt.abi0(SB)", "")
	// the code after morestack returns to the entry, which `go tool objdump`
	// prints as a jump to the function's symbol or, for the entry, as its address
	add("", "ceval_fast.go", 22, jmp, "entryLabel")
	l[0].label = "entryLabel"
	return toyDump(goarch, l)
}

func TestEvalFastAsmAnalysis(t *testing.T) {
	inRegion := func(file string, line int) bool { return file == "ceval_fast.go" && line >= 1543 && line <= 1594 }
	for _, goarch := range []string{"arm64", "amd64"} {
		store := "MOVD R3, 0x%x(RSP)"
		if goarch == "amd64" {
			store = "MOVQ AX, 0x%x(SP)"
		}
		st := func(off int) string { return fmt.Sprintf(store, off) }
		cases := []struct {
			name                string
			entry, frames, head []string
			callee              string
			callLine            int
			stores, frameStores int
			badCalls            int
			okCalls             int
		}{
			{"clean", nil, nil, nil, "vm.callNativeRun", 1585, 0, 0, 0, 1},
			{"stores at the entry run once", []string{st(0x10), st(0x18)}, nil, nil, "vm.callNativeRun", 1585, 0, 0, 0, 1},
			{"stores after a change of the frame", nil, []string{st(0x10), st(0x18)}, nil, "vm.callNativeRun", 1585, 0, 2, 0, 1},
			{"stores in the dispatch", nil, nil, []string{st(0x20), st(0x28), st(0x30)}, "vm.callNativeRun", 1585, 3, 0, 0, 1},
			{"a call outside the region", nil, nil, nil, "vm.helper", 1528, 0, 0, 1, 0},
			{"entry, frames and dispatch", []string{st(0x10)}, []string{st(0x18)}, []string{st(0x20)}, "vm.callNativeRun", 1590, 1, 1, 0, 1},
		}
		for _, c := range cases {
			t.Run(goarch+"/"+c.name, func(t *testing.T) {
				dump := toyEvalFast(goarch, c.entry, c.frames, c.head, c.callee, c.callLine)
				insns, err := parseObjdump(dump, goarch)
				if err != nil {
					t.Fatal(err)
				}
				rep := analyzeEvalFast(insns, goarch, inRegion)
				if len(rep.dispatch) != 1 {
					t.Fatalf("%d dispatch jumps found, want 1 (the nested jump table is in a case, not reachable from the entry)", len(rep.dispatch))
				}
				if got := len(rep.dispatch[0].stores); got != c.stores {
					t.Errorf("%d stack stores on the way into the dispatch, want %d: %v", got, c.stores, rep.dispatch[0].stores)
				}
				if got := len(rep.dispatch[0].frameStores); got != c.frameStores {
					t.Errorf("%d stack stores after a change of the frame, want %d: %v", got, c.frameStores, rep.dispatch[0].frameStores)
				}
				bad, ok := 0, 0
				for _, cs := range rep.calls {
					if cs.allowed {
						ok++
					} else {
						bad++
					}
				}
				if bad != c.badCalls || ok != c.okCalls {
					t.Errorf("calls: %d outside the region and %d inside, want %d and %d (%v)", bad, ok, c.badCalls, c.okCalls, rep.calls)
				}
			})
		}
	}
}

// TestEvalFastAsmStackStore checks what counts as a store to the stack.
func TestEvalFastAsmStackStore(t *testing.T) {
	for _, c := range []struct {
		goarch, text string
		want         bool
	}{
		{"arm64", "MOVD R3, 320(RSP)", true},
		{"arm64", "MOVD.W R30, -16(RSP)", true},
		{"arm64", "STP (R0, R1), 16(RSP)", true},
		{"arm64", "FMOVD F0, 8(RSP)", true},
		{"arm64", "MOVD 320(RSP), R3", false},
		{"arm64", "LDP 16(RSP), (R0, R1)", false},
		{"arm64", "MOVD R3, 8(R5)", false},
		{"arm64", "STP (R29, R30), -8(R20)", false},
		{"arm64", "ADD $16, RSP, R3", false},
		{"amd64", "MOVQ DI, 0x228(SP)", true},
		{"amd64", "MOVQ $0x0, 0x28(SP)", true},
		{"amd64", "MOVUPS X0, 0x40(SP)", true},
		{"amd64", "INCQ 0x20(SP)", true},
		{"amd64", "MOVQ 0x228(SP), DI", false},
		{"amd64", "LEAQ 0x40(SP), DI", false},
		{"amd64", "CMPQ 0x40(SP), DI", false},
		{"amd64", "MOVQ DI, 0x8(R14)", false},
	} {
		op, rest, _ := strings.Cut(c.text, " ")
		in := asmInsn{text: c.text, op: op, args: splitOperands(rest)}
		if got := isStackStore(&in, c.goarch); got != c.want {
			t.Errorf("%s %q: store %v, want %v", c.goarch, c.text, got, c.want)
		}
	}
}
