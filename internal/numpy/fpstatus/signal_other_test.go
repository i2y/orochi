//go:build !unix

package fpstatus

func selfSignal(stop <-chan struct{}) { <-stop }
