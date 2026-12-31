package bundler

import (
	"context"
	"io"
)

// SetBuild replaces what orochi.bundle calls to build.
func SetBuild(f func(context.Context, *Request, io.Writer) error) { build = f }
