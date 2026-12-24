package greenlet_test

import (
	"context"
	"testing"

	"github.com/i2y/orochi"
)

// TestCloseLeavesOthersAlone: the end of an interpreter interrupts the statements of
// SQLite that its threads are in, and only these. The connections of an interpreter
// that is made afterwards can have the memory of the closed ones, as SQLite's memory
// is one for the process.
func TestCloseLeavesOthersAlone(t *testing.T) {
	const setup = `
import sqlite3, threading
from greenlet import greenlet, getcurrent
ready = threading.Semaphore(0)
def connect():
    c = sqlite3.connect(":memory:")
    c.create_function("ready", 0, lambda: ready.release())
    return c
def query(c): # calls ready once, when it has begun, and has no end
    c.execute("with recursive n(i) as (select 1 union all select i + 1 from n) select max(i) from n where i <> 1000 or ready()").fetchall()
def start(f):
    threading.Thread(target=f, daemon=True).start()
    ready.acquire()
`
	for _, test := range []struct{ name, code string }{
		{"in a thread", "start(lambda: query(connect()))"},
		{"in a greenlet", "start(lambda: greenlet(query).switch(connect()))"},
		{"in both", `
def thread():
    c = connect()
    g = greenlet(query)
    c.create_function("f", 0, lambda: g.switch(connect()))
    c.execute("select f()").fetchall()
start(thread)`},
		{"in three", `
def nested(depth):
    c = connect()
    if not depth:
        query(c)
    c.create_function("f", 0, lambda: greenlet(nested).switch(depth - 1))
    c.execute("select f()").fetchall()
start(lambda: nested(2))`},
	} {
		t.Run(test.name, func(t *testing.T) {
			closed := newHost(t, orochi.Options{})
			if err := closed.it.Exec(context.Background(), setup+test.code); err != nil {
				t.Fatal(err)
			}
			if err := closed.it.Close(); err != nil {
				t.Error(err)
			}
			// Each query takes longer than the interrupts of a call are apart.
			h := newHost(t, orochi.Options{})
			defer h.it.Close()
			if err := h.it.Exec(context.Background(), `
import sqlite3
cons = [sqlite3.connect(":memory:", timeout=7) for i in range(6)]
interrupted = 0
for i in range(4):
    for con in cons:
        try:
            con.execute("with recursive n(i) as (select 1 union all select i + 1 from n limit 100000) select count(*) from n").fetchall()
        except sqlite3.OperationalError as e:
            assert str(e) == "interrupted", e
            interrupted += 1
timeouts = {con.execute("pragma busy_timeout").fetchone()[0] for con in cons}
assert not interrupted and timeouts == {7000}, (interrupted, timeouts)
`); err != nil {
				t.Error(err)
			}
		})
	}
}
