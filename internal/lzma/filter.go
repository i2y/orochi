// SPDX-License-Identifier: 0BSD
//
// Go translation of xz 5.8.5's liblzma common/filter_common.c,
// common/filter_encoder.c and common/filter_decoder.c.

package lzma

import "math"

type filterFeatures struct {
	id          uint64
	nonLastOK   bool
	lastOK      bool
	changesSize bool
}

var features = [...]filterFeatures{
	{FilterLZMA1, false, true, true},
	{FilterLZMA1EXT, false, true, true},
	{FilterLZMA2, false, true, true},
	{FilterX86, true, false, false},
	{FilterPowerPC, true, false, false},
	{FilterIA64, true, false, false},
	{FilterARM, true, false, false},
	{FilterARMThumb, true, false, false},
	{FilterARM64, true, false, false},
	{FilterSPARC, true, false, false},
	{FilterRISCV, true, false, false},
	{FilterDelta, true, false, false},
}

func chainCount(filters []Filter) int {
	for i, f := range filters {
		if f.ID == VLIUnknown {
			return i
		}
	}
	return len(filters)
}

func featureFind(id uint64) (filterFeatures, bool) {
	for _, f := range features {
		if f.id == id {
			return f, true
		}
	}
	return filterFeatures{}, false
}

// validateChain is lzma_validate_chain. count is the number of filters,
// excluding a VLIUnknown terminator if one is present.
func validateChain(filters []Filter) (count int, ret Ret) {
	if len(filters) == 0 || filters[0].ID == VLIUnknown {
		return 0, ProgError
	}

	changesSizeCount := 0
	nonLastOK := true
	lastOK := false

	count = chainCount(filters)
	for i := 0; i < count; i++ {
		ff, ok := featureFind(filters[i].ID)
		if !ok {
			return 0, OptionsError
		}
		if !nonLastOK {
			return 0, OptionsError
		}
		nonLastOK = ff.nonLastOK
		lastOK = ff.lastOK
		if ff.changesSize {
			changesSizeCount++
		}
	}

	if count > FiltersMax || !lastOK || changesSizeCount > 3 {
		return 0, OptionsError
	}
	return count, OK
}

type filterCoder struct {
	id           uint64
	init         initFunction
	memusage     func(options any) uint64
	blockSize    func(options any) uint64
	propsSizeGet func(options any) (size uint32, ret Ret)
	propsSizeFix uint32
	propsEncode  func(options any, out []byte) Ret
	propsDecode  func(props []byte) (options any, ret Ret)
}

var encoderDescriptors = []filterCoder{
	{FilterLZMA1, lzmaEncoderInit, lzmaEncoderMemusage, nil, nil, 5, lzmaPropsEncode, nil},
	{FilterLZMA1EXT, lzmaEncoderInit, lzmaEncoderMemusage, nil, nil, 5, lzmaPropsEncode, nil},
	{FilterLZMA2, lzma2EncoderInit, lzma2EncoderMemusage, lzma2BlockSize, nil, 1, lzma2PropsEncode, nil},
	{FilterX86, simpleX86EncoderInit, nil, nil, simplePropsSize, 0, simplePropsEncode, nil},
	{FilterPowerPC, simplePowerPCEncoderInit, nil, nil, simplePropsSize, 0, simplePropsEncode, nil},
	{FilterIA64, simpleIA64EncoderInit, nil, nil, simplePropsSize, 0, simplePropsEncode, nil},
	{FilterARM, simpleARMEncoderInit, nil, nil, simplePropsSize, 0, simplePropsEncode, nil},
	{FilterARMThumb, simpleARMThumbEncoderInit, nil, nil, simplePropsSize, 0, simplePropsEncode, nil},
	{FilterARM64, simpleARM64EncoderInit, nil, nil, simplePropsSize, 0, simplePropsEncode, nil},
	{FilterSPARC, simpleSPARCEncoderInit, nil, nil, simplePropsSize, 0, simplePropsEncode, nil},
	{FilterRISCV, simpleRISCVEncoderInit, nil, nil, simplePropsSize, 0, simplePropsEncode, nil},
	{FilterDelta, deltaEncoderInit, deltaCoderMemusage, nil, nil, 1, deltaPropsEncode, nil},
}

var decoderDescriptors = []filterCoder{
	{FilterLZMA1, lzmaDecoderInit, lzmaDecoderMemusage, nil, nil, 0, nil, lzmaPropsDecode},
	{FilterLZMA1EXT, lzmaDecoderInit, lzmaDecoderMemusage, nil, nil, 0, nil, lzmaPropsDecode},
	{FilterLZMA2, lzma2DecoderInit, lzma2DecoderMemusage, nil, nil, 0, nil, lzma2PropsDecode},
	{FilterX86, simpleX86DecoderInit, nil, nil, nil, 0, nil, simplePropsDecode},
	{FilterPowerPC, simplePowerPCDecoderInit, nil, nil, nil, 0, nil, simplePropsDecode},
	{FilterIA64, simpleIA64DecoderInit, nil, nil, nil, 0, nil, simplePropsDecode},
	{FilterARM, simpleARMDecoderInit, nil, nil, nil, 0, nil, simplePropsDecode},
	{FilterARMThumb, simpleARMThumbDecoderInit, nil, nil, nil, 0, nil, simplePropsDecode},
	{FilterARM64, simpleARM64DecoderInit, nil, nil, nil, 0, nil, simplePropsDecode},
	{FilterSPARC, simpleSPARCDecoderInit, nil, nil, nil, 0, nil, simplePropsDecode},
	{FilterRISCV, simpleRISCVDecoderInit, nil, nil, nil, 0, nil, simplePropsDecode},
	{FilterDelta, deltaDecoderInit, deltaCoderMemusage, nil, nil, 0, nil, deltaPropsDecode},
}

