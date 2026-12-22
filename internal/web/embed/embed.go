// Package embed makes the interpreters of the pools of packages asgi and
// wsgi, from the Options of an embedder.
package embed

import (
	"context"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/internal/hostapi"
	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/internal/web"
)

// New returns the function that makes the interpreters of a pool.
func New(opts orochi.Options) func() (*web.Interp, error) {
	return func() (*web.Interp, error) {
		interp, err := orochi.New(opts)
		if err != nil {
			return nil, err
		}
		return &web.Interp{
			Main: func(ctx context.Context, fn func(ts *vm.ThreadState) error) error {
				return hostapi.RunMain(interp, ctx, opts.CancelGrace, fn)
			},
			Close: func(ctx context.Context) error { return hostapi.Close(interp, ctx, opts.CancelGrace) },
		}, nil
	}
}
