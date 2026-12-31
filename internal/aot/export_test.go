package aot

import (
	"fmt"
	"strings"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/pyimports"
)

// BoundArgs returns a function that says where bindArgs gets the values of
// the parameters of the def src in a call with npos positional arguments and
// the keywords kwnames, as bindingProgram prints what a call gives them, or
// "error".
func BoundArgs(src string) (func(npos int, kwnames []string) (string, error), error) {
	m, code, err := pyimports.Compile("sig.py", []byte(src), nil)
	if err != nil {
		return nil, err
	}
	sig := signature(m.Body[0].(*ast.FunctionDef).Args)
	var names []string
	for _, c := range code.Consts {
		if c.Kind == bytecode.ConstCode {
			names = c.Code.LocalsPlusNames
		}
	}
	return func(npos int, kwnames []string) (string, error) {
		return boundArgs(sig, names, npos, kwnames)
	}, nil
}

func boundArgs(sig []param, names []string, npos int, kwnames []string) (string, error) {
	sources, why := bindArgs(sig, names, npos, kwnames)
	if why != "" {
		return "error", nil
	}
	arg := func(i int) string {
		if i < npos {
			return fmt.Sprintf("p%d", i)
		}
		return "k_" + kwnames[i-npos]
	}
	parts := make([]string, len(sources))
	for i, s := range sources {
		switch s.Kind {
		case SourceArg:
			parts[i] = arg(s.Arg)
		case SourceDefault, SourceKwDefault:
			if (s.Kind == SourceKwDefault) != (sig[i].kind == paramKwOnly) {
				return "", fmt.Errorf("a default of the wrong kind for %s", names[i])
			}
			parts[i] = "d_" + names[i]
		case SourceRest, SourceKwRest:
			var items []string
			for _, a := range s.Rest {
				item := arg(a)
				if s.Kind == SourceKwRest {
					item = kwnames[a-npos] + "=" + item
				}
				items = append(items, item)
			}
			parts[i] = "(" + strings.Join(items, " ") + ")"
		}
	}
	return strings.Join(parts, ","), nil
}
