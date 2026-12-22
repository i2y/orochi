// This stands for the translation of jiter's src/python.rs, which replaces the
// file.

package pydantic

import "github.com/i2y/orochi/internal/pydantic/jiter"

// jsonToPython is into_pyobject of a JsonValue: the object of a JSON value, or
// NULL with an exception set.
func jsonToPython(ts *TS, _ *jiter.Value) Value { return notImplemented(ts, "a JSON input") }
