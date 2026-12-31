//go:build !unix

package embedprog

// Own returns nil: Embed writes no executable for this system.
func Own() (*Program, error) { return nil, nil }
