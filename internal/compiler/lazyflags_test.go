package compiler

import (
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/parser"
)

// compileModule compiles src as a module and returns its code object, or
// the exception compile raised.
func compileModule(t *testing.T, src string) (*bytecode.Code, errorType) {
	t.Helper()
	mod, exc := parser.ParseString([]byte(src), "<test>", parser.Py_file_input, nil, nil)
	if exc != nil {
		return nil, errorType{exc.Type, exc.Msg}
	}
	co, exc := Compile(mod, "<test>", "exec", nil, 0, []byte(src), nil)
	if exc != nil {
		return nil, errorType{exc.Type, exc.Msg}
	}
	return co, errorType{}
}

type errorType struct {
	typ, msg string
}

// importFlags returns the Flags of every OpImportName instruction of co and
// the code objects nested in it, in a depth-first walk.
func importFlags(co *bytecode.Code, out []uint8) []uint8 {
	for _, in := range co.Instrs {
		if in.Op == bytecode.OpImportName {
			out = append(out, in.Flags)
		}
	}
	for _, k := range co.Consts {
		if k.Kind == bytecode.ConstCode && k.Code != nil {
			out = importFlags(k.Code, out)
		}
	}
	return out
}

// TestLazyImportFlags checks the compiler half of PEP 810: OpImportName
// carries 0 (default), 1 (explicit lazy) or 2 (forced eager) in Flags, by
// the rules of CPython 3.15's codegen_compute_import_flags.
func TestLazyImportFlags(t *testing.T) {
	for _, test := range []struct {
		src   string
		flags []uint8
	}{
		// A plain import at module level defers to the global setting.
		{"import os", []uint8{0}},
		{"import os, sys", []uint8{0, 0}},
		{"from os import getcwd", []uint8{0}},
		// An explicit lazy import at module level is lazy.
		{"lazy import os", []uint8{1}},
		{"lazy import os as o", []uint8{1}},
		{"lazy from os import getcwd", []uint8{1}},
		{"lazy import os\nimport sys", []uint8{1, 0}},
		// Imports away from module level are forced eager.
		{"def f():\n import os", []uint8{2}},
		{"class C:\n import os", []uint8{2}},
		{"if 1:\n import os", []uint8{0}},
		// Star imports are never lazy.
		{"from os import *", []uint8{2}},
		{"lazy import os\nfrom sys import *", []uint8{1, 2}},
		// A with block at module level is none of the exception-handler
		// blocks of _PyCompile_InExceptionHandler: lazy stays lazy.
		{"with x:\n lazy import os", []uint8{1}},
		// Imports in an exception handler are forced eager even at
		// module level: re-raising must not suspend in a lazy lookup.
		{"try:\n pass\nexcept:\n import os", []uint8{2}},
		{"try:\n import os\nexcept:\n pass", []uint8{2}},
	} {
		co, errt := compileModule(t, test.src)
		if errt.typ != "" {
			t.Errorf("%q: compile error %s: %s", test.src, errt.typ, errt.msg)
			continue
		}
		flags := importFlags(co, nil)
		if len(flags) != len(test.flags) {
			t.Errorf("%q: %d imports %v, want %d %v", test.src, len(flags), flags, len(test.flags), test.flags)
			continue
		}
		for i, f := range flags {
			if f != test.flags[i] {
				t.Errorf("%q: import %d flags %d, want %d", test.src, i, f, test.flags[i])
			}
		}
	}
}

// TestLazyImportRejected checks the errors of lazy imports in the contexts
// CPython 3.15 forbids them in. All of them are the symtable's, whose
// messages the reference confirms; the compiler's own "cannot lazy import *"
// and "lazy imports only allowed in module scope" are unreachable for the
// same inputs, exactly as in CPython. A lazy import in a with block compiles
// in 3.15, so it is covered by TestLazyImportFlags instead.
func TestLazyImportRejected(t *testing.T) {
	for _, test := range []struct {
		src string
		msg string
	}{
		{"lazy from os import *", "lazy from ... import * is not allowed"},
		{"def f():\n lazy import os", "lazy import not allowed inside functions"},
		{"class C:\n lazy import os", "lazy import not allowed inside classes"},
		{"try:\n lazy import os\nexcept:\n pass", "lazy import not allowed inside try/except blocks"},
		{"try:\n pass\nexcept:\n lazy import os", "lazy import not allowed inside try/except blocks"},
	} {
		_, errt := compileModule(t, test.src)
		if errt.typ == "" {
			t.Errorf("%q: compiles, want error %q", test.src, test.msg)
			continue
		}
		if !strings.Contains(errt.msg, test.msg) {
			t.Errorf("%q: error %q, want substring %q", test.src, errt.msg, test.msg)
		}
	}
}
