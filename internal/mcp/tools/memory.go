package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jasondostal/rill/internal/mcp"
	"github.com/jasondostal/rill/internal/memory"
)

// V3 MCP tools — surface the intentional-memory model directly to agents.
// They share a Store but each is a separate tool so the schema is precise.

// ============================================================
// remember
// ============================================================

type RememberTool struct {
	store *memory.Store
}

func NewRememberTool(s *memory.Store) *RememberTool { return &RememberTool{store: s} }

func (t *RememberTool) Definition() mcp.ToolDefinition {
	if t.store.Freeform() {
		return mcp.ToolDefinition{
			Name: "remember", Description: "Record a memory in your own words.",
			RequiredScopes: []string{"write"},
			InputSchema: map[string]any{
				"type": "object", "properties": map[string]any{"memory": map[string]any{"type": "string"}},
				"required": []string{"memory"}, "additionalProperties": false,
			},
		}
	}
	return mcp.ToolDefinition{
		Name: "remember",
		Description: "Save one durable claim to rill. The only required fields are summary, kind and author; a call with just those is a complete write. " +
			"Writes land: if something in the payload is off (unknown kind, an entity typed differently than the graph has it, an edge naming something you did not declare), rill repairs it and tells you what it did in `notes` / `consolidation_hints` instead of rejecting the memory. " +
			"Summary = one claim in a few sentences, written to be found later; put elaboration in details (a long summary spills into details automatically). " +
			"Entities and edges are how a memory joins the graph: name the things the claim is about when you know them, and an edge when the claim is a relationship (X uses Y, X part_of Y). If you are unsure whether an entity already exists, call find_entity first, or just declare it — exact names and aliases fold into the existing node. " +
			"Save what will still matter in a later session: decisions and their reasons, preferences, facts about people/projects/tools, procedures that worked. Session logs and status updates belong in git. " +
			"Set author to your real model id (e.g. claude-fable-5-2) or a human handle.",
		RequiredScopes: []string{"write"},
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"summary": map[string]any{"type": "string", "description": "The claim, in a few sentences (~600 chars). This is what recall searches, so state the fact itself, not that something happened."},
				"details": map[string]any{"type": "string", "description": "Optional supporting detail, any length. Searchable by keyword. If you record something unfinished, date it ('as of YYYY-MM-DD')."},
				"kind":    map[string]any{"type": "string", "enum": kindEnum(), "description": "What sort of claim this is. Use fact if unsure."},
				"tags":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"author":  map[string]any{"type": "string", "description": "Your real model id (e.g. claude-fable-5-2) or a human handle."},
				"project": map[string]any{"type": "string", "description": "Optional scope, e.g. 'rill' or 'homelab'."},
				"valence": map[string]any{"type": "string", "enum": []string{"positive", "negative", "neutral"}, "description": "Only for kind=preference."},
				"open":    map[string]any{"type": "boolean", "description": "true ONLY for something someone must still do or check ('don't let me forget X'). It stays in orient until closed with edit_memory(outcome=...), so never set it on status notes or finished work."},
				"due":     map[string]any{"type": "string", "description": "Optional, YYYY-MM-DD. Makes the open loop a tickler: it stays out of orient until that date, then shows at the top as due. Implies open."},
				"entities": map[string]any{
					"type":        "array",
					"description": "The things this claim is about. Optional. An exact name or known alias joins the existing entity; a new name creates one.",
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"name":      map[string]any{"type": "string"},
							"type":      map[string]any{"type": "string", "enum": entityTypeEnum()},
							"aliases":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Other names for the same thing."},
							"summary":   map[string]any{"type": "string", "description": "One line saying what this is. Used wherever the entity is listed."},
							"force_new": map[string]any{"type": "boolean", "description": "Create a separate entity even though the same name exists under another type (a genuine homonym)."},
						},
						"required": []string{"name", "type"},
					},
				},
				"edges": map[string]any{
					"type":        "array",
					"description": "Relationships this claim asserts. Optional. Any predicate string works (uses, depends_on, part_of, works_on, built, replaces, ...). prefers is person → preference and works_at is person → organization; other pairings are stored as generic assertions.",
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"subject":      map[string]any{"type": "string", "description": "Entity name."},
							"subject_type": map[string]any{"type": "string", "enum": entityTypeEnum()},
							"predicate":    map[string]any{"type": "string"},
							"object":       map[string]any{"type": "string", "description": "Entity name."},
							"object_type":  map[string]any{"type": "string", "enum": entityTypeEnum()},
							"valence":      map[string]any{"type": "string", "enum": []string{"positive", "negative", "neutral"}, "description": "For prefers."},
							"role_title":   map[string]any{"type": "string", "description": "For works_at."},
						},
						"required": []string{"subject", "predicate", "object"},
					},
				},
				"payload": map[string]any{"type": "string", "description": "Fallback only: the whole payload as one JSON string, for clients that corrupt nested array params. If set it replaces the fields above. Use the structured fields normally."},
			},
			"required": []string{"summary", "kind", "author"},
		},
	}
}

