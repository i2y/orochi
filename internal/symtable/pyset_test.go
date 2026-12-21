package symtable

import (
	"reflect"
	"testing"
)

// These constants were produced by CPython 3.15.3 with PYTHONHASHSEED=0.
func TestPySetCPythonHashesAndOrder(t *testing.T) {
	hashes := map[string]int64{
		"":                            0,
		"a":                           4644417185603328019,
		"abc":                         -4594863902769663758,
		"__class__":                   4335737084545076858,
		"__classdict__":               3845483836221109768,
		"__conditional_annotations__": 3065761804324491002,
		"é":                           6047309291227476195,
		"日本":                          6243316497235261705,
		"😀":                           -3536540696076613844,
		"aé日本😀":                       2007205375426467176,
	}
	for s, want := range hashes {
		if got := pyHashString(s); got != want {
			t.Errorf("hash(%q) got %d, want %d", s, got, want)
		}
	}

	names := []string{"日本", "é", "__class__", "__classdict__", "__conditional_annotations__"}
	s := newPySet()
	for _, name := range names {
		s.Add(name)
	}
	want := []string{"é", "__classdict__", "日本", "__conditional_annotations__", "__class__"}
	if got := s.IterKeys(); !reflect.DeepEqual(got, want) {
		t.Errorf("set order got %v, want %v", got, want)
	}

	all := newPySet()
	for _, name := range []string{"a", "abc", "__class__", "__classdict__", "__conditional_annotations__", "é", "日本", "😀", "aé日本😀"} {
		all.Add(name)
	}
	wantAll := []string{"é", "__classdict__", "日本", "aé日本😀", "😀", "abc", "a", "__class__", "__conditional_annotations__"}
	if got := all.IterKeys(); !reflect.DeepEqual(got, wantAll) {
		t.Errorf("large set order got %v, want %v", got, wantAll)
	}
	if got := newPySetFrom(all).IterKeys(); !reflect.DeepEqual(got, wantAll) {
		t.Errorf("copy order got %v, want %v", got, wantAll)
	}

	// Exercise dummy entries and clean reinsertion. These expectations are
	// likewise stable only for PYTHONHASHSEED=0.
	for _, name := range []string{"abc", "😀"} {
		all.Discard(name)
	}
	all.Add("abc")
	if !all.Contains("abc") || all.Contains("😀") {
		t.Fatalf("discard/add membership wrong: %v", all.IterKeys())
	}
}
