package aot_test

import (
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/aot"
	"github.com/i2y/orochi/internal/bytecode"
)

// programTreeCase is one file tree. The integration test at the end of
// this file runs the entry of every case with orochi itself.
type programTreeCase struct {
	name  string
	entry string
	files map[string]string
	// links are symbolic links inside the tree: link path -> target path.
	// The target may be outside the root.
	links map[string]string
}

var programTreeCases = []programTreeCase{
	{
		name:  "packages-relative-dotted",
		entry: "app.py",
		files: map[string]string{
			"app.py": `import pkg.sub.use
import pkg.sub.use as use
from pkg import f as pf

def run(n: int) -> int:
    return use.g(n) + pf(n)
`,
			"pkg/__init__.py": `from .core import f
`,
			"pkg/core.py": `def f(n: int) -> int:
    return n + 5
`,
			"pkg/sub/__init__.py": ``,
			"pkg/sub/use.py": `from ..core import f as cf
from . import sibling

def g(n: int) -> int:
    return cf(n) + sibling.h(n)
`,
			"pkg/sub/sibling.py": `def h(n: int) -> int:
    return n * 3
`,
		},
	},
	{
		name:  "namespace-package",
		entry: "app.py",
		files: map[string]string{
			"app.py": `from ns import mod

def run(n: int) -> int:
    return mod.f(n)
`,
			"ns/mod.py": `def f(n: int) -> int:
    return n + 4
`,
		},
	},
	{
		name:  "namespace-loses-to-stdlib",
		entry: "app.py",
		files: map[string]string{
			// email has no __init__.py in the root, so it is only a
			// namespace package here. The standard library's regular email
			// package wins; email.mime exists there, so the entry runs.
			"app.py": `import email.mime
`,
			"email/mime/__init__.py": `# not the file the import system loads`,
		},
	},
	{
		name:  "shadowing",
		entry: "app.py",
		files: map[string]string{
			"app.py": `import json
import math
import os

def run(n: int) -> int:
    return json.f(n)
`,
			"json.py": `def f(n: int) -> int:
    return n + 6
`,
			"math.py": `def f(n: int) -> int:
    return n + 7
`,
			"os.py": `def f(n: int) -> int:
    return n + 8
`,
		},
	},
	{
		name:  "import-contexts",
		entry: "app.py",
		files: map[string]string{
			"app.py": `import math
import os
import json

if True:
    import top_if

try:
    import top_try
except ImportError:
    pass

def setup(flag: bool) -> bool:
    if flag:
        import inside_if
    try:
        import inside_try
    except ImportError:
        pass
    try:
        import missing_inside
    except ImportError:
        import inside_except
    return flag

def other() -> bool:
    import inside_func
    return True

try:
    import missing_total
except ImportError:
    pass
setup(True)
other()
`,
			"top_if.py":        ``,
			"top_try.py":       ``,
			"inside_if.py":     ``,
			"inside_try.py":    ``,
			"inside_except.py": ``,
			"inside_func.py":   ``,
		},
	},
	{
		name:  "aliases-reexports",
		entry: "app.py",
		files: map[string]string{
			"app.py": `from mid import f as h
import base as b

def run(n: int) -> int:
    return h(n) + b.f(n)
`,
			"mid.py": `from base import f as f
`,
			"base.py": `def f(n: int) -> int:
    return n + 3
`,
		},
	},
	{
		name:  "double-binding",
		entry: "app.py",
		files: map[string]string{
			"app.py": `from base import f
f = 1

def call(n: int) -> int:
    return f(n)
`,
			"base.py": `def f(n: int) -> int:
    return n
`,
		},
	},
	{
		name:  "global-store",
		entry: "app.py",
		files: map[string]string{
			"app.py": `from base import f

def evil() -> bool:
    global f
    f = 1
    return True

def call(n: int) -> int:
    return f(n)
`,
			"base.py": `def f(n: int) -> int:
    return n
`,
		},
	},
	{
		name:  "star-import",
		entry: "app.py",
		files: map[string]string{
			"app.py": `from base import *

def call(n: int) -> int:
    return f(n)
`,
			"base.py": `def f(n: int) -> int:
    return n
`,
		},
	},
	{
		name:  "import-cycle-calls",
		entry: "app.py",
		files: map[string]string{
			"app.py": `import ca

def start(n: int) -> int:
    return ca.fa(n)
`,
			"ca.py": `import cb

def fa(n: int) -> int:
    if n <= 0:
        return 0
    return cb.fb(n - 1) + 1
`,
			"cb.py": `import ca

def fb(n: int) -> int:
    if n <= 0:
        return 0
    return ca.fa(n - 1) + 1
`,
		},
	},
	{
		name:  "entry-imported-under-own-name",
		entry: "selfapp.py",
		files: map[string]string{
			"selfapp.py": `import helper

def f(n: int) -> int:
    if n <= 0:
        return 0
    return helper.g(n - 1) + 1
`,
			"helper.py": `import selfapp

def g(n: int) -> int:
    if n <= 0:
        return 0
    return selfapp.f(n - 1) + 1
`,
		},
	},
	{
		name:  "callee-rejected",
		entry: "app.py",
		files: map[string]string{
			"app.py": `from badmod import bad
import badmod

def call(n: int) -> int:
    return bad(n)

def call2(n: int) -> int:
    return badmod.bad(n)
`,
			"badmod.py": `def bad(n: int) -> int:
    return n[0]
`,
		},
	},
	{
		name:  "module-call",
		entry: "app.py",
		files: map[string]string{
			"app.py": `if True:
    import kernels

def run(n: int) -> int:
    return kernels.f(n)
`,
			"kernels.py": `def f(n: int) -> int:
    return n + 1
`,
		},
	},
	{
		name:  "nested-module-call",
		entry: "app.py",
		files: map[string]string{
			"app.py": `import a.b

def run(n: int) -> int:
    return a.b.f(n)
`,
			"a/__init__.py": ``,
			"a/b.py": `def f(n: int) -> int:
    return n + 1
`,
		},
	},
	{
		name:  "relative-in-script",
		entry: "app.py",
		files: map[string]string{
			"app.py": `def setup() -> bool:
    from . import helper
    return True
`,
			"helper.py": ``,
		},
	},
	{
		name:  "package-before-module",
		entry: "app.py",
		files: map[string]string{
			"app.py": `import choice

def run(n: int) -> int:
    return choice.f(n)
`,
			"choice/__init__.py": `def f(n: int) -> int:
    return n + 1
`,
			"choice.py": `def f(n: int) -> int:
    return n + 100
`,
		},
	},
	{
		name:  "dynamic-import",
		entry: "app.py",
		files: map[string]string{
			"app.py": `def setup() -> bool:
    __import__('dyn')
    return True
`,
			"dyn.py": ``,
		},
	},
}