func (t *RememberTool) Call(ctx context.Context, params json.RawMessage) (any, error) {
	if t.store.Freeform() {
		text, err := memory.DecodeCapture(params)
		if err != nil {
			return nil, asUserFacing(err)
		}
		return t.store.Capture(ctx, text)
	}
	p, err := decodeToolArgs[memory.RememberPayload](params)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid remember params: %s", mcp.ErrUserFacing, err)
	}
	res, err := t.store.Remember(ctx, p)
	return res, asUserFacing(err)
}

// decodeToolArgs decodes MCP tool arguments into T, honoring the `payload`
// escape hatch: the whole args object may be passed as a single JSON string in a
// `payload` field, which is parsed here and WINS over the top-level fields.
// Rationale: some MCP clients corrupt tool calls that carry nested array params
// (entities/edges) — they drop sibling scalar fields like `kind` while
// serializing the arrays, so a well-formed call arrives with those fields empty
// and is wrongly rejected. Transmitting everything as one scalar string, which
// clients handle reliably, sidesteps the corruption. Absent `payload`, behavior
// is unchanged. Tools with nested array/object params (remember, doc_put) expose
// a `payload` string in their schema and decode via this helper.
func decodeToolArgs[T any](params json.RawMessage) (T, error) {
	var wrapper struct {
		Payload string `json:"payload"`
	}
	_ = json.Unmarshal(params, &wrapper)

	raw := params
	if strings.TrimSpace(wrapper.Payload) != "" {
		raw = json.RawMessage(wrapper.Payload)
	}

	raw = unwrapStringArrays(raw, "entities", "edges", "tags")

	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		var zero T
		return zero, err
	}
	return v, nil
}

// unwrapStringArrays repairs a common client quirk: an array param sent as a
// JSON-encoded string ("entities": "[{...}]"). For each named key whose value
// is a string that itself parses as a JSON array, the string is replaced by
// that array. Anything else is left exactly as it was.
func unwrapStringArrays(raw json.RawMessage, keys ...string) json.RawMessage {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return raw
	}
	changed := false
	for _, k := range keys {
		var str string
		if json.Unmarshal(obj[k], &str) != nil {
			continue
		}
		var arr []json.RawMessage
		if json.Unmarshal([]byte(str), &arr) != nil {
			continue
		}
		obj[k] = json.RawMessage(str)
		changed = true
	}
	if !changed {
		return raw
	}
	out, err := json.Marshal(obj)
	if err != nil {
		return raw
	}
	return out
}

func kindEnum() []string {
	out := make([]string, len(memory.ValidKinds))
	for i, k := range memory.ValidKinds {
		out[i] = string(k)
	}
	return out
}

func entityTypeEnum() []string {
	out := make([]string, len(memory.ValidEntityTypes))
	for i, t := range memory.ValidEntityTypes {
		out[i] = string(t)
	}
	return out
}

// flexBool is a bool that also accepts the string forms MCP clients commonly
// send ("true"/"false"/"1"/"0") — connectors with a stale cached tool schema
// serialize unknown boolean params as strings, and rejecting those turns a
// schema-cache lag into a hard tool failure.
type flexBool bool

func (b *flexBool) UnmarshalJSON(data []byte) error {
	switch strings.ToLower(strings.Trim(string(data), `"`)) {
	case "true", "1":
		*b = true
	case "false", "0", "", "null":
		*b = false
	default:
		return fmt.Errorf("invalid boolean value %s", string(data))
	}
	return nil
}

// asUserFacing surfaces payload/validation errors (memory.ErrInvalidPayload) to
// the MCP caller with their message intact (wrapping mcp.ErrUserFacing). Other
// errors pass through untouched, to be sanitized to a generic message by the
// handler. Apply to any tool Call whose store method validates user input.
func asUserFacing(err error) error {
	if err != nil && errors.Is(err, memory.ErrInvalidPayload) {
		return fmt.Errorf("%w: %s", mcp.ErrUserFacing, err)
	}
	return err
}

