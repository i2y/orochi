// The error types of pydantic-core: their names, the values in their contexts
// and their messages. Translates src/errors/types.rs.

package pydantic

import (
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/i2y/orochi/internal/vm"
)

// errorKind names an error type (the variants of ErrorType, in the order of
// list_all_errors).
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

// fieldKind is the type of a value in the context of an error type.
type fieldKind uint8

const (
	fieldString fieldKind = iota
	fieldNumber
	fieldUsize
	fieldU64
	fieldOptionalUsize
	fieldI32
	fieldObject
)

// fieldKindNames are the names of the types in the error messages.
var fieldKindNames = [...]string{
	fieldString: "String", fieldNumber: "Number", fieldUsize: "usize", fieldU64: "u64",
	fieldOptionalUsize: "Option<usize>", fieldI32: "i32", fieldObject: "Option<Py<PyAny>>",
}

// errorField is a value that the context of an error type must have.
type errorField struct {
	name string
	key  internedString
	kind fieldKind
}

func field(name string, kind fieldKind) errorField {
	return errorField{name: name, key: newInterned(name), kind: kind}
}

// errorInfo describes an error type.
type errorInfo struct {
	name string // "greater_than"
	item string // the name of the variant, which errors about contexts give
	// python and json are the templates of the message for the input types; an
	// empty json means python.
	python, json string
	fields       []errorField
	// plural is the number (from 1) of the field that {expected_plural} looks
	// at, or 0.
	plural int
}

