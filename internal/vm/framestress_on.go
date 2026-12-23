//go:build framestress

package vm

import (
	"math/bits"
	"os"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/i2y/orochi/internal/bytecode"
)

// The framestress build has two modes, selected by OROCHI_FRAMESTRESS:
// "poison" fills temporary registers with a private object at frame entry,
// and "sweep" runs the complete frame sweep before calls. The empty value
// and "both" enable both. Sweeping before every call makes the vm suite
// take far more than 60 minutes, so the default is the permitted fallback
// of every eighth call; OROCHI_FRAMESTRESS_SWEEP_EVERY overrides it.
const framestressBuild = true

var (
	framestressMode         = os.Getenv("OROCHI_FRAMESTRESS")
	framestressPoison       = framestressMode == "" || framestressMode == "both" || framestressMode == "poison"
	framestressSweep        = framestressMode == "" || framestressMode == "both" || framestressMode == "sweep"
	framestressSweepEvery   = framestressSweepEveryValue()
	framestressSweepCount   uint64
	framestressPoisonOnce   sync.Once
	framestressPoisonType   TypeObject
	framestressPoisonObject Object
)

// maxSites is as in the normal build. OROCHI_FRAMESTRESS_SITES lowers it, so that
// most sites of every program share the entry that nothing may fill.
var maxSites = func() int {
	n, err := strconv.ParseUint(os.Getenv("OROCHI_FRAMESTRESS_SITES"), 10, 16)
	if err != nil {
		return 1<<16 - 1
	}
	return int(n)
}()

// framestressCheckSite checks, before the cache of the instruction in of code is
// used, that its generic operation op is one that has a cache, and that the entry
// of the sites past maxSites is still empty.
func framestressCheckSite(code *PyCodeObject, in *bytecode.Instr, op bytecode.Op) {
	if !hasCache(op) {
		panic("framestress: the cache of a " + op.String() + ", which has none")
	}
	caches := code.inlineCaches()
	if int(in.Cache) >= len(caches) {
		panic("framestress: a " + op.String() + " with the cache " + strconv.Itoa(int(in.Cache)) + " of " + strconv.Itoa(len(caches)))
	}
	if len(caches) > maxSites && caches[maxSites] != (inlineCache{kind: cacheNever}) {
		panic("framestress: the shared cache of the sites past the limit was filled")
	}
}

func framestressSweepEveryValue() uint64 {
	n, err := strconv.ParseUint(os.Getenv("OROCHI_FRAMESTRESS_SWEEP_EVERY"), 10, 64)
	if err != nil || n == 0 {
		return 8
	}
	return n
}

func framestressPoisonValue() Value {
	framestressPoisonOnce.Do(func() {
		// A private type with object's behavior: the poison must never
		// reach Python, but if a validation bug exposes it, nothing about
		// it is a real object instance.
		framestressPoisonType = PyBaseObject_Type
		framestressPoisonType.TpName = "framestress poison"
		framestressPoisonObject.ObType = &framestressPoisonType
	})
	return Value{O: &framestressPoisonObject}
}

func framestressDeadValue() Value {
	if framestressPoison {
		return framestressPoisonValue()
	}
	return NULL
}

// framestressPoisonFrame fills the temporaries of a new frame. A correct
// register bytecode writes a temporary before reading it, so the poison is
// never a valid operand.
func framestressPoisonFrame(frame *_PyInterpreterFrame) {
	if !framestressPoison {
		return
	}
	poison := framestressPoisonValue()
	code := _PyFrame_GetCode(frame)
	for i := code.coNlocalsplus; i < len(frame.localsplus); i++ {
		frame.localsplus[i] = poison
	}
}

// framestressCheckFree checks that frame, which a push takes, has no rare
// field (frameRare).
func framestressCheckFree(frame *_PyInterpreterFrame) {
	if frame.special&^frameFirst != 0 || frame.owner != FRAME_OWNED_BY_THREAD || frame.genSize != 0 ||
		!frame.fLocals.IsNULL() || frame.frameObj != nil || frame.gen != nil || !frame.initObj.IsNULL() {
		panic("framestress: a pushed frame has rare fields of its last use")
	}
}