// ============================================================
// recall
// ============================================================

type RecallTool struct {
	store *memory.Store
}

func NewRecallTool(s *memory.Store) *RecallTool { return &RecallTool{store: s} }

func (t *RecallTool) Definition() mcp.ToolDefinition {
	description := "Find relevant evidence by wording, meaning when available, and linked entities. Supply the actual topic or question."
	if t.store.Freeform() {
		description = "Ask a specific question to find source notes and reviewed interpretations. For current decisions check both sides of a finding, including exceptions and newer_evidence. A later mention or a proposed change alone cannot settle a preference. Kind, author and date filters search original records only."
	}
	return mcp.ToolDefinition{
		Name:           "recall",
		Description:    description,
		RequiredScopes: []string{"read"},
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{"type": "string"},
				"strategy": map[string]any{
					"type": "string", "enum": []string{"auto", "text", "literal"},
					"description": "Use auto for a question (default), text for keyword matches, or literal for a known substring such as a version or identifier. Literal ignores case and lists newest filings first. Text and literal search stored wording only.",
				},
				"kind":    map[string]any{"type": "string"},
				"project": map[string]any{"type": "string"},
				"author":  map[string]any{"type": "string"},
				"since":   map[string]any{"type": "string", "description": "Include records written on or after this date or timestamp (UTC date or RFC3339)."},
				"before":  map[string]any{"type": "string", "description": "Only records written before this date or timestamp. Returns current wording."},
				"explain": map[string]any{"type": "boolean", "description": "Show candidate counts, unavailable search methods and the ranking signals behind each hit."},
				"k":       map[string]any{"type": "integer", "description": "Top-K (default 5)"},
			},
			"required": []string{"query"},
		},
	}
}

func (t *RecallTool) Call(ctx context.Context, params json.RawMessage) (any, error) {
	var q memory.RecallQuery
	if err := json.Unmarshal(params, &q); err != nil {
		return nil, err
	}
	return t.store.Recall(ctx, q)
}

// ============================================================
// orient
// ============================================================

type OrientTool struct {
	store *memory.Store
}

func NewOrientTool(s *memory.Store) *OrientTool { return &OrientTool{store: s} }

func (t *OrientTool) Definition() mcp.ToolDefinition {
	if t.store.Freeform() {
		return mcp.ToolDefinition{
			Name: "orient", Description: "Start a session with shared working context. Omit both inputs for a general introduction. Pass project to resume it, or task to find local evidence. An unscoped task searches all projects.",
			RequiredScopes: []string{"read"},
			InputSchema: map[string]any{"type": "object", "additionalProperties": false, "properties": map[string]any{
				"project": map[string]any{"type": "string"},
				"task":    map[string]any{"type": "string", "maxLength": 2000, "description": "Concrete work or a question to research. Omit this field at startup, including when the user simply asks to orient."},
			}},
		}
	}
	return mcp.ToolDefinition{
		Name:           "orient",
		Description:    "Session-boot orientation, kept small on purpose (a few thousand tokens, held to a size budget). Global (no project): a per-caller 'Since last orient' delta, rule headlines, the owner's identity, pinned entities, recently active projects with the names of the rest, the newest recent memories and open loops, and entity/document counts. It shows the top of each list and names the tool that returns the rest (recall, get_entity, list_memories, doc_list). With project=X: Focus mode — rules + identity + delta + X's full card with 1-hop edges + X-scoped docs, open loops, and recent memories. Set force_regen=true to rebuild even if cache is fresh.",
		RequiredScopes: []string{"read"},
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"project":     map[string]any{"type": "string", "description": "Optional scope (defaults to global)"},
				"force_regen": map[string]any{"type": "boolean"},
			},
		},
	}
}

func (t *OrientTool) Call(ctx context.Context, params json.RawMessage) (any, error) {
	var q memory.OrientQuery
	if len(params) > 0 {
		var args struct {
			Project    string   `json:"project"`
			Task       string   `json:"task"`
			ForceRegen flexBool `json:"force_regen"`
		}
		if t.store.Freeform() {
			dec := json.NewDecoder(bytes.NewReader(params))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&args); err != nil {
				return nil, fmt.Errorf("%w: invalid orient params: %v", mcp.ErrUserFacing, err)
			}
		} else if err := json.Unmarshal(params, &args); err != nil {
			return nil, err
		}
		q = memory.OrientQuery{Task: args.Task, Project: args.Project, ForceRegen: bool(args.ForceRegen)}
	}
	return t.store.Orient(ctx, q)
}

