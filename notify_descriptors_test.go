//go:build darwin || linux

package orochi

import (
	"context"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestDescriptorsAfterNotify checks a Go program that calls signal.Notify
// before it makes an interpreter, whose Python code then closes or replaces
// every descriptor number, as daemons do. The descriptors of Go's runtime are
// not among them: timers, new files and the signals of the program go on.
func TestDescriptorsAfterNotify(t *testing.T) {
	const env = "OROCHI_DESCRIPTORS_AFTER_NOTIFY"
	programs := map[string]string{
		"closerange": "import os; os.closerange(3, 1024)",
		"close":      "import os\nfor fd in range(3, 256):\n    try: os.close(fd)\n    except OSError: pass",
		"dup2":       "import os\nfor fd in range(3, 64):\n    try: os.dup2(1, fd)\n    except OSError: pass",
		"write":      "import os\nfor fd in range(3, 64):\n    try: os.write(fd, b'x')\n    except OSError: pass",
	}
	if name := os.Getenv(env); name != "" {
		c := make(chan os.Signal, 1)
		signal.Notify(c, syscall.SIGUSR1)
		it := startTestInterpreter(t, nil)
		if err := it.Exec(context.Background(), programs[name]); err != nil {
			t.Fatal(err)
		}
		for range 3 {
			time.Sleep(time.Millisecond)
			syscall.Kill(os.Getpid(), syscall.SIGUSR1)
			select {
			case <-c:
			case <-time.After(10 * time.Second):
				t.Fatal("no signal")
			}
		}
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		go w.WriteString("done")
		b := make([]byte, 10)
		n, err := r.Read(b)
		os.Stdout.WriteString("\n" + string(b[:n]) + "\n")
		os.Exit(0)
	}
	for name := range programs {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDescriptorsAfterNotify$")
			cmd.Env = append(os.Environ(), env+"="+name)
			out, err := cmd.CombinedOutput()
			if err != nil || !strings.Contains(string(out), "\ndone\n") {
				t.Errorf("%v\n%.1000s", err, out)
			}
		})
	}
}
