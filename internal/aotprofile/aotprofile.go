// Package aotprofile holds the profile of a run of a Python program: which
// types its functions were called with. orochi-compile -record writes it
// (the recorder is internal/vm/aot_record.go) and -types reads it, to choose
// the types of what the program does not annotate (internal/aot).
//
// A profile is a guess about later runs, never more: the compiled code tests
// every type that it relies on, so that a wrong or an old profile can only
// make it hand over to the interpreter more often.
//
// # Types
//
// Types are written as in annotations: int (one that fits in an int64),
// bigint (an int that does not), float, bool, None, str and the names of
// other builtin types; list[T], set[T], dict[K, V]; tuple[T, U] for tuples of
// one length and tuple[T, ...] for tuples of several; a class of the program
// as the path of its file and its qualified name, pkg/shapes.py:Circle; any
// other class by module and name, decimal.Decimal. A | B is a value that was
// of one type at one time and of the other at another. The types of a
// container are those of the items that were looked at, a part of them where
// there are many. A bare list, set, dict or tuple was always empty. The type
// object stands for more types than are worth a list. A character of a path or
// a name that means something in a type is written as % and its number.
package aotprofile

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
)

// Version is the version of the format that this package reads and writes.
const Version = 1

// Format is Profile.Format.
const Format = "orochi-compile types"

// Profile is the profile of a program.
type Profile struct {
	// Format names the format, so that a file of another kind is refused.
	Format  string `json:"format"`
	Version int    `json:"version"`
	// Functions are the code objects of the program's files that ran: the
	// functions, methods, lambdas and generator expressions, and each file's
	// module code (<module>), by path, line and qualified name.
	Functions []*Function `json:"functions"`
	// Classes are the classes of the program of which instances were seen.
	Classes []*Class `json:"classes,omitempty"`
}

// Function is what was recorded of a code object.
type Function struct {
	// Path is the path of the file, relative to the directory of the entry
	// script, with '/' separators. Name is the qualified name, and Line the
	// line of the def.
	Path string `json:"path"`
	Name string `json:"name"`
	Line int    `json:"line"`
	// Hash is a hash of the code object without its lines, in hexadecimal: an
	// entry whose function has changed since is not used, and one whose
	// function only moved is.
	Hash string `json:"hash"`
	// Calls are the types of the arguments of the calls, the most frequent
	// first.
	Calls []Call `json:"calls,omitempty"`
	// Returns and Yields are the types of the results.
	Returns string `json:"returns,omitempty"`
	Yields  string `json:"yields,omitempty"`
	// Loops are the loops that ran more than once, by Index.
	Loops []Loop `json:"loops,omitempty"`
	// Sites are the calls in the code whose callee is code of the program,
	// by Index.
	Sites []Site `json:"sites,omitempty"`
	// Globals are the types of the variables of the module, at the end of
	// its code (of <module> alone).
	Globals map[string]string `json:"globals,omitempty"`
}

// Call is one combination of argument types.
type Call struct {
	// Count is how many calls had it.
	Count int64 `json:"count"`
	// Args are the types of the parameters by name, *args and **kwargs left
	// out.
	Args map[string]string `json:"args,omitempty"`
}

// Loop is what was recorded at the back edges of a loop.
type Loop struct {
	Line int `json:"line"`
	// Index is the index of the instruction at the head of the loop.
	Index int   `json:"index"`
	Count int64 `json:"count"`
	// Vars are the types of the variables there: the locals of a function,
	// the names that the code of a module assigns.
	Vars map[string]string `json:"vars,omitempty"`
}

// Site is a call instruction.
type Site struct {
	Line  int `json:"line"`
	Index int `json:"index"`
	// Callees are the functions and classes of the program that it called,
	// as path:name, with the number of the calls.
	Callees map[string]int64 `json:"callees"`
	// Self is the class of the object whose method was called.
	Self string `json:"self,omitempty"`
}

// Class is what was recorded of a class of the program.
type Class struct {
	Path string `json:"path"`
	Name string `json:"name"`
	// Attrs are the types of the attributes of its instances.
	Attrs map[string]string `json:"attrs,omitempty"`
}

// Sort puts the lists of p in their order.
func (p *Profile) Sort() {
	sort.SliceStable(p.Functions, func(i, j int) bool {
		a, b := p.Functions[i], p.Functions[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.Hash < b.Hash
	})
	sort.SliceStable(p.Classes, func(i, j int) bool {
		a, b := p.Classes[i], p.Classes[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.Name < b.Name
	})
	for _, f := range p.Functions {
		sort.SliceStable(f.Calls, func(i, j int) bool { return f.Calls[i].Count > f.Calls[j].Count })
		sort.SliceStable(f.Loops, func(i, j int) bool { return f.Loops[i].Index < f.Loops[j].Index })
		sort.SliceStable(f.Sites, func(i, j int) bool { return f.Sites[i].Index < f.Sites[j].Index })
	}
}

// Encode returns p as the contents of a file, the same for equal profiles.
func (p *Profile) Encode() ([]byte, error) {
	p.Format, p.Version = Format, Version
	p.Sort()
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.SetIndent("", " ")
	if err := e.Encode(p); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// Decode reads the contents of a file.
func Decode(data []byte) (*Profile, error) {
	var head struct {
		Format  string `json:"format"`
		Version int    `json:"version"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return nil, fmt.Errorf("not a profile of orochi-compile: %v", err)
	}
	if head.Format != Format {
		return nil, fmt.Errorf("not a profile of orochi-compile (its format is %q, not %q)", head.Format, Format)
	}
	if head.Version != Version {
		return nil, fmt.Errorf("a profile of version %d; this orochi-compile reads version %d: record it again", head.Version, Version)
	}
	p := &Profile{}
	if err := json.Unmarshal(data, p); err != nil {
		return nil, fmt.Errorf("not a profile of orochi-compile: %v", err)
	}
	for i, f := range p.Functions {
		if f == nil || f.Path == "" || f.Name == "" {
			return nil, fmt.Errorf("function %d of the profile has no path or name", i)
		}
	}
	for i, c := range p.Classes {
		if c == nil || c.Path == "" || c.Name == "" {
			return nil, fmt.Errorf("class %d of the profile has no path or name", i)
		}
	}
	return p, nil
}
