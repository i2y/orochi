// Go translation of zstd 1.6.0's lib/zstd_errors.h, lib/common/error_private.h
// and lib/common/error_private.c.
//
// Copyright (c) Meta Platforms, Inc. and affiliates.
// All rights reserved.
//
// This source code is licensed under both the BSD-style license (found in the
// LICENSE file in the root directory of this source tree) and the GPLv2 (found
// in the COPYING file in the root directory of this source tree).
// You may select, at your option, one of the above-listed licenses.
//
// orochi selects the BSD-style license; it is the file LICENSE of this folder.

package zstd

// ErrorCode is ZSTD_ErrorCode. Zero means that there is no error.
type ErrorCode uint8

const (
	Error_no_error                          ErrorCode = 0
	Error_GENERIC                           ErrorCode = 1
	Error_prefix_unknown                    ErrorCode = 10
	Error_version_unsupported               ErrorCode = 12
	Error_frameParameter_unsupported        ErrorCode = 14
	Error_frameParameter_windowTooLarge     ErrorCode = 16
	Error_corruption_detected               ErrorCode = 20
	Error_checksum_wrong                    ErrorCode = 22
	Error_literals_headerWrong              ErrorCode = 24
	Error_dictionary_corrupted              ErrorCode = 30
	Error_dictionary_wrong                  ErrorCode = 32
	Error_dictionaryCreation_failed         ErrorCode = 34
	Error_parameter_unsupported             ErrorCode = 40
	Error_parameter_combination_unsupported ErrorCode = 41
	Error_parameter_outOfBound              ErrorCode = 42
	Error_tableLog_tooLarge                 ErrorCode = 44
	Error_maxSymbolValue_tooLarge           ErrorCode = 46
	Error_maxSymbolValue_tooSmall           ErrorCode = 48
	Error_cannotProduce_uncompressedBlock   ErrorCode = 49
	Error_stabilityCondition_notRespected   ErrorCode = 50
	Error_stage_wrong                       ErrorCode = 60
	Error_init_missing                      ErrorCode = 62
	Error_memory_allocation                 ErrorCode = 64
	Error_workSpace_tooSmall                ErrorCode = 66
	Error_dstSize_tooSmall                  ErrorCode = 70
	Error_srcSize_wrong                     ErrorCode = 72
	Error_dstBuffer_null                    ErrorCode = 74
	Error_noForwardProgress_destFull        ErrorCode = 80
	Error_noForwardProgress_inputEmpty      ErrorCode = 82
	Error_frameIndex_tooLarge               ErrorCode = 100
	Error_seekableIO                        ErrorCode = 102
	Error_dstBuffer_wrong                   ErrorCode = 104
	Error_srcBuffer_wrong                   ErrorCode = 105
	Error_sequenceProducer_failed           ErrorCode = 106
	Error_externalSequences_invalid         ErrorCode = 107
	Error_maxCode                           ErrorCode = 120
)

// Error is the text of ZSTD_getErrorName.
func (e ErrorCode) Error() string { return GetErrorString(e) }

// err returns e as an error: nil when there is none.
func (e ErrorCode) err() error {
	if e == Error_no_error {
		return nil
	}
	return e
}

// GetErrorName is ZSTD_getErrorName for the error of a function of this
// package.
func GetErrorName(err error) string {
	if err == nil {
		return GetErrorString(Error_no_error)
	}
	if e, ok := err.(ErrorCode); ok {
		return GetErrorString(e)
	}
	return err.Error()
}

// GetErrorString is ERR_getErrorString.
func GetErrorString(code ErrorCode) string {
	switch code {
	case Error_no_error:
		return "No error detected"
	case Error_GENERIC:
		return "Error (generic)"
	case Error_prefix_unknown:
		return "Unknown frame descriptor"
	case Error_version_unsupported:
		return "Version not supported"
	case Error_frameParameter_unsupported:
		return "Unsupported frame parameter"
	case Error_frameParameter_windowTooLarge:
		return "Frame requires too much memory for decoding"
	case Error_corruption_detected:
		return "Data corruption detected"
	case Error_checksum_wrong:
		return "Restored data doesn't match checksum"
	case Error_literals_headerWrong:
		return "Header of Literals' block doesn't respect format specification"
	case Error_parameter_unsupported:
		return "Unsupported parameter"
	case Error_parameter_combination_unsupported:
		return "Unsupported combination of parameters"
	case Error_parameter_outOfBound:
		return "Parameter is out of bound"
	case Error_init_missing:
		return "Context should be init first"
	case Error_memory_allocation:
		return "Allocation error : not enough memory"
	case Error_workSpace_tooSmall:
		return "workSpace buffer is not large enough"
	case Error_stage_wrong:
		return "Operation not authorized at current processing stage"
	case Error_tableLog_tooLarge:
		return "tableLog requires too much memory : unsupported"
	case Error_maxSymbolValue_tooLarge:
		return "Unsupported max Symbol Value : too large"
	case Error_maxSymbolValue_tooSmall:
		return "Specified maxSymbolValue is too small"
	case Error_cannotProduce_uncompressedBlock:
		return "This mode cannot generate an uncompressed block"
	case Error_stabilityCondition_notRespected:
		return "pledged buffer stability condition is not respected"
	case Error_dictionary_corrupted:
		return "Dictionary is corrupted"
	case Error_dictionary_wrong:
		return "Dictionary mismatch"
	case Error_dictionaryCreation_failed:
		return "Cannot create Dictionary from provided samples"
	case Error_dstSize_tooSmall:
		return "Destination buffer is too small"
	case Error_srcSize_wrong:
		return "Src size is incorrect"
	case Error_dstBuffer_null:
		return "Operation on NULL destination buffer"
	case Error_noForwardProgress_destFull:
		return "Operation made no progress over multiple calls, due to output buffer being full"
	case Error_noForwardProgress_inputEmpty:
		return "Operation made no progress over multiple calls, due to input being empty"
	case Error_frameIndex_tooLarge:
		return "Frame index is too large"
	case Error_seekableIO:
		return "An I/O error occurred when reading/seeking"
	case Error_dstBuffer_wrong:
		return "Destination buffer is wrong"
	case Error_srcBuffer_wrong:
		return "Source buffer is wrong"
	case Error_sequenceProducer_failed:
		return "Block-level external sequence producer returned an error code"
	case Error_externalSequences_invalid:
		return "External sequences are not valid"
	}
	return "Unspecified error code"
}