// ============================================================
// add_edge / close_edge
// ============================================================

type AddEdgeTool struct{ store *memory.Store }

func NewAddEdgeTool(s *memory.Store) *AddEdgeTool { return &AddEdgeTool{store: s} }

func (t *AddEdgeTool) Definition() mcp.ToolDefinition {
	return mcp.ToolDefinition{
		Name:           "add_edge",
		Description:    "Add a single relationship edge between two existing entities (no memory written). Both endpoints must already exist. Recomputes both entities' derived cards.",
		RequiredScopes: []string{"write"},
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"subject":      map[string]any{"type": "string"},
				"subject_type": map[string]any{"type": "string"},
				"predicate":    map[string]any{"type": "string"},
				"object":       map[string]any{"type": "string"},
				"object_type":  map[string]any{"type": "string"},
				"valence":      map[string]any{"type": "string"},
				"role_title":   map[string]any{"type": "string"},
				"weight":       map[string]any{"type": "number"},
				"author":       map[string]any{"type": "string"},
			},
			"required": []string{"subject", "subject_type", "predicate", "object", "object_type", "author"},
		},
	}
}

func (t *AddEdgeTool) Call(ctx context.Context, params json.RawMessage) (any, error) {
	var args struct {
		memory.EdgeDecl
		Author string `json:"author"`
	}
	if err := json.Unmarshal(params, &args); err != nil {
		return nil, err
	}
	return t.store.AddEdge(ctx, args.EdgeDecl, args.Author)
}

type CloseEdgeTool struct{ store *memory.Store }

func NewCloseEdgeTool(s *memory.Store) *CloseEdgeTool { return &CloseEdgeTool{store: s} }

func (t *CloseEdgeTool) Definition() mcp.ToolDefinition {
	return mcp.ToolDefinition{
		Name:           "close_edge",
		Description:    "Soft-close an active edge (sets valid_until = now). Provenance is preserved; the edge stays in the DB as inactive history. Use when a relationship has ENDED (left a job, stopped using a tool) — bi-temporal closure, not deletion. Recomputes the affected derived cards.",
		RequiredScopes: []string{"write"},
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"edge_id": map[string]any{"type": "string", "description": "Full edge record id"},
				"author":  map[string]any{"type": "string"},
			},
			"required": []string{"edge_id", "author"},
		},
	}
}

func (t *CloseEdgeTool) Call(ctx context.Context, params json.RawMessage) (any, error) {
	var args struct {
		EdgeID string `json:"edge_id"`
		Author string `json:"author"`
	}
	if err := json.Unmarshal(params, &args); err != nil {
		return nil, err
	}
	if err := t.store.CloseEdge(ctx, args.EdgeID, args.Author); err != nil {
		return nil, err
	}
	return map[string]any{"status": "ok"}, nil
}

// ============================================================
// promote / demote
// ============================================================

type PromoteTool struct {
	store *memory.Store
}

func NewPromoteTool(s *memory.Store) *PromoteTool { return &PromoteTool{store: s} }

func (t *PromoteTool) Definition() mcp.ToolDefinition {
	return mcp.ToolDefinition{
		Name:           "promote",
		Description:    "Mark an entity as promoted — it now appears in the default orient render. Agents may promote autonomously; promotion is reversible from CLI/UI.",
		RequiredScopes: []string{"write"},
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"entity": map[string]any{"type": "string"},
				"type":   map[string]any{"type": "string"},
				"author": map[string]any{"type": "string"},
			},
			"required": []string{"entity", "author"},
		},
	}
}

func (t *PromoteTool) Call(ctx context.Context, params json.RawMessage) (any, error) {
	var args struct {
		Entity string            `json:"entity"`
		Type   memory.EntityType `json:"type"`
		Author string            `json:"author"`
	}
	if err := json.Unmarshal(params, &args); err != nil {
		return nil, err
	}
	if err := t.store.Promote(ctx, args.Entity, args.Type, args.Author); err != nil {
		return nil, err
	}
	return map[string]any{"status": "ok"}, nil
}

type DemoteTool struct {
	store *memory.Store
}

func NewDemoteTool(s *memory.Store) *DemoteTool { return &DemoteTool{store: s} }

