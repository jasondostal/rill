package server

import "testing"

func TestUnauditedPath(t *testing.T) {
	for path, want := range map[string]bool{
		"/health": true, "/healthz": true, "/favicon.ico": true,
		"/mcp": false, "/api/memories": false, "/health/extra": false, "/": false,
	} {
		if got := unauditedPath(path); got != want {
			t.Errorf("unauditedPath(%q) = %v, want %v", path, got, want)
		}
	}
}
