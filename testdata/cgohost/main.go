// The program of TestCgoHost: a host that uses cgo, which the C compiler links.
package main

/*
static int three(void) { return 3; }
*/
import "C"

import (
	"context"
	"fmt"
	"os"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/stdlib"
)

func main() {
	fmt.Println("C says", C.three())
	it, err := orochi.New(orochi.Options{Stdlib: stdlib.FS, Stdout: os.Stdout, Stderr: os.Stderr})
	if err == nil {
		err = it.Exec(context.Background(), os.Args[1])
		it.Close()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
