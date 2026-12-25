package pydantic

import (
	"container/list"
	"testing"
)

// TestRegexCacheAfterPanic: a panic in the cache of the patterns, which all
// interpreters share, does not leave it locked.
func TestRegexCacheAfterPanic(t *testing.T) {
	c := &regexLRU{index: map[string]*list.Element{}}
	c.index["a"] = c.order.PushFront("no pattern")
	func() {
		defer func() {
			if recover() == nil {
				t.Error("no panic")
			}
		}()
		c.get("a")
	}()
	if !c.mu.TryLock() {
		t.Fatal("the cache stays locked")
	}
	c.mu.Unlock()
	if _, err := c.get("b"); err != nil {
		t.Error(err)
	}
}