func programCase(t *testing.T, name string) programTreeCase {
	t.Helper()
	for _, c := range programTreeCases {
		if c.name == name {
			return c
		}
	}
	t.Fatalf("no program tree case %q", name)
	return programTreeCase{}
}

func writeProgramTree(t *testing.T, c programTreeCase) string {
	t.Helper()
	root := t.TempDir()
	for name, src := range c.files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := mkdirAll(filepath.Dir(path)); err != nil {
			t.Fatal(err)
		}
		if err := writeFile(path, src); err != nil {
			t.Fatal(err)
		}
	}
	for name, target := range c.links {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := mkdirAll(filepath.Dir(path)); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// These small wrappers keep os out of the table literal above.
func mkdirAll(dir string) error        { return os.MkdirAll(dir, 0o755) }
func writeFile(path, src string) error { return os.WriteFile(path, []byte(src), 0o644) }

func unitProgramOptions() aot.ProgramOptions {
	return aot.ProgramOptions{
		BuiltinModules: []string{"math", "sys", "builtins", "_imp"},
		FrozenModules: []string{
			"os", "abc", "codecs", "io", "zipimport", "importlib.util", "importlib.machinery", "runpy",
		},
		StdlibModules: []string{
			"json", "email", "os", "math", "sys", "abc", "importlib", "runpy",
		},
	}
}

func pickProgramCase(t *testing.T, name string) (*aot.Program, string) {
	t.Helper()
	c := programCase(t, name)
	root := writeProgramTree(t, c)
	prog, err := aot.PickProgram(filepath.Join(root, filepath.FromSlash(c.entry)), unitProgramOptions())
	if err != nil {
		t.Fatalf("PickProgram: %v", err)
	}
	return prog, root
}

func modulePaths(prog *aot.Program) []string {
	var out []string
	for _, m := range prog.Modules {
		out = append(out, m.Path)
	}
	sort.Strings(out)
	return out
}

func requireModulePaths(t *testing.T, prog *aot.Program, want ...string) {
	t.Helper()
	got := modulePaths(prog)
	sort.Strings(want)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("module paths = %v, want %v", got, want)
	}
}

