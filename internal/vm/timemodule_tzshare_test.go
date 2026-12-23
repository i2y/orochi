//go:build darwin || linux

package vm

import "testing"

// TestLocalZoneShared checks that the interpreters share the state of
// /etc/localtime, and that one that sets another zone changes a copy.
func TestLocalZoneShared(t *testing.T) {
	var a, b, own libc_time
	tzsetwall_basic(&a)
	tzsetwall_basic(&b)
	if a.lclmem != b.lclmem {
		t.Fatal("the state of /etc/localtime is loaded twice")
	}
	if a.tzname != b.tzname || a.timezone != b.timezone || a.altzone != b.altzone || a.daylight != b.daylight {
		t.Error("the names or offsets differ")
	}
	before := *a.lclmem
	tzload(nil, cstring{}, own.own_state(), true)
	settzname(&own)
	if *own.lclmem != before {
		t.Error("the shared state is not that of /etc/localtime")
	}

	copied := b.own_state()
	if copied == a.lclmem || *copied != before {
		t.Fatal("no copy of the shared state for a change")
	}
	copied.timecnt = 0
	copied.chars[0] = 'X'
	if b.own_state() != copied {
		t.Error("a second copy of a state of its own")
	}
	if *a.lclmem != before {
		t.Error("the change of one interpreter is in the state of another")
	}
	var c libc_time
	tzsetwall_basic(&c)
	if c.lclmem != a.lclmem {
		t.Error("the shared state is not used after a change of a copy")
	}
}
