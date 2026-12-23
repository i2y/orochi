//go:build (darwin || linux) && !orochi_noasyncpg

package main

import (
	"os"
	"testing"
)

// TestAsyncpgDistribution checks that asyncpg, which no directory holds, is an
// installed distribution, and that its modules work.
func TestAsyncpgDistribution(t *testing.T) {
	out, ok := runPython(t, os.Args[0], nil, "-c", `
import os
from importlib import metadata as M
d = M.distribution('asyncpg')
print(d.name, d.version, d.read_text('INSTALLER').strip(), d.read_text('RECORD'), d.read_text('licenses/LICENSE') is not None)
print(os.path.relpath(d._path, os.path.dirname(os.__file__)))
import asyncpg
print(asyncpg.__version__ == d.version, asyncpg.protocol.Protocol.__module__)
`)
	want := "asyncpg 0.32.0 orochi None True\norochi-asyncpg/asyncpg-0.32.0.dist-info\nTrue asyncpg.protocol.protocol\n"
	if !ok || out != want {
		t.Errorf("got\n%swant\n%s", out, want)
	}
}
