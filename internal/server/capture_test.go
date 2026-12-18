package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jasondostal/rill/internal/memory"
)

func TestTrialREST(t *testing.T) {
	h := &restHandler{memStore: memory.NewFreeform(nil, nil)}
	for _, tc := range []struct {
		body, scope string
		want        int
	}{
		{`{"memory":"test"}`, "read", http.StatusForbidden},
		{`{"summary":"test","kind":"idea","open":true}`, "write", http.StatusBadRequest},
		{`{"memory":"test","due":"2030-01-01"}`, "write", http.StatusBadRequest},
		{`{"memory":" \n "}`, "write", http.StatusBadRequest},
	} {
		w := httptest.NewRecorder()
		h.handleRemember(w, reqWithScopes("POST", tc.body, []string{tc.scope}))
		if w.Code != tc.want {
			t.Errorf("got %d for %s, want %d", w.Code, tc.body, tc.want)
		}
	}
}

func TestTaskRequestValidation(t *testing.T) {
	h := &restHandler{memStore: memory.NewFreeform(nil, nil)}
	w := httptest.NewRecorder()
	h.handleOrient(w, reqWithScopes("POST", `{"task":"Read guide"}`, []string{"write"}))
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected read scope, got %d", w.Code)
	}
	for _, raw := range []string{`{}`, `{"task":false}`, `{"task":"   "}`, `{"task":"Read guide"} {}`, `{"task":"Read guide","projects":["other"]}`} {
		w := httptest.NewRecorder()
		h.handleOrient(w, reqWithScopes("POST", raw, []string{"read"}))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("got %d for %s", w.Code, raw)
		}
	}
}
