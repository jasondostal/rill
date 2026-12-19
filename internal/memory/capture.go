package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jasondostal/rill/internal/auth"
)

// NewFreeform opts a server into the capture experiment.
func NewFreeform(db *Client, embedder Embedder) *Store {
	return &Store{db: db, embedder: embedder, freeform: true}
}

func (s *Store) Freeform() bool { return s != nil && s.freeform }

// Source is transport context, outside the agent's remember arguments.
// Only Channel is server assigned. Model, Harness and Project are optional
// client reports. The authenticated caller is recorded separately.
type Source struct {
	Channel, Model, Harness, Project string
}

type sourceKey struct{}

func WithSource(ctx context.Context, src Source) context.Context {
	return context.WithValue(ctx, sourceKey{}, src)
}

// DecodeCapture enforces the one-field contract on both transports.
func DecodeCapture(raw json.RawMessage) (string, error) {
	var fields map[string]json.RawMessage
	var text string
	if json.Unmarshal(raw, &fields) != nil || len(fields) != 1 || json.Unmarshal(fields["memory"], &text) != nil || strings.TrimSpace(text) == "" {
		return "", errs("expected only a non-blank memory string")
	}
	return text, nil
}

// NoteEdit is the deliberate user action surface shared by REST and MCP.
// Keep state changes out of the capture contract.
type NoteEdit struct {
	Memory  *string `json:"memory,omitempty"`
	Project *string `json:"project,omitempty"`
	Pinned  *bool   `json:"pinned,omitempty"`
	Open    *bool   `json:"open,omitempty"`
	Due     *string `json:"due,omitempty"`
	Outcome *string `json:"outcome,omitempty"`
}

func (e NoteEdit) Patch() EditMemoryPatch {
	return EditMemoryPatch{Memory: e.Memory, Project: e.Project, Pinned: e.Pinned, Open: e.Open, Due: e.Due, Outcome: e.Outcome}
}

type CaptureResult struct {
	MemoryID string `json:"memory_id"`
}

func optionalString(value string) string {
	if value == "" {
		return "NONE"
	}
	return EscapeStr(value)
}

// Capture commits the original and its search projection together. A note
// is unclassified. In particular it is never repaired into a fact, split at
// a summary boundary, or given a guessed event date.
func (s *Store) Capture(ctx context.Context, text string) (*CaptureResult, error) {
	if !s.Freeform() {
		return nil, errs("free-form capture is disabled")
	}
	if strings.TrimSpace(text) == "" {
		return nil, errs("memory cannot be blank")
	}
	src, _ := ctx.Value(sourceKey{}).(Source)
	if s.filter.Excludes(src.Project, src.Model, src.Channel, text) {
		return nil, errs("outside the scope of this server")
	}
	vector := "NONE"
	if v := s.embedForWrite(ctx, text); v != nil {
		if b, err := json.Marshal(v); err == nil {
			vector = string(b)
		}
	}
	ts := now()
	id := newMemoryID(ts)
	eventID, event := eventInsert(ctx, id, "capture", ts, text, "")
	stmt := fmt.Sprintf(`CREATE %s SET origin = %s, body = %s, kind = 'note',
        author = %s, project = %s, embedding = %s, created_at = %s, updated_at = %s;`,
		id, eventID, EscapeStr(text), EscapeStr(src.Model), optionalString(src.Project), vector, EscapeDatetime(ts), EscapeDatetime(ts))
	if err := s.commitEvent(ctx, event, stmt); err != nil {
		return nil, err
	}
	s.local.prepareText(text)
	return &CaptureResult{MemoryID: id}, nil
}

func eventInsert(ctx context.Context, id, action string, ts time.Time, body, patch string) (string, string) {
	src, _ := ctx.Value(sourceKey{}).(Source)
	caller, sender := "", ""
	who := auth.IdentityFromContext(ctx)
	if who.Name != "" {
		caller = who.Type + "/" + who.Name
	}
	if who.Type == "bearer" && strings.HasPrefix(who.TokenID, "auth_token:") {
		sender = who.TokenID
	}
	eventID := "memory_event:" + strings.TrimPrefix(newMemoryID(ts), "memory:")
	return eventID, fmt.Sprintf(`CREATE %s SET memory_id = %s, action = %s, recorded_at = %s,
        body = %s, patch = %s, channel = %s, caller = %s, sender = %s, model = %s, harness = %s, project = %s;`,
		eventID, id, EscapeStr(action), EscapeDatetime(ts), optionalString(body), optionalString(patch),
		optionalString(src.Channel), optionalString(caller), optionalString(sender), optionalString(src.Model), optionalString(src.Harness), optionalString(src.Project))
}

func (s *Store) commitEvent(ctx context.Context, event, projection string) error {
	// Trial orientation reads the live projection and never caches note text.
	_, err := s.db.SQL(ctx, "BEGIN TRANSACTION;\n"+event+"\n"+projection+"\nCOMMIT TRANSACTION;", true)
	if err != nil {
		return fmt.Errorf("memory event: %w", err)
	}
	s.wakeDreams()
	return nil
}
