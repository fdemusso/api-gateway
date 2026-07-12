package httpx

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func TestWriteError(t *testing.T) {
	cases := []struct {
		status int
		code   string
	}{
		{404, "not_found"},
		{413, "request_entity_too_large"},
		{502, "bad_gateway"},
		{504, "gateway_timeout"},
	}

	for _, tc := range cases {
		rec := httptest.NewRecorder()
		WriteError(rec, tc.status, tc.code, "some message", "req-123")

		if rec.Code != tc.status {
			t.Errorf("status = %d, want %d", rec.Code, tc.status)
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
			t.Errorf("Content-Type = %q, want application/json", ct)
		}

		var body errorBody
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal body: %v", err)
		}
		if body.Error != tc.code {
			t.Errorf("Error = %q, want %q", body.Error, tc.code)
		}
		if body.Message != "some message" {
			t.Errorf("Message = %q, want %q", body.Message, "some message")
		}
		if body.RequestID != "req-123" {
			t.Errorf("RequestID = %q, want %q", body.RequestID, "req-123")
		}
	}
}
