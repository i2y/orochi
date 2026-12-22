package orochi

import (
	"context"
	"testing"
	"time"
)

// TestCancelCallsOfBuiltins checks that the end of the context stops the
// builtins that call another builtin for each item, or add the items, where no
// Python code runs between the calls: each program takes minutes at least.
func TestCancelCallsOfBuiltins(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	if err := it.Exec(context.Background(), `
import functools, itertools, math, operator
ints, lists = [0] * 10**6, [[0]] * 10**6
count = ints.count
`); err != nil {
		t.Fatal(err)
	}
	for _, src := range []string{
		"sum(map(count, ints))",
		"list(filter(count, ints))",
		"sum(lists, [])",
		"min(ints, key=count)",
		"sorted(ints, key=count)",
		"list(itertools.starmap(count, zip(ints)))",
		"list(itertools.filterfalse(count, ints))",
		"list(itertools.takewhile(count, ints))",
		"list(itertools.dropwhile(count, ints))",
		"list(itertools.groupby(ints, count))",
		"functools.reduce(operator.add, lists)",
		"for x in itertools.accumulate(lists): pass",
		"sum(itertools.chain.from_iterable([ints] * 10**6))",
		"max(itertools.chain(*[ints] * 10**6))",
		"list(filter(None, itertools.chain.from_iterable([ints] * 10**6)))",
		"math.factorial(10**12)",
		"math.comb(10**18, 10**12)",
		"math.perm(10**18, 10**12)",
	} {
		t.Run(src, func(t *testing.T) {
			err, after := runUntilDeadline(it, src)
			checkInterrupted(t, err, context.DeadlineExceeded)
			if limit := DefaultCancelGrace + time.Second; after > limit {
				t.Errorf("Run returned %v after the end of its context, want at most %v", after, limit)
			}
		})
	}
}
