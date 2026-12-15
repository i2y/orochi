// SPDX-License-Identifier: 0BSD
//
// Go translation of xz 5.8.5's liblzma lzma/lzma_encoder_presets.c,
// common/easy_preset.c and common/easy_encoder.c.

package lzma

const PresetLevelMask uint32 = 0x1f

// LZMAPreset is lzma_lzma_preset.
func LZMAPreset(options *OptionsLZMA, preset uint32) bool {
	level := preset & PresetLevelMask
	flags := preset &^ PresetLevelMask
	if level > 9 || flags&^PresetExtreme != 0 {
		return true
	}
	options.PresetDict = nil
	options.PresetDictSize = 0
	options.LC = LCDefault
	options.LP = LPDefault
	options.PB = PBDefault
	dictPow2 := [...]uint8{18, 20, 21, 22, 22, 23, 23, 24, 25, 26}
	options.DictSize = uint32(1) << dictPow2[level]
	if level <= 3 {
		options.Mode = ModeFast
		if level == 0 {
			options.MF = MFHC3
		} else {
			options.MF = MFHC4
		}
		if level <= 1 {
			options.NiceLen = 128
		} else {
			options.NiceLen = 273
		}
		depths := [...]uint32{4, 8, 24, 48}
		options.Depth = depths[level]
	} else {
		options.Mode = ModeNormal
		options.MF = MFBT4
		if level == 4 {
			options.NiceLen = 16
		} else if level == 5 {
			options.NiceLen = 32
		} else {
			options.NiceLen = 64
		}
		options.Depth = 0
	}
	if flags&PresetExtreme != 0 {
		options.Mode = ModeNormal
		options.MF = MFBT4
		if level == 3 || level == 5 {
			options.NiceLen = 192
			options.Depth = 0
		} else {
			options.NiceLen = 273
			options.Depth = 512
		}
	}
	return false
}

// EasyEncoder is lzma_easy_encoder.
func EasyEncoder(strm *Stream, preset uint32, check Check) Ret {
	var opt OptionsLZMA
	if LZMAPreset(&opt, preset) {
		strm.End()
		strm.TotalIn = 0
		strm.TotalOut = 0
		return OptionsError
	}
	return StreamEncoder(strm, []Filter{{ID: FilterLZMA2, Options: &opt}, {ID: VLIUnknown}}, check)
}
