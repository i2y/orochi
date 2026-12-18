package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"syscall"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/internal/stdfds"
	"github.com/i2y/orochi/mcpserver"
)

// repeatedStrings is the flag.Value of the repeatable allow-list flags.
type repeatedStrings []string

func (values *repeatedStrings) String() string { return fmt.Sprint([]string(*values)) }

func (values *repeatedStrings) Set(value string) error {
	*values = append(*values, value)
	return nil
}

// parseMCPFlags parses the flags after orochi --mcp. The numeric limit
// fields keep their zero values, which Executor turns into its defaults.
func parseMCPFlags(args []string, stderr io.Writer) (orochi.ExecOptions, error) {
	var opts orochi.ExecOptions
	var read, write, net repeatedStrings
	var allowExec, noSandbox bool

	flags := flag.NewFlagSet("orochi --mcp", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		// Print the documented double-dash spelling; flag.PrintDefaults uses
		// the single-dash spelling of Go's flag package even though both are
		// accepted.
		fmt.Fprint(stderr, `Usage of orochi --mcp [server flags]:
  --allow-read PATH
      allow Python code to read PATH (repeatable)
  --allow-write PATH
      allow Python code to write PATH (repeatable; writing implies reading)
  --allow-net HOST[:PORT]
      allow Python code to reach HOST[:PORT] (repeatable)
  --allow-exec
      allow Python code to start subprocesses
  --no-sandbox
      run Python code without a sandbox
  --timeout DURATION
      time limit of each run_python call (0 uses the executor default; negative disables it)
  --max-steps N
      step budget of each run_python call (0 is no budget)
  --max-output BYTES
      bytes of stdout and stderr kept by each result (0 uses the executor default)
`)
	}
	flags.Var(&read, "allow-read", "allow Python code to read `PATH` (repeatable)")
	flags.Var(&write, "allow-write", "allow Python code to write `PATH` (repeatable; writing implies reading)")
	flags.Var(&net, "allow-net", "allow Python code to reach `HOST[:PORT]` (repeatable)")
	flags.BoolVar(&allowExec, "allow-exec", false, "allow Python code to start subprocesses")
	flags.BoolVar(&noSandbox, "no-sandbox", false, "run Python code without a sandbox")
	timeout := flags.Duration("timeout", 0, "time limit of each run_python call (0 uses the executor default; negative disables it)")
	maxSteps := flags.Int64("max-steps", 0, "step budget of each run_python call (0 is no budget)")
	maxOutput := flags.Int("max-output", 0, "bytes of stdout and stderr kept by each result (0 uses the executor default)")
	if err := flags.Parse(args); err != nil {
		return opts, err
	}
	if flags.NArg() != 0 {
		return opts, fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	if noSandbox && (len(read) != 0 || len(write) != 0 || len(net) != 0 || allowExec) {
		return opts, fmt.Errorf("--no-sandbox cannot be combined with the sandbox allow flags")
	}

	opts.Limits.Timeout = *timeout
	opts.Limits.MaxSteps = *maxSteps
	opts.Limits.MaxOutput = *maxOutput
	if noSandbox {
		opts.NoSandbox = true
		return opts, nil
	}
	opts.Sandbox = &orochi.Sandbox{
		Read:  append([]string(nil), read...),
		Write: append([]string(nil), write...),
		Net:   append([]string(nil), net...),
		Exec:  allowExec,
	}
	return opts, nil
}

// runMCP is orochi --mcp. Its first operation is the standard-descriptor
// protection, before flag parsing, logging or the interpreter: after it,
// fd 1 of the process points at stderr and fd 0 at the null device, while
// the returned files are the client's original stdout and stdin.
func runMCP(args []string) int {
	protocolIn, protocolOut, err := stdfds.Protect()
	if err != nil {
		fmt.Fprintf(os.Stderr, "orochi --mcp: cannot protect the protocol descriptors: %v\n", err)
		return 2
	}
	defer protocolIn.Close()
	defer protocolOut.Close()

	execOpts, err := parseMCPFlags(args, os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "orochi --mcp: %v\n", err)
		return 2
	}
	if runtime.GOOS == "windows" && !execOpts.NoSandbox {
		fmt.Fprintln(os.Stderr, "orochi --mcp: the sandbox is not implemented on Windows; use --no-sandbox to run Python code with the rights of the process")
		return 2
	}
	if runtime.GOOS != "windows" && execOpts.Sandbox != nil {
		// stdfds.Protect has made fd 1 a copy of fd 2, so the code may
		// use it as its standard output without reaching the protocol
		// stream. Executor cannot grant it itself: in an ordinary host fd 1
		// is the host's output, not a safe standard stream of the session.
		execOpts.Sandbox.FDs = append(execOpts.Sandbox.FDs, 1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	inputDone := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			// Serve returns without waiting for a read that blocks on
			// the input; closing it makes a later read fail at once.
			// os.File.Close is safe to repeat.
			protocolIn.Close()
		case <-inputDone:
		}
	}()
	defer close(inputDone)

	err = mcpserver.Serve(ctx, protocolIn, protocolOut, mcpserver.Options{
		Exec: execOpts,
		Logf: func(format string, args ...any) {
			fmt.Fprintf(os.Stderr, "orochi --mcp: "+format+"\n", args...)
		},
	})
	if err != nil && ctx.Err() == nil {
		fmt.Fprintf(os.Stderr, "orochi --mcp: %v\n", err)
		return 1
	}
	return 0
}
