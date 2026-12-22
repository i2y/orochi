// Translates src/common/union.rs: how a tagged union finds the tag, for the
// validators and the serializers.

package pydantic

import (
	"strings"

	"github.com/i2y/orochi/internal/vm"
)

// discriminator is Discriminator: a function that returns the tag, or the
// paths to the tag when function is NULL.
type discriminator struct {
	function Value
	paths    []lookupPath
}

// newDiscriminator is Discriminator::new.
func newDiscriminator(ts *TS, raw Value) (*discriminator, bool) {
	if vm.PyCallable_Check(raw) {
		return &discriminator{function: raw}, true
	}
	paths, ok := extractValidationAlias(ts, raw)
	return &discriminator{paths: paths}, ok
}

// text is to_string_py: the discriminator in the texts of errors.
func (d *discriminator) text(ts *TS) (string, bool) {
	if !d.function.IsNULL() {
		name := vm.PyObject_GetAttr(ts, d.function, strDunderName.value(ts))
		if name.IsNULL() {
			return "", false
		}
		return displayObject(ts, name) + "()", true
	}
	texts := make([]string, len(d.paths))
	for i := range d.paths {
		texts[i] = d.paths[i].String()
	}
	return strings.Join(texts, " | "), true
}
