//go:build integration

package memory

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestStartSessionDoesNotPickATask(t *testing.T) {
	s := NewFreeform(newTestStore(t).db, nil)
	ctx := t.Context()
	for _, item := range []RememberPayload{
		{Kind: KindIdea, Summary: "Backlog hobby", Open: true},
		{Kind: KindFact, Summary: "Private pin"},
		{Kind: KindFact, Summary: "Overdue renewal", Due: FlexDate{Time: now().Add(-time.Hour)}},
		{Kind: KindDecision, Summary: "Expired decision", Open: true, ValidUntil: new(now().Add(-time.Hour))},
		{Kind: KindFact, Summary: "Prototype secret", Project: "workshop", Open: true},
		{Kind: KindRule, Summary: "Keep measurements local."},
	} {
		item.Author = "test"
		r, err := s.Remember(ctx, item)
		if err != nil {
			t.Fatal(err)
		}
		if item.Summary == "Private pin" {
			if _, err = s.EditMemory(ctx, r.MemoryID, EditMemoryPatch{Pinned: new(true)}); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, note := range []string{"Log 1. Install draft.", "Log 2. Install draft.", "Log 3. Install draft."} {
		if _, err := s.Capture(ctx, note); err != nil {
			t.Fatal(err)
		}
	}
	for _, task := range []string{"", "    ", "unrelatedgalaxy"} {
		got, err := s.Orient(ctx, OrientQuery{Task: task})
		if err != nil {
			t.Fatal(err)
		}
		if (strings.TrimSpace(task) == "") != strings.HasPrefix(got.Rendered, "# Session brief") ||
			strings.Contains(got.Rendered, "Use orient with") {
			t.Errorf("the introduction must stand alone: %s", got.Rendered)
		}
		for _, bad := range []string{"Backlog hobby", "Private pin", "Log ", "Prototype secret", "Expired decision"} {
			if strings.Contains(got.Rendered, bad) {
				t.Errorf("unprompted disclosure for %q: %s", task, got.Rendered)
			}
		}
		if !strings.Contains(got.Rendered, "Keep measurements local.") || strings.Contains(got.Rendered, "Overdue renewal") != (strings.TrimSpace(task) == "") {
			t.Errorf("unexpected rules or due reminder: %s", got.Rendered)
		}
	}
	focused, err := s.Orient(ctx, OrientQuery{Task: "Backlog hobby"})
	if err != nil || !strings.Contains(focused.Rendered, "Backlog hobby") {
		t.Fatalf("lost explicit evidence: %v %+v", err, focused)
	}
}

func TestOrientStartupRequestKeepsScopeWithoutSearching(t *testing.T) {
	s := NewFreeform(newTestStore(t).db, nil)
	ctx := t.Context()
	for _, p := range []RememberPayload{
		{Kind: KindFact, Summary: "Orient the lighthouse lens towards the east.", Author: "test"},
		{Kind: KindDecision, Summary: "Start a new session with the art class.", Project: "studio", Author: "test", Open: true},
	} {
		if _, err := s.Remember(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	for _, project := range []string{"", "studio"} {
		blank, err := s.Orient(ctx, OrientQuery{Project: project})
		if err != nil {
			t.Fatal(err)
		}
		for _, task := range []string{"Can you orient?", "Starting a new session.", "No task yet", "What are we working on?", "Where did we leave off?"} {
			got, err := s.Orient(ctx, OrientQuery{Project: project, Task: task})
			if err != nil || got.Scope != blank.Scope || got.Rendered != blank.Rendered {
				t.Errorf("unexpected search for %q in %q: %v", task, project, err)
			}
		}
	}
	got, err := s.Orient(ctx, OrientQuery{Task: "Can you orient the lighthouse lens?"})
	if err != nil || !strings.Contains(got.Rendered, "towards the east") {
		t.Fatalf("lost the actual task: %v %+v", err, got)
	}
}

func TestReviewedSessionContextFromStructuredHistory(t *testing.T) {
	s := NewFreeform(newTestStore(t).db, nil)
	ctx := t.Context()
	add := func(k Kind, body, project string) string {
		t.Helper()
		r, err := s.Remember(ctx, RememberPayload{Kind: k, Summary: body, Details: "Original detail", Author: "test", Project: project})
		if err != nil {
			t.Fatal(err)
		}
		return r.MemoryID
	}
	identity := add(KindIdentity, "Rowan runs the gallery.", "")
	rule := add(KindRule, "Former long wording about checking the public catalog.", "")
	other := add(KindRule, "Use the private archive for originals.", "")
	project := add(KindDecision, "Workshop only.", "workshop")
	regular, err := s.PrepareDream(ctx, "")
	if err != nil || len(regular.Inputs) != 0 {
		t.Fatalf("ordinary offline packet scope changed %v", err)
	}
	for _, bad := range [][]string{{identity, project}, {identity, identity}, {"memory:missing"}, {"person:other"}, {}} {
		if _, err := s.PrepareSelectedDream(ctx, "", bad); !errors.Is(err, ErrInvalidPayload) {
			t.Fatalf("bad input accepted %v %v", bad, err)
		}
	}
	p, err := s.PrepareSelectedDream(ctx, "", []string{identity, rule})
	if err != nil || len(p.Notes) != 2 || !strings.Contains(p.Notes[0].Memory, "Original detail") {
		t.Fatalf("missing structured input: %+v %v", p, err)
	}
	d := DreamOutput{Model: "reviewer", Findings: []Finding{
		{Section: "identity", Kind: "report", Scope: "Gallery", Text: "Rowan is the gallery operator.", Sources: []string{identity}},
		{Section: "rule_digest", Kind: "report", Scope: "Publication", Text: "Check the catalog before shipping.", Sources: []string{identity}},
	}}
	if _, err = s.SubmitDream(ctx, p.ID, d); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("identity supplied rule: %v", err)
	}
	d.Findings[1].Sources = []string{rule}
	if _, err = s.SubmitDream(ctx, p.ID, d); err != nil {
		t.Fatal(err)
	}
	if _, err = s.PublishDream(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	check := func(current bool) {
		t.Helper()
		for _, q := range []OrientQuery{{}, {Project: "workshop"}, {Task: "printmaking"}} {
			r, err := s.Orient(ctx, q)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(r.Rendered, "Rowan is") != current || strings.Contains(r.Rendered, "Check the catalog") != current ||
				strings.Contains(r.Rendered, "Former long") == current || !strings.Contains(r.Rendered, "Use the private archive") || strings.Contains(r.Rendered, "Original detail") {
				t.Errorf("invalid session %s", r.Rendered)
			}
		}
	}
	check(true)
	if err = s.Forget(ctx, identity); err != nil {
		t.Fatal(err)
	}
	check(false)
	if _, err = s.PrepareSelectedDream(ctx, "", []string{identity, other}); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("forgotten included %v", err)
	}
}
