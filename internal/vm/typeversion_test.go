package vm

import "testing"

// TestStaticTypeVersionTagAfterStartup checks that a static type whose tag
// PyType_Modified resets after start-up, as the first import of _ast does
// for ast.AST, gets a tag of the static types' range. The interpreters
// share it: a tag from one interpreter's counter could be the tag of a heap
// type of another, whose caches that key on tags would take one type for
// the other.
func TestStaticTypeVersionTagAfterStartup(t *testing.T) {
	ts := newInitializedThreadState(t)
	PyType_Modified(ts, &AST_Type)
	if !assign_version_tag(ts, &AST_Type) {
		t.Fatal("no version tag for ast.AST")
	}
	if tag := AST_Type.TpVersionTag; tag == 0 || tag > _Py_MAX_GLOBAL_TYPE_VERSION_TAG {
		t.Fatalf("ast.AST has the tag %d, which is in the range of heap types", tag)
	}
}