func findProgramModule(t *testing.T, prog *aot.Program, path string) *aot.ProgramModule {
	t.Helper()
	for _, m := range prog.Modules {
		if m.Path == path {
			return m
		}
	}
	t.Fatalf("no module %s in %v", path, modulePaths(prog))
	return nil
}

func verdictOf(t *testing.T, prog *aot.Program, path, qualname string) *aot.Verdict {
	t.Helper()
	m := findProgramModule(t, prog, path)
	v := m.Report.Verdict(qualname)
	if v == nil {
		t.Fatalf("no verdict %s in %s", qualname, path)
	}
	return v
}

func requireAccepted(t *testing.T, prog *aot.Program, path, qualname string) *aot.Function {
	t.Helper()
	v := verdictOf(t, prog, path, qualname)
	if !v.Accepted {
		t.Fatalf("%s:%s rejected [%s] line %d: %s", path, qualname, v.Reason, v.At, v.Message)
	}
	return v.Func
}

func requireRejected(t *testing.T, prog *aot.Program, path, qualname string, reason aot.Reason) *aot.Verdict {
	t.Helper()
	v := verdictOf(t, prog, path, qualname)
	if v.Accepted || v.Reason != reason {
		t.Fatalf("%s:%s accepted=%v reason=%q, want rejection %q (message %q)", path, qualname, v.Accepted, v.Reason, reason, v.Message)
	}
	return v
}

func unfollowed(prog *aot.Program, name string) []aot.UnfollowedImport {
	var out []aot.UnfollowedImport
	for _, u := range prog.Unfollowed {
		if u.Name == name {
			out = append(out, u)
		}
	}
	return out
}

func requireUnfollowed(t *testing.T, prog *aot.Program, name string, reason aot.ImportReason) {
	t.Helper()
	for _, u := range unfollowed(prog, name) {
		if u.Reason == reason {
			return
		}
	}
	t.Fatalf("no unfollowed import %s with reason %s in %#v", name, reason, prog.Unfollowed)
}

func callsOf(f *aot.Function) []*aot.Call {
	var out []*aot.Call
	for i := range f.Instrs {
		if f.Instrs[i].Call != nil {
			out = append(out, f.Instrs[i].Call)
		}
	}
	return out
}

func globalOf(f *aot.Function, name string) *aot.Global {
	for i := range f.Globals {
		if f.Globals[i].Name == name {
			return &f.Globals[i]
		}
	}
	return nil
}

func TestProgramPackagesRelativeAndDotted(t *testing.T) {
	prog, _ := pickProgramCase(t, "packages-relative-dotted")
	requireModulePaths(t, prog,
		"app.py", "pkg/__init__.py", "pkg/core.py", "pkg/sub/__init__.py", "pkg/sub/use.py", "pkg/sub/sibling.py")
	if len(prog.Unfollowed) != 0 {
		t.Fatalf("unexpected unfollowed imports: %#v", prog.Unfollowed)
	}
	run := requireAccepted(t, prog, "app.py", "run")
	requireAccepted(t, prog, "pkg/sub/use.py", "g")
	requireAccepted(t, prog, "pkg/core.py", "f")
	requireAccepted(t, prog, "pkg/sub/sibling.py", "h")

	g := globalOf(run, "use")
	if g == nil || g.Kind != aot.GlobalModule {
		t.Fatalf("global use = %#v, want a program module", g)
	}
	if g.Module == nil || g.Module.Path != "pkg/sub/use.py" {
		t.Fatalf("use resolves to module %#v, want pkg/sub/use.py", g.Module)
	}
	if len(g.Attrs) != 1 || g.Attrs[0] != "g" || len(g.AttrFuncs) != 1 || g.AttrFuncs[0] == nil {
		t.Fatalf("use attrs = %v funcs %v, want g linked", g.Attrs, g.AttrFuncs)
	}
	calls := callsOf(run)
	if len(calls) != 2 {
		t.Fatalf("run calls = %#v, want two", calls)
	}
	var callNames []string
	for _, c := range calls {
		if c.Kind != aot.CallFunc || c.Func == nil {
			t.Fatalf("run call %#v is not a linked function call", c)
		}
		callNames = append(callNames, c.Name)
	}
	sort.Strings(callNames)
	if strings.Join(callNames, ",") != "pkg.core:f,pkg.sub.use:g" {
		t.Fatalf("run call names = %v, want pkg.core:f and pkg.sub.use:g", callNames)
	}
	pf := globalOf(run, "pf")
	if pf == nil || pf.Kind != aot.GlobalFunc || pf.Func == nil || pf.Func.Filename != "pkg/core.py" {
		t.Fatalf("pf = %#v, want the function re-exported through pkg/__init__.py", pf)
	}
	useG := requireAccepted(t, prog, "pkg/sub/use.py", "g")
	wantCallees := []string{"pkg.core:f", "pkg.sub.sibling:h"}
	if strings.Join(useG.Callees, ",") != strings.Join(wantCallees, ",") {
		t.Fatalf("g callees = %v, want %v", useG.Callees, wantCallees)
	}
}

