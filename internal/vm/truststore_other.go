//go:build !darwin || orochi_nossl

package vm

// truststoreFrozen is for macOS (truststore_darwin.go): elsewhere truststore
// needs no module of orochi.
func truststoreFrozen(string) *_frozen { return nil }
