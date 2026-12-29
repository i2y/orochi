package orochi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"

	"github.com/i2y/orochi/internal/hostapi"
)

// The confinement of the orochi command itself, whose program runs in a
// sandbox (command/sandbox.go). It is that of an Executor's child
// (Confinement), with these differences:
//   - The command confines its own process, and there is no host outside: on
//     Linux in the two stages of confineSelf, and on macOS by executing
//     sandbox-exec, which executes the command again.
//   - The new process has the environment that the program may see.
//   - The process may use the terminal that it was started in. What puts
//     characters in the terminal's input, which the shell would read as a
//     command after the end of the program, is refused by the system too, for
//     the programs that it starts (TIOCSTI).
//   - The directories of code: Seatbelt lets the process read the files of
//     code in them alone. Landlock has no rule by the name of a file, and lets
//     it read all, so that the check of orochi alone refuses the others.

func init() {
	hostapi.ConfineCommand = confineCommand
	hostapi.RestartCommand = func(c hostapi.CommandConfinement) error {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		return execCommandStage(exe, os.Args, c, false)
	}
	hostapi.ResumeCommand = resumeCommand
}

// commandPolicy is the policy of c.
func commandPolicy(c hostapi.CommandConfinement) confinePolicy {
	return confinePolicy{read: c.Read, write: c.Write, net: c.Net, exec: c.Exec, code: c.Code, own: c.Own, temp: c.Temp, command: true}
}

// commandStageVar is the variable of the environment that has the
// commandStage of the new process, where it does not go through the stage of
// Linux's confinement. The new process unsets it before it runs any code.
const commandStageVar = "OROCHI_COMMAND_STAGE"

// commandConfinedVar is the variable of the environment by which a program that
// starts itself, or the command, in a sandbox like its own tells the new process
// that it is confined already, as a confined process cannot confine itself again
// (macOS), or not see that it did (Linux): it has the confinementID of the
// policy. A process that is told so wrongly has the confinement that the one
// that started it has, and orochi's own checks.
const commandConfinedVar = "OROCHI_CONFINED"

// inheritsConfinement reports whether a process with the policy p started this
// one, so that it is confined to p already, and lets the program of c, which is
// to have p, tell the same to the processes that it starts.
func inheritsConfinement(c *hostapi.CommandConfinement, p confinePolicy) bool {
	if !c.Exec {
		return false
	}
	id := confinementID(p)
	c.Environ = append(environWithout(c.Environ, commandConfinedVar), commandConfinedVar+"="+id)
	return os.Getenv(commandConfinedVar) == id && checkCommandConfined() == nil
}

// confinementID stands for the policy p. A confined process may not find out
// what p.temp is, which has the files of any such process.
func confinementID(p confinePolicy) string {
	p.temp = ""
	sum := sha256.Sum256([]byte(p.key()))
	return hex.EncodeToString(sum[:])
}

type commandStage struct {
	Confined bool            `json:"confined"`
	Payload  json.RawMessage `json:"payload"`
	// Secret is the descriptor of a pipe that has CommandConfinement.Secret, or
	// 0: other processes of the user can read an environment.
	Secret int `json:"secret,omitempty"`
}

// execCommandStage executes path with args and the environment of c, with
// the commandStage of c. It returns only an error.
func execCommandStage(path string, args []string, c hostapi.CommandConfinement, confined bool) error {
	st := commandStage{Confined: confined, Payload: c.Payload}
	if len(c.Secret) != 0 {
		fd, err := secretPipe(c.Secret)
		if err != nil {
			return err
		}
		st.Secret = fd
	}
	stage, err := json.Marshal(st)
	if err != nil {
		return err
	}
	env := append(environWithout(c.Environ, commandStageVar), commandStageVar+"="+string(stage))
	if err := syscall.Exec(path, args, env); err != nil {
		return fmt.Errorf("execute %s: %w", path, err)
	}
	return nil
}

// environWithout is environ without the variable name.
func environWithout(environ []string, name string) []string {
	out := make([]string, 0, len(environ)+1)
	for _, kv := range environ {
		if !strings.HasPrefix(kv, name+"=") {
			out = append(out, kv)
		}
	}
	return out
}

func resumeCommand(policy func(payload, secret []byte) (hostapi.CommandConfinement, error)) (bool, error) {
	if v, ok := os.LookupEnv(commandStageVar); ok {
		os.Unsetenv(commandStageVar)
		var stage commandStage
		if err := json.Unmarshal([]byte(v), &stage); err != nil {
			return true, fmt.Errorf("the state of the first process: %w", err)
		}
		var secret []byte
		if stage.Secret != 0 {
			var err error
			if secret, err = readSecretPipe(stage.Secret); err != nil {
				return true, fmt.Errorf("the state of the first process: %w", err)
			}
		}
		if _, err := policy(stage.Payload, secret); err != nil {
			return true, err
		}
		if stage.Confined {
			return true, checkCommandConfined()
		}
		return true, nil
	}
	carry, err := confineResumeCarry()
	if err != nil {
		return true, err
	}
	if carry == nil {
		return false, nil
	}
	if len(carry.Payload) == 0 {
		return true, errors.New("the first process left no state")
	}
	c, err := policy(carry.Payload, carry.Secret)
	if err != nil {
		return true, err
	}
	_, err = confineSelf(commandPolicy(c), nil)
	return true, err
}
