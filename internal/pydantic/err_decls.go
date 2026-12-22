// The declarations of the errors that the validators use (src/errors).
//
// The representation of errorType is provisional until the errors are
// translated. The names and the parameters of the functions here stay.

package pydantic

import (
	"math/big"

	"github.com/i2y/orochi/internal/pydantic/jiter"
)

// valErrKind is the variant of a ValError.
type valErrKind uint8

const (
	lineErrors    valErrKind = iota + 1 // LineErrors: lines says what is wrong with the input
	internalErr                         // InternalErr: a Python exception is set on the thread state
	omitErr                             // Omit: a validator raised PydanticOmit
	useDefaultErr                       // UseDefault: a validator raised PydanticUseDefault
)

// valError is ValError, the error of a ValResult. A nil *valError is Ok.
type valError struct {
	kind  valErrKind
	lines []lineError
}

// The errors without lines have no state: one of each is enough.
var (
	errInternal   = &valError{kind: internalErr}
	errOmit       = &valError{kind: omitErr}
	errUseDefault = &valError{kind: useDefaultErr}
)

// lineError is ValLineError.
type lineError struct {
	typ errorType
	// loc is reversed: the outermost item is the last.
	loc   location
	input inputValue
}

// newValError is ValError::new.
func newValError(typ errorType, in input) *valError {
	return newValErrorValue(typ, in.asErrorValue())
}

// newValErrorLoc is ValError::new_with_loc.
func newValErrorLoc(typ errorType, in input, item locItem) *valError {
	return newValError(typ, in).withOuterLocation(item)
}

// newValErrorValue is ValError::new_custom_input.
func newValErrorValue(typ errorType, value inputValue) *valError {
	return newValErrorLines([]lineError{{typ: typ, input: value}})
}

// newValErrorLines is ValError::LineErrors(lines).
func newValErrorLines(lines []lineError) *valError {
	return &valError{kind: lineErrors, lines: lines}
}

// withOuterLocation is with_outer_location: it adds item to the locations of
// the lines of e, in place, and returns e.
func (e *valError) withOuterLocation(item locItem) *valError {
	for i := range e.lines {
		e.lines[i].loc = append(e.lines[i].loc, item)
	}
	return e
}

// location is Location, from the innermost item to the outermost.
type location []locItem

// locItem is LocItem: a text (S and PyS) or an integer (I).
type locItem struct {
	text  string
	index int64
	isInt bool
}

func locText(s string) locItem { return locItem{text: s} }
func locInt(i int64) locItem   { return locItem{index: i, isInt: true} }

// inputValue is InputValue, the input that an error shows: a Python object, or
// the JSON value js when that is not nil.
type inputValue struct {
	py Value
	js *jiter.Value
}

// number is Number, a bound in an error.
type number struct {
	kind    numberKind
	integer int64
	big     *big.Int
	float   float64
	text    string
}

type numberKind uint8

const (
	numberInt numberKind = iota
	numberBigInt
	numberFloat
	numberString
)

// errorType is ErrorType: the variant and the values of its fields. No text is
// made before somebody asks for it.
type errorType struct {
	kind   errorKind
	fields []any
	// context is the user's context, a dict or NULL.
	context Value
}

// errorKind is the variant of an ErrorType, in the crate's order.
type errorKind uint8