func (t *DemoteTool) Definition() mcp.ToolDefinition {
	return mcp.ToolDefinition{
		Name:           "demote",
		Description:    "Flip an entity back to unpromoted (it stops appearing in default orient render). Use this to counter autonomous agent promotions.",
		RequiredScopes: []string{"write"},
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"entity": map[string]any{"type": "string"},
				"type":   map[string]any{"type": "string"},
				"author": map[string]any{"type": "string"},
			},
			"required": []string{"entity", "author"},
		},
	}
}

func (t *DemoteTool) Call(ctx context.Context, params json.RawMessage) (any, error) {
	var args struct {
		Entity string            `json:"entity"`
		Type   memory.EntityType `json:"type"`
		Author string            `json:"author"`
	}
	if err := json.Unmarshal(params, &args); err != nil {
		return nil, err
	}
	if err := t.store.Demote(ctx, args.Entity, args.Type, args.Author); err != nil {
		return nil, err
	}
	return map[string]any{"status": "ok"}, nil
}

// ============================================================
// list_entities / get_entity (browse)
// ============================================================

type ListEntitiesTool struct{ store *memory.Store }

func NewListEntitiesTool(s *memory.Store) *ListEntitiesTool { return &ListEntitiesTool{store: s} }

func (t *ListEntitiesTool) Definition() mcp.ToolDefinition {
	return mcp.ToolDefinition{
		Name:           "list_entities",
		Description:    "Browse entities in the graph: name, type, aliases, one-line summary, mention count, promoted flag. Cards are not included; use get_entity for one entity's full state, or find_entity to look a name up.",
		RequiredScopes: []string{"read"},
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"type":     map[string]any{"type": "string", "description": "Filter by type. One of: person|project|tool|organization|place|preference|concept. Omit for all 7 types."},
				"promoted": map[string]any{"type": "boolean", "description": "Filter by promoted flag. true = only promoted (appear in orient), false = only unpromoted."},
				"sort":     map[string]any{"type": "string", "description": "mention_count | recent | name"},
				"limit":    map[string]any{"type": "integer", "description": "Max entities to return (default 100)"},
			},
		},
	}
}

func (t *ListEntitiesTool) Call(ctx context.Context, params json.RawMessage) (any, error) {
	var args struct {
		Type     memory.EntityType `json:"type"`
		Promoted *flexBool         `json:"promoted"`
		Sort     string            `json:"sort"`
		Limit    int               `json:"limit"`
	}
	if len(params) > 0 {
		if err := json.Unmarshal(params, &args); err != nil {
			return nil, err
		}
	}
	rows, err := t.store.ListEntities(ctx, memory.ListEntitiesQuery{
		Type:     args.Type,
		Promoted: (*bool)(args.Promoted),
		Sort:     args.Sort,
		Limit:    args.Limit,
	})
	if err != nil {
		return nil, err
	}
	// Cards stay out of the listing: with them a default call returned over
	// 200K characters. get_entity returns one entity's card in full.
	for i := range rows {
		rows[i].DerivedCard, rows[i].HandNotes = "", ""
	}
	return map[string]any{"entities": rows}, nil
}

// ============================================================
// find_entity
// ============================================================

type FindEntityTool struct{ store *memory.Store }

func NewFindEntityTool(s *memory.Store) *FindEntityTool { return &FindEntityTool{store: s} }

func (t *FindEntityTool) Definition() mcp.ToolDefinition {
	return mcp.ToolDefinition{
		Name:           "find_entity",
		Description:    "Look up entities by name. Returns the closest few matches (id, name, type, aliases, one-line summary) across all types.",
		RequiredScopes: []string{"read"},
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{"type": "string", "description": "A name or part of one."},
				"type":  map[string]any{"type": "string", "enum": entityTypeEnum(), "description": "Optional: only this type."},
				"limit": map[string]any{"type": "integer", "description": "Max matches (default 5)."},
			},
			"required": []string{"query"},
		},
	}
}

func (t *FindEntityTool) Call(ctx context.Context, params json.RawMessage) (any, error) {
	var args struct {
		Query string            `json:"query"`
		Type  memory.EntityType `json:"type"`
		Limit int               `json:"limit"`
	}
	if err := json.Unmarshal(params, &args); err != nil {
		return nil, err
	}
	matches, err := t.store.FindEntity(ctx, args.Query, args.Type, args.Limit)
	if err != nil {
		return nil, asUserFacing(err)
	}
	return map[string]any{"matches": matches}, nil
}

type GetEntityTool struct{ store *memory.Store }

func NewGetEntityTool(s *memory.Store) *GetEntityTool { return &GetEntityTool{store: s} }