func TestProgramNamespacePackage(t *testing.T) {
	prog, _ := pickProgramCase(t, "namespace-package")
	requireModulePaths(t, prog, "app.py", "ns/mod.py")
	run := requireAccepted(t, prog, "app.py", "run")
	g := globalOf(run, "mod")
	if g == nil || g.Kind != aot.GlobalModule || g.Module == nil || g.Module.Path != "ns/mod.py" {
		t.Fatalf("mod global = %#v, want ns/mod.py as a module", g)
	}
}

func TestProgramNamespaceLosesToStdlib(t *testing.T) {
	prog, _ := pickProgramCase(t, "namespace-loses-to-stdlib")
	requireModulePaths(t, prog, "app.py")
	requireUnfollowed(t, prog, "email.mime", aot.ImportStdlib)
}

func TestProgramShadowing(t *testing.T) {
	prog, _ := pickProgramCase(t, "shadowing")
	requireModulePaths(t, prog, "app.py", "json.py")
	requireUnfollowed(t, prog, "math", aot.ImportBuiltin)
	requireUnfollowed(t, prog, "os", aot.ImportFrozen)
	requireAccepted(t, prog, "app.py", "run")
	requireAccepted(t, prog, "json.py", "f")
}

func TestProgramImportContextsAndUnfollowed(t *testing.T) {
	prog, _ := pickProgramCase(t, "import-contexts")
	requireModulePaths(t, prog,
		"app.py", "top_if.py", "top_try.py", "inside_if.py", "inside_try.py", "inside_except.py", "inside_func.py")
	requireUnfollowed(t, prog, "math", aot.ImportBuiltin)
	requireUnfollowed(t, prog, "os", aot.ImportFrozen)
	requireUnfollowed(t, prog, "json", aot.ImportStdlib)
	requireUnfollowed(t, prog, "missing_inside", aot.ImportNotFound)
	requireUnfollowed(t, prog, "missing_total", aot.ImportNotFound)
}