var errorInfos = [numErrorKinds]errorInfo{
	kindNoSuchAttribute:               {name: "no_such_attribute", item: "NoSuchAttribute", python: "Object has no attribute '{attribute}'", fields: []errorField{field("attribute", fieldString)}},
	kindJsonInvalid:                   {name: "json_invalid", item: "JsonInvalid", python: "Invalid JSON: {error}", fields: []errorField{field("error", fieldString)}},
	kindJsonType:                      {name: "json_type", item: "JsonType", python: "JSON input should be string, bytes or bytearray"},
	kindNeedsPythonObject:             {name: "needs_python_object", item: "NeedsPythonObject", python: "Cannot check `{method_name}` when validating from json, use a JsonOrPython validator instead", fields: []errorField{field("method_name", fieldString)}},
	kindRecursionLoop:                 {name: "recursion_loop", item: "RecursionLoop", python: "Recursion error - cyclic reference detected"},
	kindRecursionDepthExceeded:        {name: "recursion_depth_exceeded", item: "RecursionDepthExceeded", python: "Recursion error - maximum validation depth exceeded"},
	kindMissing:                       {name: "missing", item: "Missing", python: "Field required"},
	kindFrozenField:                   {name: "frozen_field", item: "FrozenField", python: "Field is frozen"},
	kindFrozenInstance:                {name: "frozen_instance", item: "FrozenInstance", python: "Instance is frozen"},
	kindExtraForbidden:                {name: "extra_forbidden", item: "ExtraForbidden", python: "Extra inputs are not permitted"},
	kindInvalidKey:                    {name: "invalid_key", item: "InvalidKey", python: "Keys should be strings"},
	kindGetAttributeError:             {name: "get_attribute_error", item: "GetAttributeError", python: "Error extracting attribute: {error}", fields: []errorField{field("error", fieldString)}},
	kindModelType:                     {name: "model_type", item: "ModelType", python: "Input should be a valid dictionary or instance of {class_name}", json: "Input should be an object", fields: []errorField{field("class_name", fieldString)}},
	kindModelAttributesType:           {name: "model_attributes_type", item: "ModelAttributesType", python: "Input should be a valid dictionary or object to extract fields from", json: "Input should be an object"},
	kindDataclassType:                 {name: "dataclass_type", item: "DataclassType", python: "Input should be a dictionary or an instance of {class_name}", json: "Input should be an object", fields: []errorField{field("class_name", fieldString)}},
	kindDataclassExactType:            {name: "dataclass_exact_type", item: "DataclassExactType", python: "Input should be an instance of {class_name}", fields: []errorField{field("class_name", fieldString)}},
	kindNamedTupleType:                {name: "named_tuple_type", item: "NamedTupleType", python: "Input should be a tuple, list, dictionary or an instance of {class_name}", json: "Input should be an array or an object", fields: []errorField{field("class_name", fieldString)}},
	kindDefaultFactoryNotCalled:       {name: "default_factory_not_called", item: "DefaultFactoryNotCalled", python: "The default factory uses validated data, but at least one validation error occurred"},
	kindNoneRequired:                  {name: "none_required", item: "NoneRequired", python: "Input should be None", json: "Input should be null"},
	kindGreaterThan:                   {name: "greater_than", item: "GreaterThan", python: "Input should be greater than {gt}", fields: []errorField{field("gt", fieldNumber)}},
	kindGreaterThanEqual:              {name: "greater_than_equal", item: "GreaterThanEqual", python: "Input should be greater than or equal to {ge}", fields: []errorField{field("ge", fieldNumber)}},
	kindLessThan:                      {name: "less_than", item: "LessThan", python: "Input should be less than {lt}", fields: []errorField{field("lt", fieldNumber)}},
	kindLessThanEqual:                 {name: "less_than_equal", item: "LessThanEqual", python: "Input should be less than or equal to {le}", fields: []errorField{field("le", fieldNumber)}},
	kindMultipleOf:                    {name: "multiple_of", item: "MultipleOf", python: "Input should be a multiple of {multiple_of}", fields: []errorField{field("multiple_of", fieldNumber)}},
	kindFiniteNumber:                  {name: "finite_number", item: "FiniteNumber", python: "Input should be a finite number"},
	kindTooShort:                      {name: "too_short", item: "TooShort", python: "{field_type} should have at least {min_length} item{expected_plural} after validation, not {actual_length}", fields: []errorField{field("field_type", fieldString), field("min_length", fieldUsize), field("actual_length", fieldUsize)}, plural: 2},
	kindTooLong:                       {name: "too_long", item: "TooLong", python: "{field_type} should have at most {max_length} item{expected_plural} after validation, not {actual_length}", fields: []errorField{field("field_type", fieldString), field("max_length", fieldUsize), field("actual_length", fieldOptionalUsize)}, plural: 2},
	kindIterableType:                  {name: "iterable_type", item: "IterableType", python: "Input should be iterable", json: "Input should be a valid array"},
	kindIterationError:                {name: "iteration_error", item: "IterationError", python: "Error iterating over object, error: {error}", fields: []errorField{field("error", fieldString)}},
	kindStringType:                    {name: "string_type", item: "StringType", python: "Input should be a valid string"},
	kindStringUnicode:                 {name: "string_unicode", item: "StringUnicode", python: "Input should be a valid string, unable to parse raw data as a unicode string"},
	kindStringTooShort:                {name: "string_too_short", item: "StringTooShort", python: "String should have at least {min_length} character{expected_plural}", fields: []errorField{field("min_length", fieldUsize)}, plural: 1},
	kindStringTooLong:                 {name: "string_too_long", item: "StringTooLong", python: "String should have at most {max_length} character{expected_plural}", fields: []errorField{field("max_length", fieldUsize)}, plural: 1},
	kindStringPatternMismatch:         {name: "string_pattern_mismatch", item: "StringPatternMismatch", python: "String should match pattern '{pattern}'", fields: []errorField{field("pattern", fieldString)}},
	kindStringNotAscii:                {name: "string_not_ascii", item: "StringNotAscii", python: "String should contain only ASCII characters"},
	kindEnum:                          {name: "enum", item: "Enum", python: "Input should be {expected}", fields: []errorField{field("expected", fieldString)}},
	kindDictType:                      {name: "dict_type", item: "DictType", python: "Input should be a valid dictionary", json: "Input should be an object"},
	kindFrozenDictType:                {name: "frozen_dict_type", item: "FrozenDictType", python: "Input should be a valid frozendict", json: "Input should be an object"},
	kindOrderedDictType:               {name: "ordered_dict_type", item: "OrderedDictType", python: "Input should be a valid OrderedDict", json: "Input should be an object"},
	kindCounterType:                   {name: "counter_type", item: "CounterType", python: "Input should be a valid Counter", json: "Input should be an object"},
	kindMappingType:                   {name: "mapping_type", item: "MappingType", python: "Input should be a valid mapping, error: {error}", fields: []errorField{field("error", fieldString)}},
	kindListType:                      {name: "list_type", item: "ListType", python: "Input should be a valid list", json: "Input should be a valid array"},
	kindDequeType:                     {name: "deque_type", item: "DequeType", python: "Input should be a valid deque", json: "Input should be a valid array"},
	kindTupleType:                     {name: "tuple_type", item: "TupleType", python: "Input should be a valid tuple", json: "Input should be a valid array"},
	kindSetType:                       {name: "set_type", item: "SetType", python: "Input should be a valid set", json: "Input should be a valid array"},
	kindSetItemNotHashable:            {name: "set_item_not_hashable", item: "SetItemNotHashable", python: "Set items should be hashable"},
	kindBoolType:                      {name: "bool_type", item: "BoolType", python: "Input should be a valid boolean"},
	kindBoolParsing:                   {name: "bool_parsing", item: "BoolParsing", python: "Input should be a valid boolean, unable to interpret input"},
	kindIntType:                       {name: "int_type", item: "IntType", python: "Input should be a valid integer"},
	kindIntParsing:                    {name: "int_parsing", item: "IntParsing", python: "Input should be a valid integer, unable to parse string as an integer"},
	kindIntParsingSize:                {name: "int_parsing_size", item: "IntParsingSize", python: "Unable to parse input string as an integer, exceeded maximum size"},
	kindIntFromFloat:                  {name: "int_from_float", item: "IntFromFloat", python: "Input should be a valid integer, got a number with a fractional part"},
	kindFloatType:                     {name: "float_type", item: "FloatType", python: "Input should be a valid number"},
	kindFloatParsing:                  {name: "float_parsing", item: "FloatParsing", python: "Input should be a valid number, unable to parse string as a number"},
	kindBytesType:                     {name: "bytes_type", item: "BytesType", python: "Input should be a valid bytes"},
	kindBytesTooShort:                 {name: "bytes_too_short", item: "BytesTooShort", python: "Data should have at least {min_length} byte{expected_plural}", fields: []errorField{field("min_length", fieldUsize)}, plural: 1},
	kindBytesTooLong:                  {name: "bytes_too_long", item: "BytesTooLong", python: "Data should have at most {max_length} byte{expected_plural}", fields: []errorField{field("max_length", fieldUsize)}, plural: 1},
	kindBytesInvalidEncoding:          {name: "bytes_invalid_encoding", item: "BytesInvalidEncoding", python: "Data should be valid {encoding}: {encoding_error}", fields: []errorField{field("encoding", fieldString), field("encoding_error", fieldString)}},
	kindValueError:                    {name: "value_error", item: "ValueError", python: "Value error, {error}", fields: []errorField{field("error", fieldObject)}},
	kindAssertionError:                {name: "assertion_error", item: "AssertionError", python: "Assertion failed, {error}", fields: []errorField{field("error", fieldObject)}},
	kindCustomError:                   {name: "custom_error", item: "CustomError", python: "", fields: []errorField{field("error_type", fieldString), field("message_template", fieldString)}},
	kindLiteralError:                  {name: "literal_error", item: "LiteralError", python: "Input should be {expected}", fields: []errorField{field("expected", fieldString)}},
	kindMissingSentinelError:          {name: "missing_sentinel_error", item: "MissingSentinelError", python: "Input should be the 'MISSING' sentinel"},
	kindEllipsisError:                 {name: "ellipsis_error", item: "EllipsisError", python: "Input should be the 'Ellipsis' literal"},
	kindDateType:                      {name: "date_type", item: "DateType", python: "Input should be a valid date"},
	kindDateParsing:                   {name: "date_parsing", item: "DateParsing", python: "Input should be a valid date in the format YYYY-MM-DD, {error}", fields: []errorField{field("error", fieldString)}},
	kindDateFromDatetimeParsing:       {name: "date_from_datetime_parsing", item: "DateFromDatetimeParsing", python: "Input should be a valid date or datetime, {error}", fields: []errorField{field("error", fieldString)}},
	kindDateFromDatetimeInexact:       {name: "date_from_datetime_inexact", item: "DateFromDatetimeInexact", python: "Datetimes provided to dates should have zero time - e.g. be exact dates"},
	kindDatePast:                      {name: "date_past", item: "DatePast", python: "Date should be in the past"},
	kindDateFuture:                    {name: "date_future", item: "DateFuture", python: "Date should be in the future"},
	kindTimeType:                      {name: "time_type", item: "TimeType", python: "Input should be a valid time"},
	kindTimeParsing:                   {name: "time_parsing", item: "TimeParsing", python: "Input should be in a valid time format, {error}", fields: []errorField{field("error", fieldString)}},
	kindDatetimeType:                  {name: "datetime_type", item: "DatetimeType", python: "Input should be a valid datetime"},
	kindDatetimeParsing:               {name: "datetime_parsing", item: "DatetimeParsing", python: "Input should be a valid datetime, {error}", fields: []errorField{field("error", fieldString)}},
	kindDatetimeObjectInvalid:         {name: "datetime_object_invalid", item: "DatetimeObjectInvalid", python: "Invalid datetime object, got {error}", fields: []errorField{field("error", fieldString)}},
	kindDatetimeFromDateParsing:       {name: "datetime_from_date_parsing", item: "DatetimeFromDateParsing", python: "Input should be a valid datetime or date, {error}", fields: []errorField{field("error", fieldString)}},
	kindDatetimePast:                  {name: "datetime_past", item: "DatetimePast", python: "Input should be in the past"},
	kindDatetimeFuture:                {name: "datetime_future", item: "DatetimeFuture", python: "Input should be in the future"},
	kindTimezoneNaive:                 {name: "timezone_naive", item: "TimezoneNaive", python: "Input should not have timezone info"},
	kindTimezoneAware:                 {name: "timezone_aware", item: "TimezoneAware", python: "Input should have timezone info"},
	kindTimezoneOffset:                {name: "timezone_offset", item: "TimezoneOffset", python: "Timezone offset of {tz_expected} required, got {tz_actual}", fields: []errorField{field("tz_expected", fieldI32), field("tz_actual", fieldI32)}},
	kindTimeDeltaType:                 {name: "time_delta_type", item: "TimeDeltaType", python: "Input should be a valid timedelta", json: "Input should be a valid duration"},
	kindTimeDeltaParsing:              {name: "time_delta_parsing", item: "TimeDeltaParsing", python: "Input should be a valid timedelta, {error}", json: "Input should be a valid duration, {error}", fields: []errorField{field("error", fieldString)}},
	kindFrozenSetType:                 {name: "frozen_set_type", item: "FrozenSetType", python: "Input should be a valid frozenset", json: "Input should be a valid array"},
	kindIsInstanceOf:                  {name: "is_instance_of", item: "IsInstanceOf", python: "Input should be an instance of {class}", fields: []errorField{field("class", fieldString)}},
	kindIsSubclassOf:                  {name: "is_subclass_of", item: "IsSubclassOf", python: "Input should be a subclass of {class}", fields: []errorField{field("class", fieldString)}},
	kindCallableType:                  {name: "callable_type", item: "CallableType", python: "Input should be callable"},
	kindUnionTagInvalid:               {name: "union_tag_invalid", item: "UnionTagInvalid", python: "Input tag '{tag}' found using {discriminator} does not match any of the expected tags: {expected_tags}", fields: []errorField{field("discriminator", fieldString), field("tag", fieldString), field("expected_tags", fieldString)}},
	kindUnionTagNotFound:              {name: "union_tag_not_found", item: "UnionTagNotFound", python: "Unable to extract tag using discriminator {discriminator}", fields: []errorField{field("discriminator", fieldString)}},
	kindArgumentsType:                 {name: "arguments_type", item: "ArgumentsType", python: "Arguments must be a tuple, list or a dictionary", json: "Arguments must be an array or an object"},
	kindMissingArgument:               {name: "missing_argument", item: "MissingArgument", python: "Missing required argument"},
	kindUnexpectedKeywordArgument:     {name: "unexpected_keyword_argument", item: "UnexpectedKeywordArgument", python: "Unexpected keyword argument"},
	kindMissingKeywordOnlyArgument:    {name: "missing_keyword_only_argument", item: "MissingKeywordOnlyArgument", python: "Missing required keyword only argument"},
	kindUnexpectedPositionalArgument:  {name: "unexpected_positional_argument", item: "UnexpectedPositionalArgument", python: "Unexpected positional argument"},
	kindMissingPositionalOnlyArgument: {name: "missing_positional_only_argument", item: "MissingPositionalOnlyArgument", python: "Missing required positional only argument"},
	kindMultipleArgumentValues:        {name: "multiple_argument_values", item: "MultipleArgumentValues", python: "Got multiple values for argument"},
	kindUrlType:                       {name: "url_type", item: "UrlType", python: "URL input should be a string or URL"},
	kindUrlParsing:                    {name: "url_parsing", item: "UrlParsing", python: "Input should be a valid URL, {error}", fields: []errorField{field("error", fieldString)}},
	kindUrlSyntaxViolation:            {name: "url_syntax_violation", item: "UrlSyntaxViolation", python: "Input violated strict URL syntax rules, {error}", fields: []errorField{field("error", fieldString)}},
	kindUrlTooLong:                    {name: "url_too_long", item: "UrlTooLong", python: "URL should have at most {max_length} character{expected_plural}", fields: []errorField{field("max_length", fieldUsize)}, plural: 1},
	kindUrlScheme:                     {name: "url_scheme", item: "UrlScheme", python: "URL scheme should be {expected_schemes}", fields: []errorField{field("expected_schemes", fieldString)}},
	kindUuidType:                      {name: "uuid_type", item: "UuidType", python: "UUID input should be a string, bytes or UUID object"},
	kindUuidParsing:                   {name: "uuid_parsing", item: "UuidParsing", python: "Input should be a valid UUID, {error}", fields: []errorField{field("error", fieldString)}},
	kindUuidVersion:                   {name: "uuid_version", item: "UuidVersion", python: "UUID version {expected_version} expected", fields: []errorField{field("expected_version", fieldUsize)}},
	kindDecimalType:                   {name: "decimal_type", item: "DecimalType", python: "Decimal input should be an integer, float, string or Decimal object"},
	kindDecimalParsing:                {name: "decimal_parsing", item: "DecimalParsing", python: "Input should be a valid decimal"},
	kindDecimalMaxDigits:              {name: "decimal_max_digits", item: "DecimalMaxDigits", python: "Decimal input should have no more than {max_digits} digit{expected_plural} in total", fields: []errorField{field("max_digits", fieldU64)}, plural: 1},
	kindDecimalMaxPlaces:              {name: "decimal_max_places", item: "DecimalMaxPlaces", python: "Decimal input should have no more than {decimal_places} decimal place{expected_plural}", fields: []errorField{field("decimal_places", fieldU64)}, plural: 1},
	kindDecimalWholeDigits:            {name: "decimal_whole_digits", item: "DecimalWholeDigits", python: "Decimal input should have no more than {whole_digits} digit{expected_plural} before the decimal point", fields: []errorField{field("whole_digits", fieldU64)}, plural: 1},
	kindFractionType:                  {name: "fraction_type", item: "FractionType", python: "Fraction input should be an integer, float, string or Fraction object"},
	kindFractionParsing:               {name: "fraction_parsing", item: "FractionParsing", python: "Input is not a valid fraction"},
	kindComplexType:                   {name: "complex_type", item: "ComplexType", python: "Input should be a valid python complex object, a number, or a valid complex string following the rules at https://docs.python.org/3/library/functions.html#complex"},
	kindComplexStrParsing:             {name: "complex_str_parsing", item: "ComplexStrParsing", python: "Input should be a valid complex string following the rules at https://docs.python.org/3/library/functions.html#complex"},
}

