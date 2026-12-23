package pydantic

import "testing"

// TestFinderModule checks that each finder of sys.meta_path has a __module__,
// by which programs tell the interpreter's own finders from others.
func TestFinderModule(t *testing.T) {
	got, err := runPython("import sys\nprint([f.__module__ for f in sys.meta_path], type(sys.meta_path[-1]).__module__)\n")
	const want = "['_frozen_importlib', '_frozen_importlib', 'importlib._embedded', '_frozen_importlib_external', 'importlib._embedded'] importlib._embedded\n"
	if err != nil || got != want {
		t.Fatalf("got %q, %v; want %q", got, err, want)
	}
}
