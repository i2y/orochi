package vm

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"testing"
)

// plainSections are the functions that unlock a mutex without a deferred call although
// something is called while it is locked, and why no panic leaves it locked.
var plainSections = map[string]string{
	"HEAD_LOCK": "it only locks: TestHeadLocksUnlockDeferred has its callers",

	// On the path of each switch of threads.
	"take_gil":                     "it loads and stores fields of the GIL, of the thread state and of a GILHandOver, which are there; HangThread unlocks first",
	"drop_gil_impl":                "it stores a field; released counts and starts a timer that is there, or gives a word to a channel that has room and that nobody closes",
	"drop_gil":                     "it waits, and changes a bit of the thread state",
	"PyCOND_T.enqueue":             "the place to insert is one that the loop before found",
	"PyCOND_SIGNAL":                "the channel of a waiter has room for the one value that it gets, and nobody closes it",
	"PyCOND_BROADCAST":             "as PyCOND_SIGNAL",
	"_PySemaphore_Wakeup":          "it counts, and signals a condition as PyCOND_SIGNAL",
	"runWeakrefQueue":              "it takes the first of what is there, appends and starts or stops a timer; the callbacks run without the mutex",
	"runFinalizerQueue":            "the finalizers run without the mutex",
	"finalizerState.unwindIfGrown": "it compares times and makes a value",
	"_ssl_MemoryBIO_write_impl":    "what it calls comes after an unlock or the deferred one",

	// Calls of the system, with memory of their own.
	"_PySemaphore_PlatformWait": "it waits in the system",
	"UseCFileDescriptors":       "it runs before the first interpreter",
	"intr_pipe":                 "it makes a pipe",
	"posix_spawn_pipe":          "it makes a pipe",
	"posix_spawn_fork":          "nothing that can panic may run between a fork and the exec",
	"posix_system_fork":         "as posix_spawn_fork",
	"do_fork_exec":              "as posix_spawn_fork",

	"PySys_AddAuditHook":     "it goes through a list of pointers",
	"cancel_handles_signals": "the thread state is the caller's, in the start of its interpreter",
	"lock_mutex":             "it unlocks in a deferred call when the thread ends",
	"sighub_set_alarm":       "it computes with times",
	"sslEngine.sniConfig":    "it copies a slice",
}

// lockHelpers are the functions that return with a mutex locked, or seem to, and what sees
// to the sections of their callers.
var lockHelpers = map[string]string{
	"HEAD_LOCK":         "TestHeadLocksUnlockDeferred",
	"MUTEX_LOCK":        "mutexCall",
	"_PyRawMutex_Lock":  "mutexCall",
	"_queue_lock":       "mutexCall",
	"_xidregistry_lock": "mutexCall",
	"cond_wait":         "it locks what its caller had locked before",
	"do_fork_exec":      "both ways out unlock",
	"posix_spawn_fork":  "both ways out unlock",
}

// quietCalls are the functions and methods that a section may call without a deferred
// unlock, as they cannot panic with what orochi gives them: built-in ones, conversions,
// atomics, a few of Go's library, and those of the package that only look at fields,
// count, or append.
var quietCalls = map[string]bool{
	"append": true, "cap": true, "clear": true, "copy": true, "delete": true, "len": true, "make": true,
	"max": true, "min": true, "new": true,
	"int": true, "int32": true, "int64": true, "string": true, "uint32": true, "uint64": true, "uintptr": true,
	"Add": true, "And": true, "CompareAndSwap": true, "Load": true, "Or": true, "Store": true, "Swap": true,
	"IsNULL": true, "Lock": true, "RLock": true, "RUnlock": true, "Unlock": true, "TryLock": true,
	"weak.Make": true, "Value": true, "time.Now": true, "time.Since": true,
	"slices.Clone": true, "slices.Concat": true, "slices.Contains": true, "atomic.StoreInt32": true,
	"_Py_set_eval_breaker_bit": true, "_Py_unset_eval_breaker_bit": true, "addBatch": true, "empty": true,
	"importsOf": true, "plainPendingLocked": true, "sighub_caught": true, "sqliteNextCallbackID": true,
	"sslBIOPendingLocked": true,
}

