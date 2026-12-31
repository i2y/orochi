package vm

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// boundaries are the functions that end the run, and not the program, when what they call
// panics.
var boundaries = map[string]bool{
	"run_guard": true, "run_guard_of": true, "run_guard_shared": true, "run_thread": true, "guardRun": true,
	"guarded_cleanup": true, // it makes a function with a boundary
}

// startsWithout are the functions that start such a goroutine, or give Go's runtime such
// a function, whose first call is not one of a boundary, by the directory of the package,
// and why.
var startsWithout = map[string]string{
	// What runs there has its boundary in a form that the test does not see.
	"internal/vm.FDWatcher.Arm":                 "FDWatcher.run has one: it is not the only method run",
	"internal/vm.do_start_joinable_thread":      "pythread_wrapper only calls the function of the thread, thread_run, which has one",
	"internal/vm.greenletStrand.start":          "greenlet_goroutine recovers in a deferred function",
	"internal/vm.hostCall.begin":                "hostRun.main recovers in a deferred function: the work is the host's code",
	"internal/vm.sslOpSlot.getOrStart":          "runWorker calls the operations in one, and then tells their waiters",
	"internal/zstd.mtCCtx.tryAddJob":            "compressionJob does the work in that of GuardWorkers, and then tells its waiters",
	"internal/vm.sighub_watch_sigprof":          "it waits for the kernel, and sighub_caught_one has one",
	"internal/vm.startFrameSweepSentinel":       "frameSweepCycle has some, after a look at a map",
	"internal/vm.frameSweepCycle":               "as startFrameSweepSentinel",
	"..childConfig.start":                       "childSession.guard has one in each loop, and hands a panic of the host's to the caller",
	"internal/web.Start":                        "Pool.slot runs an interpreter in web.guard, which has one",
	"internal/web.Pool.run":                     "it closes an interpreter in web.guard",
	"internal/web/asgi.wsSession.upgrade":       "worker.guard has one, and the handler of the request gets a panic of the host's",
	"internal/web/asgi.httpSession.receiveStep": "as wsSession.upgrade",
	"internal/web/asgi.App.serveHTTP":           "as wsSession.upgrade",
	"internal/workers.Group.Go":                 "it recovers in a deferred function, and Wait raises the panic in the goroutine that waits",

	// Nothing there can panic.
	"internal/vm.interp_opens":        "interp_ends deletes from a map",
	"internal/vm.sighub_inherit":      "it sets the signal mask of a thread, and waits for ever",
	"internal/runtimefds.init":        "a timer that is stopped at once",
	"internal/web.Pool.Shutdown":      "it waits for two groups",
	"..Executor.runOnce":              "it cancels a context",
	"..Executor.asyncTool":            "it cancels a context",
	"..Interpreter.awaitFinalization": "it cancels a context",
	"..childSession.waitTools":        "it waits for a group",

	// The host's code, or a panic of it, which goes on.
	"internal/vm.hostBell.drop":           "a panic of the host's, where nobody waits for it",
	"internal/vm.hostBell.close":          "as hostBell.drop",
	"internal/vm.hostContext.AfterFunc":   "a function that the host gave to context.AfterFunc",
	"internal/vm.hostContextState.cancel": "as hostContext.AfterFunc",
	"..childSession.toolCall":             "it calls a tool of the host",

	// The child process of an Executor ends, and not the program: its parent gets an error.
	"..childServer.postLocked": "in the child process",
	"..childServer.execute":    "in the child process",
	"..childServer.modules":    "in the child process",
	"..childServer.shutdown":   "in the child process",
	"..serveChild":             "in the child process",
}

// otherPrograms are the directories whose code runs in no program that embeds orochi, or
// is the program: the servers of the orochi command, and the runtime of the Python package.
var otherPrograms = map[string]bool{
	"cmd": true, "command": true, "examples": true, "scripts": true, "third_party": true, "testdata": true,
	"internal/aot/gentest": true, "internal/installer": true, "internal/web/webtest": true,
	"internal/web/serve": true, "mcpserver": true, "python": true,
}

