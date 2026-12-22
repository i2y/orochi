package pydantic

import "testing"

func TestTzInfo(t *testing.T) { runPrograms(t, "datetime_tzinfo") }

// TestTemporalValidators runs the programs for the schemas date, time, datetime
// and timedelta. They need SchemaValidator, unions and, for the errors of wrong
// schemas, SchemaSerializer with the four types.
func TestTemporalValidators(t *testing.T) {
	if classSpecs[classSchemaValidator] == nil || classSpecs[classSchemaSerializer] == nil ||
		validatorBuilders["union"] == nil || serializerBuilders["timedelta"] == nil {
		t.Skip("SchemaValidator, SchemaSerializer or a schema type that the programs use is not translated yet")
	}
	runPrograms(t, "datetime_inside", "datetime_date", "datetime_time", "datetime_datetime", "datetime_timedelta")
}
