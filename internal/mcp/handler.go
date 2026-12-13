package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jasondostal/rill/internal/auth"
	rilllog "github.com/jasondostal/rill/internal/log"
	"github.com/jasondostal/rill/internal/memory"
)

// HandlerOpts controls MCP handler behavior. Empty today — the compact-tools
// modes died with the discover/load meta-tools (modern harnesses defer tool
// schemas themselves; a compact list with no load would strand clients).
type HandlerOpts struct{}

// Handler dispatches MCP JSON-RPC requests to the tool registry.
type Handler struct {
	registry *Registry
	opts     HandlerOpts
}

// NewHandler creates an MCP handler with the given registry and options.
func NewHandler(reg *Registry, opts HandlerOpts) *Handler {
	return &Handler{registry: reg, opts: opts}
}

// ServeHTTP handles JSON-RPC requests at POST /mcp.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSON(w, http.StatusMethodNotAllowed, newError(nil, ErrInvalid, "POST required"))
		return
	}

	var req Request
	dec := json.NewDecoder(r.Body)
	dec.UseNumber() // JSON-RPC IDs must round-trip even beyond float64 precision.
	if err := dec.Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, newError(nil, ErrParse, "invalid JSON"))
		return
	}

	if req.JSONRPC != JSONRPCVersion {
		writeJSON(w, http.StatusBadRequest, newError(req.ID, ErrInvalid, "jsonrpc must be 2.0"))
		return
	}

	// Streamable HTTP accepts notifications without a JSON-RPC response.
	// In particular, an id:null reply to notifications/initialized breaks
	// the handshake for strict clients before they can request tools/list.
	if req.ID == nil && strings.HasPrefix(req.Method, "notifications/") {
		w.WriteHeader(http.StatusAccepted)
		return
	}

	version, protocolErr := requestVersion(r.Header, req)
	if protocolErr != nil {
		rilllog.Logger().Warn("mcp: request rejected", "code", protocolErr.Error.Code)
		writeJSON(w, http.StatusBadRequest, protocolErr)
		return
	}

	result, err := h.dispatch(r.Context(), req.Method, req.Params)
	if errors.Is(err, errMethodNotFound) {
		status := http.StatusOK
		if version == statelessVersion {
			status = http.StatusNotFound
		}
		writeJSON(w, status, newError(req.ID, ErrMethod, "method not found"))
		return
	}
	if err != nil {
		rilllog.Logger().Error("mcp: tool dispatch error", "method", req.Method, "req_id", req.ID, "error", err)
		// User-facing errors (validation / bad input / DB constraint / not-found /
		// conflict) are safe to surface with their message so the caller can fix
		// the request. ErrUserFacing covers transport-level cases (param decode);
		// memory.IsUserFacing covers every Store sentinel, so all tools classify
		// consistently. Everything else is sanitized to avoid leaking internals.
		if errors.Is(err, ErrUserFacing) || memory.IsUserFacing(err) {
			writeJSON(w, http.StatusOK, newError(req.ID, ErrParams, err.Error()))
			return
		}
		writeJSON(w, http.StatusOK, newError(req.ID, ErrInternal, "internal error"))
		return
	}

	if version == statelessVersion {
		result["resultType"] = "complete"
	}
	// Keep discovery visible without logging request bodies or credentials.
	switch req.Method {
	case "server/discover", "tools/list", "initialize":
		rilllog.Logger().Info("mcp: discovery", "method", req.Method, "protocol", version)
	}
	writeJSON(w, http.StatusOK, newResponse(req.ID, result))
}

var errMethodNotFound = errors.New("method not found")

func (h *Handler) dispatch(ctx context.Context, method string, params json.RawMessage) (map[string]any, error) {
	switch method {
	case "server/discover":
		return discover(), nil
	case "initialize":
		return initialize(params), nil
	case "ping":
		// MCP keepalive. The reply must carry an empty result object; a
		// non-nil map serializes as {} (nil would be dropped by the Result
		// field's omitempty, yielding a bare {"jsonrpc":...,"id":N} that
		// strict clients reject and loop reconnecting on).
		return map[string]any{}, nil
	case "tools/list":
		return h.handleToolsList()
	case "tools/call":
		return h.handleToolsCall(ctx, params)
	default:
		return nil, errMethodNotFound
	}
}

func (h *Handler) handleToolsList() (map[string]any, error) {
	tools := h.registry.Discover()
	defs := make([]map[string]any, len(tools))
	for i, t := range tools {
		entry := map[string]any{
			"name":        t.Name,
			"description": t.Description,
		}
		if def, err := h.registry.Load(t.Name); err == nil {
			entry["inputSchema"] = def.InputSchema
		} else {
			entry["inputSchema"] = map[string]any{"type": "object"}
		}
		defs[i] = entry
	}
	return map[string]any{"tools": defs}, nil
}

type toolsCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

func (h *Handler) handleToolsCall(ctx context.Context, params json.RawMessage) (map[string]any, error) {
	var p toolsCallParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, err
	}

	// Scope enforcement (fail-closed): every callable tool must declare its
	// required scopes, and the identity must hold at least one of them. A
	// registered tool with no declared scopes is treated as a bug and denied —
	// never as a public endpoint — so a forgotten RequiredScopes line cannot
	// silently expose a tool to any authenticated caller.
	id := auth.IdentityFromContext(ctx)
	required := h.registry.GetRequiredScopes(p.Name)
	if len(required) == 0 || !hasAnyScope(id.Scopes, required) {
		return nil, fmt.Errorf("forbidden — your token lacks the required scope for this operation")
	}

	// One line per tool call, success or failure. Without the successes there
	// is no denominator: a failure rate can only be reconstructed from client
	// transcripts.
	start := time.Now()
	result, err := h.registry.Call(ctx, p.Name, p.Arguments)
	outcome := "ok"
	if err != nil {
		outcome = "error"
	}
	rilllog.Logger().Info("mcp: tool call", "tool", p.Name, "caller", id.Type+"/"+id.Name,
		"outcome", outcome, "ms", time.Since(start).Milliseconds())
	if err != nil {
		return nil, err
	}

	return map[string]any{
		"content": []map[string]any{
			{
				"type": "text",
				"text": toJSON(result),
			},
		},
	}, nil
}

func hasAnyScope(userScopes, required []string) bool {
	for _, r := range required {
		for _, u := range userScopes {
			if u == r {
				return true
			}
		}
	}
	return false
}

func toJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		rilllog.Logger().Error("mcp: failed to marshal result", "error", err)
		return "{}"
	}
	return string(b)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		rilllog.Logger().Error("mcp: failed to encode response", "error", err)
	}
}
