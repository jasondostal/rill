package memory

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestStandaloneStartupRequests(t *testing.T) {
	for _, task := range []string{
		"orient()", "Please orient me.", "Can you orient?", "Could you please run orient?",
		"Get oriented, please", "STARTING a fresh session", "New session.",
		"I just started a session and have no task yet.", "We have no specific task yet",
		"What are we working on right now?", "What have I been working on lately?",
		"Where did we leave off?", "Could you pick up where we left off?", "Catch me up!",
	} {
		if !startupOnly(task) {
			t.Errorf("searched without a subject: %q", task)
		}
	}
	for _, task := range []string{
		"How does orient work?", "Can you orient me on the project?", "orient() results",
		"New session timeout", "starting a session on a phone", "When did the session start?",
		"No task yet for the museum?", "No task assigned", "Orient Express", `"orient"`,
		"Please orient. Which version shipped?", "orient\ncheck the rollout", "Help me get oriented in Paris",
		"What are we working on for the opening?", "What were we working on in March?",
		"Where did we leave off with the lighthouse?", "Catch me up on the forecast",
	} {
		if startupOnly(task) {
			t.Errorf("dropped a real task: %q", task)
		}
	}
}

func TestDirectWordingDoesNotDemoteHistoricalRecords(t *testing.T) {
	expired := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	hits := []MemoryHit{{ID: "match", ValidUntil: &expired}, {ID: "other"}}
	for _, strategy := range []string{"literal", "text", "auto", ""} {
		query := RecallQuery{Strategy: strategy, K: 1}
		got := rankLists([]rankedList{{name: "keyword", hits: hits}}, query, expired.Add(time.Hour))
		if query.wordSearch() {
			if len(got) != 1 || got[0].ID != "match" || !got[0].Historical {
				t.Fatalf("%q lost original match order or historical flag: %+v", strategy, got)
			}
		} else if len(got) != 1 || got[0].ID != "other" {
			t.Fatalf("%q lost current-record preference: %+v", strategy, got)
		}
	}
}

func TestUnknownStrategyRejectedBeforeRetrieval(t *testing.T) {
	if _, err := new(Store).Recall(t.Context(), RecallQuery{Query: "test", Strategy: "typo"}); err == nil {
		t.Fatal("invalid strategy accepted")
	}
}

func TestQuestionKeywords(t *testing.T) {
	for _, trial := range []struct {
		q    string
		want []string
	}{
		{"Museum lamp", []string{"Museum lamp"}},
		{"no bodies", []string{"no bodies"}},
		{"Atlas 1.2", []string{"Atlas 1.2"}},
		{"What is Atlas?", []string{"atlas"}},
		{"Is this the Atlas 1.2.1 beta for Atlas?", []string{"atlas", "1.2.1", "beta"}},
		{"How do we track café sales on 火星?", []string{"track", "café", "sales", "火星"}},
		{"the or a", nil},
		{"?", nil},
		{"", nil},
	} {
		if got := keywordTerms(trial.q); !slices.Equal(got, trial.want) {
			t.Errorf("%q got %v want %v", trial.q, got, trial.want)
		}
	}
	words := []string{}
	for i := range 50 {
		words = append(words, fmt.Sprintf("item%d", i))
	}
	if got := keywordTerms(strings.Join(words, " ")); !slices.Equal(got, words[:maxKeywordTerms]) {
		t.Fatalf("unbounded plan %v", got)
	}
}

func TestKeywordSQL(t *testing.T) {
	q := RecallQuery{Project: "film", Author: "jane"}
	stmt := keywordSQL([]string{"atlas", "light box"}, 5, q.where(""))
	for n := 1; n <= 8; n++ {
		if strings.Count(stmt, fmt.Sprintf("@%d@", n)) != 1 || strings.Count(stmt, fmt.Sprintf("search::score(%d)", n)) != 1 {
			t.Fatalf("unpaired reference %d in %s", n, stmt)
		}
	}
	if !strings.Contains(stmt, ") AND "+q.where("")) || !strings.Contains(stmt, "ORDER BY fts_score DESC, id ASC LIMIT 5;") {
		t.Fatal(stmt)
	}
	raw := "a\"b'c"
	if q := keywordSQL([]string{raw}, 5, "is_active = true"); strings.Count(q, EscapeStr(raw)) != 4 {
		t.Fatal(q)
	}
}

