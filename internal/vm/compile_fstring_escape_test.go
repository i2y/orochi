package vm

import "testing"

// TestCompileFStringEscapeError compares the errors of compile() for an escape
// sequence of an f-string or a t-string that does not end with CPython's.
func TestCompileFStringEscapeError(t *testing.T) {
	checkSameAsCPython(t, `
for src in (r'f"\xz"', r't"\xz"', r'f"a{1}\N{zz}"', r'f"\u12" "x"', r'"x" f"\u12"', r'f"{1}\U1{2}"', r'(f"\xz" 3)',
            'f"""a\n\\xz"""', 'x = 1\ny = f"{x}\\x"\n', r'f"{f"\xz"}"', r'rf"\xz"', r'"\xz"'):
    try:
        compile(src, 'f', 'exec')
        print(src, 'ok')
    except Exception as e:
        print(src, type(e).__name__, e.args)
`)
}