const (
	kindNoSuchAttribute errorKind = iota
	kindJsonInvalid
	kindJsonType
	kindNeedsPythonObject
	kindRecursionLoop
	kindRecursionDepthExceeded
	kindMissing
	kindFrozenField
	kindFrozenInstance
	kindExtraForbidden
	kindInvalidKey
	kindGetAttributeError
	kindModelType
	kindModelAttributesType
	kindDataclassType
	kindDataclassExactType
	kindNamedTupleType
	kindDefaultFactoryNotCalled
	kindNoneRequired
	kindGreaterThan
	kindGreaterThanEqual
	kindLessThan
	kindLessThanEqual
	kindMultipleOf
	kindFiniteNumber
	kindTooShort
	kindTooLong
	kindIterableType
	kindIterationError
	kindStringType
	kindStringUnicode
	kindStringTooShort
	kindStringTooLong
	kindStringPatternMismatch
	kindStringNotAscii
	kindEnum
	kindDictType
	kindFrozenDictType
	kindOrderedDictType
	kindCounterType
	kindMappingType
	kindListType
	kindDequeType
	kindTupleType
	kindSetType
	kindSetItemNotHashable
	kindBoolType
	kindBoolParsing
	kindIntType
	kindIntParsing
	kindIntParsingSize
	kindIntFromFloat
	kindFloatType
	kindFloatParsing
	kindBytesType
	kindBytesTooShort
	kindBytesTooLong
	kindBytesInvalidEncoding
	kindValueError
	kindAssertionError
	kindCustomError
	kindLiteralError
	kindMissingSentinelError
	kindEllipsisError
	kindDateType
	kindDateParsing
	kindDateFromDatetimeParsing
	kindDateFromDatetimeInexact
	kindDatePast
	kindDateFuture
	kindTimeType
	kindTimeParsing
	kindDatetimeType
	kindDatetimeParsing
	kindDatetimeObjectInvalid
	kindDatetimeFromDateParsing
	kindDatetimePast
	kindDatetimeFuture
	kindTimezoneNaive
	kindTimezoneAware
	kindTimezoneOffset
	kindTimeDeltaType
	kindTimeDeltaParsing
	kindFrozenSetType
	kindIsInstanceOf
	kindIsSubclassOf
	kindCallableType
	kindUnionTagInvalid
	kindUnionTagNotFound
	kindArgumentsType
	kindMissingArgument
	kindUnexpectedKeywordArgument
	kindMissingKeywordOnlyArgument
	kindUnexpectedPositionalArgument
	kindMissingPositionalOnlyArgument
	kindMultipleArgumentValues
	kindUrlType
	kindUrlParsing
	kindUrlSyntaxViolation
	kindUrlTooLong
	kindUrlScheme
	kindUuidType
	kindUuidParsing
	kindUuidVersion
	kindDecimalType
	kindDecimalParsing
	kindDecimalMaxDigits
	kindDecimalMaxPlaces
	kindDecimalWholeDigits
	kindFractionType
	kindFractionParsing
	kindComplexType
	kindComplexStrParsing
	numErrorKinds
)

// One constructor for each variant of ErrorType, with the fields in the crate's
// order. An actualLength of -1 is None.

func errNoSuchAttribute(attribute string) errorType {
	return errorType{kind: kindNoSuchAttribute, fields: []any{attribute}}
}

func errJsonInvalid(message string) errorType {
	return errorType{kind: kindJsonInvalid, fields: []any{message}}
}

func errJsonType() errorType { return errorType{kind: kindJsonType} }

func errNeedsPythonObject(methodName string) errorType {
	return errorType{kind: kindNeedsPythonObject, fields: []any{methodName}}
}

func errRecursionLoop() errorType { return errorType{kind: kindRecursionLoop} }

func errRecursionDepthExceeded() errorType { return errorType{kind: kindRecursionDepthExceeded} }

func errMissing() errorType { return errorType{kind: kindMissing} }

func errFrozenField() errorType { return errorType{kind: kindFrozenField} }

func errFrozenInstance() errorType { return errorType{kind: kindFrozenInstance} }

func errExtraForbidden() errorType { return errorType{kind: kindExtraForbidden} }

func errInvalidKey() errorType { return errorType{kind: kindInvalidKey} }

func errGetAttributeError(message string) errorType {
	return errorType{kind: kindGetAttributeError, fields: []any{message}}
}

func errModelType(className string) errorType {
	return errorType{kind: kindModelType, fields: []any{className}}
}

func errModelAttributesType() errorType { return errorType{kind: kindModelAttributesType} }

func errDataclassType(className string) errorType {
	return errorType{kind: kindDataclassType, fields: []any{className}}
}

func errDataclassExactType(className string) errorType {
	return errorType{kind: kindDataclassExactType, fields: []any{className}}
}

func errNamedTupleType(className string) errorType {
	return errorType{kind: kindNamedTupleType, fields: []any{className}}
}

func errDefaultFactoryNotCalled() errorType { return errorType{kind: kindDefaultFactoryNotCalled} }

func errNoneRequired() errorType { return errorType{kind: kindNoneRequired} }

func errGreaterThan(gt number) errorType {
	return errorType{kind: kindGreaterThan, fields: []any{gt}}
}

func errGreaterThanEqual(ge number) errorType {
	return errorType{kind: kindGreaterThanEqual, fields: []any{ge}}
}

func errLessThan(lt number) errorType {
	return errorType{kind: kindLessThan, fields: []any{lt}}
}

func errLessThanEqual(le number) errorType {
	return errorType{kind: kindLessThanEqual, fields: []any{le}}
}

func errMultipleOf(multipleOf number) errorType {
	return errorType{kind: kindMultipleOf, fields: []any{multipleOf}}
}

func errFiniteNumber() errorType { return errorType{kind: kindFiniteNumber} }

func errTooShort(fieldType string, minLength int, actualLength int) errorType {
	return errorType{kind: kindTooShort, fields: []any{fieldType, minLength, actualLength}}
}

