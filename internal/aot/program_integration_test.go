package aot_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/internal/aot"
	"github.com/i2y/orochi/stdlib"
)

// runtimeProgramOptions takes the import-system facts from orochi itself,
// as PickProgram's contract requires: internal/aot does not import
// internal/vm.
func runtimeProgramOptions(t *testing.T, it *orochi.Interpreter) aot.ProgramOptions {
	t.Helper()
	var opts aot.ProgramOptions
	err := it.Run(context.Background(), func(th *orochi.Thread) error {
		collect := func(expr string, dst *[]string) error {
			obj, err := th.Eval(expr)
			if err != nil {
				return err
			}
			return th.Iter(obj, func(item orochi.Object) error {
				s, err := th.String(item)
				if err != nil {
					return err
				}
				*dst = append(*dst, s)
				return nil
			})
		}
		if err := collect("__import__('sys').builtin_module_names", &opts.BuiltinModules); err != nil {
			return fmt.Errorf("builtin_module_names: %w", err)
		}
		if err := collect("__import__('sys').stdlib_module_names", &opts.StdlibModules); err != nil {
			return fmt.Errorf("stdlib_module_names: %w", err)
		}
		if err := collect("__import__('_imp')._frozen_module_names()", &opts.FrozenModules); err != nil {
			return fmt.Errorf("_frozen_module_names: %w", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return opts
}

func startProgramInterpreter(t *testing.T, stdout, stderr *bytes.Buffer) *orochi.Interpreter {
	t.Helper()
	it, err := orochi.New(orochi.Options{
		Stdin:  strings.NewReader(""),
		Stdout: stdout,
		Stderr: stderr,
		Stdlib: stdlib.FS,
	})
	if err != nil {
		t.Fatalf("orochi.New: %v", err)
	}
	return it
}

func closeProgramInterpreter(t *testing.T, it *orochi.Interpreter, stderr *bytes.Buffer) {
	t.Helper()
	if err := it.Close(); err != nil {
		t.Fatalf("Close: %v\nstderr:\n%s", err, stderr.String())
	}
}

func rootRelativeFile(root, file string) (string, bool) {
	rootReal, err := filepath.EvalSymlinks(root)
	if err != nil {
		rootReal = root
	}
	fileReal, err := filepath.EvalSymlinks(file)
	if err != nil {
		fileReal = file
	}
	rel, err := filepath.Rel(rootReal, fileReal)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

// moduleSnapshot is appended to an entry after picking it. It prints
// sys.modules[name].__file__ while the RunFile metadata of __main__ is
// still present (Interpreter.RunFile restores that metadata when it
// returns). __import__ is deliberately dynamic: the snapshot adds no import
// for static discovery to follow.
const moduleSnapshot = `
for __snapshot_n, __snapshot_m in list(__import__('sys').modules.items()):
    __snapshot_f = getattr(__snapshot_m, '__file__', None)
    if isinstance(__snapshot_f, str):
        print('AOTMODULE\t' + __snapshot_n + '\t' + __snapshot_f)
`

// filesPrintedFromRoot parses the snapshot's sys.modules[name].__file__
// lines, prints those inside the root through the test log, and returns
// them as a set.
func filesPrintedFromRoot(t *testing.T, stdout, root string) map[string]bool {
	t.Helper()
	files := map[string]bool{}
	for line := range strings.Lines(stdout) {
		line = strings.TrimSuffix(line, "\n")
		parts := strings.Split(line, "\t")
		if len(parts) != 3 || parts[0] != "AOTMODULE" {
			continue
		}
		if rel, ok := rootRelativeFile(root, parts[2]); ok {
			files[rel] = true
		}
	}
	t.Logf("sys.modules files under the root: %v", sortedKeys(files))
	return files
}

// TestProgramDiscoveryAgainstRuntime runs every test tree's entry with
// orochi in process and checks that the files loaded from the root are
// exactly the files static discovery picked. In particular, no import that
// discovery did not follow is loaded from the root.
func TestProgramDiscoveryAgainstRuntime(t *testing.T) {
	for _, c := range programTreeCases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			root := writeProgramTree(t, c)
			entry := filepath.Join(root, filepath.FromSlash(c.entry))
			var stdout, stderr bytes.Buffer
			it := startProgramInterpreter(t, &stdout, &stderr)
			defer closeProgramInterpreter(t, it, &stderr)

			opts := runtimeProgramOptions(t, it)
			prog, err := aot.PickProgram(entry, opts)
			if err != nil {
				t.Fatalf("PickProgram: %v", err)
			}
			original, err := os.ReadFile(entry)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(entry, append(original, []byte(moduleSnapshot)...), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := it.RunFile(context.Background(), entry); err != nil {
				t.Fatalf("RunFile: %v\nstdout:\n%s\nstderr:\n%s", err, stdout.String(), stderr.String())
			}
			got := filesPrintedFromRoot(t, stdout.String(), root)
			want := map[string]bool{}
			for _, m := range prog.Modules {
				want[m.Path] = true
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("files loaded from the root = %v, want the picked files %v\nprogram:\n%s", sortedKeys(got), sortedKeys(want), prog.String())
			}
		})
	}
}

func sortedKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for key := range set {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}
