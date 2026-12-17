package mcpserver

import (
	"bytes"
	"encoding/json"
	"math/big"
)

// rpcID is a validated JSON-RPC request id. raw is the id to echo in its
// response; key is type-dependent, so the string "1" and the integer 1 are
// different requests, as they are in JSON-RPC.
type rpcID struct {
	raw json.RawMessage
	key string
}

var nullID = rpcID{raw: json.RawMessage("null"), key: "null"}

// parseID validates an MCP request id: a string or an integer, never null.
// Fractional and exponential numbers are not integers even when their
// values are whole.
func parseID(raw json.RawMessage) (rpcID, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nullID, false
	}
	id := rpcID{raw: append(json.RawMessage(nil), trimmed...)}
	if trimmed[0] == '"' {
		var s string
		if json.Unmarshal(trimmed, &s) != nil {
			return nullID, false
		}
		id.key = "string\x00" + s
		return id, true
	}
	start := 0
	if trimmed[0] == '-' {
		start = 1
	}
	if start == len(trimmed) {
		return nullID, false
	}
	for _, c := range trimmed[start:] {
		if c < '0' || c > '9' {
			return nullID, false
		}
	}
	n, ok := new(big.Int).SetString(string(trimmed), 10)
	if !ok {
		return nullID, false
	}
	id.key = "number\x00" + n.String()
	return id, true
}

type wireMessage struct {
	id            rpcID
	hasID         bool
	method        string
	params        json.RawMessage
	hasParams     bool
	strayResponse bool
}

type messageError struct {
	id      rpcID
	code    int
	message string
}

// parseMessage validates the JSON-RPC envelope of one object. It does not
// validate method-specific params. A response object (result or error
// without a method) is not a request; this server never sends requests, so
// such a stray response is ignored rather than answered.
func parseMessage(raw json.RawMessage) (*wireMessage, *messageError) {
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) != nil || object == nil {
		return nil, &messageError{id: nullID, code: -32600, message: "Invalid Request"}
	}

	msg := &wireMessage{id: nullID}
	idInvalid := false
	if rawID, present := object["id"]; present {
		if id, ok := parseID(rawID); ok {
			msg.id, msg.hasID = id, true
		} else {
			idInvalid = true
		}
	}
	if idInvalid {
		return nil, &messageError{id: nullID, code: -32600, message: "Invalid Request: id must be a string or an integer"}
	}

	var version string
	rawVersion, present := object["jsonrpc"]
	if !present || json.Unmarshal(rawVersion, &version) != nil || version != "2.0" {
		return nil, &messageError{id: msg.id, code: -32600, message: "Invalid Request: jsonrpc must be \"2.0\""}
	}

	rawMethod, hasMethod := object["method"]
	if !hasMethod {
		if _, hasResult := object["result"]; hasResult {
			msg.strayResponse = true
			return msg, nil
		}
		if _, hasError := object["error"]; hasError {
			msg.strayResponse = true
			return msg, nil
		}
		return nil, &messageError{id: msg.id, code: -32600, message: "Invalid Request: missing method"}
	}
	method, ok := jsonString(rawMethod)
	if !ok {
		return nil, &messageError{id: msg.id, code: -32600, message: "Invalid Request: method must be a string"}
	}
	msg.method = method
	if params, present := object["params"]; present {
		msg.params = append(json.RawMessage(nil), params...)
		msg.hasParams = true
	}
	return msg, nil
}

// paramsObject decodes method params, which MCP defines as an object when
// present. Absent params and an empty object are equivalent.
func paramsObject(msg *wireMessage) (map[string]json.RawMessage, bool) {
	if !msg.hasParams {
		return map[string]json.RawMessage{}, true
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(msg.params, &object) != nil || object == nil {
		return nil, false
	}
	return object, true
}

// jsonString decodes a value that must be a JSON string. Unlike
// json.Unmarshal into a string, it does not accept null as the empty
// string.
func jsonString(raw json.RawMessage) (string, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '"' {
		return "", false
	}
	var value string
	if json.Unmarshal(trimmed, &value) != nil {
		return "", false
	}
	return value, true
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func successResponse(id rpcID, result any) []byte {
	return marshalResponse(id, result, nil)
}

func errorResponse(id rpcID, code int, message string) []byte {
	return marshalResponse(id, nil, &rpcError{Code: code, Message: message})
}

// marshalResponse makes one complete JSON-RPC response object. The id is
// raw JSON already validated by parseID; encoding/json writes it unchanged.
func marshalResponse(id rpcID, result any, rpcErr *rpcError) []byte {
	if id.raw == nil {
		id = nullID
	}
	message := map[string]any{
		"jsonrpc": "2.0",
		"id":      id.raw,
	}
	if rpcErr != nil {
		message["error"] = rpcErr
	} else {
		message["result"] = result
	}
	encoded, err := json.Marshal(message)
	if err != nil {
		// The values above are JSON-shaped by construction; only a caller
		// bug can reach this, so report it as an internal protocol error.
		encoded, _ = json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      nullID.raw,
			"error":   rpcError{Code: -32603, Message: "Internal error"},
		})
	}
	return encoded
}