// The functions err... make the error types, with the values in the crate's
// order. An errorType does not change, so a validator can make the one that it
// needs when it is built and use it for each error. Nothing is formatted
// before the message is asked for.

func errJsonType() errorType                  { return errorType{kind: kindJsonType} }
func errRecursionLoop() errorType             { return errorType{kind: kindRecursionLoop} }
func errRecursionDepthExceeded() errorType    { return errorType{kind: kindRecursionDepthExceeded} }
func errMissing() errorType                   { return errorType{kind: kindMissing} }
func errFrozenField() errorType               { return errorType{kind: kindFrozenField} }
func errFrozenInstance() errorType            { return errorType{kind: kindFrozenInstance} }
func errExtraForbidden() errorType            { return errorType{kind: kindExtraForbidden} }
func errInvalidKey() errorType                { return errorType{kind: kindInvalidKey} }
func errModelAttributesType() errorType       { return errorType{kind: kindModelAttributesType} }
func errDefaultFactoryNotCalled() errorType   { return errorType{kind: kindDefaultFactoryNotCalled} }
func errNoneRequired() errorType              { return errorType{kind: kindNoneRequired} }
func errFiniteNumber() errorType              { return errorType{kind: kindFiniteNumber} }
func errIterableType() errorType              { return errorType{kind: kindIterableType} }
func errStringType() errorType                { return errorType{kind: kindStringType} }
func errStringUnicode() errorType             { return errorType{kind: kindStringUnicode} }
func errStringNotAscii() errorType            { return errorType{kind: kindStringNotAscii} }
func errDictType() errorType                  { return errorType{kind: kindDictType} }
func errFrozenDictType() errorType            { return errorType{kind: kindFrozenDictType} }
func errOrderedDictType() errorType           { return errorType{kind: kindOrderedDictType} }
func errCounterType() errorType               { return errorType{kind: kindCounterType} }
func errListType() errorType                  { return errorType{kind: kindListType} }
func errDequeType() errorType                 { return errorType{kind: kindDequeType} }
func errTupleType() errorType                 { return errorType{kind: kindTupleType} }
func errSetType() errorType                   { return errorType{kind: kindSetType} }
func errSetItemNotHashable() errorType        { return errorType{kind: kindSetItemNotHashable} }
func errBoolType() errorType                  { return errorType{kind: kindBoolType} }
func errBoolParsing() errorType               { return errorType{kind: kindBoolParsing} }
func errIntType() errorType                   { return errorType{kind: kindIntType} }
func errIntParsing() errorType                { return errorType{kind: kindIntParsing} }
func errIntParsingSize() errorType            { return errorType{kind: kindIntParsingSize} }
func errIntFromFloat() errorType              { return errorType{kind: kindIntFromFloat} }
func errFloatType() errorType                 { return errorType{kind: kindFloatType} }
func errFloatParsing() errorType              { return errorType{kind: kindFloatParsing} }
func errBytesType() errorType                 { return errorType{kind: kindBytesType} }
func errMissingSentinelError() errorType      { return errorType{kind: kindMissingSentinelError} }
func errEllipsisError() errorType             { return errorType{kind: kindEllipsisError} }
func errDateType() errorType                  { return errorType{kind: kindDateType} }
func errDateFromDatetimeInexact() errorType   { return errorType{kind: kindDateFromDatetimeInexact} }
func errDatePast() errorType                  { return errorType{kind: kindDatePast} }
func errDateFuture() errorType                { return errorType{kind: kindDateFuture} }
func errTimeType() errorType                  { return errorType{kind: kindTimeType} }
func errDatetimeType() errorType              { return errorType{kind: kindDatetimeType} }
func errDatetimePast() errorType              { return errorType{kind: kindDatetimePast} }
func errDatetimeFuture() errorType            { return errorType{kind: kindDatetimeFuture} }
func errTimezoneNaive() errorType             { return errorType{kind: kindTimezoneNaive} }
func errTimezoneAware() errorType             { return errorType{kind: kindTimezoneAware} }
func errTimeDeltaType() errorType             { return errorType{kind: kindTimeDeltaType} }
func errFrozenSetType() errorType             { return errorType{kind: kindFrozenSetType} }
func errCallableType() errorType              { return errorType{kind: kindCallableType} }
func errArgumentsType() errorType             { return errorType{kind: kindArgumentsType} }
func errMissingArgument() errorType           { return errorType{kind: kindMissingArgument} }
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
func errUrlType() errorType                { return errorType{kind: kindUrlType} }
func errUuidType() errorType               { return errorType{kind: kindUuidType} }
func errDecimalType() errorType            { return errorType{kind: kindDecimalType} }
func errDecimalParsing() errorType         { return errorType{kind: kindDecimalParsing} }
func errFractionType() errorType           { return errorType{kind: kindFractionType} }
func errFractionParsing() errorType        { return errorType{kind: kindFractionParsing} }
func errComplexType() errorType            { return errorType{kind: kindComplexType} }
func errComplexStrParsing() errorType      { return errorType{kind: kindComplexStrParsing} }

