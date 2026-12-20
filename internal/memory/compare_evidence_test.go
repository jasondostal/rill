package memory

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/jasondostal/rill/internal/dream"
)

func TestEvidenceComparisonKeepsWarningsAndSources(t *testing.T) {
	item := func(text, id string) insight {
		return convertFact(dream.Page{}, dream.Fact{Text: text, Kind: "report", Category: "state", Quotes: []dream.Quote{{ID: id, Role: "support"}}})
	}
	hits := []MemoryHit{{ID: "a", Memory: "The gallery installed a ramp at the side entrance."}}
	nearby := item("The gallery installed a sign over the main entrance.", "b")
	relevant := item("The side entrance has a new ramp.", "a")
	hold := item("The exhibition is on hold pending inspection.", "c")
	dispute := item("Accounts disagree about the opening date.", "d")
	dispute.Kind = "conflict"
	update := item("The exhibition was approved for printing.", "e")
	update.PossibleUpdate = "later"
	all := []insight{nearby, relevant, hold, dispute, update}
	got := filterComparisons("Can we print the gallery entrance poster?", all, hits, []float64{-7, 1, -9, -11, -10, 4}, len(all))
	if len(got) != 4 || got[0].Text != relevant.Text || got[1].Text != hold.Text || got[2].Kind != "conflict" || got[3].PossibleUpdate != "later" {
		t.Fatalf("lost a warning or led with the wrong entrance: %+v", got)
	}
	if got := filterComparisons("who made the gallery map?", all[:2], hits, []float64{-6, -5, -3}, 2); len(got) != 1 || got[0].Text != relevant.Text {
		t.Fatal("weak topic alone outweighed a direct source")
	}
	if got := filterComparisons("which entrance is accessible?", all[:2], hits, []float64{-1, 0, 2}, 2); len(got) != 2 || got[0].Text != nearby.Text {
		t.Fatal("close scores changed the order")
	}
	if len(hits) != 1 || hits[0].ID != "a" || all[0].Text != nearby.Text {
		t.Fatal("comparison mutated input")
	}
}

func TestComparePassagesDoesNotTouchTheIndex(t *testing.T) {
	p := fakeLocal(t)
	p.view = 4
	_, err := p.exchange(t.Context(), localMessage{Mode: "load", View: p.view, Rows: []localNote{{Body: "original"}}}, 1)
	if err != nil {
		t.Fatal(err)
	}
	p.indexes[0].versions = []localRevision{{ID: "original"}}
	s := &Store{local: &localRanker{jobs: make(chan localJob), done: make(chan struct{})}}
	a := convertFact(dream.Page{}, dream.Fact{Text: "A sign about the gallery.", Kind: "report"})
	hits := []MemoryHit{{ID: "a", Memory: strings.Repeat("🦆", 5000)}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	worker := make(chan struct{})
	go func() {
		defer close(worker)
		select {
		case job := <-s.local.jobs:
			if len(job.msg.Passages) != 2 || len([]rune(job.msg.Passages[1])) > 4096 || job.msg.Mode != "compare" || job.where != "" {
				t.Error("bad candidate packet")
			}
			job.out <- s.localSearch(ctx, p, job)
		case <-ctx.Done():
		}
	}()
	got := s.compareEvidence(ctx, "what happened to the gallery ramp?", []insight{a}, hits)
	cancel()
	<-worker
	if len(got) != 0 || p.view != 4 || p.seq != 2 || !slices.Equal(p.indexes[0].versions, []localRevision{{ID: "original"}}) {
		t.Fatal("comparison changed a view or failed to exclude an unrelated claim")
	}
	if len(s.compareEvidence(ctx, "what happened to the gallery ramp?", []insight{a}, hits)) != 1 {
		t.Fatal("unavailable scoring discarded a finding")
	}
}

func TestDirectAnswerInsteadOfAWeakerSummary(t *testing.T) {
	item := convertFact(dream.Page{}, dream.Fact{Kind: "report", Category: "state", Text: "The garden opens at 9.",
		Quotes: []dream.Quote{{ID: "original", Role: "support"}},
	})
	query := "How much time does the garden tour take?"
	hits := []MemoryHit{{ID: "original", Memory: "The garden tour takes 45 minutes and starts hourly. The garden opens at 9."}}
	input := []insight{item}
	for _, tc := range []struct {
		claim, direct float64
		prefer        bool
	}{{1, 4, true}, {1, 1.5, false}, {5, 2, false}, {-4, -1, false}} {
		rows := filterComparisons(query, input, hits, []float64{tc.claim, tc.direct}, 1)
		if len(rows) != 1 || repeatsFirstOriginal(rows, hits) != tc.prefer || input[0].preferOriginal {
			t.Fatalf("bad comparison for %+v", tc)
		}
	}
}

func TestLaterMentionMustConcernTheQuestion(t *testing.T) {
	first := convertFact(dream.Page{}, dream.Fact{Kind: "report", Text: "The garden tour takes 45 minutes."})
	first.PossibleUpdate = "recent"
	first.NewerEvidence = []string{"recent"}
	first.updatePassage = "The garden gate is now blue."
	const query = "How long is the garden tour?"
	input := []insight{first}
	got := compareUpdate(query, input, -7, 3)
	if got[0].PossibleUpdate != "" || !slices.Equal(got[0].NewerEvidence, first.NewerEvidence) || input[0].PossibleUpdate == "" {
		t.Fatal("a tangential update became the answer, or lost its source")
	}
	if compareUpdate(query, input, -1, 2)[0].PossibleUpdate == "" || compareUpdate("Can we book the garden?", input, -8, 3)[0].PossibleUpdate == "" {
		t.Fatal("lost plausible update or authorization warning")
	}
	for _, text := range []string{"Correction. Garden tours take 60 minutes.", "Garden tours are on hold.", "Garden tours have been cancelled."} {
		input[0].updatePassage = text
		if compareUpdate(query, input, -7, 3)[0].PossibleUpdate == "" {
			t.Fatalf("lost explicit update %q", text)
		}
	}
}

func TestCompareReplyBoundToProvidedBatch(t *testing.T) {
	m := localMessage{Mode: "compare", Passages: []string{"a", "b"}}
	r := localReply{Hits: []int{}, Scores: []float64{-2, 1}}
	if !r.valid(m, 0) || r.valid(localMessage{Mode: "prepare"}, 0) {
		t.Fatal("reply in wrong operation")
	}
	for _, bad := range []localReply{
		{Hits: []int{}, Scores: []float64{-2}},
		{Hits: []int{}, Scores: []float64{0, 0, 0}},
		{Hits: []int{}, Scores: r.Scores, Unfamiliar: true},
		{Hits: []int{1}, Scores: r.Scores},
	} {
		if bad.valid(m, 0) {
			t.Fatal("unexpected comparison accepted")
		}
	}
}

func TestSecondaryUpdateStaysWithItsClaim(t *testing.T) {
	first := convertFact(dream.Page{}, dream.Fact{Text: "The map is available."})
	second := convertFact(dream.Page{}, dream.Fact{Text: "The brochure was approved."})
	second.PossibleUpdate = "memory:latest"
	second.updatePassage = "Brochure approval was revoked."
	var b strings.Builder
	writeInsights(&b, []insight{first, second})
	got := b.String()
	a, c, d := strings.Index(got, first.Text), strings.Index(got, second.updatePassage), strings.Index(got, second.Text)
	if a < 0 || c < a || d < c || !strings.Contains(got, "memory:latest") {
		t.Fatalf("warning did not precede the right claim: %s", got)
	}
}