func TestTaskEvidenceOrderingAndClips(t *testing.T) {
	first := "Use an amber lamp."
	second := "The style is now " + strings.Repeat("🌊", 120)
	var b strings.Builder
	writeTaskHits(&b, []MemoryHit{
		{ID: "memory:late", Memory: second, CreatedAt: "2026-01-10T06:01:00Z"},
		{ID: "memory:early", Summary: first, CreatedAt: "2026-01-02T01:00:00Z"},
	}, 60)
	got := b.String()
	if strings.Index(got, "memory:late") >= strings.Index(got, "memory:early") || !strings.Contains(got, first) ||
		!strings.Contains(got, "2026-01-10 [rank 1") || !strings.Contains(got, "…") || strings.Contains(got, "�") {
		t.Fatalf("incorrect ranking, filing date or clipping: %s", got)
	}
	if n := strings.Count(got, "🌊"); n != 60-len(first)-len("The style is now ")-1 {
		t.Fatalf("bad redistribution: %d", n)
	}
}

func TestBriefingReservesRoomForLeadingEvidence(t *testing.T) {
	hits := make([]MemoryHit, 5)
	for j := range hits {
		hits[j] = MemoryHit{ID: fmt.Sprintf("memory:note%d", j), Memory: strings.Repeat(string(rune('α'+j)), 1000)}
	}
	var b strings.Builder
	writeTaskHits(&b, hits, 2600)
	for j, want := range []int{600, 600, 600, 400, 400} {
		got := strings.Count(b.String(), string(rune('α'+j))) + 1 // ellipsis
		if got != want {
			t.Errorf("rank %d got %d characters, want %d", j+1, got, want)
		}
	}
}

func TestTaskBriefingCompleteNotesAndPreviews(t *testing.T) {
	hits := make([]MemoryHit, taskPrimary+taskLeads)
	for j := range hits {
		hits[j] = MemoryHit{ID: fmt.Sprintf("memory:source%d", j), Memory: strings.Repeat(string(rune('α'+j)), 1800) + fmt.Sprintf(" end%d", j)}
	}
	var b strings.Builder
	writeTaskHits(&b, hits, taskEvidenceChars)
	for j := range hits {
		if strings.Contains(b.String(), fmt.Sprintf("end%d", j)) != (j < taskPrimary) {
			t.Fatalf("wrong source length for rank %d", j+1)
		}
	}
	if strings.Count(b.String(), "…") != taskLeads {
		t.Fatal("previews should indicate clipping")
	}
	b.Reset()
	for j := range hits {
		hits[j].Memory = strings.Repeat("🌊", taskEvidenceChars)
	}
	writeTaskHits(&b, hits, taskEvidenceChars)
	if strings.Count(b.String(), "🌊")+len(hits) != taskEvidenceChars {
		t.Fatal("large text exceeds limit or lost space")
	}
}

func TestBriefingNeedsEvidence(t *testing.T) {
	hits := []MemoryHit{
		{Project: "museum", Memory: "The lamp in the lobby has been repaired."},
		{Project: "parks.example", Memory: "We approved the new park lights plan."},
	}
	for _, tc := range []struct {
		task, project string
		ok            bool
	}{
		{"What is the latest plan for lights at the park?", "", true},
		{"What is our plan for the spare printer cartridge?", "", false},
		{"Are new lights approved for AzureFern?", "", false},
		{"Which lamp was in the museum?", "", true},
		{"What did we decide about the lobby lamp?", "", true},
		{"What did we decide about the lobby carpet?", "", false},
		{"For AzureFern what was the lights plan at Parks?", "", true},
		{"Do we have a previous plan for this?", "museum", true},
		{"park lights", "", true},
		{"the or a", "", false},
	} {
		q := OrientQuery{Task: tc.task, Project: tc.project}
		terms := keywordTerms(tc.task)
		if taskMatch(q, terms, hits) != tc.ok {
			t.Errorf("unexpected gate for %q: %v", tc.task, terms)
		}
		if taskMatch(q, terms, nil) {
			t.Errorf("accepted a missing source")
		}
	}
}

func TestProjectCannotAnswerAnUnrelatedQuestion(t *testing.T) {
	hits := []MemoryHit{
		{Project: "cedar", Memory: "Cedar will publish the monthly newsletter in June."},
		{Project: "cedar", Memory: "Cedar opened its gallery on Friday."},
		{Project: "hall", Memory: "Hall already scheduled a costume parade."},
	}
	for _, q := range []string{"When is the Cedar costume parade?", "Did Cedar announce a newsletter auction?"} {
		for _, project := range []string{"", "cedar"} {
			if taskMatch(OrientQuery{Task: q, Project: project}, keywordTerms(q), hits) {
				t.Errorf("accepted a project without the requested detail: %s", q)
			}
		}
	}
	for _, q := range []string{"When will Cedar publish the monthly newsletter?", "Tell me about Cedar", "Did Cedar open its gallery on Friday?"} {
		if !taskMatch(OrientQuery{Task: q}, keywordTerms(q), hits) {
			t.Errorf("lost a real match %s", q)
		}
	}
}
