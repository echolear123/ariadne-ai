package apperr

import (
	"errors"
	"fmt"
	"testing"
)

func TestFrom(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		wantCode string
	}{
		{name: "structured error", err: NotFound("missing", map[string]any{"book_id": 1}), wantCode: "E_NOT_FOUND"},
		{name: "plain error becomes internal", err: fmt.Errorf("boom"), wantCode: "E_INTERNAL"},
		{name: "wrapped structured error", err: fmt.Errorf("outer: %w", Conflict("slot taken", nil)), wantCode: "E_CONFLICT"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := From(tc.err)
			if got.Code != tc.wantCode {
				t.Fatalf("From() code = %q, want %q", got.Code, tc.wantCode)
			}
			if got.Details == nil {
				t.Fatalf("Details must be non-nil")
			}
		})
	}
	if From(nil) != nil {
		t.Fatalf("From(nil) must be nil")
	}
}

func TestNewCopiesDetails(t *testing.T) {
	src := map[string]any{"k": "v"}
	err := New("E_IO", "disk", src)
	src["k"] = "changed"
	if err.Details["k"] != "v" {
		t.Fatalf("New() must copy details map")
	}
	if !errors.As(error(err), new(*Error)) {
		t.Fatalf("Error must be detectable with errors.As")
	}
}