func errNoSuchAttribute(attribute string) errorType {
	return newErrorType1(kindNoSuchAttribute, textValue(attribute))
}

func errJsonInvalid(err string) errorType {
	return newErrorType1(kindJsonInvalid, textValue(err))
}

func errNeedsPythonObject(methodName string) errorType {
	return newErrorType1(kindNeedsPythonObject, textValue(methodName))
}

func errGetAttributeError(err string) errorType {
	return newErrorType1(kindGetAttributeError, textValue(err))
}

func errModelType(className string) errorType {
	return newErrorType1(kindModelType, textValue(className))
}

func errDataclassType(className string) errorType {
	return newErrorType1(kindDataclassType, textValue(className))
}

func errDataclassExactType(className string) errorType {
	return newErrorType1(kindDataclassExactType, textValue(className))
}

func errNamedTupleType(className string) errorType {
	return newErrorType1(kindNamedTupleType, textValue(className))
}

func errGreaterThan(gt number) errorType {
	return newErrorType1(kindGreaterThan, gt.ctxValue())
}

func errGreaterThanEqual(ge number) errorType {
	return newErrorType1(kindGreaterThanEqual, ge.ctxValue())
}

func errLessThan(lt number) errorType {
	return newErrorType1(kindLessThan, lt.ctxValue())
}

