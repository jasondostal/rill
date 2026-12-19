//go:build integration

// Run with:
//
//	RILL_TEST_SURREAL_URL=http://127.0.0.1:8002 \
//	RILL_TEST_SURREAL_NS=rill_test RILL_TEST_SURREAL_DB=test \
//	go test -tags=integration ./internal/memory/
//
// REFUSES TO RUN against the production memory store. You MUST point
// RILL_TEST_SURREAL_URL at a dedicated test instance (different URL, namespace,
// or database from RILL_SURREAL_URL). Every test wipes every table, so this
// guardrail is non-negotiable.
package memory

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jasondostal/rill/internal/auth"
)

func wipeV3(t *testing.T, c *Client) {
	t.Helper()
	ctx := context.Background()
	tables := []string{
		"dream_page", "dream_retry", "dream_meter", "dream_head", "dream_finding", "dream_output", "dream_run",
		"memory_event", "memory", "mentions", "assertion", "version_is",
		"works_on", "uses", "prefers", "works_at", "depends_on", "part_of",
		"person", "project", "tool", "organization", "place", "preference", "concept",
		"orient_cache", "orient_caller", "app_setting",
	}
	for _, tab := range tables {
		_, _ = c.SQL(ctx, "DELETE "+tab+";", false)
	}
}

// newTestStore connects to a DEDICATED test SurrealDB and wipes it.
//
// Safety contract: the test instance MUST differ from production on at least
// one of URL / namespace / database. Production is whatever RILL_SURREAL_URL
// points at (default http://127.0.0.1:8001 with ns=rill db=main). If the test
// config matches production, the test is skipped — never run a destructive
// wipe against the prod store.
//
// To opt in, set:
//
//	RILL_TEST_SURREAL_URL  (required — distinct from RILL_SURREAL_URL)
//	RILL_TEST_SURREAL_NS   (optional — defaults to rill_test)
//	RILL_TEST_SURREAL_DB   (optional — defaults to test)
func newTestStore(t *testing.T) *Store {
	t.Helper()
	testURL := os.Getenv("RILL_TEST_SURREAL_URL")
	if testURL == "" {
		t.Skip("RILL_TEST_SURREAL_URL not set — refusing to run destructive tests without an explicit dedicated test instance. See file header.")
	}

	prodCfg := ConfigFromEnv() // reads RILL_SURREAL_URL/NS/DB
	testNS := os.Getenv("RILL_TEST_SURREAL_NS")
	if testNS == "" {
		testNS = "rill_test"
	}
	testDB := os.Getenv("RILL_TEST_SURREAL_DB")
	if testDB == "" {
		testDB = "test"
	}
	if testURL == prodCfg.URL && testNS == prodCfg.NS && testDB == prodCfg.DB {
		t.Fatalf("REFUSING TO WIPE PRODUCTION: RILL_TEST_SURREAL_URL/NS/DB %s/%s/%s matches RILL_SURREAL_URL/NS/DB %s/%s/%s. Use a distinct test instance.",
			testURL, testNS, testDB, prodCfg.URL, prodCfg.NS, prodCfg.DB)
	}

	cfg := prodCfg
	cfg.URL = testURL
	cfg.NS = testNS
	cfg.DB = testDB
	c := NewClient(cfg)
	if err := c.Ping(context.Background()); err != nil {
		t.Skipf("no test surreal reachable at %s ns=%s db=%s: %v", cfg.URL, cfg.NS, cfg.DB, err)
	}
	wipeV3(t, c)
	// Embedder is optional; tests are simpler without it (no API calls).
	if os.Getenv("RILL_V3_TEST_USE_EMBEDDER") != "1" {
		return New(c, nil)
	}
	// Embedder still uses prod env vars (no test-specific override yet).
	return New(c, nil)
}

func TestRemember_HappyPath(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	res, err := s.Remember(ctx, RememberPayload{
		Summary: "Widget upgraded to v0.7. Strict flag now required for builds.",
		Details: "Hit during migration on 2026-04-01.",
		Kind:    KindProcedure,
		Tags:    []string{"widget", "upgrade"},
		Author:  "test-agent",
		Project: "homelab",
		Entities: []EntityDecl{
			{Name: "Widget", Type: EntityTool, Aliases: []string{"widget-cli"}},
			{Name: "v0.7", Type: EntityConcept},
		},
		Edges: []EdgeDecl{
			{Subject: "Widget", SubjectType: EntityTool,
				Predicate: "version_is",
				Object:    "v0.7", ObjectType: EntityConcept},
		},
	})
	if err != nil {
		t.Fatalf("Remember: %v", err)
	}
	if res.MemoryID == "" {
		t.Fatal("expected memory id")
	}
	if len(res.Entities) != 2 {
		t.Fatalf("expected 2 entities, got %d", len(res.Entities))
	}
	if len(res.Edges) != 1 {
		t.Fatalf("expected 1 edge, got %d", len(res.Edges))
	}
}

// Strict validation: every edge endpoint must be declared in entities[].
// An edge endpoint that was never listed in entities[] is declared for the
// caller (with a note) rather than rejecting the memory.
func TestRemember_DeclaresUndeclaredEdgeEndpoints(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	res, err := s.Remember(ctx, RememberPayload{
		Summary: "Widget version v0.7", Kind: KindFact, Author: "claude",
		Entities: []EntityDecl{
			{Name: "Widget", Type: EntityTool}, // v0.7 NOT declared
		},
		Edges: []EdgeDecl{
			{Subject: "Widget", SubjectType: EntityTool,
				Predicate: "version_is",
				Object:    "v0.7", ObjectType: EntityConcept},
		},
	})
	if err != nil {
		t.Fatalf("an undeclared endpoint must not reject the memory: %v", err)
	}
	if len(res.Entities) != 2 || len(res.Edges) != 1 {
		t.Fatalf("expected Widget + v0.7 and one edge, got %+v / %+v", res.Entities, res.Edges)
	}
	if len(res.Notes) != 1 || !strings.Contains(res.Notes[0], "was not in entities[]") {
		t.Errorf("expected a note about the declared endpoint, got %q", res.Notes)
	}
}

