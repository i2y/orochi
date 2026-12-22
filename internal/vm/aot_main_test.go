package vm

import (
	"os"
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
