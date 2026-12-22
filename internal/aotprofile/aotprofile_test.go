package aotprofile

import (
	"reflect"
	"strings"
	"testing"
)

func TestEncode(t *testing.T) {
	p := &Profile{
		Functions: []*Function{
			{Path: "b.py", Name: "f", Line: 3, Hash: "1"},
			{Path: "a.py", Name: "g", Line: 9, Hash: "2",
				Calls: []Call{{Count: 1, Args: map[string]string{"x": "int"}}, {Count: 5, Args: map[string]string{"x": "list[int | None]"}}},
				Loops: []Loop{{Line: 11, Index: 20, Count: 1}, {Line: 10, Index: 4, Count: 2, Vars: map[string]string{"i": "int"}}}},
			{Path: "a.py", Name: "<module>", Line: 1, Hash: "3", Globals: map[string]string{"N": "int"}},
		},
		Classes: []*Class{{Path: "b.py", Name: "C"}, {Path: "a.py", Name: "D", Attrs: map[string]string{"x": "float"}}},
	}
	data, err := p.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `\u003c`) {
		t.Errorf("the angle brackets of <module> are escaped:\n%s", data)
	}
	got, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, p) {
		t.Errorf("Decode gives another profile:\n%+v\nwant\n%+v", got, p)
	}
	var names []string
	for _, f := range got.Functions {
		names = append(names, f.Path+":"+f.Name)
	}
	if want := "a.py:<module> a.py:g b.py:f"; strings.Join(names, " ") != want {
		t.Errorf("the order is %v, want %s", names, want)
	}
	if got.Functions[1].Calls[0].Count != 5 || got.Functions[1].Loops[0].Index != 4 || got.Classes[0].Name != "D" {
		t.Errorf("the calls, loops or classes are not in order:\n%s", data)
	}
}

func TestDecodeErrors(t *testing.T) {
	for _, test := range []struct{ data, want string }{
		{``, "not a profile"},
		{`[]`, "not a profile"},
		{`{}`, "not a profile"},
		{`{"format": "other", "version": 1}`, `"other"`},
		{`{"format": "orochi-compile types", "version": 2}`, "version 2"},
		{`{"format": "orochi-compile types", "version": 1, "functions": [null]}`, "function 0"},
		{`{"format": "orochi-compile types", "version": 1, "functions": [{"path": "a.py"}]}`, "function 0"},
		{`{"format": "orochi-compile types", "version": 1, "functions": 3}`, "not a profile"},
		{`{"format": "orochi-compile types", "version": 1, "classes": [{"name": "C"}]}`, "class 0"},
	} {
		if _, err := Decode([]byte(test.data)); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("Decode(%s): %v, want an error with %q", test.data, err, test.want)
		}
	}
}
