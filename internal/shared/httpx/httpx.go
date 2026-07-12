// Package httpx holds the single error-envelope writer shared by every
// slice that needs to emit a classified gateway error.
package httpx

import (
	"encoding/json"
	"net/http"
)

type errorBody struct {
	Error     string `json:"error"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
}

// WriteError writes status and the JSON body
// {"error":code,"message":msg,"request_id":requestID} with
// Content-Type application/json.
func WriteError(w http.ResponseWriter, status int, code, msg, requestID string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(errorBody{
		Error:     code,
		Message:   msg,
		RequestID: requestID,
	})
}