func (t *GetEntityTool) Definition() mcp.ToolDefinition {
	return mcp.ToolDefinition{
		Name:           "get_entity",
		Description:    "Fetch one entity's full state: header fields, hand_notes (human-curated), derived_card, mentions, and edges.",
		RequiredScopes: []string{"read"},
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"entity": map[string]any{"type": "string", "description": "Full record id ('person:alice') OR bare name (then `type` is required)"},
				"type":   map[string]any{"type": "string", "description": "Entity type when `entity` is a bare name"},
			},
			"required": []string{"entity"},
		},
	}
}

func (t *GetEntityTool) Call(ctx context.Context, params json.RawMessage) (any, error) {
	var args struct {
		Entity string            `json:"entity"`
		Type   memory.EntityType `json:"type"`
	}
	if err := json.Unmarshal(params, &args); err != nil {
		return nil, err
	}
	return t.store.GetEntity(ctx, args.Entity, args.Type)
}

// ============================================================
// list_memories / get_memory (browse)
// ============================================================

type ListMemoriesTool struct{ store *memory.Store }

func NewListMemoriesTool(s *memory.Store) *ListMemoriesTool { return &ListMemoriesTool{store: s} }

func (t *ListMemoriesTool) Definition() mcp.ToolDefinition {
	return mcp.ToolDefinition{
		Name:           "list_memories",
		Description:    "Browse recorded memories, newest first. Use get_memory to inspect a source.",
		RequiredScopes: []string{"read"},
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"kind":    map[string]any{"type": "string", "description": "Filter by kind, including note for free-form memories."},
				"project": map[string]any{"type": "string"},
				"author":  map[string]any{"type": "string", "description": "Filter by author (e.g. operator handle for humans, 'claude' for autonomous)"},
				"limit":   map[string]any{"type": "integer", "description": "Max memories (default 50)"},
				"before":  map[string]any{"type": "string", "description": "RFC3339 timestamp — return memories strictly before this. Use the previous page's last created_at for pagination."},
				"open":    map[string]any{"type": "boolean", "description": "Filter by open follow-up status. Include undated work by setting open to true. Omit for all."},
			},
		},
	}
}

func (t *ListMemoriesTool) Call(ctx context.Context, params json.RawMessage) (any, error) {
	var args struct {
		Kind    memory.Kind `json:"kind"`
		Project string      `json:"project"`
		Author  string      `json:"author"`
		Limit   int         `json:"limit"`
		Before  string      `json:"before"`
		Open    *flexBool   `json:"open"`
	}
	if len(params) > 0 {
		if err := json.Unmarshal(params, &args); err != nil {
			return nil, err
		}
	}
	q := memory.ListMemoriesQuery{
		Kind:    args.Kind,
		Project: args.Project,
		Author:  args.Author,
		Limit:   args.Limit,
		Open:    (*bool)(args.Open),
	}
	if args.Before != "" {
		if t, err := time.Parse(time.RFC3339Nano, args.Before); err == nil {
			q.Before = t
		}
	}
	rows, err := t.store.ListMemories(ctx, q)
	if err != nil {
		return nil, err
	}
	return map[string]any{"memories": rows}, nil
}

type GetMemoryTool struct{ store *memory.Store }

func NewGetMemoryTool(s *memory.Store) *GetMemoryTool { return &GetMemoryTool{store: s} }

func (t *GetMemoryTool) Definition() mcp.ToolDefinition {
	return mcp.ToolDefinition{
		Name:           "get_memory",
		Description:    "Get one active memory by ID, including its original wording and source when available.",
		RequiredScopes: []string{"read"},
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"memory_id": map[string]any{"type": "string"},
			},
			"required": []string{"memory_id"},
		},
	}
}

func (t *GetMemoryTool) Call(ctx context.Context, params json.RawMessage) (any, error) {
	var args struct {
		MemoryID string `json:"memory_id"`
	}
	if err := json.Unmarshal(params, &args); err != nil {
		return nil, err
	}
	return t.store.GetMemory(ctx, args.MemoryID)
}

// ============================================================
// edit_memory (in-place patch)
// ============================================================

type EditMemoryTool struct{ store *memory.Store }

func NewEditMemoryTool(s *memory.Store) *EditMemoryTool { return &EditMemoryTool{store: s} }