func errLessThanEqual(le number) errorType {
	return newErrorType1(kindLessThanEqual, le.ctxValue())
}

func errMultipleOf(multipleOf number) errorType {
	return newErrorType1(kindMultipleOf, multipleOf.ctxValue())
}

func errTooShort(fieldType string, minLength, actualLength int) errorType {
	return newErrorType3(kindTooShort, textValue(fieldType), intValue(int64(minLength)), intValue(int64(actualLength)))
}

// errTooLong: an actualLength of less than 0 is None, a length that nobody
// knows ("more").
func errTooLong(fieldType string, maxLength, actualLength int) errorType {
	actual := ctxValue{}
	if actualLength >= 0 {
		actual = intValue(int64(actualLength))
	}
	return newErrorType3(kindTooLong, textValue(fieldType), intValue(int64(maxLength)), actual)
}

func errIterationError(err string) errorType {
	return newErrorType1(kindIterationError, textValue(err))
}

func errStringTooShort(minLength int) errorType {
	return newErrorType1(kindStringTooShort, intValue(int64(minLength)))
}

func errStringTooLong(maxLength int) errorType {
	return newErrorType1(kindStringTooLong, intValue(int64(maxLength)))
}

func errStringPatternMismatch(pattern string) errorType {
	return newErrorType1(kindStringPatternMismatch, textValue(pattern))
}

func errEnum(expected string) errorType {
	return newErrorType1(kindEnum, textValue(expected))
}

func errMappingType(err string) errorType {
	return newErrorType1(kindMappingType, textValue(err))
}

func errBytesTooShort(minLength int) errorType {
	return newErrorType1(kindBytesTooShort, intValue(int64(minLength)))
}

func errBytesTooLong(maxLength int) errorType {
	return newErrorType1(kindBytesTooLong, intValue(int64(maxLength)))
}

