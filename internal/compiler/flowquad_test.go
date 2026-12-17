package compiler

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/parser"
)

// referenceDuplicateExitBlocks is the pass as it was before it was made
// linear: it splits the code into blocks again for every jump it resolves
// and visits every handler for every copy. It is the oracle for the fast one.
func referenceDuplicateExitBlocks(instrs []bytecode.Instr, positions []bytecode.Position, handlers []bytecode.Handler) ([]bytecode.Instr, []bytecode.Position, []bytecode.Handler) {
	resolve := func(instrs []bytecode.Instr, positions []bytecode.Position, handlers []bytecode.Handler, pc int) int {
		blocks := splitLineBlocks(instrs, handlers)
		blockAt := make([]int, len(instrs))
		for bi, b := range blocks {
			for at := b.start; at < b.end; at++ {
				blockAt[at] = bi
			}
		}
		seen := make(map[int]bool)
		for pc >= 0 && pc < len(instrs) && !seen[pc] {
			seen[pc] = true
			b := blocks[blockAt[pc]]
			trampoline := true
			for at := b.start; at < b.end; at++ {
				op := instrs[at].Op
				if positions[at].Line >= 0 || (op != bytecode.OpNop && op != bytecode.OpJump && op != bytecode.OpJumpBackward) {
					trampoline = false
					break
				}
			}
			last := instrs[b.end-1]
			next, ok := jumpTarget(last)
			if !trampoline || !ok || !isUnconditionalJump(last.Op) {
				return pc
			}
			pc = int(next)
		}
		return pc
	}
	n := len(instrs)
	if n == 0 {
		return instrs, positions, handlers
	}
	blocks := splitLineBlocks(instrs, handlers)
	blockAt := make([]int, n)
	for bi, b := range blocks {
		for pc := b.start; pc < b.end; pc++ {
			blockAt[pc] = bi
		}
	}
	outI := append([]bytecode.Instr(nil), instrs...)
	outP := append([]bytecode.Position(nil), positions...)
	for _, b := range blocks {
		last := outI[b.end-1]
		targetPC, ok := jumpTarget(last)
		if !ok || int(targetPC) < 0 || int(targetPC) >= n {
			continue
		}
		targetPC = int32(resolve(outI, outP, handlers, int(targetPC)))
		if int(targetPC) < 0 || int(targetPC) >= n {
			continue
		}
		tb := blockAt[targetPC]
		target := blocks[tb]
		if target.preds <= 1 || !blockHasNoLineno(positions, target) || !isScopeExit(outI[target.end-1].Op) {
			continue
		}
		copyAt := len(outI)
		for pc := target.start; pc < target.end; pc++ {
			outI = append(outI, outI[pc])
			outP = append(outP, outP[pc])
		}
		outP[copyAt] = outP[b.end-1]
		for _, h := range handlers {
			lo := max(int(h.Start), target.start)
			hi := min(int(h.End), target.end)
			if lo < hi {
				handlers = append(handlers, bytecode.Handler{
					Start:  int32(copyAt + lo - target.start),
					End:    int32(copyAt + hi - target.start),
					Target: h.Target,
					Reg:    h.Reg,
					Lasti:  h.Lasti,
				})
			}
		}
		switch last.Op {
		case bytecode.OpJump, bytecode.OpJumpBackward:
			outI[b.end-1].A = int32(copyAt)
		case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone:
			outI[b.end-1].B = int32(copyAt)
		case bytecode.OpForIter, bytecode.OpSend:
			outI[b.end-1].C = int32(copyAt)
		}
	}
	return outI, outP, handlers
}

// The pass that duplicates exits without a line gives what the quadratic one
// gave, over the code of the standard library and over code that has more
// than one handler around an exit.
func TestDuplicateExitBlocksMatchesReference(t *testing.T) {
	root := filepath.Join("..", "..", "third_party", "cpython-src", "Lib")
	if _, err := os.Stat(root); err != nil {
		t.Skip("CPython source not present")
	}
	var sources []string
	for _, s := range []string{
		"def f(a):\n try:\n  try:\n   if a: return 1\n  finally:\n   g()\n except E:\n  pass\n finally:\n  h()\n",
		"def f(a):\n for x in a:\n  with x:\n   if x: break\n   try: g()\n   except E: continue\n  else: return 2\n",
		"async def f(a):\n async with a:\n  async for x in a:\n   try:\n    if x: return\n   finally:\n    await g()\n",
	} {
		sources = append(sources, s)
	}
	var files []string
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".py") && !strings.HasPrefix(filepath.Base(path), "bad") {
			files = append(files, path)
		}
		return nil
	})
	if testing.Short() {
		files = files[:min(len(files), 100)]
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		sources = append(sources, string(b))
	}
	var calls, copies int
	var mismatch string
	duplicateExitBlocks = func(instrs []bytecode.Instr, positions []bytecode.Position, handlers []bytecode.Handler) ([]bytecode.Instr, []bytecode.Position, []bytecode.Handler) {
		wantI, wantP, wantH := referenceDuplicateExitBlocks(
			append([]bytecode.Instr(nil), instrs...),
			append([]bytecode.Position(nil), positions...),
			append([]bytecode.Handler(nil), handlers...))
		gotI, gotP, gotH := duplicateExitBlocksWithoutLineno(instrs, positions, handlers)
		calls++
		copies += len(wantI) - len(instrs)
		if mismatch == "" && !(reflect.DeepEqual(wantI, gotI) && reflect.DeepEqual(wantP, gotP) && reflect.DeepEqual(wantH, gotH)) {
			mismatch = fmt.Sprintf("code of %d instructions: got %d instructions and %d handlers, want %d and %d",
				len(instrs), len(gotI), len(gotH), len(wantI), len(wantH))
		}
		return gotI, gotP, gotH
	}
	defer func() { duplicateExitBlocks = duplicateExitBlocksWithoutLineno }()
	for _, src := range sources {
		mod, exc := parser.ParseString([]byte(src), "<test>", parser.Py_file_input, nil, nil)
		if exc != nil {
			continue
		}
		func() {
			defer func() { recover() }()
			Compile(mod, "<test>", "exec", nil, 0, []byte(src), nil)
		}()
	}
	if mismatch != "" {
		t.Error(mismatch)
	}
	if copies == 0 {
		t.Errorf("no exit was copied in %d code objects: the comparison tests nothing", calls)
	}
	t.Logf("%d code objects, %d instructions copied", calls, copies)
}
