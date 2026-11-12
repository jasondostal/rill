//go:build integration

package memory

import (
	"context"
	"testing"
)

// A name that looks like an abbreviated form of an existing entity is still
// created — the memory lands — and the result carries a hint naming the
// candidate so the caller can merge. A name that merely shares one word with
// an existing entity gets no hint at all.
func TestRemember_LexicalVariantHints(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	if _, err := s.Remember(ctx, RememberPayload{
		Summary: "Ada works at Acme Communities Credit Union and uses CARROT Weather.",
		Kind:    KindFact, Author: "claude",
		Entities: []EntityDecl{
			{Name: "Acme Communities Credit Union", Type: EntityOrganization},
			{Name: "CARROT Weather", Type: EntityTool},
		},
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	res, err := s.Remember(ctx, RememberPayload{
		Summary: "Acme CU rolled out a new portal.",
		Kind:    KindFact, Author: "claude",
		Entities: []EntityDecl{{Name: "Acme CU", Type: EntityOrganization}},
	})
	if err != nil {
		t.Fatalf("a look-alike name must not reject the memory: %v", err)
	}
	if len(res.Entities) != 1 || !res.Entities[0].Created {
		t.Fatalf("Acme CU should be created, got %+v", res.Entities)
	}
	if len(res.ConsolidationHints) != 1 || res.ConsolidationHints[0].Kind != "entity_lexical_similar" ||
		res.ConsolidationHints[0].Existing != "organization:acme_communities_credit_union" {
		t.Fatalf("expected a lexical hint naming the candidate, got %+v", res.ConsolidationHints)
	}

	// The false positive that lost a real memory on 2026-11-11.
	res, err = s.Remember(ctx, RememberPayload{
		Summary: "Pirate Weather is a Dark Sky compatible forecast API.",
		Kind:    KindFact, Author: "claude",
		Entities: []EntityDecl{{Name: "Pirate Weather", Type: EntityTool}},
	})
	if err != nil {
		t.Fatalf("Pirate Weather must be accepted: %v", err)
	}
	for _, h := range res.ConsolidationHints {
		if h.Kind == "entity_lexical_similar" {
			t.Errorf("one shared word is not evidence of a duplicate, got hint %+v", h)
		}
	}
}

// A name that matches an existing entity's alias folds into that entity instead
// of minting a duplicate — and force_new does NOT bypass exact-alias identity.
func TestRemember_AliasExactResolution(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	if _, err := s.Remember(ctx, RememberPayload{
		Summary: "Acme Communities Credit Union, aka ACCU.",
		Kind:    KindFact, Author: "claude",
		Entities: []EntityDecl{{Name: "Acme Communities Credit Union", Type: EntityOrganization, Aliases: []string{"ACCU"}}},
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	res, err := s.Remember(ctx, RememberPayload{
		Summary: "ACCU hit a milestone.",
		Kind:    KindFact, Author: "claude",
		Entities: []EntityDecl{{Name: "ACCU", Type: EntityOrganization}},
	})
	if err != nil {
		t.Fatalf("alias resolution: %v", err)
	}
	if len(res.Entities) != 1 {
		t.Fatalf("expected 1 entity, got %d", len(res.Entities))
	}
	if res.Entities[0].Created {
		t.Fatal("ACCU should resolve to the existing entity, not create a new one")
	}
	if res.Entities[0].ID != "organization:acme_communities_credit_union" {
		t.Fatalf("ACCU should resolve to the CU, got %s", res.Entities[0].ID)
	}
}

// Specialization and numbered siblings are allowed through (no block): the
// graph legitimately holds rill + Rill Sidecar, Kimi + Kimi K2.6, etc.
func TestRemember_SpecializationSiblingAllowed(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	if _, err := s.Remember(ctx, RememberPayload{
		Summary: "rill is the memory graph.",
		Kind:    KindFact, Author: "claude",
		Entities: []EntityDecl{{Name: "rill", Type: EntityProject}},
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	res, err := s.Remember(ctx, RememberPayload{
		Summary: "Rill Sidecar is the macOS client.",
		Kind:    KindFact, Author: "claude",
		Entities: []EntityDecl{{Name: "Rill Sidecar", Type: EntityProject}},
	})
	if err != nil {
		t.Fatalf("specialization sibling should be allowed: %v", err)
	}
	if len(res.Entities) != 1 || !res.Entities[0].Created {
		t.Fatalf("Rill Sidecar should be created as a distinct project, got %+v", res.Entities)
	}
}
