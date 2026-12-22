package vm

import "testing"

// TestStaticTypeVersionTagAfterStartup checks that a static type whose tag
// PyType_Modified resets after start-up gets a tag of the static types'
// range. The interpreters share it: a tag from one interpreter's counter
// could be the tag of a heap type of another, whose caches that key on tags
// would take one type for the other.
func TestStaticTypeVersionTagAfterStartup(t *testing.T) {
	ts := newInitializedThreadState(t)
	PyType_Modified(ts, &PyODict_Type)
	if !assign_version_tag(ts, &PyODict_Type) {
		t.Fatal("no version tag for OrderedDict")
	}
	if tag := PyODict_Type.TpVersionTag; tag == 0 || tag > _Py_MAX_GLOBAL_TYPE_VERSION_TAG {
		t.Fatalf("OrderedDict has the tag %d, which is in the range of heap types", tag)
	}
}
