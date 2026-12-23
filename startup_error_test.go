package orochi

import (
	"testing"
	"testing/fstest"
)

// TestNewError checks that the error of New has the exception that stopped the
// start of the interpreter.
func TestNewError(t *testing.T) {
	for _, tt := range []struct {
		name, encodings, want string
	}{
		{"missing", "", "orochi: Failed to import encodings module: ModuleNotFoundError: No module named 'encodings'"},
		{"raises", "raise OSError(5, 'broken disk')", "orochi: Failed to import encodings module: OSError: [Errno 5] broken disk"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			lib := fstest.MapFS{"os.py": &fstest.MapFile{}}
			if tt.encodings != "" {
				lib["encodings/__init__.py"] = &fstest.MapFile{Data: []byte(tt.encodings)}
			}
			it, err := New(Options{Stdlib: lib})
			if err == nil {
				it.Close()
				t.Fatal("New returned no error")
			}
			if err.Error() != tt.want {
				t.Errorf("the error is %q, want %q", err, tt.want)
			}
		})
	}
}