// TestProgramBrokenModules checks the modules that do not compile: their
// imports are not followed, the rest of the program is picked, and only a
// broken entry is an error.
func TestProgramBrokenModules(t *testing.T) {
	root := t.TempDir()
	for name, src := range map[string]string{
		"app.py":          "import good\ntry:\n    import bad\nexcept SyntaxError:\n    pass\nimport bad\nimport pkg.mod\nfrom ret import f\n\ndef run(x: int) -> int:\n    return good.g(x)\n\ndef no(x: int) -> int:\n    return bad.g(x)\nimport null\n",
		"null.py":         "x = 1\n\x00def f(x: int) -> int: return x\n",
		"good.py":         "def g(x: int) -> int:\n    return x + 1\n",
		"bad.py":          "def g(x: int) -> int:\n    return x +\n",
		"ret.py":          "return 1\n",
		"pkg/mod.py":      "X = 1\n",
		"pkg/__init__.py": "print 'python 2'\n",
	} {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := mkdirAll(filepath.Dir(path)); err != nil {
			t.Fatal(err)
		}
		if err := writeFile(path, src); err != nil {
			t.Fatal(err)
		}
	}
	prog, err := aot.PickProgram(filepath.Join(root, "app.py"), unitProgramOptions())
	if err != nil {
		t.Fatalf("PickProgram: %v", err)
	}
	requireModulePaths(t, prog, "app.py", "good.py")
	for _, name := range []string{"bad", "pkg.mod", "ret", "null"} {
		requireUnfollowed(t, prog, name, aot.ImportSyntaxError)
	}
	requireAccepted(t, prog, "app.py", "run")
	for _, v := range prog.Modules[0].Report.Verdicts {
		if v.QualName == "no" && v.Accepted {
			t.Errorf("a function that calls a function of a broken module is accepted")
		}
	}
	var broken []string
	for _, m := range prog.Broken {
		broken = append(broken, m.Path+": "+m.Error())
	}
	want := []string{
		"bad.py: SyntaxError: invalid syntax (bad.py, line 2)",
		"pkg/__init__.py: SyntaxError: Missing parentheses in call to 'print'. Did you mean print(...)? (pkg/__init__.py, line 1)",
		"ret.py: SyntaxError: 'return' outside function (ret.py, line 1)",
		"null.py: SyntaxError: source code string cannot contain null bytes",
	}
	if !slices.Equal(broken, want) {
		t.Errorf("broken modules %q, want %q", broken, want)
	}

	if out := prog.String(); !strings.HasSuffix(out, "\nmodules that raise when the program imports them:\n"+strings.Join(want, "\n")+"\n") {
		t.Errorf("the report does not name the broken modules:\n%s", out)
	}

	_, err = aot.PickProgram(filepath.Join(root, "bad.py"), unitProgramOptions())
	if err == nil || err.Error() != "SyntaxError: invalid syntax (bad.py, line 2)" {
		t.Errorf("PickProgram of a broken entry: %v", err)
	}
}

func TestProgramAliasesAndReexports(t *testing.T) {
	prog, _ := pickProgramCase(t, "aliases-reexports")
	requireModulePaths(t, prog, "app.py", "mid.py", "base.py")
	run := requireAccepted(t, prog, "app.py", "run")
	h := globalOf(run, "h")
	if h == nil || h.Kind != aot.GlobalFunc || h.Func == nil || h.Func.Filename != "base.py" || h.Func.QualName != "f" {
		t.Fatalf("h = %#v, want base.py's f through the re-export", h)
	}
	b := globalOf(run, "b")
	if b == nil || b.Kind != aot.GlobalModule || b.Module == nil || b.Module.Path != "base.py" {
		t.Fatalf("b = %#v, want base.py as a module", b)
	}
	var names []string
	for _, c := range callsOf(run) {
		names = append(names, c.Name)
		if c.Func == nil || c.Func.Filename != "base.py" {
			t.Fatalf("call %s is not linked into base.py", c.Name)
		}
	}
	sort.Strings(names)
	if strings.Join(names, ",") != "base:f,base:f" {
		t.Fatalf("call names = %v, want two base:f calls", names)
	}
}

func TestProgramDoubleBinding(t *testing.T) {
	prog, _ := pickProgramCase(t, "double-binding")
	requireRejected(t, prog, "app.py", "call", aot.ReasonGlobalRebound)
}

func TestProgramGlobalStore(t *testing.T) {
	prog, _ := pickProgramCase(t, "global-store")
	requireRejected(t, prog, "app.py", "call", aot.ReasonGlobalRebound)
	requireAccepted(t, prog, "app.py", "evil")
}

func TestProgramStarImport(t *testing.T) {
	prog, _ := pickProgramCase(t, "star-import")
	requireRejected(t, prog, "app.py", "call", aot.ReasonStarImport)
}

func TestProgramImportCycleCallsBothWays(t *testing.T) {
	prog, _ := pickProgramCase(t, "import-cycle-calls")
	requireAccepted(t, prog, "app.py", "start")
	requireAccepted(t, prog, "ca.py", "fa")
	requireAccepted(t, prog, "cb.py", "fb")
	fa := verdictOf(t, prog, "ca.py", "fa").Func
	fb := verdictOf(t, prog, "cb.py", "fb").Func
	if len(fa.Callees) != 1 || fa.Callees[0] != "cb:fb" || len(fb.Callees) != 1 || fb.Callees[0] != "ca:fa" {
		t.Fatalf("cycle callees fa=%v fb=%v", fa.Callees, fb.Callees)
	}
}

