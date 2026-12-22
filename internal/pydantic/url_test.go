package pydantic

import "testing"

// url_nested needs the validators of dicts, lists and unions, which are not
// there yet.
func TestURLPrograms(t *testing.T) {
	runPrograms(t, "url_classes", "url_validators")
}