func errBytesInvalidEncoding(encoding, encodingError string) errorType {
	return newErrorType2(kindBytesInvalidEncoding, textValue(encoding), textValue(encodingError))
}

func errValueError(err Value) errorType {
	return newErrorType1(kindValueError, objectValue(err))
}

func errAssertionError(err Value) errorType {
	return newErrorType1(kindAssertionError, objectValue(err))
}

func errLiteralError(expected string) errorType {
	return newErrorType1(kindLiteralError, textValue(expected))
}

func errDateParsing(err string) errorType {
	return newErrorType1(kindDateParsing, textValue(err))
}

func errDateFromDatetimeParsing(err string) errorType {
	return newErrorType1(kindDateFromDatetimeParsing, textValue(err))
}

func errTimeParsing(err string) errorType {
	return newErrorType1(kindTimeParsing, textValue(err))
}

func errDatetimeParsing(err string) errorType {
	return newErrorType1(kindDatetimeParsing, textValue(err))
}

func errDatetimeObjectInvalid(err string) errorType {
	return newErrorType1(kindDatetimeObjectInvalid, textValue(err))
}

func errDatetimeFromDateParsing(err string) errorType {
	return newErrorType1(kindDatetimeFromDateParsing, textValue(err))
}

func errTimezoneOffset(tzExpected, tzActual int) errorType {
	return newErrorType2(kindTimezoneOffset, intValue(int64(tzExpected)), intValue(int64(tzActual)))
}

func errTimeDeltaParsing(err string) errorType {
	return newErrorType1(kindTimeDeltaParsing, textValue(err))
}

func errIsInstanceOf(class_ string) errorType {
	return newErrorType1(kindIsInstanceOf, textValue(class_))
}

func errIsSubclassOf(class_ string) errorType {
	return newErrorType1(kindIsSubclassOf, textValue(class_))
}

func errUnionTagInvalid(discriminator, tag, expectedTags string) errorType {
	return newErrorType3(kindUnionTagInvalid, textValue(discriminator), textValue(tag), textValue(expectedTags))
}

func errUnionTagNotFound(discriminator string) errorType {
	return newErrorType1(kindUnionTagNotFound, textValue(discriminator))
}

func errUrlParsing(err string) errorType {
	return newErrorType1(kindUrlParsing, textValue(err))
}

func errUrlSyntaxViolation(err string) errorType {
	return newErrorType1(kindUrlSyntaxViolation, textValue(err))
}

func errUrlTooLong(maxLength int) errorType {
	return newErrorType1(kindUrlTooLong, intValue(int64(maxLength)))
}

func errUrlScheme(expectedSchemes string) errorType {
	return newErrorType1(kindUrlScheme, textValue(expectedSchemes))
}

func errUuidParsing(err string) errorType {
	return newErrorType1(kindUuidParsing, textValue(err))
}

func errUuidVersion(expectedVersion int) errorType {
	return newErrorType1(kindUuidVersion, intValue(int64(expectedVersion)))
}

func errDecimalMaxDigits(maxDigits int) errorType {
	return newErrorType1(kindDecimalMaxDigits, intValue(int64(maxDigits)))
}

func errDecimalMaxPlaces(decimalPlaces int) errorType {
	return newErrorType1(kindDecimalMaxPlaces, intValue(int64(decimalPlaces)))
}

func errDecimalWholeDigits(wholeDigits int) errorType {
	return newErrorType1(kindDecimalWholeDigits, intValue(int64(wholeDigits)))
}

