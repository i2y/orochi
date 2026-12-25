package vm

import (
	"reflect"
	"testing"
)

// TestChunkPoolsRecycle checks what recycle gives back: every chunk of a
// thread state with no frame pushed, cleared, and nothing of a thread
// state that ends with frames on it.
func TestChunkPoolsRecycle(t *testing.T) {
	obj := typeValue(&PyLong_Type)
	// push pushes a frame of n registers and fills it, as a call does.
	push := func(ts *ThreadState, n int) *_PyInterpreterFrame {
		frame := _PyThreadState_PushFrame(ts, n)
		frame.fFuncobj = obj.O
		frame.fExecutable = obj.O
		for i := range frame.localsplus {
			frame.localsplus[i] = obj
		}
		return frame
	}
	// pushes pushes frames: enough for a second chunk of frame structs,
	// and with their registers a second chunk of the data stack.
	pushes := func(ts *ThreadState) []*_PyInterpreterFrame {
		var frames []*_PyInterpreterFrame
		for range frameChunkLen + 3 {
			frames = append(frames, push(ts, datastackChunkValues/frameChunkLen+10))
		}
		return frames
	}
	pop := func(ts *ThreadState, frames []*_PyInterpreterFrame) {
		for i := len(frames) - 1; i >= 0; i-- {
			_PyThreadState_PopFrame(ts, frames[i])
		}
	}
	empty := func(chunk *datastackChunk) bool {
		for _, v := range chunk.data {
			if v.O != nil || v.N != 0 {
				return false
			}
		}
		return chunk.top == 0 && chunk.dirty == 0 && chunk.previous == nil
	}
	emptyFrames := func(chunk *frameChunk) bool {
		return reflect.ValueOf(*chunk).IsZero()
	}

	t.Run("no frame", func(t *testing.T) {
		ts := &ThreadState{}
		pop(ts, pushes(ts))
		data, spare, frames := ts.datastack, ts.spareChunk, ts.frameChunks
		if spare == nil || frames.next == nil {
			t.Fatal("the frames did not take two chunks of each kind")
		}
		second := frames.next
		var p chunkPools
		p.recycle(ts)
		for _, chunk := range []*datastackChunk{data, spare} {
			if !empty(chunk) {
				t.Errorf("a chunk of the data stack holds values after recycle")
			}
		}
		for _, chunk := range []*frameChunk{frames, second} {
			if !emptyFrames(chunk) {
				t.Errorf("a chunk of frame structs holds frames after recycle")
			}
		}
	})

	t.Run("frames pushed", func(t *testing.T) {
		ts := &ThreadState{}
		frames := pushes(ts)
		pop(ts, frames[1:])
		var p chunkPools
		p.recycle(ts)
		if !Is(ts.datastack.data[0], obj) || !Is(objectValue(ts.frameChunks.frames[0].fFuncobj), obj) {
			t.Error("recycle cleared the chunks of a thread state with a frame pushed")
		}
		if p.data.Get() != nil || p.frames.Get() != nil {
			t.Error("recycle gave back the chunks of a thread state with a frame pushed")
		}
	})

	t.Run("a current frame", func(t *testing.T) {
		ts := &ThreadState{}
		pop(ts, pushes(ts))
		ts.currentFrame = &_PyInterpreterFrame{}
		var p chunkPools
		p.recycle(ts)
		if p.data.Get() != nil || p.frames.Get() != nil {
			t.Error("recycle gave back the chunks of a thread state with a current frame")
		}
	})

	t.Run("a large chunk", func(t *testing.T) {
		ts := &ThreadState{}
		frame := push(ts, datastackChunkValues+1)
		_PyThreadState_PopFrame(ts, frame)
		var p chunkPools
		p.recycle(ts)
		if p.data.Get() != nil {
			t.Error("recycle gave back a chunk of the data stack larger than the standard size")
		}
	})
}
