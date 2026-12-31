// The command show writes the program that is in its executable.
package main

import (
	"fmt"
	"os"

	"github.com/i2y/orochi/internal/embedprog"
)

func main() {
	p, err := embedprog.Own()
	if err != nil {
		fmt.Fprintln(os.Stderr, "show:", err)
		os.Exit(2)
	}
	if p == nil {
		fmt.Println("none")
		return
	}
	fmt.Printf("%s %s %q %q %+v %d %s\n", p.Entry, p.Module, p.Args, p.Packages, p.Sandbox, len(p.Zip), p.Zip[:min(len(p.Zip), 20)])
	fds, err := os.ReadDir("/dev/fd")
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, fd := range fds {
		if target, err := os.Readlink("/proc/self/fd/" + fd.Name()); err == nil && target == os.Args[0] {
			fmt.Println("open:", fd.Name())
		}
	}
	fmt.Println(len(fds), "descriptors")
}