// errCustomError is the error type of a PydanticCustomError; context is a dict
// or NULL.
func errCustomError(errorTypeName, messageTemplate string, context Value) errorType {
	t := newErrorType2(kindCustomError, textValue(errorTypeName), textValue(messageTemplate))
	t.data.context = context
	return t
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

// ctxValue returns n as a value of a context.
func (n number) ctxValue() ctxValue {
	switch n.kind {
	case numberBigInt:
		return objectValue(vm.PyLong_FromBig(n.big))
	case numberFloat:
		return objectValue(vm.PyFloat_FromDouble(n.float))
	case numberString:
		return textValue(n.text)
	}
	return intValue(n.integer)
}

// ctxValue is a value in the context of an error type: a text or an object.
// The zero value is the None of an Option.
type ctxValue struct {
	kind ctxValueKind
	v    Value
	text string
}

type ctxValueKind uint8

const (
	ctxNone ctxValueKind = iota
	ctxText
	ctxObject
)

func textValue(s string) ctxValue  { return ctxValue{text: s, kind: ctxText} }
func objectValue(v Value) ctxValue { return ctxValue{v: v, kind: ctxObject} }
func intValue(n int64) ctxValue    { return ctxValue{v: vm.PyLong_FromLong(n), kind: ctxObject} }

// toPython returns the value as an object.
func (c *ctxValue) toPython() Value {
	switch {
	case c.kind == ctxText:
		return vm.PyUnicode_FromString(c.text)
	case c.kind == ctxNone || c.v.IsNULL():
		return vm.Py_None
	}
	return c.v
}

// errorData holds the values of an error type.
type errorData struct {
	// context is the dict that Python code gave for the error, or NULL. Its
	// items replace the fields in the context that Python code reads.
	context Value
	fields  []ctxValue
}

// errorType is an error type with its values (ErrorType). It never changes.
type errorType struct {
	kind errorKind
	data *errorData // nil without values and context
}

// The functions newErrorType... make an error type with one allocation.

func newErrorType1(kind errorKind, a ctxValue) errorType {
	d := &struct {
		errorData
		values [1]ctxValue
	}{values: [1]ctxValue{a}}
	d.fields = d.values[:]
	return errorType{kind: kind, data: &d.errorData}
}

func newErrorType2(kind errorKind, a, b ctxValue) errorType {
	d := &struct {
		errorData
		values [2]ctxValue
	}{values: [2]ctxValue{a, b}}
	d.fields = d.values[:]
	return errorType{kind: kind, data: &d.errorData}
}

func newErrorType3(kind errorKind, a, b, c ctxValue) errorType {
	d := &struct {
		errorData
		values [3]ctxValue
	}{values: [3]ctxValue{a, b, c}}
	d.fields = d.values[:]
	return errorType{kind: kind, data: &d.errorData}
}

// errorKinds finds an error type by its name. custom_error is not in it.
var errorKinds = func() map[string]errorKind {
	m := make(map[string]errorKind, numErrorKinds)
	for k := range errorInfos {
		if errorKind(k) != kindCustomError {
			m[errorInfos[k].name] = errorKind(k)
		}
	}
	return m
}()

// validErrorType is ErrorType::valid_type.
func validErrorType(name string) bool {
	_, ok := errorKinds[name]
	return ok
}

// errorTypeFromPython is ErrorType::new: the error type name with the values
// that the dict context (or NULL) has for it. It returns false with KeyError or
// TypeError set when there is no such type or the context does not fit.
func errorTypeFromPython(ts *TS, name string, context Value) (errorType, bool) {
	kind, ok := errorKinds[name]
	if !ok {
		setError(ts, vm.PyExc_KeyError, "Invalid error type: '"+name+"'")
		return errorType{}, false
	}
	info := &errorInfos[kind]
	if info.fields == nil && context.IsNULL() {
		return errorType{kind: kind}, true
	}
	data := &errorData{context: context}
	if n := len(info.fields); n != 0 {
		data.fields = make([]ctxValue, n)
	}
	for i := range info.fields {
		if !fieldFromContext(ts, context, &info.fields[i], info.item, &data.fields[i]) {
			return errorType{}, false
		}
	}
	return errorType{kind: kind, data: data}, true
}

// fieldFromContext is field_from_context.
func fieldFromContext(ts *TS, context Value, f *errorField, item string, out *ctxValue) bool {
	var v Value
	if !context.IsNULL() && vm.PyDict_GetItemRef(ts, context, f.key.value(ts), &v) < 0 {
		return false
	}
	if v.IsNULL() {
		setError(ts, vm.PyExc_TypeError, item+": '"+f.name+"' required in context")
		return false
	}
	ok := false
	switch f.kind {
	case fieldString:
		var s string
		if vm.PyUnicode_Check(v) {
			s, ok = strUTF8(ts, v)
		}
		*out = textValue(s)
	case fieldNumber:
		*out, ok = numberFromPython(ts, v)
	case fieldOptionalUsize:
		if vm.Is(v, vm.Py_None) {
			*out = ctxValue{}
			return true
		}
		fallthrough
	case fieldUsize, fieldU64:
		var n uint64
		n, ok = extractU64(ts, v)
		*out = objectValue(makeUsize(n))
	case fieldI32:
		var n int64
		n, ok = extractI64(ts, v)
		ok = ok && n >= math.MinInt32 && n <= math.MaxInt32
		*out = intValue(n)
	case fieldObject:
		if vm.Is(v, vm.Py_None) {
			*out = ctxValue{}
		} else {
			*out = objectValue(v)
		}
		return true
	}
	if !ok {
		vm.PyErr_Clear(ts)
		setError(ts, vm.PyExc_TypeError,
			item+": '"+f.name+"' context value must be a "+fieldKindNames[f.kind])
	}
	return ok
}

// numberFromPython is Number's extract: an int of 64 bits, else a float, else
// a text. An exception can be left set when it returns false.
func numberFromPython(ts *TS, v Value) (ctxValue, bool) {
	if n, ok := tryI64(ts, v); ok {
		return intValue(n), true
	}
	if vm.PyUnicode_Check(v) {
		s, ok := strUTF8(ts, v)
		return textValue(s), ok
	}
	f := vm.PyFloat_AsDouble(ts, v)
	if f == -1 && vm.PyErr_Occurred(ts) != nil {
		return ctxValue{}, false
	}
	return objectValue(vm.PyFloat_FromDouble(f)), true
}

// typeString is type_string: the name of the error type.
func (t errorType) typeString() string {
	if t.kind == kindCustomError {
		return t.data.fields[0].text
	}
	return errorInfos[t.kind].name
}

// typeValue is typeString as a str object: one for each type of the crate.
func (t errorType) typeValue(ts *TS) Value {
	if t.kind == kindCustomError {
		return vm.PyUnicode_FromString(t.data.fields[0].text)
	}
	return errorTypeNames[t.kind].value(ts)
}

// errorTypeNames are the names of the error types as interned strings.
var errorTypeNames = func() (names [numErrorKinds]internedString) {
	for k := range errorInfos {
		names[k] = newInterned(errorInfos[k].name)
	}
	return names
}()

// messageTemplate is message_template_python, or message_template_json for the
// other input types.
func (t errorType) messageTemplate(python bool) string {
	info := &errorInfos[t.kind]
	if !python && info.json != "" {
		return info.json
	}
	return info.python
}

// renderMessage is render_message. It returns false with an exception set
// when the message of a custom error cannot be made.
func (t errorType) renderMessage(ts *TS, python bool) (string, bool) {
	if t.kind == kindCustomError {
		return formatMessage(ts, t.data.fields[1].text, t.data.context)
	}
	message := t.messageTemplate(python)
	info := &errorInfos[t.kind]
	if info.fields == nil {
		return message, true
	}
	// One after the other, as the crate does it: a text that has the name of a
	// later field in braces gets its value too.
	for i := range info.fields {
		name := "{" + info.fields[i].name + "}"
		if strings.Contains(message, name) {
			message = strings.ReplaceAll(message, name, t.data.fields[i].display(ts, info.fields[i].kind))
		}
	}
	if info.plural != 0 {
		plural := "s"
		if v := t.data.fields[info.plural-1].v; vm.Is(v, vm.PyLong_FromLong(1)) {
			plural = ""
		}
		message = strings.ReplaceAll(message, "{expected_plural}", plural)
	}
	return message, true
}

// display returns the text of the value in a message.
func (c *ctxValue) display(ts *TS, kind fieldKind) string {
	switch {
	case c.kind == ctxText:
		return c.text
	case kind == fieldObject:
		if c.kind == ctxNone || c.v.IsNULL() || vm.Is(c.v, vm.Py_None) {
			return "None"
		}
		return displayObject(ts, c.v)
	case c.kind == ctxNone:
		return "more" // the actual_length of too_long
	}
	return displayNumber(ts, c.v)
}

// displayNumber is Number's Display: Rust's text of an int or a float.
func displayNumber(ts *TS, v Value) string {
	switch {
	case vm.PyFloat_Check(v):
		return rustFloatString(vm.PyFloat_AS_DOUBLE(v))
	case vm.PyLong_Check(v):
		if n, overflow := vm.PyLong_AsLongAndOverflow(v); overflow == 0 {
			return strconv.FormatInt(n, 10)
		}
		if b, ok := vm.PyLong_AsBigCopy(v); ok {
			return b.String()
		}
	case vm.PyUnicode_Check(v):
		return toStringLossy(v)
	}
	return displayObject(ts, v)
}

// rustFloatString is Rust's format!("{f}"): the shortest digits that give f
// back, without an exponent and filled with zeros.
func rustFloatString(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 0):
		if f < 0 {
			return "-inf"
		}
		return "inf"
	}
	s := strconv.FormatFloat(f, 'e', -1, 64)
	sign := ""
	if s[0] == '-' {
		sign, s = "-", s[1:]
	}
	mantissa, exponent, _ := strings.Cut(s, "e")
	exp, _ := strconv.Atoi(exponent)
	digits := strings.Replace(mantissa, ".", "", 1)
	point := exp + 1 // digits before the point
	switch {
	case digits == "0":
		return sign + "0"
	case point <= 0:
		return sign + "0." + strings.Repeat("0", -point) + digits
	case point >= len(digits):
		return sign + digits + strings.Repeat("0", point-len(digits))
	}
	return sign + digits[:point] + "." + digits[point:]
}

