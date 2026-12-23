package main

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/aot"
)

// TestWithoutRefused checks that a fault of the generator about a function has
// the program compiled again without it, once for each, and that any other
// error, and one that comes again, ends it.
func TestWithoutRefused(t *testing.T) {
	fault := func(name string, line int) *aot.NotGenerated {
		return &aot.NotGenerated{Path: "m.py", Key: aot.FuncKey{QualName: name, FirstLineNo: line}, Err: errors.New("no code of " + name)}
	}
	other := errors.New("other")
	for _, tt := range []struct {
		errs []error // of each call
		want error
	}{
		{[]error{nil}, nil},
		{[]error{fault("f", 1), fault("f", 9), nil}, nil},
		{[]error{fault("f", 1), other}, other},
		{[]error{fault("f", 1), fault("f", 1)}, fault("f", 1)},
	} {
		var stderr strings.Builder
		calls := 0
		err := withoutRefused(&stderr, func(refused []*aot.NotGenerated) error {
			if !slices.EqualFunc(refused, tt.errs[:calls], func(r *aot.NotGenerated, err error) bool { return r == err }) {
				t.Errorf("call %d is without %v, want %v", calls, refused, tt.errs[:calls])
			}
			calls++
			return tt.errs[calls-1]
		})
		if calls != len(tt.errs) || (err == nil) != (tt.want == nil) || err != nil && err.Error() != tt.want.Error() {
			t.Errorf("%v: %d calls, error %v, want %v", tt.errs, calls, err, tt.want)
		}
		if n := strings.Count(stderr.String(), "is left to the interpreter"); n != calls-1 {
			t.Errorf("%v: %d lines on stderr:\n%s", tt.errs, n, stderr.String())
		}
	}
}