func (t *EditMemoryTool) Definition() mcp.ToolDefinition {
	if t.store.Freeform() {
		return mcp.ToolDefinition{
			Name: "edit_memory", Description: "Correct a memory or update its project, pin, or follow-up. Original wording stays in history.",
			RequiredScopes: []string{"write"},
			InputSchema: map[string]any{
				"type": "object", "additionalProperties": false,
				"properties": map[string]any{
					"memory_id": map[string]any{"type": "string"},
					"memory":    map[string]any{"type": "string", "description": "Full replacement text."},
					"project":   map[string]any{"type": "string", "description": "Project label. Empty clears it."},
					"pinned":    map[string]any{"type": "boolean"},
					"open":      map[string]any{"type": "boolean", "description": "Open or close a follow-up."},
					"due":       map[string]any{"type": "string", "description": "A date (YYYY-MM-DD) opens a follow-up and hides it until then. Empty clears the date."},
					"outcome":   map[string]any{"type": "string", "description": "Record how a follow-up ended and close it."},
				},
				"required": []string{"memory_id"},
			},
		}
	}
	return mcp.ToolDefinition{
		Name:           "edit_memory",
		Description:    "Change an existing memory: summary, details, tags, valence, project, pinned, or its open-loop state. To close a loop pass outcome='what happened' (one line); to snooze one pass due='YYYY-MM-DD'. Re-embeds the summary if it changed. Cannot change id, kind, author or created_at. When you read a memory and can see it has gone stale (a to-do that is done, a 'not yet' that since happened), fix or close it then.",
		RequiredScopes: []string{"write"},
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"memory_id": map[string]any{"type": "string", "description": "Full record id"},
				"summary":   map[string]any{"type": "string", "description": "New summary for a structured memory."},
				"details":   map[string]any{"type": "string", "description": "New details. Empty string clears."},
				"tags":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Replaces existing tags."},
				"valence":   map[string]any{"type": "string", "description": "positive|negative|neutral; empty clears."},
				"project":   map[string]any{"type": "string", "description": "New project scope; empty clears."},
				"pinned":    map[string]any{"type": "boolean", "description": "★ pin/unpin this memory."},
				"open":      map[string]any{"type": "boolean", "description": "Open/close this loop. false closes it (opened_at is retained)."},
				"due":       map[string]any{"type": "string", "description": "YYYY-MM-DD. Sets or moves the loop's due date (a snooze); it stays out of orient until then. Empty string clears it."},
				"outcome":   map[string]any{"type": "string", "description": "One line on how it ended, e.g. 'approved Nov 10'. Setting it closes the loop."},
				"author":    map[string]any{"type": "string"},
			},
			"required": []string{"memory_id", "author"},
		},
	}
}

func (t *EditMemoryTool) Call(ctx context.Context, params json.RawMessage) (any, error) {
	if t.store.Freeform() {
		var args struct {
			MemoryID string `json:"memory_id"`
			memory.NoteEdit
		}
		dec := json.NewDecoder(bytes.NewReader(params))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&args); err != nil {
			return nil, fmt.Errorf("%w: invalid edit: %s", mcp.ErrUserFacing, err)
		}
		return t.store.EditMemory(ctx, args.MemoryID, args.Patch())
	}
	var args struct {
		MemoryID string    `json:"memory_id"`
		Summary  *string   `json:"summary,omitempty"`
		Details  *string   `json:"details,omitempty"`
		Tags     []string  `json:"tags,omitempty"`
		Valence  *string   `json:"valence,omitempty"`
		Project  *string   `json:"project,omitempty"`
		Pinned   *flexBool `json:"pinned,omitempty"`
		Open     *flexBool `json:"open,omitempty"`
		Due      *string   `json:"due,omitempty"`
		Outcome  *string   `json:"outcome,omitempty"`
		Author   string    `json:"author"`
	}
	if err := json.Unmarshal(params, &args); err != nil {
		return nil, err
	}
	return t.store.EditMemory(ctx, args.MemoryID, memory.EditMemoryPatch{
		Summary: args.Summary,
		Details: args.Details,
		Tags:    args.Tags,
		Valence: args.Valence,
		Project: args.Project,
		Pinned:  (*bool)(args.Pinned),
		Open:    (*bool)(args.Open),
		Due:     args.Due,
		Outcome: args.Outcome,
		Author:  args.Author,
	})
}

// ============================================================
// forget
// ============================================================

type ForgetTool struct {
	store *memory.Store
}

func NewForgetTool(s *memory.Store) *ForgetTool { return &ForgetTool{store: s} }

