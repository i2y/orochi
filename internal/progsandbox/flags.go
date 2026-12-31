package progsandbox

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/i2y/orochi/internal/vm"
)

// CheckHost returns the error that the start of a program would have for the
// value host of --allow-net.
func CheckHost(host string) error {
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

// CheckVariable returns an error when name is no value of --allow-env.
func CheckVariable(name string) error {
	if strings.Contains(name, "=") || strings.Contains(strings.TrimSuffix(name, "*"), "*") {
		return errors.New("this is no name of a variable, nor the beginning of one with a *")
	}
	return nil
}

// ServerFiles reads the certificate and its key that args, the arguments of -m
// orochi.serve, name. The server is Go code and gets them with
// CommandConfinement.Secret: the process may not read the files, and Python code
// does not see the key.
func ServerFiles(args []string) (map[string][]byte, error) {
	files := map[string][]byte{}
	for i := 0; i < len(args) && args[i] != "--"; i++ {
		flag, name, ok := strings.Cut(args[i], "=")
		// argparse takes the beginning of a flag for the flag.
		if len(flag) < 3 || !strings.HasPrefix("--certfile", flag) && !strings.HasPrefix("--keyfile", flag) {
			continue
		}
		if !ok {
			if i++; i == len(args) {
				break // argparse tells of it
			}
			name = args[i]
		}
		if _, ok := files[name]; ok {
			continue
		}
		data, err := os.ReadFile(name)
		if err != nil {
			return nil, fmt.Errorf("%s %s: %w", flag, name, errors.Unwrap(err))
		}
		files[name] = data
	}
	return files, nil
}
