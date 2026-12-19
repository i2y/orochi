//go:build darwin || linux

package orochi

func init() {
	toolLimitChild = newChildExecutor
	toolLimitChildOpts = childOpts
}