// TestGoroutinesHaveBoundary reads the source of the packages of the module: what runs in
// a goroutine of its own (a go statement, time.AfterFunc, context.AfterFunc,
// runtime.AddCleanup and runtime.SetFinalizer) is a call of a boundary, or startsWithout
// has the function that starts it with the reason. A panic of Go that nothing recovers
// there ends the program and not the interpreter.
func TestGoroutinesHaveBoundary(t *testing.T) {
	const root = "../.."
	pkgs := map[string]*startsPackage{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		dir, _ := filepath.Rel(root, filepath.Dir(path))
		dir = filepath.ToSlash(dir)
		if d.IsDir() {
			rel, _ := filepath.Rel(root, path)
			if rel = filepath.ToSlash(rel); rel != "." && (otherPrograms[rel] || otherPrograms[d.Name()] || strings.HasPrefix(d.Name(), ".")) {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		p := pkgs[dir]
		if p == nil {
			p = &startsPackage{funcs: map[string][]*ast.FuncDecl{}, guards: map[string]bool{}}
			pkgs[dir] = p
		}
		p.add(file)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	starts := 0
	used := map[string]bool{}
	for dir, p := range pkgs {
		for _, d := range p.decls {
			name := dir + "." + startsName(d)
			p.starts(d, func(n ast.Node, started ast.Expr) {
				if starts++; p.guarded(started) {
					return
				}
				if used[name] = true; startsWithout[name] == "" {
					t.Errorf("%v: %s starts %s without a boundary (run_guard)", fset.Position(n.Pos()), name, startsText(started))
				}
			})
		}
	}
	for name := range startsWithout {
		if !used[name] {
			t.Errorf("%s starts nothing without a boundary any more", name)
		}
	}
	if starts < 50 {
		t.Errorf("%d starts: the test does not find them", starts)
	}
}

// TestGoroutinesHaveBoundaryFound checks what TestGoroutinesHaveBoundary finds.
func TestGoroutinesHaveBoundaryFound(t *testing.T) {
	const funcs = `
func safe(x int) { defer g(); if x.Load() { run_guard(rt, g) } }
func (c *T) guard(f func()) { run_guard(c.rt, f) }
func g() { h() }
func again() { again() }
`
	for src, want := range map[string]string{
		"go g()":                           "g",
		"go safe(1)":                       "",
		"go c.guard(g)":                    "",
		"go x.f()":                         "x.f",
		"go again()":                       "again",
		"go func() { run_guard(rt, g) }()": "",
		"go func() { defer g(); for range c { safe(1) } }()": "",
		"go func() { g(); run_guard(rt, g) }()":              "a function",
		"go func() { if g() { run_guard(rt, g) } }()":        "a function",
		"go func() { x := y.(T); run_guard(rt, x) }()":       "a function",
		"go func() { wg.Wait() }()":                          "a function",
		"time.AfterFunc(d, func() { c.guard(g) })":           "",
		"time.AfterFunc(d, g)":                               "g",
		"stop = context.AfterFunc(ctx, c.cancel)":            "c.cancel",
		"runtime.AddCleanup(x, guarded_cleanup(ts, g), 1)":   "",
		"runtime.AddCleanup(x, safe, 1)":                     "",
		"runtime.SetFinalizer(x, nil)":                       "",
		"runtime.SetFinalizer(x, func(x *T) { h() })":        "a function",
		"run_guard(rt, func() { go g() })":                   "g",
	} {
		file, err := parser.ParseFile(token.NewFileSet(), "", "package p\nfunc f() {"+src+"}"+funcs, 0)
		if err != nil {
			t.Fatal(err)
		}
		p := &startsPackage{funcs: map[string][]*ast.FuncDecl{}, guards: map[string]bool{}}
		p.add(file)
		got := ""
		p.starts(file.Decls[0], func(_ ast.Node, started ast.Expr) {
			if !p.guarded(started) {
				got += startsText(started)
			}
		})
		if got != want {
			t.Errorf("%s: %q, want %q", src, got, want)
		}
	}
}

// startsPackage is a package that TestGoroutinesHaveBoundary reads, with the files of all
// systems.
type startsPackage struct {
	decls  []ast.Decl
	funcs  map[string][]*ast.FuncDecl // the functions and methods, by name without the type
	guards map[string]bool            // whether the functions of a name are boundaries
}

func (p *startsPackage) add(file *ast.File) {
	p.decls = append(p.decls, file.Decls...)
	for _, d := range file.Decls {
		if f, ok := d.(*ast.FuncDecl); ok && f.Body != nil {
			p.funcs[f.Name.Name] = append(p.funcs[f.Name.Name], f)
		}
	}
}

// starts calls found with each function that a goroutine of its own is to run that d
// starts, and the statement or the call that starts it.
func (p *startsPackage) starts(d ast.Decl, found func(ast.Node, ast.Expr)) {
	ast.Inspect(d, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.GoStmt:
			found(n, n.Call.Fun)
		case *ast.CallExpr:
			switch types.ExprString(n.Fun) {
			case "time.AfterFunc", "context.AfterFunc", "runtime.AddCleanup":
				found(n, n.Args[1])
			case "runtime.SetFinalizer":
				if types.ExprString(n.Args[1]) != "nil" {
					found(n, n.Args[1])
				}
			}
		}
		return true
	})
}

// guarded reports whether f, an expression, is a function that is a boundary.
func (p *startsPackage) guarded(f ast.Expr) bool {
	switch f := f.(type) {
	case *ast.ParenExpr:
		return p.guarded(f.X)
	case *ast.FuncLit:
		return p.calls(f.Body)
	case *ast.CallExpr: // guarded_cleanup
		return p.guarded(f.Fun)
	case *ast.Ident:
		return p.guardedName(f.Name)
	case *ast.SelectorExpr:
		return p.guardedName(f.Sel.Name)
	}
	return false
}

func (p *startsPackage) guardedName(name string) bool {
	guards, ok := p.guards[name]
	if !ok && !boundaries[name] {
		p.guards[name] = false // while the bodies are read: a function that calls itself
		guards = len(p.funcs[name]) != 0
		for _, f := range p.funcs[name] {
			guards = guards && p.calls(f.Body)
		}
		p.guards[name] = guards
	}
	return guards || boundaries[name]
}

// calls reports whether body calls boundaries, and nothing else that can panic but
// deferred functions.
func (p *startsPackage) calls(body *ast.BlockStmt) bool {
	n := 0
	var quiet func(s ast.Stmt) bool
	all := func(list []ast.Stmt) bool {
		for _, s := range list {
			if !quiet(s) {
				return false
			}
		}
		return true
	}
	expr := func(e ast.Expr) bool { return e == nil || len(callsIn([]ast.Stmt{&ast.ExprStmt{X: e}})) == 0 }
	quiet = func(s ast.Stmt) bool {
		switch s := s.(type) {
		case nil:
			return true
		case *ast.DeferStmt:
			return true
		case *ast.ExprStmt:
			if c, ok := s.X.(*ast.CallExpr); ok && p.guarded(c.Fun) {
				n++
				return true
			}
		case *ast.BlockStmt:
			return all(s.List)
		case *ast.IfStmt:
			return quiet(s.Init) && expr(s.Cond) && all(s.Body.List) && quiet(s.Else)
		case *ast.ForStmt:
			return quiet(s.Init) && expr(s.Cond) && quiet(s.Post) && all(s.Body.List)
		case *ast.RangeStmt:
			return expr(s.X) && all(s.Body.List)
		}
		return len(callsIn([]ast.Stmt{s})) == 0
	}
	return all(body.List) && n != 0
}

// startsName is the name of the function d, with the type of a method.
func startsName(d ast.Decl) string {
	f, ok := d.(*ast.FuncDecl)
	if !ok {
		return "a variable"
	}
	if f.Recv == nil {
		return f.Name.Name
	}
	return strings.TrimPrefix(types.ExprString(f.Recv.List[0].Type), "*") + "." + f.Name.Name
}

func startsText(started ast.Expr) string {
	if _, ok := started.(*ast.FuncLit); ok {
		return "a function"
	}
	return types.ExprString(started)
}
