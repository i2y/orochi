package gentest_test

import (
	"math/rand/v2"
	"sync"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/vm"
)

// compareUsed is one more run of a test of forced stops, whose counts it gets,
// with compiled code that goes out of use and comes back as chance has it: the
// clock that says what pays goes on so that for some time all of it loses, then
// some, then none.
func compareUsed(t *testing.T, kept counts, compare func() counts) {
	t.Helper()
	random := rand.New(rand.NewPCG(1, 2))
	var mu sync.Mutex
	now, most := time.Duration(0), time.Duration(1)
	stop := vm.AOTUseClock(func() time.Duration {
		mu.Lock()
		defer mu.Unlock()
		switch random.IntN(1000) {
		case 0:
			now += time.Second // code that went off for the first times can come back
		case 1, 2, 3:
			most = []time.Duration{1, 8, 64}[random.IntN(3)]
		}
		now += random.N(most + 1)
		return now
	}, 4)
	defer stop()
	defer vm.AOTKeep(vm.AOTKeep(false))
	c := compare()
	entries := func(c counts) (n int64) {
		for _, e := range c.entries {
			n += e
		}
		return n
	}
	t.Logf("out of use by chance: %s, not %s", c.total(), kept.total())
	if entries(c) >= entries(kept) {
		t.Error("no compiled code went out of use")
	}
}