func (t *ForgetTool) Definition() mcp.ToolDefinition {
	return mcp.ToolDefinition{
		Name:        "forget",
		Description: "Hide a memory from reads, search and orientation. Its history is retained.",
		// Reversible graph-curation op (soft delete) — write scope, like remember/edit.
		RequiredScopes: []string{"write"},
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"memory_id": map[string]any{"type": "string", "description": "Full record id like memory:`20260521T...`"},
			},
			"required": []string{"memory_id"},
		},
	}
}

func (t *ForgetTool) Call(ctx context.Context, params json.RawMessage) (any, error) {
	var args struct {
		MemoryID string `json:"memory_id"`
	}
	if err := json.Unmarshal(params, &args); err != nil {
		return nil, err
	}
	if err := t.store.Forget(ctx, args.MemoryID); err != nil {
		return nil, err
	}
	return map[string]any{"status": "ok"}, nil
}

// ============================================================
// merge_entity
// ============================================================

type MergeEntityTool struct {
	store *memory.Store
}

func NewMergeEntityTool(s *memory.Store) *MergeEntityTool { return &MergeEntityTool{store: s} }

func (t *MergeEntityTool) Definition() mcp.ToolDefinition {
	return mcp.ToolDefinition{
		Name:        "merge_entity",
		Description: "Merge one duplicate entity into another. Re-points every edge + mention from `source` onto `target` (reusing dedup + exclusive-predicate consolidation), folds source's name/aliases/hand_notes into target, sums mention_count, and soft-retires source via merged_into (archived, reversible — not deleted). Use when the graph has a duplicate or a version-suffixed variant that should be a single node (e.g. 'Kimi K2.6' into 'Kimi'). Same-type by default; when the SAME thing was recorded under two different types (e.g. tool:fsevents vs concept:fsevents — the most common real dupe), set allow_cross_type:true and pass BOTH refs as full record ids. Reversible graph-curation op.",
		// Reversible (source archived via merged_into, not deleted) — write scope.
		RequiredScopes: []string{"write"},
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"source":           map[string]any{"type": "string", "description": "Entity to retire — full record id (e.g. 'tool:kimi_k2_6') or bare name (then set `type`)."},
				"target":           map[string]any{"type": "string", "description": "Surviving entity — full record id (e.g. 'tool:kimi') or bare name."},
				"type":             map[string]any{"type": "string", "description": "Entity type (person|project|tool|organization|place|preference|concept), required when source/target are bare names."},
				"author":           map[string]any{"type": "string", "description": "<human-handle> | claude | <named-agent>"},
				"allow_cross_type": map[string]any{"type": "boolean", "description": "Permit merging across entity types — only when source and target are genuinely the SAME thing recorded under two types. Both refs must be full record ids. Default false."},
			},
			"required": []string{"source", "target", "author"},
		},
	}
}

func (t *MergeEntityTool) Call(ctx context.Context, params json.RawMessage) (any, error) {
	var a struct {
		Source         string   `json:"source"`
		Target         string   `json:"target"`
		Type           string   `json:"type"`
		Author         string   `json:"author"`
		AllowCrossType flexBool `json:"allow_cross_type"`
	}
	if err := json.Unmarshal(params, &a); err != nil {
		return nil, fmt.Errorf("%w: invalid merge_entity params: %s", mcp.ErrUserFacing, err)
	}
	if a.Author == "" {
		a.Author = "claude"
	}
	res, err := t.store.MergeEntity(ctx, a.Source, a.Target, memory.EntityType(a.Type), a.Author, bool(a.AllowCrossType))
	return res, asUserFacing(err)
}

// ============================================================
// Bulk registration
// ============================================================

// RegisterMemoryTools wires all memory MCP tools into the registry. Call this from main.go
// after the existing tool registrations. Safe no-op if store is nil — but the
// caller is responsible for not constructing a nil store in production.
func RegisterMemoryTools(registry *mcp.Registry, store *memory.Store) {
	registry.Register(NewRememberTool(store))
	registry.Register(NewRecallTool(store))
	registry.Register(NewOrientTool(store))
	registry.Register(NewListMemoriesTool(store))
	registry.Register(NewEditMemoryTool(store))
	registry.Register(NewGetMemoryTool(store))
	registry.Register(NewForgetTool(store))
	if store.Freeform() {
		return
	}
	registry.Register(NewAddEdgeTool(store))
	registry.Register(NewCloseEdgeTool(store))
	registry.Register(NewListEntitiesTool(store))
	registry.Register(NewGetEntityTool(store))
	registry.Register(NewFindEntityTool(store))
	registry.Register(NewPromoteTool(store))
	registry.Register(NewDemoteTool(store))
	registry.Register(NewMergeEntityTool(store))
}
