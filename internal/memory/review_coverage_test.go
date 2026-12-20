package memory

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/jasondostal/rill/internal/dream"
)

func TestWithholdReadingKeepsReceiptAndUnrelatedRevisions(t *testing.T) {
	note := dream.Note{Project: "museum", ID: "memory:one", Text: "Gallery opening", Updated: time.Unix(1800000000, 0).UTC()}
	b := dream.Batch{Notes: []dream.Note{note}, Targets: 1}
	p := b.Page()
	for i, word := range []string{"opening date", "admission", "tour schedule", "map price"} {
		p.Facts = append(p.Facts, dream.Fact{Category: "decision", Kind: "report", Scope: word, Text: "Gallery confirmed " + word + ".", Quotes: []dream.Quote{{ID: note.ID, Role: "support", Text: note.Text}}})
		p.Revisions = append(p.Revisions, dream.Revision{Previous: word, By: i})
	}
	ids := make([]string, len(p.Facts))
	for i, f := range p.Facts {
		ids[i] = activityFinding(convertFact(p, f).RecallFinding, "").ID
	}
	read := func(p dream.Page, hide ...string) *reviews {
		t.Helper()
		body, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		policy, err := dream.ReadPolicy(strings.NewReader(`{"daily_cents":10,"all_sources":true}`))
		if err != nil {
			t.Fatal(err)
		}
		policy.WithholdFindings = hide
		r, err := currentReviews(policy, b.Notes, []storedPage{{Report: string(body)}})
		if err != nil {
			t.Fatal(err)
		}
		if len(r.valid) != 1 || !r.done[note.ID] || len(r.withheld) != 0 || len(r.eligible) != 1 {
			t.Fatal("a withdrawn claim changed source coverage")
		}
		if next := r.next(b.Notes, nil, &DreamStatus{}); next.Targets != 0 {
			t.Fatal("withdrawal requeued a reviewed source")
		}
		return r
	}
	r := read(p, ids[1], ids[3])
	got := r.valid[0]
	if len(got.Facts) != 2 || got.Facts[1].Text != p.Facts[2].Text || len(got.Revisions) != 2 || got.Revisions[1].By != 1 || r.withheldFindings != 2 {
		t.Fatal("the model's prior evidence retained a withdrawn finding or lost an unrelated one")
	}
	if !maps.Equal(r.retired, map[string]bool{"opening date": true, "tour schedule": true}) || len(r.resolve()) != 2 {
		t.Fatal("wrong replacements after withdrawal")
	}
	for _, v := range r.resolve() {
		if id := v.activityID(); id != ids[0] && id != ids[2] {
			t.Fatal("unrelated activity IDs changed")
		}
	}
	if all := read(p, ids...); len(all.resolve()) != 0 || len(all.retired) != 0 || all.withheldFindings != 4 {
		t.Fatal("a withdrawn statement or replacement survived")
	}
	if restored := read(p); len(restored.resolve()) != 4 || restored.withheldFindings != 0 {
		t.Fatal("removing the decision did not restore the receipt")
	}
	b.Notes[0].Updated = note.Updated.Add(time.Minute)
	next := b.Page()
	next.Facts = p.Facts
	if nextReview := read(next, ids...); len(nextReview.resolve()) != 4 || nextReview.withheldFindings != 0 {
		t.Fatal("a later revision inherited a prior withdrawal")
	}
}

func TestWithholdFindingPolicy(t *testing.T) {
	const id = "1234567890abcdef1234567890abcdef"
	for _, mode := range []string{`"all_sources":true`, `"exclude":"confidential"`} {
		for _, value := range []string{`["` + id + `"]`, `["*"]`, `[""]`, `["memory:1"]`, `["` + id + `","` + id + `"]`} {
			spec := `{"daily_cents":10,` + mode + `,"withhold_findings":` + value + `}`
			p, err := dream.ReadPolicy(strings.NewReader(spec))
			if value == `["`+id+`"]` {
				if err != nil || len(p.WithholdFindings) != 1 || p.WithholdFindings[0] != id {
					t.Fatal("valid ID was lost")
				}
			} else if err == nil {
				t.Fatalf("accepted invalid withdrawal %q", value)
			}
		}
	}
}

func TestReviewCoverageCountsEachRevisionOnce(t *testing.T) {
	cutoff := time.Date(2026, 2, 2, 0, 0, 0, 0, time.UTC)
	note := func(id string, at time.Time) dream.Note {
		return dream.Note{ID: "memory:" + id, Kind: "note", Project: "studio", Text: "Gallery plan", Sender: "auth_token:studio", Created: at, Updated: at}
	}
	old := note("older", cutoff.Add(-time.Hour))
	old.Kind, old.Sender = "decision", ""
	held := old
	held.ID = "memory:held"
	auto := note("new", cutoff)
	unknown := note("noorigin", cutoff)
	unknown.Sender = ""
	unknown.Project = ""
	unknown.Text = "Confidential"
	notes := []dream.Note{old, held, auto, unknown}
	policy, err := dream.ReadPolicy(strings.NewReader(`{
		"daily_cents":1, "exclude":"confidential", "since":"2026-02-02T00:00:00Z",
		"approved_sha256":["` + old.Fingerprint() + `"],
		"personal_senders":["auth_token:studio"],"personal":{"studio":"Gallery .*"}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	r, err := currentReviews(policy, notes, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.eligible) != 2 || r.approved != 1 || !maps.Equal(r.localReasons, map[string]int{"before_cutoff": 1, "sender": 1}) {
		t.Fatalf("approved=%d eligible=%d reasons=%v", r.approved, len(r.eligible), r.localReasons)
	}
	for _, tc := range []struct{ source, coverage, reason string }{
		{"older", "pending", ""}, {"memory:new", "pending", ""}, {"held", "local", "before_cutoff"},
		{"memory:noorigin", "local", "sender"}, {"absent", "unavailable", ""}, {"", "", ""},
	} {
		if got, why := r.coverage(tc.source, notes); got != tc.coverage || why != tc.reason {
			t.Errorf("source %s: %q %q, want %q %q", tc.source, got, why, tc.coverage, tc.reason)
		}
	}
}
