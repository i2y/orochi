package main

import (
	"errors"
	"flag"
	"fmt"
	"runtime"
	"strings"

	"github.com/i2y/orochi/aotrt"
	"github.com/i2y/orochi/internal/vm"
)

// sandboxFlags adds the flags of the sandbox to flags. Each of them that the
// command line has sets *to, which is nil without one.
func sandboxFlags(flags *flag.FlagSet, to **aotrt.Permissions) {
	set := func(name, usage string, value func(p *aotrt.Permissions, value string) error) {
		flags.Func(name, usage, func(v string) error {
			if v == "" {
				return errors.New("give a value")
			}
			if *to == nil {
				*to = new(aotrt.Permissions)
			}
			return value(*to, v)
		})
	}
	is := func(name, usage string, value func(p *aotrt.Permissions)) {
		flags.BoolFunc(name, usage, func(v string) error {
			if v != "true" {
				return errors.New("the flag takes no value")
			}
			if *to == nil {
				*to = new(aotrt.Permissions)
			}
			value(*to)
			return nil
		})
	}
	is("sandbox", "run the program of -o in a sandbox that allows nothing more than its own files", func(*aotrt.Permissions) {})
	set("allow-read", "allow the program to read the `path`; implies -sandbox, as the flags below; may be given more than once", func(p *aotrt.Permissions, v string) error {
		p.Read = append(p.Read, v)
		return nil
	})
	set("allow-write", "allow the program to read and write the `path`; may be given more than once", func(p *aotrt.Permissions, v string) error {
		p.Write = append(p.Write, v)
		return nil
	})
	set("allow-net", "allow the program to reach the `host[:port]`, or to serve at it; may be given more than once", func(p *aotrt.Permissions, v string) error {
		if err := checkHost(v); err != nil {
			return err
		}
		p.Net = append(p.Net, v)
		return nil
	})
	set("allow-env", "allow the program to see the environment variable `name`, or name*; may be given more than once", func(p *aotrt.Permissions, v string) error {
		if strings.Contains(v, "=") || strings.Contains(strings.TrimSuffix(v, "*"), "*") {
			return errors.New("this is no name of a variable, nor the beginning of one with a *")
		}
		p.Env = append(p.Env, v)
		return nil
	})
	is("allow-exec", "allow the program to start other programs", func(p *aotrt.Permissions) { p.Exec = true })
	is("sandbox-log", "write what the sandbox refuses to standard error", func(p *aotrt.Permissions) { p.Log = true })
	set("confine", "`none` leaves out the confinement by the operating system", func(p *aotrt.Permissions, v string) error {
		if v != "none" {
			return fmt.Errorf("%s: the only value is none", v)
		}
		p.NoConfine = true
		return nil
	})
}

// checkHost returns the error that the start of the binary would have for the
// value of -allow-net.
func checkHost(host string) error {
	if runtime.GOOS == "windows" {
		return nil // no sandbox to ask
	}
	sb, err := vm.NewSandbox(vm.SandboxConfig{Net: []string{host}, OwnProcess: true, PrivateNames: true})
	if err != nil {
		return err
	}
	sb.Release()
	return nil
}
