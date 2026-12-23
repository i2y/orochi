//go:build (darwin || linux) && !orochi_nogreenlet

package main

import (
	"os"
	"testing"
)

// TestGreenletDistribution checks that greenlet, which no directory holds, is an
// installed distribution, and that its module works.
func TestGreenletDistribution(t *testing.T) {
	out, ok := runPython(t, os.Args[0], nil, "-c", `
import os
from importlib import metadata as M
d = M.distribution('greenlet')
print(d.name, d.version, d.read_text('INSTALLER').strip(), d.read_text('RECORD'), d.read_text('licenses/LICENSE') is not None)
print(os.path.relpath(d._path, os.path.dirname(os.__file__)))
import greenlet
print(greenlet.__version__ == d.version, greenlet.greenlet(lambda x: x + 1).switch(1))
`)
	want := "greenlet 3.5.6 orochi None True\norochi-greenlet/greenlet-3.5.6.dist-info\nTrue 2\n"
	if !ok || out != want {
		t.Errorf("got\n%swant\n%s", out, want)
	}
}