func TestProgramEntryImportedUnderOwnName(t *testing.T) {
	prog, _ := pickProgramCase(t, "entry-imported-under-own-name")
	requireModulePaths(t, prog, "helper.py", "selfapp.py")
	entry := findProgramModule(t, prog, "selfapp.py")
	if len(entry.Names) != 2 || entry.Names[0] != "__main__" || entry.Names[1] != "selfapp" {
		t.Fatalf("entry names = %v, want [__main__ selfapp]", entry.Names)
	}
	f := requireAccepted(t, prog, "selfapp.py", "f")
	g := requireAccepted(t, prog, "helper.py", "g")
	if len(f.Callees) != 1 || f.Callees[0] != "helper:g" {
		t.Fatalf("f callees = %v, want [helper:g]", f.Callees)
	}
	if len(g.Callees) != 1 || g.Callees[0] != "selfapp:f" {
		t.Fatalf("g callees = %v, want [selfapp:f]", g.Callees)
	}
	// The entry file's f is one Function, whether the caller reaches it
	// through __main__ or through the self-import as selfapp.
	gmod := globalOf(g, "selfapp")
	if gmod == nil || gmod.Kind != aot.GlobalModule || gmod.Module != entry {
		t.Fatalf("selfapp in helper = %#v, want the entry's ProgramModule", gmod)
	}
	if len(gmod.AttrFuncs) != 1 || gmod.AttrFuncs[0] != f {
		t.Fatalf("selfapp.f in helper is not the entry file's one Function")
	}
}

func TestProgramCalleeRejectedPropagation(t *testing.T) {
	prog, _ := pickProgramCase(t, "callee-rejected")
	requireRejected(t, prog, "badmod.py", "bad", aot.ReasonContainer)
	v := requireRejected(t, prog, "app.py", "call", aot.ReasonCalleeRejected)
	if v.At != 5 {
		t.Fatalf("propagated rejection line = %d, want the call line 5", v.At)
	}
	if !strings.Contains(v.Message, "badmod:bad") || !strings.Contains(v.Message, "container") {
		t.Fatalf("propagated rejection message %q does not name the callee and its reason", v.Message)
	}
	// The same rejection propagates through a module-attribute call.
	v = requireRejected(t, prog, "app.py", "call2", aot.ReasonCalleeRejected)
	if v.At != 8 {
		t.Fatalf("module-attribute propagated rejection line = %d, want the call line 8", v.At)
	}
	if !strings.Contains(v.Message, "badmod:bad") {
		t.Fatalf("module-attribute propagated message %q does not name the callee", v.Message)
	}
}

func TestProgramModuleCall(t *testing.T) {
	prog, _ := pickProgramCase(t, "module-call")
	run := requireAccepted(t, prog, "app.py", "run")
	g := globalOf(run, "kernels")
	if g == nil || g.Kind != aot.GlobalModule || g.Module == nil || g.Module.Path != "kernels.py" {
		t.Fatalf("kernels = %#v, want the module kernels.py", g)
	}
	if len(g.Attrs) != 1 || g.Attrs[0] != "f" || len(g.AttrFuncs) != 1 || g.AttrFuncs[0] == nil {
		t.Fatalf("kernels attrs = %v funcs %v, want f linked", g.Attrs, g.AttrFuncs)
	}
	var loads int
	for pc, in := range run.Code.Instrs {
		if in.Op == bytecode.OpLoadMethod {
			loads++
			if stops := run.Instrs[pc].Stops; !slices.Equal(stops, []aot.StopKind{aot.StopGlobal}) {
				t.Fatalf("the stops of the attribute are %v, want %v", stops, aot.StopGlobal)
			}
		}
	}
	if loads != 1 {
		t.Fatalf("%d loads of an attribute, want 1", loads)
	}
	calls := callsOf(run)
	if len(calls) != 1 || calls[0].Name != "kernels:f" || calls[0].Func != g.AttrFuncs[0] {
		t.Fatalf("calls = %#v, want one linked kernels:f call", calls)
	}
}

