package aotprofile

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseType(t *testing.T) {
	i, f, none := Type{Name: "int"}, Type{Name: "float"}, Type{Name: "None"}
	for _, test := range []struct {
		text string
		want Type
	}{
		{"int", i},
		{"decimal.Decimal", Type{Name: "decimal.Decimal"}},
		{"int | None", Type{Alts: []Type{i, none}}},
		{"list[int]", Type{Name: "list", Args: []Type{i}}},
		{"list", Type{Name: "list"}},
		{"tuple[int, float]", Type{Name: "tuple", Args: []Type{i, f}}},
		{"tuple[int]", Type{Name: "tuple", Args: []Type{i}}},
		{"tuple[int, ...]", Type{Name: "tuple", Args: []Type{i}, Any: true}},
		{"dict[int | None, list[float]] | None", Type{Alts: []Type{{Name: "dict", Args: []Type{{Alts: []Type{i, none}}, {Name: "list", Args: []Type{f}}}}, none}}},
		{"pkg/shapes.py:f.<locals>.C", Type{Path: "pkg/shapes.py", Name: "f.<locals>.C"}},
		{ClassName("a b[1]/x:y,z|100%.py", "C") + " | " + PlainName("odd name"), Type{Alts: []Type{{Path: "a b[1]/x:y,z|100%.py", Name: "C"}, {Name: "odd name"}}}},
		{"set[" + ClassName("é.py", "Ü") + "]", Type{Name: "set", Args: []Type{{Path: "é.py", Name: "Ü"}}}},
	} {
		got, err := ParseType(test.text)
		if err != nil || !reflect.DeepEqual(got, test.want) {
			t.Errorf("ParseType(%q) = %+v, %v, want %+v", test.text, got, err, test.want)
		}
		if s := test.want.String(); s != test.text {
			t.Errorf("%+v is written as %q, want %q", test.want, s, test.text)
		}
	}
	for _, text := range []string{"", " ", "int ", "int|None", "int | ", "list[", "list[]", "list[int", "list[int]]", "list[int,int]", "tuple[int, float, ...]",
		"list[int, ...]", "tuple[...]", ":C", "a.py:", "a.py:C:D", "%", "%4", "%zz", "...", strings.Repeat("list[", 1000) + "int" + strings.Repeat("]", 1000)} {
		if got, err := ParseType(text); err == nil {
			t.Errorf("ParseType(%q) = %+v, want an error", text, got)
		}
	}
}