// codeStress is the framestress state of a code object (PyCodeObject embeds
// it): the precomputed input mask of each instruction.
type codeStress struct {
	coStressReads [][]uint64
	coStressOnce  sync.Once
}

// framestressReadMasks computes, once per code object, the registers each
// instruction can read before their first write in the fused sequence that
// starts at that instruction. Checking the mask at dispatch is what makes
// every operation on a poisoned register raise SystemError.
func framestressReadMasks(code *PyCodeObject) [][]uint64 {
	code.coStressOnce.Do(func() {
		n := len(code.code)
		words := (code.coFramesize + 63) / 64
		masks := make([][]uint64, n)
		set := func(mask []uint64, r int32) {
			if r >= 0 && int(r) < code.coFramesize {
				mask[uint(r)/64] |= 1 << (uint(r) % 64)
			}
		}
		for pc := 0; pc < n; pc++ {
			mask := make([]uint64, words)
			written := make([]uint64, words)
			for q := pc; q < n; q++ {
				in := code.code[q]
				read, write := bytecode.RegEffects(nil, in)
				for _, r := range read {
					if r >= 0 && int(r) < code.coFramesize && written[uint(r)/64]&(1<<(uint(r)%64)) == 0 {
						set(mask, r)
					}
				}
				for _, r := range write {
					set(written, r)
				}
				next := false
				if in.Op == bytecode.OpMove && in.Flags&bytecode.InstrFlagMoveChain != 0 {
					next = true
				}
				if in.Flags&(bytecode.InstrFlagFusedNext|bytecode.InstrFlagFusedBranch|bytecode.InstrFlagFusedCall) != 0 {
					next = true
				}
				if !next {
					break
				}
			}
			masks[pc] = mask
		}
		code.coStressReads = masks
	})
	return code.coStressReads
}

func framestressCheckReads(ts *ThreadState, code *PyCodeObject, instrs []bytecode.Instr, regs []Value, pc int) bool {
	if !framestressPoison {
		return false
	}
	poison := framestressPoisonValue()
	mask := framestressReadMasks(code)[pc]
	for word, bits64 := range mask {
		for bits64 != 0 {
			r := word*64 + bits.TrailingZeros64(bits64)
			// Compare only the object pointer. The sweep deliberately clears
			// just .O; a slot that held an inline int or float can therefore
			// have poison in .O with a stale scalar in .N.
			if r < len(regs) && regs[r].O == poison.O {
				if os.Getenv("OROCHI_FRAMESTRESS_DEBUG") != "" {
					println("framestress poison", code.coQualname.goString(), "pc", pc, "register", r, "op", instrs[pc].Op.String())
				}
				PyErr_SetString(ts, PyExc_SystemError, "poisoned register")
				return true
			}
			bits64 &= bits64 - 1
		}
	}
	return false
}

func framestressBeforeCall(ts *ThreadState) {
	if !framestressSweep {
		return
	}
	n := atomic.AddUint64(&framestressSweepCount, 1)
	if n%framestressSweepEvery == 0 {
		python_sweep_all_frames(ts)
	}
}

// framestressCheckPart checks a str that has the note of strMemory, each time
// that the note is made or read; old characters in its place do not pass:
// its characters are not in its object, and the memory is not smaller than
// they are nor much more than twice as large (a buffer of concatenations can
// have a little more room), but for a large part that the memory limit did not
// let copy.
func framestressCheckPart(s *StrObject) {
	n := len(s.data)
	if s.dataInside() || s.cat == catShared || s.kind == 0 || n > int(s.inlineData[0]) || n < memLargeAlloc && n < int(s.inlineData[0])/3 {
		panic("framestress: a str with a wrong note of its memory")
	}
}