func TestProgramNestedModuleCallRejected(t *testing.T) {
	prog, _ := pickProgramCase(t, "nested-module-call")
	requireModulePaths(t, prog, "app.py", "a/__init__.py", "a/b.py")
	v := requireRejected(t, prog, "app.py", "run", aot.ReasonAttribute)
	if !strings.Contains(v.Message, "without an alias") || !strings.Contains(v.Message, "a.b.f") {
		t.Fatalf("nested-call message %q does not say that a.b.f without an alias is rejected", v.Message)
	}
}

func TestProgramRelativeInScriptUnfollowed(t *testing.T) {
	prog, _ := pickProgramCase(t, "relative-in-script")
	requireModulePaths(t, prog, "app.py")
	requireUnfollowed(t, prog, "", aot.ImportRelativeInScript)
}

func TestProgramPackageBeforeModule(t *testing.T) {
	prog, _ := pickProgramCase(t, "package-before-module")
	requireModulePaths(t, prog, "app.py", "choice/__init__.py")
	run := requireAccepted(t, prog, "app.py", "run")
	g := globalOf(run, "choice")
	if g == nil || g.Kind != aot.GlobalModule || g.Module == nil || g.Module.Path != "choice/__init__.py" {
		t.Fatalf("choice = %#v, want the package choice/__init__.py", g)
	}
	requireAccepted(t, prog, "choice/__init__.py", "f")
}

func TestProgramDynamicImportNotFollowed(t *testing.T) {
	prog, _ := pickProgramCase(t, "dynamic-import")
	requireModulePaths(t, prog, "app.py")
	for _, u := range prog.Unfollowed {
		if u.Name == "dyn" {
			t.Fatalf("dynamic import of dyn was recorded as unfollowed: %#v", u)
		}
	}
}

// TestProgramSymlinkOutsideRoot uses a tree that is not in
// programTreeCases: the symbolic link's target must live outside the root,
// which the static table cannot express. The import system would load the
// file through the link at run time; discovery still never picks it,
// because the file is outside the root.
func TestProgramSymlinkOutsideRoot(t *testing.T) {
	root := writeProgramTree(t, programTreeCase{
		name:  "symlink-outside-root",
		entry: "app.py",
		files: map[string]string{
			"app.py": `import link
`,
		},
	})
	outside := filepath.Join(t.TempDir(), "target.py")
	if err := writeFile(outside, "def f(n: int) -> int:\n    return n\n"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link.py")); err != nil {
		t.Fatal(err)
	}
	prog, err := aot.PickProgram(filepath.Join(root, "app.py"), unitProgramOptions())
	if err != nil {
		t.Fatalf("PickProgram: %v", err)
	}
	requireModulePaths(t, prog, "app.py")
	requireUnfollowed(t, prog, "link", aot.ImportOutsideRoot)
}

// TestProgramReexportCycle uses a tree that is not in programTreeCases:
// CPython itself cannot execute a top-level re-export cycle (the import of
// x fails while x is partially initialized), so there is no runtime
// discovery to compare. What matters here is that the picker's resolution
// terminates and does not resolve either name.
func TestProgramReexportCycle(t *testing.T) {
	root := writeProgramTree(t, programTreeCase{
		name:  "reexport-cycle",
		entry: "app.py",
		files: map[string]string{
			"app.py": `from x import f

def call(n: int) -> int:
    return f(n)
`,
			"x.py": `from y import f
`,
			"y.py": `from x import f
`,
		},
	})
	prog, err := aot.PickProgram(filepath.Join(root, "app.py"), unitProgramOptions())
	if err != nil {
		t.Fatalf("PickProgram: %v", err)
	}
	requireModulePaths(t, prog, "app.py", "x.py", "y.py")
	requireRejected(t, prog, "app.py", "call", aot.ReasonGlobal)
}

func TestProgramFormat(t *testing.T) {
	prog, _ := pickProgramCase(t, "module-call")
	out := prog.String()
	for _, want := range []string{"app.py: 1 functions, 1 accepted", "kernels.py: 1 functions, 1 accepted", "reads kernels.f"} {
		if !strings.Contains(out, want) {
			t.Fatalf("program report does not contain %q:\n%s", want, out)
		}
	}
	prog, _ = pickProgramCase(t, "shadowing")
	out = prog.String()
	if !strings.Contains(out, "unfollowed imports:") || !strings.Contains(out, "import math not followed (builtin)") {
		t.Fatalf("program report does not show the unfollowed import:\n%s", out)
	}
}