// contextDict is py_dict: the context as a new dict, or None when it has
// nothing. It returns NULL with an exception set on failure.
func (t errorType) contextDict(ts *TS) Value {
	if t.data == nil {
		return vm.Py_None
	}
	dict := vm.PyDict_New()
	info := &errorInfos[t.kind]
	for i := range t.data.fields {
		if vm.PyDict_SetItem(ts, dict, info.fields[i].key.value(ts), t.data.fields[i].toPython()) < 0 {
			return vm.NULL
		}
	}
	context := t.data.context
	if !context.IsNULL() && vm.PyDict_Update(ts, dict, context) < 0 {
		return vm.NULL
	}
	if t.kind == kindCustomError {
		// The name and the template are not a part of the context.
		if context.IsNULL() {
			return vm.Py_None
		}
		for i := range info.fields {
			if vm.PyDict_DelItem(ts, dict, info.fields[i].key.value(ts)) < 0 {
				return vm.NULL
			}
		}
	}
	return dict
}

func init() {
	registerFunction(&vm.PyMethodDef{
		MlName: "list_all_errors", MlMeth: vm.MethNoargs(listAllErrors), MlFlags: vm.METH_NOARGS,
		MlDoc: "list_all_errors()\n--\n\n",
	})
}

var (
	strMessageTemplatePython = newInterned("message_template_python")
	strExampleMessagePython  = newInterned("example_message_python")
	strMessageTemplateJson   = newInterned("message_template_json")
	strExampleMessageJson    = newInterned("example_message_json")
	strExampleContext        = newInterned("example_context")
)

// listAllErrors is list_all_errors.
func listAllErrors(ts *TS, _ Value) Value {
	list := vm.ValueOf(vm.PyList_New(0))
	for k := range errorInfos {
		if errorKind(k) == kindCustomError {
			continue
		}
		info := &errorInfos[k]
		t := errorType{kind: errorKind(k)}
		if info.fields != nil {
			t.data = &errorData{fields: make([]ctxValue, len(info.fields))}
			for i, f := range info.fields {
				switch f.kind {
				case fieldString:
					t.data.fields[i] = textValue("")
				case fieldNumber, fieldUsize, fieldU64, fieldI32:
					t.data.fields[i] = intValue(0)
				}
			}
		}
		d := vm.PyDict_New()
		set := func(key internedString, v Value) bool {
			return !v.IsNULL() && vm.PyDict_SetItem(ts, d, key.value(ts), v) == 0
		}
		text := vm.PyUnicode_FromString
		message, _ := t.renderMessage(ts, true)
		ok := set(strType, text(info.name)) && set(strMessageTemplatePython, text(info.python)) &&
			set(strExampleMessagePython, text(message))
		if info.json != "" {
			message, _ = t.renderMessage(ts, false)
			ok = ok && set(strMessageTemplateJson, text(info.json)) && set(strExampleMessageJson, text(message))
		}
		if !ok || !set(strExampleContext, t.contextDict(ts)) || vm.PyList_Append(ts, list, d) < 0 {
			return vm.NULL
		}
	}
	return list
}
