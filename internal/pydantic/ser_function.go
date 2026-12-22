// The serializers of functions, which are not translated yet.

package pydantic

// functionWrapSerializer is FunctionWrapSerializer.
type functionWrapSerializer struct{ typeSerializer }

func buildFunctionPlainSerializer(ts *TS, _, _ Value, _ *serDefinitionsBuilder) typeSerializer {
	notImplemented(ts, "function-plain")
	return nil
}

func buildFunctionWrapSerializer(ts *TS, _, _ Value, _ *serDefinitionsBuilder) typeSerializer {
	notImplemented(ts, "function-wrap")
	return nil
}
