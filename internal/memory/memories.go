package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	rilllog "github.com/jasondostal/rill/internal/log"
)

// ListMemoriesQuery is the input to ListMemories().
type ListMemoriesQuery struct {
	Kind    Kind      `json:"kind,omitempty"`    // optional filter
	Project string    `json:"project,omitempty"` // optional filter
	Author  string    `json:"author,omitempty"`  // optional filter
	Limit   int       `json:"limit,omitempty"`   // default 50
	Before  time.Time `json:"before,omitempty"`  // cursor — return memories created strictly before this
	Open    *bool     `json:"open,omitempty"`    // nil = no filter; true = only open loops; false = only non-open
}

// MemoryRow is the projection used in the time-ordered browse list.
type MemoryRow struct {
	ID         string     `json:"id"`
	Memory     string     `json:"memory,omitempty"`
	Summary    string     `json:"summary,omitempty"`
	Details    string     `json:"details,omitempty"`
	Kind       string     `json:"kind"`
	Tags       []string   `json:"tags,omitempty"`
	Author     string     `json:"author,omitempty"`
	Project    string     `json:"project,omitempty"`
	Valence    string     `json:"valence,omitempty"`
	Pinned     bool       `json:"pinned"`
	Open       bool       `json:"open"` // ★ open loop; NONE on unmigrated rows unmarshals to false
	OpenedAt   *time.Time `json:"opened_at,omitempty"`
	DueAt      *time.Time `json:"due_at,omitempty"`    // tickler date on an open loop
	ClosedAt   *time.Time `json:"closed_at,omitempty"` // when the loop was closed
	Outcome    string     `json:"outcome,omitempty"`   // how it ended
	IsActive   bool       `json:"is_active"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	ValidFrom  *time.Time `json:"valid_from,omitempty"`
	ValidUntil *time.Time `json:"valid_until,omitempty"`
	Source     string     `json:"source,omitempty"`
	Origin     string     `json:"origin,omitempty"`
}

// MemoryDetail is the full payload for the memory detail page.
type MemoryDetail struct {
	MemoryRow
	Original          string      `json:"original,omitempty"`
	MentionedEntities []EntityRef `json:"mentioned_entities"`
}

// ListMemories returns memories matching the query, ordered by created_at
// DESC (newest first). Inactive (soft-deleted) memories are excluded by default.
func (s *Store) ListMemories(ctx context.Context, q ListMemoriesQuery) ([]MemoryRow, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = 50
	}

	filters := []string{"is_active = true" + s.filter.Memory("")}
	if q.Kind != "" {
		filters = append(filters, fmt.Sprintf("kind = %s", EscapeStr(string(q.Kind))))
	}
	if q.Project != "" {
		filters = append(filters, fmt.Sprintf("project = %s", EscapeStr(q.Project)))
	}
	if q.Author != "" {
		filters = append(filters, fmt.Sprintf("author = %s", EscapeStr(q.Author)))
	}
	if !q.Before.IsZero() {
		filters = append(filters, fmt.Sprintf("created_at < %s", EscapeDatetime(q.Before)))
	}
	if q.Open != nil {
		// Unmigrated rows carry open = NONE, so "not open" is != true, not = false.
		if *q.Open {
			filters = append(filters, "open = true")
		} else {
			filters = append(filters, "open != true")
		}
	}

	stmt := fmt.Sprintf(`SELECT
		id, body AS memory, summary, details, kind, tags, author, project, valence,
		pinned, open, opened_at, due_at, closed_at, outcome, is_active, created_at, updated_at,
        valid_from, valid_until, origin, origin.channel AS source
		FROM memory
		WHERE %s
		ORDER BY created_at DESC
		LIMIT %d;`,
		strings.Join(filters, " AND "), limit)
	res, err := s.db.SQL(ctx, stmt, true)
	if err != nil {
		return nil, err
	}
	if len(res) == 0 || len(res[0].Result) == 0 {
		return nil, nil
	}
	var rows []MemoryRow
	if err := json.Unmarshal(res[0].Result, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

// EditMemoryPatch is a partial update of a memory's mutable fields.
// Only non-nil fields are applied. Free-form edits take attribution from context.
type EditMemoryPatch struct {
	Memory  *string  `json:"memory,omitempty"`
	Summary *string  `json:"summary,omitempty"`
	Details *string  `json:"details,omitempty"`
	Tags    []string `json:"tags,omitempty"`    // nil = leave; empty slice = clear
	Valence *string  `json:"valence,omitempty"` // optional; "" clears
	Project *string  `json:"project,omitempty"` // optional; "" clears
	Pinned  *bool    `json:"pinned,omitempty"`  // ★ toggle; nil = leave
	Open    *bool    `json:"open,omitempty"`    // ★ toggle; nil = leave. false closes the loop (opened_at retained)
	Due     *string  `json:"due,omitempty"`     // YYYY-MM-DD or RFC3339; "" clears. Setting a date (re)opens the loop — that is a snooze.
	Outcome *string  `json:"outcome,omitempty"` // how the loop ended; setting it closes the loop. "" clears.
	Author  string   `json:"author,omitempty"`
}

// EditMemory appends an edit event for free-form notes and updates the current
// projection. For structured memories, if Summary changes,
// the embedding is recomputed (so vector recall stays accurate). The memory's
// updated_at is bumped. Affected entities' derived_cards are re-rendered
// (because the projected content may have changed). Orient cache is invalidated.
//
// Immutable (deliberately): id, kind, author, created_at, valid_from. Use
// Forget + Remember if you need to change those.
func (s *Store) EditMemory(ctx context.Context, memID string, patch EditMemoryPatch) (*MemoryDetail, error) {
	if !strings.HasPrefix(memID, "memory:") {
		return nil, errs("memory id must start with 'memory:' (got %q)", memID)
	}
	memID = normalizeMemoryID(memID)
	if err := safeRecordID(memID); err != nil {
		return nil, err
	}
	if !s.Freeform() && patch.Author == "" {
		return nil, errs("author is required for an EditMemory call")
	}

	if s.filter.Excludes(patch.Tags...) || s.filter.Excludes(patch.Author) {
		return nil, errs("outside the scope of this server")
	}
	for _, field := range []*string{patch.Project, patch.Memory, patch.Summary, patch.Details, patch.Outcome} {
		if field != nil && s.filter.Excludes(*field) {
			return nil, errs("outside the scope of this server")
		}
	}
	before, err := s.GetMemory(ctx, memID)
	if err != nil {
		return nil, err
	}
	if before == nil {
		return nil, errs("memory %s not found", memID)
	}

	// Soft summary budget (same contract as Remember): if an edited summary runs
	// over, trim it to a clean boundary and spill the remainder into details
	// rather than storing a bloated, poorly-embedding summary. The spill target
	// is the explicitly-patched details if present, else the memory's existing
	// details. summaryPatch/detailsPatch carry the effective values.
	summaryPatch, detailsPatch := patch.Summary, patch.Details
	if before.Origin != "" && (summaryPatch != nil || detailsPatch != nil || patch.Tags != nil || patch.Valence != nil || patch.Author != "") {
		return nil, errs("a note accepts memory, project, pinned, open, due or outcome")
	}
	if patch.Memory != nil && (before.Origin == "" || strings.TrimSpace(*patch.Memory) == "") {
		return nil, errs("a replacement memory must be non-blank and target a note")
	}
	if summaryPatch != nil && utf8.RuneCountInString(*summaryPatch) > summaryTarget {
		base := before.Details
		if detailsPatch != nil {
			base = *detailsPatch
		}
		head, merged, _ := normalizeSummary(*summaryPatch, base)
		summaryPatch, detailsPatch = &head, &merged
		rilllog.Logger().Info("edit: summary over soft budget, trimmed + spilled into details", "memory", memID)
	}

	var sets []string
	if patch.Memory != nil {
		sets = append(sets, "body = "+EscapeStr(*patch.Memory))
	}
	if summaryPatch != nil {
		sets = append(sets, fmt.Sprintf("summary = %s", EscapeStr(*summaryPatch)))
	}
	if detailsPatch != nil {
		if *detailsPatch == "" {
			sets = append(sets, "details = NONE")
		} else {
			sets = append(sets, fmt.Sprintf("details = %s", EscapeStr(*detailsPatch)))
		}
	}
	if patch.Tags != nil {
		tagsJSON, _ := json.Marshal(patch.Tags)
		sets = append(sets, fmt.Sprintf("tags = %s", string(tagsJSON)))
	}
	if patch.Valence != nil {
		if *patch.Valence == "" {
			sets = append(sets, "valence = NONE")
		} else {
			sets = append(sets, fmt.Sprintf("valence = %s", EscapeStr(*patch.Valence)))
		}
	}
	if patch.Project != nil {
		if *patch.Project == "" {
			sets = append(sets, "project = NONE")
		} else {
			sets = append(sets, fmt.Sprintf("project = %s", EscapeStr(*patch.Project)))
		}
	}
	if patch.Pinned != nil {
		sets = append(sets, fmt.Sprintf("pinned = %t", *patch.Pinned))
	}
	// Loop state. A due date (re)opens the loop — that is what a snooze is —
	// and an outcome closes it, unless the caller says otherwise explicitly.
	openPatch := patch.Open
	if patch.Due != nil {
		due, derr := ParseFlexDate(*patch.Due)
		if derr != nil {
			return nil, errs("due: %s", derr)
		}
		if due.IsZero() {
			sets = append(sets, "due_at = NONE")
		} else {
			sets = append(sets, fmt.Sprintf("due_at = %s", EscapeDatetime(due.Time)))
			if openPatch == nil {
				yes := true
				openPatch = &yes
			}
		}
	}
	if patch.Outcome != nil {
		if *patch.Outcome == "" {
			sets = append(sets, "outcome = NONE")
		} else {
			sets = append(sets, fmt.Sprintf("outcome = %s", EscapeStr(strings.TrimSpace(*patch.Outcome))))
			if openPatch == nil {
				no := false
				openPatch = &no
			}
		}
	}
	if openPatch != nil {
		sets = append(sets, fmt.Sprintf("open = %t", *openPatch))
		if *openPatch {
			// Stamp opened_at the first time a loop opens; a re-affirmed open
			// leaves the original date alone. Reopening clears the close stamp.
			if before.OpenedAt == nil {
				sets = append(sets, fmt.Sprintf("opened_at = %s", EscapeDatetime(now())))
			}
			sets = append(sets, "closed_at = NONE")
		} else if before.Open {
			sets = append(sets, fmt.Sprintf("closed_at = %s", EscapeDatetime(now())))
		}
	}

	// A pin toggle touches neither the projected content nor orient, so a
	// pinned-only edit can skip the derived-card recompute + orient invalidation.
	// An open-loop toggle DOES need orient invalidated (it renders in the "Open
	// loops" section) even though it doesn't touch entity cards, so it's tracked
	// separately from contentChanged rather than folded in.
	contentChanged := summaryPatch != nil || detailsPatch != nil ||
		patch.Tags != nil || patch.Valence != nil || patch.Project != nil
	orientAffecting := contentChanged || openPatch != nil || patch.Due != nil || patch.Outcome != nil

	embedText := summaryPatch
	if patch.Memory != nil {
		embedText = patch.Memory
	}
	if embedText != nil {
		if emb := s.embedForWrite(ctx, *embedText); emb != nil {
			b, _ := json.Marshal(emb)
			sets = append(sets, fmt.Sprintf("embedding = %s", string(b)))
		} else if before.Origin != "" {
			sets = append(sets, "embedding = NONE")
		}
	}

	if len(sets) == 0 {
		return before, nil
	}

	ts := now()
	sets = append(sets, fmt.Sprintf("updated_at = %s", EscapeDatetime(ts)))
	stmt := fmt.Sprintf(`UPDATE %s SET %s;`, memID, strings.Join(sets, ", "))
	if before.Origin != "" {
		// Keep the submitted changes, including explicit clears, for replay.
		data, err := json.Marshal(patch)
		if err != nil {
			return nil, err
		}
		_, event := eventInsert(ctx, memID, "edit", ts, "", string(data))
		if err := s.commitEvent(ctx, event, stmt); err != nil {
			return nil, err
		}
		if patch.Memory != nil {
			s.local.prepareText(*patch.Memory)
		}
		return s.GetMemory(ctx, memID)
	}
	if _, err := s.db.SQL(ctx, stmt, true); err != nil {
		return nil, fmt.Errorf("update memory: %w", err)
	}

	s.wakeDreams()
	if contentChanged {
		for _, e := range before.MentionedEntities {
			_ = s.recomputeDerivedCard(ctx, e.ID)
		}
	}

	if orientAffecting {
		_ = s.markOrientStale(ctx, "global")
		if before.Project != "" {
			_ = s.markOrientStale(ctx, "project:"+before.Project)
		}
		if patch.Project != nil && *patch.Project != "" {
			_ = s.markOrientStale(ctx, "project:"+*patch.Project)
		}
	}

	return s.GetMemory(ctx, memID)
}

// normalizeMemoryID ensures the id suffix is backtick-wrapped so SurrealQL
// can parse it. Memory ids look like `memory:`20260523T033406.061014636Z“
// where the suffix starts with a digit and contains dots — SurrealDB
// requires backticks around such identifiers. URLs strip the backticks for
// cleanliness; this is where we put them back.
func normalizeMemoryID(memID string) string {
	const prefix = "memory:"
	if !strings.HasPrefix(memID, prefix) {
		return memID
	}
	suffix := memID[len(prefix):]
	if suffix == "" {
		return memID
	}
	// Already wrapped — leave alone.
	if strings.HasPrefix(suffix, "`") && strings.HasSuffix(suffix, "`") {
		return memID
	}
	// Bare suffix that starts with a letter and is all letters/digits/underscores
	// is a valid identifier and needs no wrapping. Anything else gets wrapped.
	needsWrap := false
	if !isIdentStart(suffix[0]) {
		needsWrap = true
	} else {
		for i := 1; i < len(suffix); i++ {
			if !isIdentChar(suffix[i]) {
				needsWrap = true
				break
			}
		}
	}
	if !needsWrap {
		return memID
	}
	return prefix + "`" + suffix + "`"
}

func isIdentStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_'
}

func isIdentChar(b byte) bool {
	return isIdentStart(b) || (b >= '0' && b <= '9')
}

// GetMemory returns the full memory row plus the entities mentioned by it.
func (s *Store) GetMemory(ctx context.Context, memID string) (*MemoryDetail, error) {
	if !strings.HasPrefix(memID, "memory:") {
		return nil, errs("memory id must start with 'memory:' (got %q)", memID)
	}
	memID = normalizeMemoryID(memID)
	if err := safeRecordID(memID); err != nil {
		return nil, err
	}

	// Memory row.
	stmt := fmt.Sprintf(`SELECT
		id, body AS memory, summary, details, kind, tags, author, project, valence,
		pinned, open, opened_at, due_at, closed_at, outcome, is_active, created_at, updated_at,
        valid_from, valid_until, origin, origin.channel AS source, origin.body AS original
		FROM %s WHERE is_active = true%s;`, memID, s.filter.Memory(""))
	res, err := s.db.SQL(ctx, stmt, true)
	if err != nil {
		return nil, err
	}
	if len(res) == 0 || len(res[0].Result) == 0 {
		return nil, nil
	}
	var rows []MemoryDetail
	if err := json.Unmarshal(res[0].Result, &rows); err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}

	detail := &rows[0]
	if detail.Origin != "" {
		return detail, nil
	}

	// Mentioned entities via the mentions edge.
	entStmt := fmt.Sprintf(`SELECT
		out.id AS id,
		out.name AS name,
		meta::tb(out) AS type
		FROM mentions WHERE in = %s%s;`, memID, s.filter.Entity("out."))
	entRes, err := s.db.SQL(ctx, entStmt, true)
	if err != nil {
		return nil, err
	}
	if len(entRes) > 0 && len(entRes[0].Result) > 0 {
		var ents []EntityRef
		if err := json.Unmarshal(entRes[0].Result, &ents); err != nil {
			return nil, err
		}
		detail.MentionedEntities = ents
	}

	return detail, nil
}
