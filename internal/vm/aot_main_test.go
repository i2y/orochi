package vm

import (
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestMultiprocessingHelper checks the command lines that a binary of
// orochi-compile runs as the helper processes of multiprocessing: those
// that multiprocessing writes, and none that has other Python code.
func TestMultiprocessingHelper(t *testing.T) {
	const (
		spawn   = "from multiprocessing.spawn import spawn_main; spawn_main("
		tracker = "from multiprocessing.resource_tracker import main;main("
		server  = "import sys; from multiprocessing.forkserver import main; main("
		fork    = "--multiprocessing-fork"
	)
	for _, tc := range []struct {
		args []string
		want mpHelper
	}{
		{[]string{"-c", spawn + "tracker_fd=5, pipe_handle=7)", fork}, mpSpawn},
		{[]string{"-c", spawn + "tracker_fd=None, pipe_handle=7)", fork}, mpSpawn},
		{[]string{"-c", spawn + "parent_pid=1234, pipe_handle=560)", fork}, mpSpawn},
		{[]string{"-OO", "-B", "-S", "-I", "-Wignore", "-Werror::X:a", "-X", "dev", "-X", "utf8=1", "-c", spawn + "pipe_handle=7)", fork}, mpSpawn},
		{[]string{"-c", tracker + "5)"}, mpResourceTracker},
		{[]string{"-bb", "-c", tracker + "12)"}, mpResourceTracker},
		{[]string{"-c", server + "6, 8, ['__main__'], sys_argv=sys.argv[1:], **{})"}, mpForkserver},
		{[]string{"-c", server + "6, 8, ['__main__'], sys_argv=sys.argv[1:], **{})", "a"}, mpForkserver},

		{nil, mpNone},
		{[]string{"-c"}, mpNone},
		{[]string{"-X"}, mpNone},
		{[]string{"-X", "-c"}, mpNone},
		{[]string{"-c", "print(1)"}, mpNone},
		{[]string{"-i", "-c", tracker + "5)"}, mpNone},
		{[]string{"app", "-c", tracker + "5)"}, mpNone},
		{[]string{"-c", tracker + "5)", "x"}, mpNone},
		{[]string{"-c", tracker + ")"}, mpNone},
		{[]string{"-c", tracker + "print(1))"}, mpNone},
		{[]string{"-c", tracker + "5);print(1)"}, mpNone},
		{[]string{"-c", spawn + "pipe_handle=7)"}, mpNone},
		{[]string{"-c", spawn + "pipe_handle=7)", fork, "x"}, mpNone},
		{[]string{"-c", spawn + ")", fork}, mpNone},
		{[]string{"-c", spawn + "pipe_handle=print(1))", fork}, mpNone},
		{[]string{"-c", spawn + "pipe_handle=7); print(1)", fork}, mpNone},
		{[]string{"-c", spawn + "pipe_handle=7)\nprint(1)", fork}, mpNone},
		{[]string{fork}, mpNone},
	} {
		if got := multiprocessingHelper(append([]string{"/bin/app"}, tc.args...)); got != tc.want {
			t.Errorf("multiprocessingHelper(%q) = %d, want %d", tc.args, got, tc.want)
		}
	}
	if got := multiprocessingHelper(nil); got != mpNone {
		t.Errorf("multiprocessingHelper of no command line = %d", got)
	}
}

// TestEmbeddedProgramRootIn checks the paths that the importer of the
// program of a binary serves: the root as the run writes it, and the same
// path written in another way.
func TestEmbeddedProgramRootIn(t *testing.T) {
	if os.PathSeparator != '/' {
		t.Skip("the paths are those of Unix")
	}
	for _, tc := range []struct{ root, name, want string }{
		{"/d/./app", "/d/./app", "/d/./app"},
		{"/d/./app", "/d/./app/pkg/a.py", "/d/./app"},
		{"/d/./app", "/d/app", "/d/app"},
		{"/d/./app", "/d/app/a.py", "/d/app"},
		{"/d/app", "/d/./app/a.py", "/d/./app"},
		{"/app/app", "/app/x/../app/app.py/app", "/app/x/../app"},
		{"/app/app", "/app/app", "/app/app"},
		{"/d/app", "/d/app2", ""},
		{"/d/app", "/d/app2/app", ""},
		{"/d/app", "/d", ""},
		{"/d/app", "", ""},
		{"/d/app", "app", ""},
		{"/d/app", "/d/app/../x", "/d/app"}, // the callers refuse ..
	} {
		config := PyConfig{EmbeddedProgramRoot: tc.root}
		if got := embeddedProgramRootIn(&config, tc.name); got != tc.want {
			t.Errorf("the root %q in %q is %q, want %q", tc.root, tc.name, got, tc.want)
		}
	}
}

// TestFrozenHelperArgs checks the command line that multiprocessing writes
// for a program that has set sys.frozen.
func TestFrozenHelperArgs(t *testing.T) {
	const fork = "--multiprocessing-fork"
	want := []string{"app", "-c", "from multiprocessing.spawn import spawn_main; spawn_main(tracker_fd=5, pipe_handle=7)", fork}
	if got := frozenHelperArgs([]string{"app", fork, "tracker_fd=5", "pipe_handle=7"}); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	for _, args := range [][]string{
		nil, {"app"}, {"app", fork}, {"app", fork, "x"}, {"app", fork, "pipe_handle=print(1)"},
		{"app", fork, "pipe_handle=7", "x=1"}, {"app", "a", fork, "pipe_handle=7"},
	} {
		if got := frozenHelperArgs(args); !slices.Equal(got, args) {
			t.Errorf("frozenHelperArgs(%q) = %q", args, got)
		}
	}
}

// TestSelfStart checks which processes of a binary do not run their program.
func TestSelfStart(t *testing.T) {
	app := func(args ...string) processInfo {
		return processInfo{exe: "app", args: append([]string{"./app"}, args...), env: []string{"A=1", "B=2"}}
	}
	shell := func(command string) processInfo {
		return processInfo{exe: "sh", args: []string{"sh", "-c", command}, env: []string{"SHLVL=1"}}
	}
	env := func(p processInfo, env ...string) processInfo {
		p.env = env
		return p
	}
	login := processInfo{exe: "sh", args: []string{"-sh"}}
	many := func(n int) (ps []processInfo) {
		for i := range n {
			ps = append(ps, app(strconv.Itoa(i)))
		}
		return ps
	}
	for _, tc := range []struct {
		name  string
		chain []processInfo // from the first process to the one that is checked
		runs  bool
	}{
		{"the first", []processInfo{login, app()}, true},
		{"the first, -c", []processInfo{login, app("-c", "x")}, true},
		{"the first, -c by a shell", []processInfo{shell("app -c x"), app("-c", "x")}, true},
		{"no parent", []processInfo{app("-c", "x")}, true},
		{"-c", []processInfo{login, app(), app("-c", "x")}, false},
		{"-m", []processInfo{login, app(), app("-m", "x")}, false},
		{"options and -c", []processInfo{app(), app("-u", "-Wd", "-X", "dev", "-Is", "-c", "x")}, false},
		{"-c without a value", []processInfo{app(), app("-c")}, true},
		{"an option -c of the program", []processInfo{app(), app("run", "-c", "x")}, true},
		{"an option -c of the program, started again", []processInfo{login, app("-c", "x"), env(app("-c", "x"), "CHILD=1")}, true},
		{"an option -c of the program, without end", []processInfo{app("-c", "x"), app("-c", "x"), app("-c", "x")}, false},
		{"-c by sh -c", []processInfo{app(), shell("app -c x"), app("-c", "x")}, false},
		{"-c in a user's shell", []processInfo{app(), login, app("-c", "x")}, true},
		{"one child", []processInfo{app(), app()}, true},
		{"the same again", []processInfo{app(), app("x"), app("x")}, false},
		{"the same again by sh -c", []processInfo{app(), shell("app x"), env(app("x"), "SHLVL=2", "A=1"), shell("app x"), env(app("x"), "A=1", "SHLVL=3")}, false},
		{"the same again in a user's shell", []processInfo{app(), login, app(), login, app(), login, app()}, true},
		{"other arguments", []processInfo{app(), app("x"), app("y")}, true},
		{"another environment", []processInfo{app(), app("x"), env(app("x"), "A=1", "B=3")}, true},
		{"the environment in another order", []processInfo{app(), app("x"), env(app("x"), "B=2", "A=1")}, false},
		{"scripts", []processInfo{app(), app("/tmp/a.py", "1"), app("/tmp/b.py", "2")}, false},
		{"31 before", many(selfStartDepth), true},
		{"32 before", many(selfStartDepth + 1), false},
	} {
		for i := range tc.chain {
			tc.chain[i].pid, tc.chain[i].ppid = i+2, i+1
		}
		read := func(pid int) (processInfo, bool) {
			if pid < 2 {
				return processInfo{}, false
			}
			return tc.chain[pid-2], true
		}
		self := tc.chain[len(tc.chain)-1]
		message := selfStartMessage(self.args, self, read, func(p processInfo) bool { return p.exe == "app" })
		if (message == "") != tc.runs {
			t.Errorf("%s: runs = %v, want %v; message %q", tc.name, message == "", tc.runs, message)
		}
	}
}

// TestReadProcessInfo checks what the system tells about this process.
func TestReadProcessInfo(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("not known on this system")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	p, ok := readProcessInfo(os.Getpid())
	if !ok || p.pid != os.Getpid() || p.ppid != os.Getppid() || !sameFile(p.exe, exe) || !slices.Equal(p.args, os.Args) {
		t.Errorf("readProcessInfo = %v, %+v, want the parent %d, %s and %q", ok, p, os.Getppid(), exe, os.Args)
	}
	if path := "PATH=" + os.Getenv("PATH"); !slices.Contains(p.env, path) {
		t.Errorf("no %s in the environment %q", path, p.env)
	}
	if parent, ok := readProcessInfo(os.Getppid()); !ok || parent.exe == "" {
		t.Errorf("the parent is %+v, %v", parent, ok)
	}
	if _, ok := readProcessInfo(0); ok {
		t.Error("there is a process 0")
	}
}

// TestAOTProgramArgv checks the command lines that the interpreter gets for a
// program with arguments of its own and for a module.
func TestAOTProgramArgv(t *testing.T) {
	at := AOTRoot{Argv0: "./app", Path: "/bin/app"}
	again := at
	again.Again = true
	for _, c := range []struct {
		module string
		own    string
		at     AOTRoot
		helper mpHelper
		args   string
		want   string
	}{
		{"", "", at, mpNone, "app x y", "./app x y"},
		{"", "a b", at, mpNone, "app x y", "./app a b x y"},
		{"", "a b", at, mpNone, "app", "./app a b"},
		{"pkg", "a", at, mpNone, "app x", "-m a x"},
		// The program starts itself: sys.argv has its own arguments already.
		{"", "a", at, mpNone, "/bin/app /bin/app/main.py x", "./app x"},
		{"", "a", again, mpNone, "/bin/app ./app a x", "./app a x"},
		{"pkg", "a", again, mpNone, "/bin/app /bin/app a x", "-m a x"},
		// A helper of multiprocessing has a command line of the interpreter's.
		{"pkg", "a", at, mpSpawn, "/bin/app -c code --multiprocessing-fork", "./app -c code --multiprocessing-fork"},
	} {
		p := &AOTProgram{Entry: "main.py", Module: c.module, Args: strings.Fields(c.own)}
		args := strings.Fields(c.args)
		if got := strings.Join(p.argv(c.at, args, c.helper), " "); got != c.want {
			t.Errorf("module %q, arguments %q, %q: got %q, want %q", c.module, c.own, c.args, got, c.want)
		}
		if got := strings.Join(args, " "); got != c.args {
			t.Errorf("the command line %q became %q", c.args, got)
		}
	}
	if got := (&AOTProgram{}).argv(AOTRoot{}, nil, mpNone); len(got) != 0 {
		t.Errorf("without a command line: got %q", got)
	}
}
