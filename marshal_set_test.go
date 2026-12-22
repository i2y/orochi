package orochi

import (
	"context"
	"testing"
)

// TestMarshalSetThatChanges checks that marshal raises RuntimeError for a set
// that the __buffer__ method of an element makes longer or shorter.
func TestMarshalSetThatChanges(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	if err := it.Exec(context.Background(), `
import marshal
class E:
    def __buffer__(self, flags):
        change()
        return memoryview(b'x')
for change in (lambda: s.update(range(1000)), lambda: s.clear()):
    s = {E(), E(), E()}
    try:
        marshal.dumps(s)
    except RuntimeError as e:
        assert str(e) == 'set changed size during iteration', e
    else:
        raise AssertionError('no error')
`); err != nil {
		t.Error(err)
	}
}
