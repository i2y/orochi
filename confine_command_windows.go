package orochi

import "errors"

// Windows has no sandbox of the command (command/sandbox.go).

func secretPipe([]byte) (int, error)     { return 0, errors.ErrUnsupported }
func readSecretPipe(int) ([]byte, error) { return nil, errors.ErrUnsupported }