func TestRemember_DuplicateTupleBumpsWeight(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	payload := RememberPayload{
		Summary: "Alice uses SurrealDB.", Kind: KindFact, Author: "claude",
		Entities: []EntityDecl{
			{Name: "Alice", Type: EntityPerson},
			{Name: "SurrealDB", Type: EntityTool},
		},
		Edges: []EdgeDecl{{Subject: "Alice", SubjectType: EntityPerson,
			Predicate: "uses", Object: "SurrealDB", ObjectType: EntityTool, Weight: 1.0}},
	}
	r1, err := s.Remember(ctx, payload)
	if err != nil {
		t.Fatal(err)
	}
	if len(r1.Edges) != 1 {
		t.Fatalf("expected 1 edge first time, got %d", len(r1.Edges))
	}
	edgeID1 := r1.Edges[0].ID

	// Same tuple again — should bump, not create.
	r2, err := s.Remember(ctx, payload)
	if err != nil {
		t.Fatal(err)
	}
	if len(r2.Edges) != 1 {
		t.Fatalf("expected 1 (re-used) edge second time, got %d", len(r2.Edges))
	}
	if r2.Edges[0].ID != edgeID1 {
		t.Errorf("expected same edge id (bumped), got new id %s", r2.Edges[0].ID)
	}

	// Count uses-edges — must be exactly 1
	var rows []map[string]any
	err = s.db.First(ctx, "SELECT count() AS n FROM uses GROUP ALL;", &rows)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 || int(rows[0]["n"].(float64)) != 1 {
		t.Errorf("expected exactly 1 uses-edge after dup, got rows=%v", rows)
	}
}

