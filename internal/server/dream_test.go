package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jasondostal/rill/internal/memory"
)

func TestDreamPermissions(t *testing.T) {
	handler := newRestHandler(nil, nil, memory.NewFreeform(nil, nil), nil)
	for _, test := range []struct {
		method, path string
		scopes       []string
	}{
		{"GET", "/api/dreams/status", []string{"write"}},
		{"GET", "/api/dreams/activity", []string{"write"}},
		{"GET", "/api/graph", []string{"admin", "write"}},
		{"GET", "/api/dreams/reviews", []string{"read"}},
		{"POST", "/api/dreams/retry", []string{"read", "write"}},
		{"GET", "/api/dreams/reviews", []string{"admin"}},
		{"POST", "/api/dreams/test/visibility", []string{"read", "write"}},
		{"POST", "/api/dreams/test/visibility", []string{"admin"}},
		{"POST", "/api/dreams/prepare", []string{"read"}},
		{"POST", "/api/dreams/prepare", []string{"write"}},
		{"POST", "/api/dreams/test/submit", []string{"read"}},
		{"GET", "/api/dreams/test", []string{"read"}},
		{"POST", "/api/dreams/test/publish", []string{"read", "write"}},
		{"POST", "/api/dreams/test/publish", []string{"admin"}},
	} {
		w := httptest.NewRecorder()
		req := reqWithScopes(test.method, "{}", test.scopes)
		req.URL.Path = test.path
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Errorf("%s scopes %v got %d", test.path, test.scopes, w.Code)
		}
	}
	w := httptest.NewRecorder()
	req := reqWithScopes("POST", "{}", []string{"read", "write", "admin"})
	req.URL.Path = "/api/dreams/prepare"
	newRestHandler(nil, nil, memory.New(nil, nil), nil).ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Errorf("trial routes on normal server: %d", w.Code)
	}
}
