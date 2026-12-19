// Package version reads the version of orochi's module, github.com/i2y/orochi,
// from the build information that the go command records in a binary
// (runtime/debug.ReadBuildInfo): in the commands of the module, and in a Go
// program that requires the module.
package version

import (
	"runtime/debug"
	"sync"
)

// Module is the path of orochi's module.
const Module = "github.com/i2y/orochi"

// Find returns orochi's module in info: the main module when it is
// orochi's, as in the commands of the module, and otherwise the required
// module of that path. It returns nil when info has neither, or is nil.
func Find(info *debug.BuildInfo) *debug.Module {
	if info == nil {
		return nil
	}
	if info.Main.Path == Module {
		return &info.Main
	}
	for _, dep := range info.Deps {
		if dep.Path == Module {
			return dep
		}
	}
	return nil
}

// Describe returns the version of mod for people. The version is a release
// such as "v0.9.1", a pseudo-version for a commit between releases, or
// "(devel)" for a build in the module itself without version control
// information. A module that a replace directive replaces gets the
// replacement after it: "v0.9.1 replaced by example.com/fork v0.9.2", or
// "v0.9.1 replaced by a directory". It names no directory. Describe returns
// "(unknown)" when mod is nil.
func Describe(mod *debug.Module) string {
	switch {
	case mod == nil:
		return "(unknown)"
	case mod.Replace != nil && mod.Replace.Version != "":
		return mod.Version + " replaced by " + mod.Replace.Path + " " + mod.Replace.Version
	case mod.Replace != nil:
		return mod.Version + " replaced by a directory"
	}
	return mod.Version
}

// String returns Describe of orochi's module in the build information of
// the running binary. It reads the build information once.
var String = sync.OnceValue(func() string {
	info, _ := debug.ReadBuildInfo()
	return Describe(Find(info))
})