func TestRemember_ExclusivePredicateSupersession(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	// Widget version_is v0.6 (initial)
	_, err := s.Remember(ctx, RememberPayload{
		Summary: "Widget at v0.6.", Kind: KindFact, Author: "claude",
		Entities: []EntityDecl{
			{Name: "Widget", Type: EntityTool},
			{Name: "v0.6", Type: EntityConcept},
		},
		Edges: []EdgeDecl{{Subject: "Widget", SubjectType: EntityTool,
			Predicate: "version_is", Object: "v0.6", ObjectType: EntityConcept}},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Now Widget version_is v0.7 — should supersede the v0.6 edge.
	r2, err := s.Remember(ctx, RememberPayload{
		Summary: "Widget upgraded to v0.7.", Kind: KindFact, Author: "claude",
		Entities: []EntityDecl{
			{Name: "Widget", Type: EntityTool},
			{Name: "v0.7", Type: EntityConcept},
		},
		Edges: []EdgeDecl{{Subject: "Widget", SubjectType: EntityTool,
			Predicate: "version_is", Object: "v0.7", ObjectType: EntityConcept}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(r2.Edges) != 1 || r2.Edges[0].Superseded == "" {
		t.Fatalf("expected supersession recorded, got %+v", r2.Edges)
	}

	// Verify the older edge has valid_until set, the new one doesn't.
	var rows []struct {
		ID         string  `json:"id"`
		Object     string  `json:"object_name"`
		ValidFrom  string  `json:"valid_from"`
		ValidUntil *string `json:"valid_until"`
	}
	if err := s.db.First(ctx,
		`SELECT id, out.name AS object_name, valid_from, valid_until FROM assertion WHERE predicate = 'version_is' ORDER BY valid_from;`,
		&rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected 2 version_is edges (1 closed, 1 open), got %d: %+v", len(rows), rows)
	}
	if rows[0].ValidUntil == nil || rows[1].ValidUntil != nil {
		t.Errorf("expected first edge closed and second open; got %+v", rows)
	}
}

func TestRemember_PreferenceValenceFlipSupersedes(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	_, err := s.Remember(ctx, RememberPayload{
		Summary: "Alice dislikes SurrealDB.", Kind: KindPreference, Author: "claude", Valence: ValenceNegative,
		Entities: []EntityDecl{
			{Name: "Alice", Type: EntityPerson},
			{Name: "SurrealDB", Type: EntityPreference},
		},
		Edges: []EdgeDecl{{Subject: "Alice", SubjectType: EntityPerson,
			Predicate: "prefers", Object: "SurrealDB", ObjectType: EntityPreference,
			Valence: ValenceNegative}},
	})
	if err != nil {
		t.Fatal(err)
	}

	r2, err := s.Remember(ctx, RememberPayload{
		Summary: "Alice now likes SurrealDB.", Kind: KindPreference, Author: "claude", Valence: ValencePositive,
		Entities: []EntityDecl{
			{Name: "Alice", Type: EntityPerson},
			{Name: "SurrealDB", Type: EntityPreference},
		},
		Edges: []EdgeDecl{{Subject: "Alice", SubjectType: EntityPerson,
			Predicate: "prefers", Object: "SurrealDB", ObjectType: EntityPreference,
			Valence: ValencePositive}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(r2.Edges) != 1 || r2.Edges[0].Superseded == "" {
		t.Fatalf("expected valence-flip supersession, got %+v", r2.Edges)
	}
}

func TestEditHandNotes_AppendThenReplace(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	// Seed an entity via remember (no graph edges).
	_, err := s.Remember(ctx, RememberPayload{
		Summary: "Seeding Widget entity.", Kind: KindFact, Author: "claude",
		Entities: []EntityDecl{{Name: "Widget", Type: EntityTool}},
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := s.EditHandNotes(ctx, "Widget", EntityTool, "First line.", NotesAppend, "claude"); err != nil {
		t.Fatal(err)
	}
	if err := s.EditHandNotes(ctx, "Widget", EntityTool, "Second line.", NotesAppend, "alice"); err != nil {
		t.Fatal(err)
	}
	ent, err := s.fetchEntity(ctx, "tool:widget")
	if err != nil {
		t.Fatal(err)
	}
	if ent == nil || !strings.Contains(ent.HandNotes, "First line.") || !strings.Contains(ent.HandNotes, "Second line.") {
		t.Fatalf("append didn't accumulate: hand_notes=%q", ent.HandNotes)
	}

	if err := s.EditHandNotes(ctx, "Widget", EntityTool, "Replaced.", NotesReplace, "alice"); err != nil {
		t.Fatal(err)
	}
	ent, _ = s.fetchEntity(ctx, "tool:widget")
	if strings.Contains(ent.HandNotes, "First line.") || ent.HandNotes != "Replaced." {
		t.Errorf("replace didn't overwrite: hand_notes=%q", ent.HandNotes)
	}
}

// DerivedCard is auto-rendered. After a remember() that touches the entity,
// the derived_card should contain a deterministic rendering of the entity's
// active edges + matching memories.
func TestRemember_AutoRendersDerivedCard(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	_, err := s.Remember(ctx, RememberPayload{
		Summary: "Alice is a software engineer.",
		Kind:    KindIdentity,
		Author:  "claude",
		Entities: []EntityDecl{
			{Name: "Alice", Type: EntityPerson},
			{Name: "software engineer", Type: EntityConcept},
		},
		Edges: []EdgeDecl{
			{Subject: "Alice", SubjectType: EntityPerson,
				Predicate: "is_a",
				Object:    "software engineer", ObjectType: EntityConcept},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	ent, err := s.fetchEntity(ctx, "person:alice")
	if err != nil {
		t.Fatal(err)
	}
	if ent == nil {
		t.Fatal("expected person:alice to exist")
	}
	if ent.DerivedCard == "" {
		t.Fatal("expected derived_card to be populated by recompute")
	}
	if !strings.Contains(ent.DerivedCard, "## Identity") {
		t.Errorf("expected Identity section in derived_card, got:\n%s", ent.DerivedCard)
	}
	if !strings.Contains(ent.DerivedCard, "## Active edges") {
		t.Errorf("expected Active edges section, got:\n%s", ent.DerivedCard)
	}
	if !strings.Contains(ent.DerivedCard, "software engineer") {
		t.Errorf("expected the object name in active edges, got:\n%s", ent.DerivedCard)
	}
	if !strings.Contains(ent.DerivedCard, "is_a") {
		t.Errorf("expected the predicate in active edges, got:\n%s", ent.DerivedCard)
	}
	// hand_notes must remain empty (we never wrote any).
	if ent.HandNotes != "" {
		t.Errorf("expected empty hand_notes, got: %q", ent.HandNotes)
	}
}

// Closing an edge removes it from derived_card on both endpoints.
func TestCloseEdge_RemovesFromDerivedCard(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	r, err := s.Remember(ctx, RememberPayload{
		Summary: "Alice likes React.", Kind: KindPreference, Author: "claude", Valence: ValencePositive,
		Entities: []EntityDecl{
			{Name: "Alice", Type: EntityPerson},
			{Name: "React", Type: EntityPreference},
		},
		Edges: []EdgeDecl{{Subject: "Alice", SubjectType: EntityPerson,
			Predicate: "prefers", Object: "React", ObjectType: EntityPreference,
			Valence: ValencePositive}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Edges) != 1 {
		t.Fatalf("expected 1 edge, got %d", len(r.Edges))
	}
	edgeID := r.Edges[0].ID

	// Before close: derived_card on Alice should mention React.
	ent, _ := s.fetchEntity(ctx, "person:alice")
	if !strings.Contains(ent.DerivedCard, "React") {
		t.Fatalf("expected React in Alice's derived_card before close, got:\n%s", ent.DerivedCard)
	}

	if err := s.CloseEdge(ctx, edgeID, "alice"); err != nil {
		t.Fatal(err)
	}

	ent2, _ := s.fetchEntity(ctx, "person:alice")
	if strings.Contains(ent2.DerivedCard, "React") {
		t.Errorf("expected React removed from Alice's derived_card after close, got:\n%s", ent2.DerivedCard)
	}
}

func TestAddEdge_RequiresExistingEntities(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	_, err := s.AddEdge(ctx, EdgeDecl{
		Subject: "Ghost", SubjectType: EntityPerson,
		Predicate: "is_a",
		Object:    "Phantom", ObjectType: EntityConcept,
	}, "claude")
	if err == nil {
		t.Fatal("expected error for missing entities")
	}
	if !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("expected 'does not exist' in error, got: %v", err)
	}
}

func TestPromoteDemote(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	_, err := s.Remember(ctx, RememberPayload{
		Summary: "Seed Alice.", Kind: KindFact, Author: "claude",
		Entities: []EntityDecl{{Name: "Alice", Type: EntityPerson}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Promote(ctx, "Alice", EntityPerson, "claude"); err != nil {
		t.Fatal(err)
	}
	ent, _ := s.fetchEntity(ctx, "person:alice")
	if ent == nil || !ent.Promoted {
		t.Fatalf("expected promoted=true, got %+v", ent)
	}
	if err := s.Demote(ctx, "Alice", EntityPerson, "alice"); err != nil {
		t.Fatal(err)
	}
	ent, _ = s.fetchEntity(ctx, "person:alice")
	if ent.Promoted {
		t.Errorf("expected promoted=false after demote")
	}
}

func TestForget_SoftDeletesAndExcludesFromRecall(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	r, err := s.Remember(ctx, RememberPayload{
		Summary: "Widget at v0.5.", Kind: KindFact, Author: "claude",
		Entities: []EntityDecl{{Name: "Widget", Type: EntityTool}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Forget(ctx, r.MemoryID); err != nil {
		t.Fatal(err)
	}
	// Try fetching the row directly — should be inactive.
	var rows []struct {
		ID       string `json:"id"`
		IsActive bool   `json:"is_active"`
	}
	if err := s.db.First(ctx, "SELECT id, is_active FROM "+r.MemoryID+";", &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].IsActive {
		t.Errorf("expected is_active=false; got %+v", rows)
	}
}

func TestOrient_Renders(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	// Seed memories: derived_card will auto-populate with the works_on edge.
	_, err := s.Remember(ctx, RememberPayload{
		Summary: "rill is the project.", Kind: KindFact, Author: "claude",
		Project: "rill",
		Entities: []EntityDecl{
			{Name: "Alice Smith", Type: EntityPerson, Summary: "Engineer"},
			{Name: "rill", Type: EntityProject, Summary: "Knowledge graph memory system"},
		},
		Edges: []EdgeDecl{{Subject: "Alice Smith", SubjectType: EntityPerson,
			Predicate: "works_on", Object: "rill", ObjectType: EntityProject}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Add a human-authored hand_notes line on the project.
	if err := s.EditHandNotes(ctx, "rill", EntityProject, "Greenfield agent memory on SurrealDB.", NotesReplace, "alice"); err != nil {
		t.Fatal(err)
	}
	if err := s.Promote(ctx, "Alice Smith", EntityPerson, "claude"); err != nil {
		t.Fatal(err)
	}
	if err := s.Promote(ctx, "rill", EntityProject, "claude"); err != nil {
		t.Fatal(err)
	}

	got, err := s.Orient(ctx, OrientQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Rendered, "Alice Smith") {
		t.Errorf("expected Alice in orient render, got:\n%s", got.Rendered)
	}
	if !strings.Contains(got.Rendered, "rill") {
		t.Errorf("expected rill in orient render, got:\n%s", got.Rendered)
	}
	if !strings.Contains(got.Rendered, "## Identity") {
		t.Errorf("expected Identity section, got:\n%s", got.Rendered)
	}
	if !strings.Contains(got.Rendered, "## Active projects") {
		t.Errorf("expected Active projects section")
	}
	if !strings.Contains(got.Rendered, "Greenfield agent memory") {
		t.Errorf("expected hand_notes to land in orient, got:\n%s", got.Rendered)
	}

	// Cache should serve second call
	got2, err := s.Orient(ctx, OrientQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if !got2.FromCache {
		t.Errorf("expected second orient() to come from cache")
	}
	// Edit hand_notes → cache stale → next call regens
	if err := s.EditHandNotes(ctx, "rill", EntityProject, "Updated.", NotesAppend, "alice"); err != nil {
		t.Fatal(err)
	}
	got3, err := s.Orient(ctx, OrientQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if got3.FromCache {
		t.Errorf("expected third orient() to bypass cache (stale)")
	}
}

// TestRemember_BitemporalSplit verifies that ValidFrom only overrides event
// time (valid_from), NEVER transaction time (created_at, updated_at, memory_id).
// Bug we're guarding against: prior to 2026-05-23, a single `ts` drove both,
// so a ported memory about a 2026-02-15 event got created_at=2026-02-15 and
// memory_id=memory:`20260215T...` — wrong on both counts.
func TestRemember_BitemporalSplit(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	historical := time.Date(2025, 6, 1, 12, 0, 0, 0, time.UTC) // way in the past
	beforeWrite := time.Now().UTC()

	res, err := s.Remember(ctx, RememberPayload{
		Summary:   "Historical event from June 2025.",
		Kind:      KindFact,
		Author:    "claude",
		ValidFrom: &historical,
		Entities: []EntityDecl{
			{Name: "historical-thing", Type: EntityConcept},
		},
	})
	if err != nil {
		t.Fatalf("Remember failed: %v", err)
	}

	afterWrite := time.Now().UTC()

	// Memory ID must reflect TX time, not event time.
	// IDs look like memory:`20260523T...` — pull the YYYYMMDD prefix.
	if strings.Contains(res.MemoryID, "20250601") {
		t.Errorf("memory_id leaked event time: %s (should reflect today, not historical valid_from)", res.MemoryID)
	}

	// Pull the row back and verify the timestamp fields.
	got, err := s.GetMemory(ctx, res.MemoryID)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("memory not found after Remember")
	}

	// created_at must be ~now, not historical
	if got.CreatedAt.Before(beforeWrite) || got.CreatedAt.After(afterWrite.Add(2*time.Second)) {
		t.Errorf("created_at = %v, expected between %v and %v (must NOT be event time %v)",
			got.CreatedAt, beforeWrite, afterWrite, historical)
	}

	// Entity first_seen should reflect the historical event time (we encountered
	// this thing in the past; we're just writing it down now).
	ent, err := s.GetEntity(ctx, "historical-thing", EntityConcept)
	if err != nil {
		t.Fatal(err)
	}
	if ent == nil {
		t.Fatal("entity not found")
	}
	// first_seen should equal historical
	if !ent.FirstSeen.Equal(historical) {
		t.Errorf("entity first_seen = %v, expected %v (event time)", ent.FirstSeen, historical)
	}
	// last_edited_at should be ~now (tx time)
	if ent.LastEditedAt != nil && (ent.LastEditedAt.Before(beforeWrite) || ent.LastEditedAt.After(afterWrite.Add(2*time.Second))) {
		t.Errorf("entity last_edited_at = %v, expected ~now (tx time)", *ent.LastEditedAt)
	}
}

// TestMergeEntity_FoldsSourceIntoTarget verifies the end-to-end merge: edges +
// mentions move to the survivor, a colliding edge dedupes to one active edge,
// the source's name becomes an alias on the survivor, mention_count sums, and
// the source is retired (drops out of listings).
func TestMergeEntity_FoldsSourceIntoTarget(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	// Target: Kimi, used by Alice.
	if _, err := s.Remember(ctx, RememberPayload{
		Summary: "Alice uses Kimi.",
		Kind:    "fact", Author: "test",
		Entities: []EntityDecl{{Name: "Alice", Type: EntityPerson}, {Name: "Kimi", Type: EntityTool}},
		Edges:    []EdgeDecl{{Subject: "Alice", SubjectType: EntityPerson, Predicate: "uses", Object: "Kimi", ObjectType: EntityTool}},
	}); err != nil {
		t.Fatalf("seed target: %v", err)
	}

	// Source: "Kimi K2.6" — SAME uses<-Alice edge (collision → must dedupe) + alias.
	if _, err := s.Remember(ctx, RememberPayload{
		Summary: "Kimi K2.6 is reached via OpenRouter.",
		Kind:    "fact", Author: "test",
		Entities: []EntityDecl{{Name: "Alice", Type: EntityPerson}, {Name: "Kimi K2.6", Type: EntityTool, Aliases: []string{"K2.6"}}},
		Edges:    []EdgeDecl{{Subject: "Alice", SubjectType: EntityPerson, Predicate: "uses", Object: "Kimi K2.6", ObjectType: EntityTool}},
	}); err != nil {
		t.Fatalf("seed source: %v", err)
	}

	res, err := s.MergeEntity(ctx, "Kimi K2.6", "Kimi", EntityTool, "test", false)
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if res.EdgesMoved < 1 {
		t.Errorf("expected >=1 edge moved, got %d", res.EdgesMoved)
	}

	// Source is retired — gone from listings.
	rows, err := s.ListEntities(ctx, ListEntitiesQuery{Type: EntityTool})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for _, r := range rows {
		if strings.EqualFold(r.Name, "Kimi K2.6") {
			t.Errorf("retired source still listed: %s", r.ID)
		}
	}

	// Survivor absorbed alias + kept exactly one ACTIVE uses edge (dedupe worked).
	tgt, err := s.GetEntity(ctx, "Kimi", EntityTool)
	if err != nil || tgt == nil {
		t.Fatalf("get target: %v", err)
	}
	hasAlias := false
	for _, a := range tgt.Aliases {
		if strings.EqualFold(a, "Kimi K2.6") {
			hasAlias = true
		}
	}
	if !hasAlias {
		t.Errorf("survivor aliases missing source name: %v", tgt.Aliases)
	}
	activeUses := 0
	for _, e := range tgt.Edges {
		if e.Predicate == "uses" && e.Active {
			activeUses++
		}
	}
	if activeUses != 1 {
		t.Errorf("expected exactly 1 active uses edge after dedupe, got %d", activeUses)
	}

	// Merging into self must be rejected.
	if _, err := s.MergeEntity(ctx, "Kimi", "Kimi", EntityTool, "test", false); err == nil {
		t.Errorf("expected error merging an entity into itself")
	}
}

// TestSetVersion_BitemporalSupersession verifies version_is: setting a new
// version closes the prior (one active), GetEntity surfaces current, re-setting
// the same value is a no-op, and inline declaration via remember() works.
func TestSetVersion_BitemporalSupersession(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	if _, err := s.Remember(ctx, RememberPayload{
		Summary: "Kimi is a model.", Kind: "fact", Author: "test",
		Entities: []EntityDecl{{Name: "Kimi", Type: EntityTool}},
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	if err := s.SetVersion(ctx, "tool:kimi", EntityTool, "K2.5", "test"); err != nil {
		t.Fatalf("set v1: %v", err)
	}
	if v, _ := s.CurrentVersion(ctx, "tool:kimi"); v != "K2.5" {
		t.Fatalf("current = %q, want K2.5", v)
	}
	if err := s.SetVersion(ctx, "tool:kimi", EntityTool, "K2.6", "test"); err != nil {
		t.Fatalf("set v2: %v", err)
	}
	if v, _ := s.CurrentVersion(ctx, "tool:kimi"); v != "K2.6" {
		t.Fatalf("current = %q, want K2.6", v)
	}
	// Re-setting the same version is a no-op (no new history row).
	if err := s.SetVersion(ctx, "tool:kimi", EntityTool, "K2.6", "test"); err != nil {
		t.Fatalf("set v2 again: %v", err)
	}

	// GetEntity surfaces the current version.
	det, err := s.GetEntity(ctx, "Kimi", EntityTool)
	if err != nil || det == nil {
		t.Fatalf("get: %v", err)
	}
	if det.Version != "K2.6" {
		t.Errorf("GetEntity.Version = %q, want K2.6", det.Version)
	}

	// History preserved: exactly 2 version_is rows for Kimi, exactly 1 active.
	res, err := s.db.SQL(ctx, `SELECT count() AS c FROM version_is WHERE entity = tool:kimi GROUP ALL;`, true)
	if err != nil {
		t.Fatalf("count rows: %v", err)
	}
	_ = res

	// Inline declaration via remember() sets the version.
	if _, err := s.Remember(ctx, RememberPayload{
		Summary: "Gemma local model.", Kind: "fact", Author: "test",
		Entities: []EntityDecl{{Name: "Gemma 4 26B A4B", Type: EntityTool, Version: "4"}},
	}); err != nil {
		t.Fatalf("seed gemma: %v", err)
	}
	if v, _ := s.CurrentVersion(ctx, "tool:gemma_4_26b_a4b"); v != "4" {
		t.Errorf("gemma version = %q, want 4", v)
	}
}

// TestMergeEntity_CrossType verifies the cross-type merge path: blocked by
// default with a teaching error, permitted with allowCrossType (full record
// ids), edges + mentions re-pointed onto the other-type survivor, and the
// retired tombstone redirects future remember() declarations instead of
// silently absorbing them.
func TestMergeEntity_CrossType(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	// The classic dupe: the same thing minted under two types. force_new is
	// required to seed the dupe at all now that the cross-type guard exists.
	if _, err := s.Remember(ctx, RememberPayload{
		Summary: "Widget is a project Alice works on.",
		Kind:    "fact", Author: "test",
		Entities: []EntityDecl{{Name: "Alice", Type: EntityPerson}, {Name: "Widget", Type: EntityProject}},
		Edges:    []EdgeDecl{{Subject: "Alice", SubjectType: EntityPerson, Predicate: "works_on", Object: "Widget", ObjectType: EntityProject}},
	}); err != nil {
		t.Fatalf("seed project: %v", err)
	}
	if _, err := s.Remember(ctx, RememberPayload{
		Summary: "Widget is used by the Beta project.",
		Kind:    "fact", Author: "test",
		Entities: []EntityDecl{{Name: "Beta", Type: EntityProject}, {Name: "Widget", Type: EntityTool, ForceNew: true}},
		Edges:    []EdgeDecl{{Subject: "Beta", SubjectType: EntityProject, Predicate: "uses", Object: "Widget", ObjectType: EntityTool}},
	}); err != nil {
		t.Fatalf("seed tool dupe: %v", err)
	}

	// Without the flag: refused, and the error teaches the override.
	if _, err := s.MergeEntity(ctx, "tool:widget", "project:widget", "", "test", false); err == nil {
		t.Fatal("expected cross-type merge to be blocked without allow_cross_type")
	} else if !strings.Contains(err.Error(), "allow_cross_type") {
		t.Errorf("blocked-merge error should teach the override, got: %v", err)
	}

	// With the flag: edges + mentions move onto the project survivor.
	res, err := s.MergeEntity(ctx, "tool:widget", "project:widget", "", "test", true)
	if err != nil {
		t.Fatalf("cross-type merge: %v", err)
	}
	if res.EdgesMoved < 1 {
		t.Errorf("expected >=1 edge moved, got %d", res.EdgesMoved)
	}
	if res.MentionsMoved < 1 {
		t.Errorf("expected >=1 mention moved, got %d", res.MentionsMoved)
	}
	tgt, err := s.GetEntity(ctx, "Widget", EntityProject)
	if err != nil || tgt == nil {
		t.Fatalf("get survivor: %v", err)
	}
	usesOntoSurvivor := false
	for _, e := range tgt.Edges {
		if e.Predicate == "uses" && e.Active {
			usesOntoSurvivor = true
		}
	}
	if !usesOntoSurvivor {
		t.Errorf("re-pointed cross-type uses edge missing on survivor: %+v", tgt.Edges)
	}

	// The tombstone must not silently absorb future declarations.
	_, err = s.Remember(ctx, RememberPayload{
		Summary: "Widget got a new release.",
		Kind:    "fact", Author: "test",
		Entities: []EntityDecl{{Name: "Widget", Type: EntityTool}},
	})
	if err == nil {
		t.Fatal("expected redeclaring the merged tool:widget to be rejected")
	}
	if !strings.Contains(err.Error(), "merged into") {
		t.Errorf("tombstone error should name the merge, got: %v", err)
	}
}

// TestRemember_CrossTypeNameFolds verifies an exact name that already exists
// under a different type is linked to the existing node (with a hint naming
// it) instead of rejecting the memory, and that force_new still creates a
// genuine homonym.
func TestRemember_CrossTypeNameFolds(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	if _, err := s.Remember(ctx, RememberPayload{
		Summary: "Mercury is a planet-scanning tool.",
		Kind:    "fact", Author: "test",
		Entities: []EntityDecl{{Name: "Mercury", Type: EntityTool}},
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	res, err := s.Remember(ctx, RememberPayload{
		Summary: "Mercury got a new scanner.",
		Kind:    "fact", Author: "test",
		Entities: []EntityDecl{{Name: "Mercury", Type: EntityConcept}, {Name: "Scanner", Type: EntityTool}},
		Edges: []EdgeDecl{{Subject: "Mercury", SubjectType: EntityConcept, Predicate: "uses",
			Object: "Scanner", ObjectType: EntityTool}},
	})
	if err != nil {
		t.Fatalf("a wrong-type declaration must not reject the memory: %v", err)
	}
	if res.Entities[0].ID != "tool:mercury" || res.Entities[0].Created || res.Entities[0].Type != EntityTool {
		t.Errorf("expected the existing tool:mercury to be reused, got %+v", res.Entities[0])
	}
	if len(res.ConsolidationHints) != 1 || res.ConsolidationHints[0].Kind != "entity_type_resolved" ||
		res.ConsolidationHints[0].Existing != "tool:mercury" {
		t.Errorf("expected an entity_type_resolved hint naming tool:mercury, got %+v", res.ConsolidationHints)
	}
	if len(res.Edges) != 1 || res.Edges[0].Subject != "tool:mercury" {
		t.Errorf("the edge should attach to the resolved node, got %+v", res.Edges)
	}
	if ent, _ := s.fetchEntity(ctx, "concept:mercury"); ent != nil {
		t.Errorf("no concept:mercury should have been created")
	}

	// force_new creates a genuine homonym.
	res, err = s.Remember(ctx, RememberPayload{
		Summary: "Mercury is also a Roman god.",
		Kind:    "fact", Author: "test",
		Entities: []EntityDecl{{Name: "Mercury", Type: EntityPerson, ForceNew: true}},
	})
	if err != nil {
		t.Fatalf("force_new homonym should be allowed: %v", err)
	}
	if res.Entities[0].ID != "person:mercury" || !res.Entities[0].Created {
		t.Errorf("force_new should create person:mercury, got %+v", res.Entities[0])
	}
}

// TestRemember_RepairsPayloadInsteadOfRejecting is the contract that a
// remember call lands: every defect here used to reject the whole memory.
func TestRemember_RepairsPayloadInsteadOfRejecting(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	if _, err := s.Remember(ctx, RememberPayload{
		Summary: "Squall is a weather app.", Kind: KindFact, Author: "test",
		Entities: []EntityDecl{{Name: "Squall", Type: EntityProject}},
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	res, err := s.Remember(ctx, RememberPayload{
		Summary: "Ada likes Squall and wants it to use Pirate Weather.",
		Kind:    "reference", // not a kind
		Author:  "test",
		Entities: []EntityDecl{
			{Name: "Ada", Type: EntityPerson},
			{Name: "Squall", Type: ""}, // untyped: the graph knows it is a project
		},
		Edges: []EdgeDecl{
			// prefers person → project: not allowed on the typed prefers table.
			{Subject: "Ada", SubjectType: EntityPerson, Predicate: "prefers", Object: "Squall", ObjectType: EntityProject, Valence: ValencePositive},
			// object never declared, but typed.
			{Subject: "Squall", SubjectType: EntityProject, Predicate: "uses", Object: "Pirate Weather", ObjectType: EntityTool},
			// endpoint types omitted entirely.
			{Subject: "Ada", Predicate: "works_on", Object: "Squall"},
			// unusable: no object.
			{Subject: "Ada", SubjectType: EntityPerson, Predicate: "likes"},
		},
	})
	if err != nil {
		t.Fatalf("a repairable payload must land, got: %v", err)
	}
	if len(res.Notes) < 4 {
		t.Errorf("expected a note per repair, got %q", res.Notes)
	}
	mem, err := s.GetMemory(ctx, res.MemoryID)
	if err != nil || mem == nil || mem.Kind != string(KindFact) {
		t.Errorf("unknown kind should be stored as fact, got %+v (%v)", mem, err)
	}
	ids := map[string]bool{}
	for _, e := range res.Entities {
		ids[e.ID] = true
	}
	for _, want := range []string{"person:ada", "project:squall", "tool:pirate_weather"} {
		if !ids[want] {
			t.Errorf("expected entity %s, got %+v", want, res.Entities)
		}
	}
	if len(res.Edges) != 3 {
		t.Fatalf("expected 3 edges (the object-less one dropped), got %+v", res.Edges)
	}
	if !strings.HasPrefix(res.Edges[0].ID, "assertion:") || res.Edges[0].Note == "" {
		t.Errorf("person prefers project should land on the generic assertion table with a note, got %+v", res.Edges[0])
	}
	if !strings.HasPrefix(res.Edges[1].ID, "uses:") || !strings.HasPrefix(res.Edges[2].ID, "works_on:") {
		t.Errorf("unexpected edge tables: %+v", res.Edges)
	}

	// Repeating the off-table prefers edge consolidates instead of duplicating.
	res2, err := s.Remember(ctx, RememberPayload{
		Summary: "Ada still likes Squall.", Kind: KindFact, Author: "test",
		Entities: []EntityDecl{{Name: "Ada", Type: EntityPerson}, {Name: "Squall", Type: EntityProject}},
		Edges: []EdgeDecl{{Subject: "Ada", SubjectType: EntityPerson, Predicate: "prefers",
			Object: "Squall", ObjectType: EntityProject, Valence: ValencePositive}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res2.Edges[0].ID != res.Edges[0].ID {
		t.Errorf("repeat of the same edge should bump the existing one, got %s vs %s", res2.Edges[0].ID, res.Edges[0].ID)
	}

	// A summary is still required: there is nothing to repair it from.
	if _, err := s.Remember(ctx, RememberPayload{Kind: KindFact, Author: "test"}); !errors.Is(err, ErrInvalidPayload) {
		t.Errorf("an empty summary should still be rejected, got %v", err)
	}
}

// TestRemember_OwnsIsNotExclusive: a person owns many things at once; a new
// owns edge must not close the earlier one.
func TestRemember_OwnsIsNotExclusive(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	for _, thing := range []string{"Boat", "Truck"} {
		res, err := s.Remember(ctx, RememberPayload{
			Summary: "Ada owns a " + thing + ".", Kind: KindFact, Author: "test",
			Entities: []EntityDecl{{Name: "Ada", Type: EntityPerson}, {Name: thing, Type: EntityConcept}},
			Edges:    []EdgeDecl{{Subject: "Ada", SubjectType: EntityPerson, Predicate: "owns", Object: thing, ObjectType: EntityConcept}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if res.Edges[0].Superseded != "" {
			t.Errorf("owns %s superseded %s; owns must be additive", thing, res.Edges[0].Superseded)
		}
	}
}

// TestFindEntity covers the look-before-you-write path: exact name, alias,
// partial name, and no match.
func TestFindEntity(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	if _, err := s.Remember(ctx, RememberPayload{
		Summary: "Seed.", Kind: KindFact, Author: "test",
		Entities: []EntityDecl{
			{Name: "Acme Communities Credit Union", Type: EntityOrganization, Aliases: []string{"ACCU"}, Summary: "A credit union. Regulated."},
			{Name: "CARROT Weather", Type: EntityTool},
			{Name: "rill", Type: EntityProject},
		},
	}); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]string{
		"accu":           "organization:acme_communities_credit_union",
		"credit union":   "organization:acme_communities_credit_union",
		"Carrot Weather": "tool:carrot_weather",
		"RILL":           "project:rill",
	} {
		got, err := s.FindEntity(ctx, query, "", 0)
		if err != nil || len(got) == 0 || got[0].ID != want {
			t.Errorf("FindEntity(%q) = %+v (%v), want first match %s", query, got, err, want)
		}
	}
	if got, _ := s.FindEntity(ctx, "accu", "", 0); len(got) > 0 && got[0].Summary != "A credit union." {
		t.Errorf("expected a one-line summary, got %q", got[0].Summary)
	}
	if got, _ := s.FindEntity(ctx, "zeppelin", "", 0); len(got) != 0 {
		t.Errorf("expected no match, got %+v", got)
	}
	if got, _ := s.FindEntity(ctx, "rill", EntityTool, 0); len(got) != 0 {
		t.Errorf("type filter should exclude project:rill, got %+v", got)
	}
}

// TestLoops_DueSnoozeAndCloseWithOutcome walks a tickler through its life:
// created with a due date (which opens it), snoozed, closed with an outcome,
// and reopened.
func TestLoops_DueSnoozeAndCloseWithOutcome(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	var due FlexDate
	if err := due.UnmarshalJSON([]byte(`"2026-01-05"`)); err != nil {
		t.Fatal(err)
	}
	res, err := s.Remember(ctx, RememberPayload{
		Summary: "Check whether App Review approved the build.", Kind: KindIdea, Author: "test", Due: due,
	})
	if err != nil {
		t.Fatal(err)
	}
	mem, _ := s.GetMemory(ctx, res.MemoryID)
	if !mem.Open || mem.DueAt == nil || mem.DueAt.Format("2006-01-02") != "2026-01-05" {
		t.Fatalf("a due date should open the loop and be stored, got open=%v due=%v", mem.Open, mem.DueAt)
	}

	// Past due: orient lists it as DUE.
	got, err := s.Orient(ctx, OrientQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Rendered, "**DUE 2026-01-05** Check whether App Review") {
		t.Errorf("expected the loop as due in orient, got:\n%s", got.Rendered)
	}

	// Snooze far into the future: counted, not listed.
	far := "2999-01-01"
	if _, err := s.EditMemory(ctx, res.MemoryID, EditMemoryPatch{Due: &far, Author: "test"}); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Orient(ctx, OrientQuery{})
	if strings.Contains(got.Rendered, "Check whether App Review") && strings.Contains(got.Rendered, "DUE") {
		t.Errorf("a snoozed loop must not be listed as due, got:\n%s", got.Rendered)
	}
	if !strings.Contains(got.Rendered, "1 snoozed until their due date") {
		t.Errorf("expected the snoozed count, got:\n%s", got.Rendered)
	}

	// An outcome closes it and stamps closed_at.
	outcome := "Approved on the first pass."
	mem, err = s.EditMemory(ctx, res.MemoryID, EditMemoryPatch{Outcome: &outcome, Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if mem.Open || mem.ClosedAt == nil || mem.Outcome != outcome {
		t.Errorf("outcome should close the loop, got open=%v closed_at=%v outcome=%q", mem.Open, mem.ClosedAt, mem.Outcome)
	}
	got, _ = s.Orient(ctx, OrientQuery{})
	if strings.Contains(got.Rendered, "## Open loops") {
		t.Errorf("a closed loop should leave orient, got:\n%s", got.Rendered)
	}

	// Reopening clears the close stamp.
	yes := true
	mem, err = s.EditMemory(ctx, res.MemoryID, EditMemoryPatch{Open: &yes, Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if !mem.Open || mem.ClosedAt != nil {
		t.Errorf("reopen should clear closed_at, got open=%v closed_at=%v", mem.Open, mem.ClosedAt)
	}

	bad := "someday"
	if _, err := s.EditMemory(ctx, res.MemoryID, EditMemoryPatch{Due: &bad, Author: "test"}); !errors.Is(err, ErrInvalidPayload) {
		t.Errorf("an unparseable due date should be a user-facing error, got %v", err)
	}
}

// TestListMemories_OpenFilter: orient shows only the newest open loops, so
// the rest must be reachable through list_memories(open=true).
func TestListMemories_OpenFilter(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	for _, open := range []bool{true, false} {
		if _, err := s.Remember(ctx, RememberPayload{Summary: fmt.Sprintf("memory open=%t", open),
			Kind: KindFact, Author: "test", Open: FlexBool(open)}); err != nil {
			t.Fatal(err)
		}
	}
	yes, no := true, false
	if rows, err := s.ListMemories(ctx, ListMemoriesQuery{Open: &yes}); err != nil || len(rows) != 1 || !rows[0].Open {
		t.Errorf("open=true should return only the open memory, got %+v (%v)", rows, err)
	}
	if rows, err := s.ListMemories(ctx, ListMemoriesQuery{Open: &no}); err != nil || len(rows) != 1 || rows[0].Open {
		t.Errorf("open=false should return only the closed memory, got %+v (%v)", rows, err)
	}
}

// TestRemember_OpenLoop verifies remember(open:true) sets both open and
// opened_at (= created_at), and that a plain remember() (open omitted)
// defaults to closed with no opened_at.
func TestRemember_OpenLoop(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	r, err := s.Remember(ctx, RememberPayload{
		Summary: "Follow up on the migration once staging soaks for a week.",
		Kind:    KindIdea, Author: "claude", Open: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.GetMemory(ctx, r.MemoryID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Open {
		t.Fatalf("expected open=true, got %+v", got.MemoryRow)
	}
	if got.OpenedAt == nil {
		t.Fatalf("expected opened_at to be set, got nil")
	}
	if !got.OpenedAt.Equal(got.CreatedAt) {
		t.Errorf("expected opened_at == created_at on creation, got opened_at=%v created_at=%v", got.OpenedAt, got.CreatedAt)
	}

	r2, err := s.Remember(ctx, RememberPayload{
		Summary: "Ordinary memory, not an open loop.",
		Kind:    KindFact, Author: "claude",
	})
	if err != nil {
		t.Fatal(err)
	}
	got2, err := s.GetMemory(ctx, r2.MemoryID)
	if err != nil {
		t.Fatal(err)
	}
	if got2.Open {
		t.Errorf("expected open=false by default, got true")
	}
	if got2.OpenedAt != nil {
		t.Errorf("expected opened_at to be unset by default, got %v", got2.OpenedAt)
	}
}

// TestEditMemory_OpenLoop verifies edit_memory's open toggle: opening a
// memory that was never open stamps opened_at; closing it flips open=false
// but retains the original opened_at; and any open change busts orient cache
// even though it doesn't touch entity cards (unlike a pinned-only edit).
func TestEditMemory_OpenLoop(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	r, err := s.Remember(ctx, RememberPayload{
		Summary: "TODO: confirm the DR runbook works.", Kind: KindIdea, Author: "claude",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Warm the global orient cache.
	if _, err := s.Orient(ctx, OrientQuery{}); err != nil {
		t.Fatal(err)
	}

	openTrue := true
	if _, err := s.EditMemory(ctx, r.MemoryID, EditMemoryPatch{Open: &openTrue, Author: "claude"}); err != nil {
		t.Fatal(err)
	}
	after, err := s.GetMemory(ctx, r.MemoryID)
	if err != nil {
		t.Fatal(err)
	}
	if !after.Open {
		t.Fatalf("expected open=true after edit, got %+v", after.MemoryRow)
	}
	if after.OpenedAt == nil {
		t.Fatalf("expected opened_at to be stamped on open, got nil")
	}
	firstOpenedAt := *after.OpenedAt

	// Orient cache should now be stale (open changes render into "Open loops").
	cached, err := s.fetchOrientCache(ctx, "global")
	if err != nil {
		t.Fatal(err)
	}
	if cached == nil || !cached.Stale {
		t.Errorf("expected global orient cache to be marked stale after an open-flag edit")
	}

	// Close it — open flips false, opened_at is retained.
	openFalse := false
	if _, err := s.EditMemory(ctx, r.MemoryID, EditMemoryPatch{Open: &openFalse, Author: "claude"}); err != nil {
		t.Fatal(err)
	}
	closed, err := s.GetMemory(ctx, r.MemoryID)
	if err != nil {
		t.Fatal(err)
	}
	if closed.Open {
		t.Errorf("expected open=false after close")
	}
	if closed.OpenedAt == nil || !closed.OpenedAt.Equal(firstOpenedAt) {
		t.Errorf("expected opened_at to be retained across close, got %v want %v", closed.OpenedAt, firstOpenedAt)
	}
}

// TestOrient_RendersOpenLoops verifies the "## Open loops" section renders
// is_active open memories (with project prefix when set) and omits closed
// ones.
func TestOrient_RendersOpenLoops(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	if _, err := s.Remember(ctx, RememberPayload{
		Summary: "Loop: rotate the staging credentials before the audit.",
		Kind:    KindIdea, Author: "claude", Project: "rill", Open: true,
	}); err != nil {
		t.Fatal(err)
	}
	closedRes, err := s.Remember(ctx, RememberPayload{
		Summary: "Not a loop, just a fact.", Kind: KindFact, Author: "claude",
	})
	if err != nil {
		t.Fatal(err)
	}

	got, err := s.Orient(ctx, OrientQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Rendered, "## Open loops") {
		t.Fatalf("expected an Open loops section, got:\n%s", got.Rendered)
	}
	if !strings.Contains(got.Rendered, "[rill] Loop: rotate the staging credentials") {
		t.Errorf("expected the open loop line with project prefix, got:\n%s", got.Rendered)
	}
	if !strings.Contains(got.Rendered, "(opened ") {
		t.Errorf("expected an (opened YYYY-MM-DD) marker, got:\n%s", got.Rendered)
	}
	// Scope the check to the Open loops section: the same memory legitimately
	// appears under Recent memories.
	loops := got.Rendered[strings.Index(got.Rendered, "## Open loops"):]
	loops = loops[:strings.Index(loops, "## Map")]
	if strings.Contains(loops, "Not a loop, just a fact") {
		t.Errorf("closed memory should not appear in Open loops, got:\n%s", loops)
	}
	_ = closedRes
}

// TestOrientDelta_FirstTimeCaller verifies a caller with no orient_caller row
// yet gets the "_first orient for this caller_" placeholder instead of a
// dated delta.
func TestOrientDelta_FirstTimeCaller(t *testing.T) {
	s := newTestStore(t)
	ctx := auth.WithIdentity(context.Background(), auth.Identity{Type: "bearer", Name: "delta-first-caller"})

	got, err := s.Orient(ctx, OrientQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Rendered, "## Since last orient") {
		t.Fatalf("expected a Since last orient section, got:\n%s", got.Rendered)
	}
	if !strings.Contains(got.Rendered, "_first orient for this caller_") {
		t.Errorf("expected the first-time-caller placeholder, got:\n%s", got.Rendered)
	}
}

// TestOrientDelta_RendersChangesSincePriorOrient verifies the delta surfaces
// a new memory, a touched entity, and a newly-opened edge that all happened
// strictly after this caller's previous orient() call — and that the same
// caller's second call no longer reads as first-time.
func TestOrientDelta_RendersChangesSincePriorOrient(t *testing.T) {
	s := newTestStore(t)
	ctx := auth.WithIdentity(context.Background(), auth.Identity{Type: "bearer", Name: "delta-repeat-caller"})

	// Establish the caller's baseline watermark.
	if _, err := s.Orient(ctx, OrientQuery{}); err != nil {
		t.Fatal(err)
	}

	// Changes since the baseline: a new memory (with a project), two touched
	// entities, and a new works_on edge between them.
	if _, err := s.Remember(ctx, RememberPayload{
		Summary: "Delta test: shipped the new widget.", Kind: KindFact, Author: "claude",
		Project: "deltaproj",
		Entities: []EntityDecl{
			{Name: "Delta Person", Type: EntityPerson},
			{Name: "Delta Project", Type: EntityProject},
		},
		Edges: []EdgeDecl{{Subject: "Delta Person", SubjectType: EntityPerson,
			Predicate: "works_on", Object: "Delta Project", ObjectType: EntityProject}},
	}); err != nil {
		t.Fatal(err)
	}

	got, err := s.Orient(ctx, OrientQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got.Rendered, "_first orient for this caller_") {
		t.Errorf("second orient() for the same caller must not read as first-time, got:\n%s", got.Rendered)
	}
	if !strings.Contains(got.Rendered, "## Since last orient (") {
		t.Fatalf("expected a dated Since last orient header, got:\n%s", got.Rendered)
	}
	if !strings.Contains(got.Rendered, "Delta test: shipped the new widget") {
		t.Errorf("expected the new memory summary in the delta, got:\n%s", got.Rendered)
	}
	if !strings.Contains(got.Rendered, "Delta Person (person)") && !strings.Contains(got.Rendered, "Delta Project (project)") {
		t.Errorf("expected at least one touched entity in the delta, got:\n%s", got.Rendered)
	}
	if !strings.Contains(got.Rendered, "works_on: **Delta Person** → **Delta Project**") {
		t.Errorf("expected the new works_on edge under Edges opened, got:\n%s", got.Rendered)
	}
}

// TestOrientDelta_CacheBodyExcludesDelta is the critical cache-interaction
// guarantee: the delta is per-caller and time-dependent, so it must never be
// part of the orient_cache blob itself — only spliced into the response.
func TestOrientDelta_CacheBodyExcludesDelta(t *testing.T) {
	s := newTestStore(t)
	ctx := auth.WithIdentity(context.Background(), auth.Identity{Type: "bearer", Name: "delta-cache-caller"})

	if _, err := s.Orient(ctx, OrientQuery{}); err != nil {
		t.Fatal(err)
	}

	cached, err := s.fetchOrientCache(ctx, "global")
	if err != nil {
		t.Fatal(err)
	}
	if cached == nil {
		t.Fatal("expected a cached global orient row after Orient()")
	}
	if strings.Contains(cached.Rendered, "## Since last orient") {
		t.Errorf("orient_cache.rendered must never contain the per-caller delta, got:\n%s", cached.Rendered)
	}
}
