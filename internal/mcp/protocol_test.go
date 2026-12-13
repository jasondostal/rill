package mcp_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jasondostal/rill/internal/auth"
	"github.com/jasondostal/rill/internal/mcp"
)

const modern = "2026-07-28"

// Each modern call is independent. No initialize or session ID is required.
func modernRequest(method, id string) *http.Request {
	return requestWithVersion(method, id, modern)
}

func requestWithVersion(method, id, version string) *http.Request {
	params := map[string]any{"_meta": map[string]any{
		"io.modelcontextprotocol/protocolVersion":    version,
		"io.modelcontextprotocol/clientInfo":         map[string]string{"name": "test", "version": "1"},
		"io.modelcontextprotocol/clientCapabilities": map[string]any{},
	}}
	if method == "tools/call" {
		params["name"] = "test_write"
		params["arguments"] = map[string]any{}
	}
	p, _ := json.Marshal(params)
	body := fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"method":%q,"params":%s}`, id, method, p)
	r := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	r.Header.Set("MCP-Protocol-Version", version)
	r.Header.Set("Mcp-Method", method)
	if method == "tools/call" {
		r.Header.Set("Mcp-Name", "test_write")
	}
	return r.WithContext(auth.WithIdentity(r.Context(), auth.Identity{Type: "bearer", Scopes: []string{"write"}}))
}

func TestStatelessMCP(t *testing.T) {
	h := setupHandler()
	for _, tc := range []struct{ method, id string }{
		{"server/discover", `"1000000000000000123"`},
		{"tools/list", "1000000000000000123"},
		{"tools/call", "0"},
	} {
		t.Run(tc.method, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, modernRequest(tc.method, tc.id))
			var resp struct {
				ID     json.RawMessage
				Result struct {
					ResultType        string
					SupportedVersions []string
					Capabilities      map[string]any
					Meta              map[string]map[string]string `json:"_meta"`
					Tools             []mcp.ToolDefinition
					Content           []struct{ Type, Text string }
				}
			}
			mustDecode(t, rec, &resp)
			result := resp.Result
			if rec.Code != 200 || string(resp.ID) != tc.id || result.ResultType != "complete" {
				t.Fatalf("bad response: %d %s", rec.Code, rec.Body)
			}
			switch tc.method {
			case "server/discover":
				info := result.Meta["io.modelcontextprotocol/serverInfo"]
				if len(result.SupportedVersions) == 0 || result.SupportedVersions[0] != modern ||
					result.Capabilities["tools"] == nil || info["name"] != "rill" || info["version"] == "" {
					t.Fatalf("incomplete discovery: %s", rec.Body)
				}
			case "tools/list":
				if len(result.Tools) != 1 || result.Tools[0].Name != "test_write" || result.Tools[0].InputSchema["type"] != "object" {
					t.Fatalf("bad catalog: %s", rec.Body)
				}
			case "tools/call":
				if len(result.Content) != 1 || result.Content[0].Text != `{"ok":true}` {
					t.Fatalf("bad tool result: %s", rec.Body)
				}
			}
		})
	}
}

func TestMCPProtocolErrors(t *testing.T) {
	h := setupHandler()
	for _, tc := range []struct {
		name, method, header, value string
		status, code                int
	}{
		{"unknown method", "unknown", "", "", 404, -32601},
		{"missing method", "tools/list", "Mcp-Method", "", 400, -32020},
		{"wrong method", "tools/list", "Mcp-Method", "tools/call", 400, -32020},
		{"wrong tool", "tools/call", "Mcp-Name", "other", 400, -32020},
		{"missing tool", "tools/call", "Mcp-Name", "", 400, -32020},
		{"missing version", "tools/list", "MCP-Protocol-Version", "", 400, -32020},
		{"wrong version", "tools/list", "MCP-Protocol-Version", "2025-11-25", 400, -32020},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := modernRequest(tc.method, "42")
			if tc.header != "" {
				if tc.value == "" {
					req.Header.Del(tc.header)
				} else {
					req.Header.Set(tc.header, tc.value)
				}
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			var resp mcp.Error
			mustDecode(t, rec, &resp)
			if rec.Code != tc.status || resp.Error.Code != tc.code || resp.ID != float64(42) {
				t.Fatalf("unexpected response: %d %s", rec.Code, rec.Body)
			}
		})
	}
}

func TestLegacyNegotiation(t *testing.T) {
	h := setupHandler()
	for _, v := range []string{"2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25", "unrecognized"} {
		rec := call(t, h, fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":%q}}`, v))
		var resp struct {
			Result struct{ ProtocolVersion string }
		}
		mustDecode(t, rec, &resp)
		want := v
		if v == "unrecognized" {
			want = "2025-11-25"
		}
		if resp.Result.ProtocolVersion != want {
			t.Errorf("client proposed %q: got %q, want %q", v, resp.Result.ProtocolVersion, want)
		}
	}
	rec := call(t, h, `{"jsonrpc":"2.0","id":"request","method":"unknown"}`)
	var resp mcp.Error
	mustDecode(t, rec, &resp)
	if resp.ID != "request" || resp.Error.Code != mcp.ErrMethod {
		t.Fatalf("missing JSON-RPC error: %s", rec.Body)
	}
}

func TestUnsupportedMCPVersion(t *testing.T) {
	req := requestWithVersion("server/discover", "42", "2099-01-01")
	rec := httptest.NewRecorder()
	setupHandler().ServeHTTP(rec, req)
	var resp mcp.Error
	mustDecode(t, rec, &resp)
	versions, _ := resp.Error.Data["supported"].([]any)
	if rec.Code != 400 || resp.Error.Code != -32022 || resp.Error.Data["requested"] != "2099-01-01" ||
		len(versions) == 0 || versions[0] != modern {
		t.Fatalf("missing supported versions: %d %s", rec.Code, rec.Body)
	}
}

func TestStatelessCallRespectsScope(t *testing.T) {
	h := setupHandler()
	for _, scope := range []string{"read", "write"} {
		req := modernRequest("tools/call", "7")
		req.Header.Set("Mcp-Name", "=?base64?dGVzdF93cml0ZQ==?=") // test_write
		req = req.WithContext(auth.WithIdentity(req.Context(), auth.Identity{Type: "bearer", Scopes: []string{scope}}))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var resp struct {
			Result map[string]any
			Error  *mcp.ErrData
		}
		mustDecode(t, rec, &resp)
		if rec.Code != 200 || (scope == "read" && (resp.Error == nil || resp.Result != nil)) ||
			(scope == "write" && (resp.Error != nil || resp.Result["content"] == nil)) {
			t.Fatalf("scope %s: unexpected response %d %s", scope, rec.Code, rec.Body)
		}
	}
}
