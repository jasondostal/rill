package mcp

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/jasondostal/rill/internal/version"
)

// Rill serves both per-request MCP and clients using the initialize handshake.
// Keep the advertised versions and HTTP validation in sync.
const (
	statelessVersion = "2026-07-28"
	latestHandshake  = "2025-11-25"
)

var supportedVersions = []string{statelessVersion, latestHandshake, "2025-06-18", "2025-03-26", "2024-11-05"}

func serverInfo() map[string]string {
	return map[string]string{"name": "rill", "version": version.Current}
}

func capabilities() map[string]any {
	return map[string]any{"tools": map[string]bool{}}
}

func discover() map[string]any {
	return map[string]any{
		"resultType":        "complete",
		"supportedVersions": supportedVersions,
		"capabilities":      capabilities(),
		"_meta":             map[string]any{"io.modelcontextprotocol/serverInfo": serverInfo()},
	}
}

func initialize(params json.RawMessage) map[string]any {
	var p struct {
		Version string `json:"protocolVersion"`
	}
	_ = json.Unmarshal(params, &p)
	switch {
	case p.Version == "":
		p.Version = "2024-11-05" // Keep the original default for older clients.
	case !slices.Contains(supportedVersions[1:], p.Version):
		p.Version = latestHandshake
	}
	return map[string]any{
		"protocolVersion": p.Version,
		"serverInfo":      serverInfo(),
		"capabilities":    capabilities(),
	}
}

// Streamable HTTP mirrors the method, version and tool name in headers.
// Check them against the body before dispatch, without trusting a header
// to select a tool. Older clients may send just the version, or no headers.
func requestVersion(header http.Header, req Request) (string, *Error) {
	var p struct {
		Meta struct {
			Version string `json:"io.modelcontextprotocol/protocolVersion"`
		} `json:"_meta"`
		Name string `json:"name"`
	}
	if len(req.Params) != 0 && json.Unmarshal(req.Params, &p) != nil {
		err := newError(req.ID, ErrParams, "invalid params")
		return "", &err
	}
	version := header.Get("MCP-Protocol-Version")
	if version == "" && p.Meta.Version == "" {
		return "", nil
	}
	if version == statelessVersion || p.Meta.Version != "" {
		if len(header.Values("MCP-Protocol-Version")) != 1 || version != p.Meta.Version ||
			len(header.Values("Mcp-Method")) != 1 || header.Get("Mcp-Method") != req.Method ||
			(req.Method == "tools/call" && !matchesName(header.Values("Mcp-Name"), p.Name)) {
			err := newError(req.ID, ErrHeaderMismatch, "missing or mismatched MCP request headers")
			return "", &err
		}
	}
	if !slices.Contains(supportedVersions, version) {
		err := newError(req.ID, ErrVersion, "unsupported protocol version")
		err.Error.Data = map[string]any{"supported": supportedVersions, "requested": version}
		return "", &err
	}
	return version, nil
}

// The transport allows a base64 wrapper for names unsafe in HTTP headers.
func matchesName(values []string, name string) bool {
	if len(values) != 1 {
		return false
	}
	v := values[0]
	if strings.HasPrefix(v, "=?base64?") && strings.HasSuffix(v, "?=") {
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimSuffix(strings.TrimPrefix(v, "=?base64?"), "?="))
		return err == nil && string(decoded) == name
	}
	return v == name
}