func errTooLong(fieldType string, maxLength int, actualLength int) errorType {
	return errorType{kind: kindTooLong, fields: []any{fieldType, maxLength, actualLength}}
}

func errIterableType() errorType { return errorType{kind: kindIterableType} }

func errIterationError(message string) errorType {
	return errorType{kind: kindIterationError, fields: []any{message}}
}

func errStringType() errorType { return errorType{kind: kindStringType} }

func errStringUnicode() errorType { return errorType{kind: kindStringUnicode} }

func errStringTooShort(minLength int) errorType {
	return errorType{kind: kindStringTooShort, fields: []any{minLength}}
}

func errStringTooLong(maxLength int) errorType {
	return errorType{kind: kindStringTooLong, fields: []any{maxLength}}
}

func errStringPatternMismatch(pattern string) errorType {
	return errorType{kind: kindStringPatternMismatch, fields: []any{pattern}}
}

func errStringNotAscii() errorType { return errorType{kind: kindStringNotAscii} }

func errEnum(expected string) errorType {
	return errorType{kind: kindEnum, fields: []any{expected}}
}

func errDictType() errorType { return errorType{kind: kindDictType} }

func errFrozenDictType() errorType { return errorType{kind: kindFrozenDictType} }

func errOrderedDictType() errorType { return errorType{kind: kindOrderedDictType} }

func errCounterType() errorType { return errorType{kind: kindCounterType} }

func errMappingType(message string) errorType {
	return errorType{kind: kindMappingType, fields: []any{message}}
}

func errListType() errorType { return errorType{kind: kindListType} }

func errDequeType() errorType { return errorType{kind: kindDequeType} }

func errTupleType() errorType { return errorType{kind: kindTupleType} }

func errSetType() errorType { return errorType{kind: kindSetType} }

func errSetItemNotHashable() errorType { return errorType{kind: kindSetItemNotHashable} }

func errBoolType() errorType { return errorType{kind: kindBoolType} }

func errBoolParsing() errorType { return errorType{kind: kindBoolParsing} }

func errIntType() errorType { return errorType{kind: kindIntType} }

func errIntParsing() errorType { return errorType{kind: kindIntParsing} }

func errIntParsingSize() errorType { return errorType{kind: kindIntParsingSize} }

func errIntFromFloat() errorType { return errorType{kind: kindIntFromFloat} }

func errFloatType() errorType { return errorType{kind: kindFloatType} }

func errFloatParsing() errorType { return errorType{kind: kindFloatParsing} }

func errBytesType() errorType { return errorType{kind: kindBytesType} }

func errBytesTooShort(minLength int) errorType {
	return errorType{kind: kindBytesTooShort, fields: []any{minLength}}
}

func errBytesTooLong(maxLength int) errorType {
	return errorType{kind: kindBytesTooLong, fields: []any{maxLength}}
}

func errBytesInvalidEncoding(encoding string, encodingError string) errorType {
	return errorType{kind: kindBytesInvalidEncoding, fields: []any{encoding, encodingError}}
}

func errValueError(exc Value) errorType {
	return errorType{kind: kindValueError, fields: []any{exc}}
}

func errAssertionError(exc Value) errorType {
	return errorType{kind: kindAssertionError, fields: []any{exc}}
}

func errCustomError(typ, messageTemplate string, context Value) errorType {
	return errorType{kind: kindCustomError, fields: []any{typ, messageTemplate}, context: context}
}

func errLiteralError(expected string) errorType {
	return errorType{kind: kindLiteralError, fields: []any{expected}}
}

func errMissingSentinelError() errorType { return errorType{kind: kindMissingSentinelError} }

func errEllipsisError() errorType { return errorType{kind: kindEllipsisError} }

func errDateType() errorType { return errorType{kind: kindDateType} }

func errDateParsing(message string) errorType {
	return errorType{kind: kindDateParsing, fields: []any{message}}
}

func errDateFromDatetimeParsing(message string) errorType {
	return errorType{kind: kindDateFromDatetimeParsing, fields: []any{message}}
}

func errDateFromDatetimeInexact() errorType { return errorType{kind: kindDateFromDatetimeInexact} }

func errDatePast() errorType { return errorType{kind: kindDatePast} }

func errDateFuture() errorType { return errorType{kind: kindDateFuture} }

func errTimeType() errorType { return errorType{kind: kindTimeType} }

func errTimeParsing(message string) errorType {
	return errorType{kind: kindTimeParsing, fields: []any{message}}
}

func errDatetimeType() errorType { return errorType{kind: kindDatetimeType} }

