package nativebridge

import "encoding/json"

const APIVersion = 1
const (
	CodeUnknownMethod = "unknown_method"
	CodeBadArguments  = "bad_arguments"
	CodeMethodError   = "method_error"
	CodePanic         = "panic"
	CodeNotStarted    = "not_started"
)

type envelope struct {
	APIVersion int          `json:"apiVersion"`
	Result     any          `json:"result,omitempty"`
	Error      *bridgeError `json:"error,omitempty"`
}
type bridgeError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func Success(value any) []byte {
	result, err := json.Marshal(struct {
		APIVersion int `json:"apiVersion"`
		Result     any `json:"result"`
	}{APIVersion, value})
	if err != nil {
		return Failure(CodeMethodError, err.Error())
	}
	return result
}
func Failure(code, message string) []byte {
	result, _ := json.Marshal(envelope{APIVersion: APIVersion, Error: &bridgeError{code, message}})
	return result
}