func encoderFind(id uint64) *filterCoder {
	for i := range encoderDescriptors {
		if encoderDescriptors[i].id == id {
			return &encoderDescriptors[i]
		}
	}
	return nil
}

func decoderFind(id uint64) *filterCoder {
	for i := range decoderDescriptors {
		if decoderDescriptors[i].id == id {
			return &decoderDescriptors[i]
		}
	}
	return nil
}

func FilterEncoderIsSupported(id uint64) bool { return encoderFind(id) != nil }
func FilterDecoderIsSupported(id uint64) bool { return decoderFind(id) != nil }

func rawCoderInit(next *nextCoder, options []Filter, encoder bool) Ret {
	count, ret := validateChain(options)
	if ret != OK {
		return ret
	}

	filters := make([]filterInfo, count+1)
	for i := 0; i < count; i++ {
		j := i
		if encoder {
			j = count - i - 1
		}
		var fc *filterCoder
		if encoder {
			fc = encoderFind(options[i].ID)
		} else {
			fc = decoderFind(options[i].ID)
		}
		if fc == nil || fc.init == nil {
			return OptionsError
		}
		filters[j].id = options[i].ID
		filters[j].init = fc.init
		filters[j].options = options[i].Options
	}
	filters[count].id = VLIUnknown

	ret = nextFilterInit(next, filters)
	if ret != OK {
		next.endCoder()
	}
	return ret
}

func rawCoderMemusage(filters []Filter, encoder bool) uint64 {
	if _, ret := validateChain(filters); ret != OK {
		return math.MaxUint64
	}

	var total uint64
	for i, count := 0, chainCount(filters); i < count; i++ {
		var fc *filterCoder
		if encoder {
			fc = encoderFind(filters[i].ID)
		} else {
			fc = decoderFind(filters[i].ID)
		}
		if fc == nil {
			return math.MaxUint64
		}
		if fc.memusage == nil {
			total += 1024
		} else {
			usage := fc.memusage(filters[i].Options)
			if usage == math.MaxUint64 {
				return math.MaxUint64
			}
			total += usage
		}
	}
	return total + memusageBase
}

// RawEncoder is lzma_raw_encoder.
func RawEncoder(strm *Stream, filters []Filter) Ret {
	ret := initNextStream(strm, func(next *nextCoder) Ret {
		return rawCoderInit(next, filters, true)
	})
	if ret != OK {
		return ret
	}
	strm.internal.supportedActions[Run] = true
	strm.internal.supportedActions[SyncFlush] = true
	strm.internal.supportedActions[Finish] = true
	return OK
}

// RawDecoder is lzma_raw_decoder.
func RawDecoder(strm *Stream, filters []Filter) Ret {
	ret := initNextStream(strm, func(next *nextCoder) Ret {
		return rawCoderInit(next, filters, false)
	})
	if ret != OK {
		return ret
	}
	strm.internal.supportedActions[Run] = true
	strm.internal.supportedActions[Finish] = true
	return OK
}

func RawEncoderMemusage(filters []Filter) uint64 { return rawCoderMemusage(filters, true) }
func RawDecoderMemusage(filters []Filter) uint64 { return rawCoderMemusage(filters, false) }

// FiltersUpdate is lzma_filters_update.
func FiltersUpdate(strm *Stream, filters []Filter) Ret {
	if strm.internal == nil || strm.internal.next.update == nil {
		return ProgError
	}
	if RawEncoderMemusage(filters) == math.MaxUint64 {
		return OptionsError
	}

	count := chainCount(filters)
	reversed := make([]Filter, count+1)
	for i := 0; i < count; i++ {
		reversed[count-i-1] = filters[i]
	}
	reversed[count].ID = VLIUnknown
	return strm.internal.next.update(strm.internal.next.coder, filters, reversed)
}

// PropertiesSize is lzma_properties_size.
func PropertiesSize(filter *Filter) (uint32, Ret) {
	fe := encoderFind(filter.ID)
	if fe == nil {
		if filter.ID <= VLIMax {
			return 0, OptionsError
		}
		return 0, ProgError
	}
	if fe.propsSizeGet == nil {
		return fe.propsSizeFix, OK
	}
	return fe.propsSizeGet(filter.Options)
}

// PropertiesEncode is lzma_properties_encode. out must be large enough.
func PropertiesEncode(filter *Filter, out []byte) Ret {
	fe := encoderFind(filter.ID)
	if fe == nil {
		return ProgError
	}
	if fe.propsEncode == nil {
		return OK
	}
	return fe.propsEncode(filter.Options, out)
}

// PropertiesDecode is lzma_properties_decode.
func PropertiesDecode(id uint64, props []byte) (any, Ret) {
	fd := decoderFind(id)
	if fd == nil {
		return nil, OptionsError
	}
	if fd.propsDecode == nil {
		if len(props) == 0 {
			return nil, OK
		}
		return nil, OptionsError
	}
	return fd.propsDecode(props)
}