// TestMutexSections reads the source of the package: a mutex is unlocked by a deferred
// call right after it is locked, as with_lock does, or nothing between the two can
// panic: nothing is called there but quietCalls, or plainSections has the function with
// the reason. A panic of Go ends the run in which it happens, and what waits for the
// mutex then, the end of the run in the host's goroutine for one, would wait for ever.
func TestMutexSections(t *testing.T) {
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, ".", func(f fs.FileInfo) bool { return !strings.HasSuffix(f.Name(), "_test.go") }, 0)
	if err != nil {
		t.Fatal(err)
	}
	used := map[string]bool{}
	sections := 0
	for _, pkg := range pkgs {
		for _, file := range pkg.Files {
			for _, d := range file.Decls {
				f, ok := d.(*ast.FuncDecl)
				if !ok || f.Body == nil {
					continue
				}
				name := f.Name.Name
				if f.Recv != nil {
					name = strings.TrimPrefix(types.ExprString(f.Recv.List[0].Type), "*") + "." + name
				}
				if returnsLocked(f.Body) && lockHelpers[name] == "" {
					t.Errorf("%v: %s returns with a mutex locked: the sections of its callers are not seen (mutexCall, lockHelpers)", fset.Position(f.Pos()), name)
				}
				for _, s := range mutexSections(f.Body) {
					sections++
					calls := callsIn(s)
					if len(calls) == 0 {
						continue
					}
					if used[name] = true; plainSections[name] == "" {
						t.Errorf("%v: %s calls %s with a mutex locked, and does not unlock it in a deferred call (with_lock)",
							fset.Position(s[0].Pos()), name, strings.Join(calls, ", "))
					}
				}
			}
		}
	}
	for name := range plainSections {
		if !used[name] {
			t.Errorf("%s has no such section any more", name)
		}
	}
	if sections < 50 {
		t.Errorf("%d sections: the test does not find them", sections)
	}
}

// TestMutexSectionsFound checks what TestMutexSections takes for a section, and what it
// finds in one.
func TestMutexSectionsFound(t *testing.T) {
	for src, want := range map[string]string{
		"mu.Lock(); defer mu.Unlock(); f()":                                 "",
		"mu.Lock(); n = append(n, x.Load()); mu.Unlock(); f()":              "[]",
		"mu.Lock(); f(); mu.Unlock()":                                       "[f]",
		"mu.RLock(); x := a.b(1); mu.RUnlock()":                             "[a.b]",
		"MUTEX_LOCK(&g.mutex); if x { f() }; MUTEX_UNLOCK(&g.mutex)":        "[f]",
		"for { mu.Lock(); c <- 1; x := y.(T); mu.Unlock() }":                "[a send a type assertion]",
		"switch { case x: mu.Lock(); if y { mu.Unlock(); return }; f()}":    "[f]",
		"other.Lock(); mu.Lock(); f(); mu.Unlock(); other.Unlock()":         "[f][f]",
		"mu.Lock(); go f(); close(c); mu.Unlock()":                          "[close f]",
		"mu.Lock(); h := func() { f() }; mu.Unlock(); h()":                  "[]",
		"e := _queue_lock(q); if e { return }; defer _queue_unlock(q); f()": "",
		"e := _queue_lock(q); if e { return }; f(); _queue_unlock(q)":       "[f]",
	} {
		file, err := parser.ParseFile(token.NewFileSet(), "", "package p\nfunc f() {"+src+"}", 0)
		if err != nil {
			t.Fatal(err)
		}
		var got strings.Builder
		for _, s := range mutexSections(file.Decls[0].(*ast.FuncDecl).Body) {
			got.WriteString("[" + strings.Join(callsIn(s), " ") + "]")
		}
		if got.String() != want {
			t.Errorf("%s: %s, want %s", src, got.String(), want)
		}
	}
}