func errDatetimeParsing(message string) errorType {
	return errorType{kind: kindDatetimeParsing, fields: []any{message}}
}

func errDatetimeObjectInvalid(message string) errorType {
	return errorType{kind: kindDatetimeObjectInvalid, fields: []any{message}}
}

func errDatetimeFromDateParsing(message string) errorType {
	return errorType{kind: kindDatetimeFromDateParsing, fields: []any{message}}
}

func errDatetimePast() errorType { return errorType{kind: kindDatetimePast} }

func errDatetimeFuture() errorType { return errorType{kind: kindDatetimeFuture} }

func errTimezoneNaive() errorType { return errorType{kind: kindTimezoneNaive} }

func errTimezoneAware() errorType { return errorType{kind: kindTimezoneAware} }

func errTimezoneOffset(tzExpected int, tzActual int) errorType {
	return errorType{kind: kindTimezoneOffset, fields: []any{tzExpected, tzActual}}
}

func errTimeDeltaType() errorType { return errorType{kind: kindTimeDeltaType} }

func errTimeDeltaParsing(message string) errorType {
	return errorType{kind: kindTimeDeltaParsing, fields: []any{message}}
}

func errFrozenSetType() errorType { return errorType{kind: kindFrozenSetType} }

func errIsInstanceOf(className string) errorType {
	return errorType{kind: kindIsInstanceOf, fields: []any{className}}
}

func errIsSubclassOf(className string) errorType {
	return errorType{kind: kindIsSubclassOf, fields: []any{className}}
}

func errCallableType() errorType { return errorType{kind: kindCallableType} }

func errUnionTagInvalid(discriminator string, tag string, expectedTags string) errorType {
	return errorType{kind: kindUnionTagInvalid, fields: []any{discriminator, tag, expectedTags}}
}

func errUnionTagNotFound(discriminator string) errorType {
	return errorType{kind: kindUnionTagNotFound, fields: []any{discriminator}}
}

func errArgumentsType() errorType { return errorType{kind: kindArgumentsType} }

func errMissingArgument() errorType { return errorType{kind: kindMissingArgument} }

func errUnexpectedKeywordArgument() errorType { return errorType{kind: kindUnexpectedKeywordArgument} }

func errMissingKeywordOnlyArgument() errorType {
	return errorType{kind: kindMissingKeywordOnlyArgument}
}

func errUnexpectedPositionalArgument() errorType {
	return errorType{kind: kindUnexpectedPositionalArgument}
}

func errMissingPositionalOnlyArgument() errorType {
	return errorType{kind: kindMissingPositionalOnlyArgument}
}

func errMultipleArgumentValues() errorType { return errorType{kind: kindMultipleArgumentValues} }

func errUrlType() errorType { return errorType{kind: kindUrlType} }

func errUrlParsing(message string) errorType {
	return errorType{kind: kindUrlParsing, fields: []any{message}}
}

func errUrlSyntaxViolation(message string) errorType {
	return errorType{kind: kindUrlSyntaxViolation, fields: []any{message}}
}

func errUrlTooLong(maxLength int) errorType {
	return errorType{kind: kindUrlTooLong, fields: []any{maxLength}}
}

func errUrlScheme(expectedSchemes string) errorType {
	return errorType{kind: kindUrlScheme, fields: []any{expectedSchemes}}
}

func errUuidType() errorType { return errorType{kind: kindUuidType} }

func errUuidParsing(message string) errorType {
	return errorType{kind: kindUuidParsing, fields: []any{message}}
}

func errUuidVersion(expectedVersion int) errorType {
	return errorType{kind: kindUuidVersion, fields: []any{expectedVersion}}
}

func errDecimalType() errorType { return errorType{kind: kindDecimalType} }

func errDecimalParsing() errorType { return errorType{kind: kindDecimalParsing} }

func errDecimalMaxDigits(maxDigits int) errorType {
	return errorType{kind: kindDecimalMaxDigits, fields: []any{maxDigits}}
}

func errDecimalMaxPlaces(decimalPlaces int) errorType {
	return errorType{kind: kindDecimalMaxPlaces, fields: []any{decimalPlaces}}
}

func errDecimalWholeDigits(wholeDigits int) errorType {
	return errorType{kind: kindDecimalWholeDigits, fields: []any{wholeDigits}}
}

func errFractionType() errorType { return errorType{kind: kindFractionType} }

func errFractionParsing() errorType { return errorType{kind: kindFractionParsing} }

func errComplexType() errorType { return errorType{kind: kindComplexType} }

func errComplexStrParsing() errorType { return errorType{kind: kindComplexStrParsing} }
