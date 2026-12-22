package orochi

import (
	"context"
	"time"

	"github.com/i2y/orochi/internal/hostapi"
	"github.com/i2y/orochi/internal/vm"
)

func init() {
	hostapi.New = func(config *vm.PyConfig) (any, error) { return newFromConfig(config) }
	hostapi.RunMain = func(interp any, ctx context.Context, grace time.Duration, fn func(ts *vm.ThreadState) error) error {
		err, _ := interp.(*Interpreter).runMain(ctx, cancelGrace(grace), 0, false, func(t *Thread) error { return fn(t.ts) })
		return err
	}
	hostapi.Close = func(interp any, ctx context.Context, grace time.Duration) error {
		return interp.(*Interpreter).closeContext(ctx, cancelGrace(grace))
	}
}
