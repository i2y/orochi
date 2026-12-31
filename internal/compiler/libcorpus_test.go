package compiler

import (
	"bufio"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/cpytest"
	"github.com/i2y/orochi/internal/pyerr"
)

type astReply struct {
	Tree  json.RawMessage `json:"tree"`
	Error any             `json:"error"`
}

func startBatch(t testing.TB, script string, files []string, sources [][]byte) (*bufio.Scanner, func()) {
	t.Helper()
	cmd := cpytest.Command(t, "-c", script)
	if strings.HasSuffix(script, ".py") {
		cmd = cpytest.Command(t, script)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		enc := json.NewEncoder(stdin)
		for i, f := range files {
			enc.Encode(oracleRequest{Source: hex.EncodeToString(sources[i]), Filename: f, Mode: "exec"})
		}
		stdin.Close()
	}()
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 4096), 1<<30)
	return sc, func() { cmd.Wait() }
}

func compileSafely(mod ast.ModTy, filename string, src []byte) (co *bytecode.Code, ex *pyerr.Exception, panicv any) {
	defer func() { panicv = recover() }()
	co, ex = Compile(mod, filename, "exec", nil, 0, src, nil)
	return
}

func TestLibCorpusOracle(t *testing.T) {
	root := filepath.Join("..", "..", "third_party", "cpython-src", "Lib")
	if _, err := os.Stat(root); err != nil {
		t.Skip("CPython source not present")
	}
	var files []string
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".py") {
			base := filepath.Base(path)
			if !strings.HasPrefix(base, "bad") {
				files = append(files, path)
			}
		}
		return nil
	})
	if testing.Short() {
		files = files[:min(len(files), 100)]
	}
	sources := make([][]byte, len(files))
	keep := files[:0]
	keepsrc := sources[:0]
	for i, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		keep = append(keep, f)
		keepsrc = append(keepsrc, b)
		sources[i] = b
	}
	files, sources = keep, keepsrc
	astscan, waitAST := startBatch(t, cpytest.ASTJSON, files, sources)
	oraclescan, waitOracle := startBatch(t, "oracle.py", files, sources)
	var matched, rejected, compileErrors, different, exact int
	var examples, compileExamples, registers, packed []string
	defer func(pack func(*bytecode.Code)) { packRegisters = pack }(packRegisters)
	file := ""
	packRegisters = func(co *bytecode.Code) {
		before := *co
		before.Instrs, before.Handlers = slices.Clone(co.Instrs), slices.Clone(co.Handlers)
		bytecode.CompactRegisters(co)
		if err := checkPacking(&before, co); err != nil {
			packed = append(packed, fmt.Sprintf("%s: %s: %v", file, co.QualName, err))
		}
	}
	for i, f := range files {
		if !astscan.Scan() {
			t.Fatalf("AST oracle stopped at %s: %v", f, astscan.Err())
		}
		if !oraclescan.Scan() {
			t.Fatalf("compile oracle stopped at %s: %v", f, oraclescan.Err())
		}
		var ar astReply
		if err := json.Unmarshal(astscan.Bytes(), &ar); err != nil {
			t.Fatalf("%s AST reply: %v", f, err)
		}
		var or oracleReply
		if err := json.Unmarshal(oraclescan.Bytes(), &or); err != nil {
			t.Fatalf("%s oracle reply: %v", f, err)
		}
		if ar.Error != nil || or.Error != nil {
			rejected++
			continue
		}
		n, err := ast.FromJSON(ar.Tree)
		if err != nil {
			compileErrors++
			if len(compileExamples) < 30 {
				compileExamples = append(compileExamples, f+": ast.FromJSON: "+err.Error())
			}
			continue
		}
		file = f
		co, ex, panicv := compileSafely(n.(ast.ModTy), f, sources[i])
		if panicv != nil {
			compileErrors++
			if len(compileExamples) < 30 {
				compileExamples = append(compileExamples, fmt.Sprintf("%s: panic: %v", f, panicv))
			}
			continue
		}
		if ex != nil {
			compileErrors++
			if len(compileExamples) < 30 {
				compileExamples = append(compileExamples, fmt.Sprintf("%s: %s: %s", f, ex.Type, ex.Msg))
			}
			continue
		}
		if err := bytecode.Validate(co); err != nil {
			compileErrors++
			if len(compileExamples) < 30 {
				compileExamples = append(compileExamples, f+": invalid: "+err.Error())
			}
			continue
		}
		got := orochiOracleCode(co)
		registers = append(registers, manyRegisters(f+": <module>", or.Codes[0], got)...)
		diffs := diffOracle("<module>", or.Codes[0], got)
		if len(diffs) == 0 {
			exact++
			matched++
		} else {
			different++
			if len(examples) < 20 {
				examples = append(examples, fmt.Sprintf("%s: %d differences; first: %s", f, len(diffs), diffs[0]))
			}
		}
	}
	waitAST()
	waitOracle()
	t.Logf("Lib corpus: %d files; %d exact, %d different, %d compile errors, %d rejected by CPython", len(files), exact, different, compileErrors, rejected)
	if len(registers) != 0 {
		t.Errorf("%d code objects need too many registers", len(registers))
	}
	for _, x := range registers[:min(len(registers), 20)] {
		t.Error(x)
	}
	for _, x := range packed[:min(len(packed), 20)] {
		t.Error(x)
	}
	for _, x := range compileExamples {
		t.Error(x)
	}
	for _, x := range examples {
		t.Error(x)
	}
}
