//go:build !darwin && !linux

package vm

import "time"

// processCPUTime is dropped_files.go's.
func processCPUTime() time.Duration { return 0 }

// fileWritersForget does nothing: there are no files here (dropped_files.go).
func fileWritersForget(ts *ThreadState) {}

// collectDescriptors is dropped_files.go's.
func collectDescriptors(ts *ThreadState) bool { return false }

// settleAccept is dropped_files.go's.
func settleAccept(ts *ThreadState, fd int) {}

// idleDropped is dropped_files.go's.
func idleDropped(ts *ThreadState, seen uint64) bool { return false }

// noteSocket is dropped_files.go's.
func (d *droppedState) noteSocket(ts *ThreadState, s *Object) {}

// usesBusyFile is dropped_files.go's.
func usesBusyFile(o *Object) bool { return false }

// nativeFinalizer is dropped_files.go's.
func nativeFinalizer(o *Object) bool { return false }

func nativeOnceUnused(o *Object) bool { return false }
