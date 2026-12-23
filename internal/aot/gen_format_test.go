package aot

import (
	"bytes"
	"go/format"
	"os"
	"strings"
	"testing"
)

// TestGoPieces formats files in pieces of several sizes, which has to give what
// gofmt makes of the whole file.
func TestGoPieces(t *testing.T) {
	files := map[string][]byte{"decls": []byte(`// Code generated. DO NOT EDIT.

package p
import ("math"; "fmt")

var (
	a  int // one
	bcd   string  // two
)

type T struct {
x int
 long  string // y
}



// f is a function.
func f(a   int) (int) {
if a>0 { return a }
	return   math.MaxInt8
}

// The loop at line 3 of f, whose doc comment gofmt writes anew:
//
//	  3 ForIter A=3
//	  9 Move A=1
//	 10 LoadConst A=8
func g() {
fmt.Println(  "x\\n}\\n\\n" )
}

// alone

var x  = 1
var yy    = 2

func init() {
	x= T{ x:1,
	 long: "a" }.x
}

`)}
	for _, name := range []string{"flow.go", "infer.go", "typed.go", "pick.go", "params.go"} {
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		// Other spaces than gofmt's, and no raw strings, with which it is one
		// piece.
		text := strings.NewReplacer("`", `"`, "/*", "//", "\n\t", "\n  ", " = ", "   = ", "\n\n", "\n\n\n").Replace(string(src))
		if _, err := format.Source([]byte(text)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		files[name] = []byte(text)
	}
	for name, src := range files {
		want, err := format.Source(src)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, size := range []int{1, 100, 3000, len(src)} {
			got, err := formatPieces(src, size)
			if err != nil {
				t.Errorf("%s in pieces of %d: %v", name, size, err)
			} else if !bytes.Equal(got, want) {
				t.Errorf("%s in %d pieces of %d is not as gofmt makes it", name, len(goPieces(src, size)), size)
			}
		}
	}
	if n := len(goPieces(files["decls"], 1)); n != 4 {
		t.Errorf("the declarations are %d pieces", n)
	}
	if _, err := formatPieces([]byte("package p\n\nfunc f() {\n}\n\nfunc g() {\n\tx :=\n}\n\nfunc h() {\n}\n"), 1); err == nil || !strings.HasPrefix(err.Error(), "8:") {
		t.Errorf("the error of a file with a fault in line 8: %v", err)
	}
}