// mutexSections returns the statements of body from each one that locks a mutex to the
// one of the same block that unlocks it, or to the end of the block, but for those with a
// deferred unlock right after the lock.
func mutexSections(body *ast.BlockStmt) (sections [][]ast.Stmt) {
	block := func(list []ast.Stmt) {
		for i, s := range list {
			mu, locks := mutexCall(lockIn(s))
			if mu == "" || !locks {
				continue
			}
			unlocks := func(e ast.Expr) bool {
				m, locks := mutexCall(e)
				return m == mu && !locks
			}
			end := i + 1
			if _, ok := s.(*ast.AssignStmt); ok && end < len(list) {
				if _, ok := list[end].(*ast.IfStmt); ok {
					end++ // it returns what the helper that locks has returned
				}
			}
			if end < len(list) {
				if d, ok := list[end].(*ast.DeferStmt); ok && unlocks(d.Call) {
					continue
				}
			}
			for end < len(list) {
				s, ok := list[end].(*ast.ExprStmt)
				if end++; ok && unlocks(s.X) {
					break
				}
			}
			sections = append(sections, list[i:end])
		}
	}
	ast.Inspect(body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.BlockStmt:
			block(n.List)
		case *ast.CaseClause:
			block(n.Body)
		case *ast.CommClause:
			block(n.Body)
		}
		return true
	})
	return sections
}

// returnsLocked reports whether a function with the given body can end with a mutex locked
// that it has locked: it never unlocks it, or its last statements come without an unlock.
func returnsLocked(body *ast.BlockStmt) bool {
	for _, s := range mutexSections(body) {
		mu, _ := mutexCall(lockIn(s[0]))
		unlocks := func(s ast.Stmt) bool {
			var e ast.Expr
			switch s := s.(type) {
			case *ast.ExprStmt:
				e = s.X
			case *ast.DeferStmt:
				e = s.Call
			}
			m, locks := mutexCall(e)
			return m == mu && !locks
		}
		if slices.ContainsFunc(s, unlocks) {
			continue
		}
		unlocked := false
		ast.Inspect(body, func(n ast.Node) bool {
			if e, ok := n.(ast.Expr); ok {
				m, locks := mutexCall(e)
				unlocked = unlocked || m == mu && !locks
			}
			return true
		})
		if !unlocked || s[len(s)-1] == body.List[len(body.List)-1] {
			return true
		}
	}
	return false
}

// lockIn returns the expression of s that can lock a mutex, or nil.
func lockIn(s ast.Stmt) ast.Expr {
	switch s := s.(type) {
	case *ast.ExprStmt:
		return s.X
	case *ast.AssignStmt: // err := _queue_lock(queue)
		return s.Rhs[0]
	}
	return nil
}

// mutexCall returns the mutex that the call e locks or unlocks, or "".
func mutexCall(e ast.Expr) (mu string, locks bool) {
	c, ok := e.(*ast.CallExpr)
	if !ok {
		return "", false
	}
	switch f := c.Fun.(type) {
	case *ast.SelectorExpr:
		switch f.Sel.Name {
		case "Lock", "RLock":
			return types.ExprString(f.X), true
		case "Unlock", "RUnlock":
			return types.ExprString(f.X), false
		}
	case *ast.Ident:
		switch f.Name {
		case "MUTEX_LOCK", "_PyRawMutex_Lock", "_queue_lock", "_xidregistry_lock":
			return types.ExprString(c.Args[0]), true
		case "MUTEX_UNLOCK", "_PyRawMutex_Unlock", "_queue_unlock", "_xidregistry_unlock":
			return types.ExprString(c.Args[0]), false
		}
	}
	return "", false
}

// callsIn returns what the statements call that is not in quietCalls, without the
// functions that they only make.
func callsIn(list []ast.Stmt) []string {
	calls := map[string]bool{}
	for _, s := range list {
		ast.Inspect(s, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.FuncLit:
				return false
			case *ast.SendStmt:
				calls["a send"] = true
			case *ast.TypeAssertExpr:
				calls["a type assertion"] = true
			case *ast.CallExpr:
				if mu, _ := mutexCall(n); mu != "" {
					return true
				}
				name := types.ExprString(n.Fun)
				method := name
				if f, ok := n.Fun.(*ast.SelectorExpr); ok {
					method = f.Sel.Name
				}
				switch n.Fun.(type) {
				case *ast.ArrayType, *ast.FuncLit:
				default:
					if !quietCalls[name] && !quietCalls[method] {
						calls[name] = true
					}
				}
			}
			return true
		})
	}
	return slices.Sorted(maps.Keys(calls))
}
