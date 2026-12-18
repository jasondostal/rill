package memory

import (
	"errors"
	"slices"
	"testing"
	"time"
)

func TestTaskSelectsTransientReviewsOnly(t *testing.T) {
	durable := []Finding{
		{Section: "identity"}, {Section: "working_relationship"}, {Section: "preferences"},
		{Section: "project_state"}, {Section: "decisions"}, {Section: "questions"},
	}
	e := publishedEvidence{findings: directFindings(slices.Concat(durable, []Finding{
		{Section: "current_events", Scope: "Museum access", Sources: []string{"a"}},
		{Section: "recent_developments", Scope: "Price", Text: "Museum tickets", Earlier: []string{"b"}},
		{Section: "current_events", Scope: "Museum shuttle", Exceptions: []string{"c"}},
		{Section: "current_events", Scope: "Hours", Text: "Museum hours", Contrary: []string{"d"}},
		{Section: "current_events", Scope: "Orchard", Sources: []string{"e"}},
		{Section: "current_events", Scope: "Museum shuttle", Sources: []string{"f"}},
		{Section: "current_events", Scope: "1.2", Sources: []string{"c"}},
	}))}
	hits := []MemoryHit{{ID: "a"}, {ID: "b"}, {ID: "c"}, {ID: "d"}, {ID: "e"}, {ID: "f"}}
	for task, want := range map[string]string{
		"Where are the museum tickets?": "Price",
		"Details about museum access":   "Museum access",
		"Where is the museum shuttle?":  "Museum shuttle",
		"Confirm museum hours":          "Hours",
		"Orchard":                       "Orchard",
		"Which museum?":                 "",
		"Do we have a new venue?":       "",
		"Details about 1.2":             "",
	} {
		focused := e.forTask(task, hits).findings
		for i, f := range durable {
			if len(focused) <= i || focused[i].Section != f.Section {
				t.Fatalf("lost standing context %s", f.Section)
			}
		}
		events := focused[len(durable):]
		if want == "" && len(events) != 0 || want != "" && (len(events) != 1 || events[0].Scope != want) {
			t.Fatalf("for %q got %+v, wanted %q", task, events, want)
		}
	}
	if len(e.forTask("Orchard", nil).findings) != len(durable) || len(e.findings) != len(durable)+7 {
		t.Fatal("an empty task result should leave standing context and the original review intact")
	}
}

func TestReviewUsesAnIndependentSourceOnlyOnceAfterAChange(t *testing.T) {
	at := time.Date(2026, 4, 5, 0, 0, 0, 0, time.UTC)
	later := at.Add(time.Second)
	item := Finding{RunID: "review", Project: "art", Sources: []string{"old"}, Kind: "report"}
	e := publishedEvidence{
		runs:     map[string]*DreamRun{"art": {ID: "review", Project: "art", Cutoff: at}},
		outside:  map[string]map[string]time.Time{"review": {"latest": later}},
		findings: directFindings([]Finding{item}),
	}
	current := MemoryHit{ID: "latest", Project: "art", CreatedAt: later.Format(time.RFC3339Nano), UpdatedAt: later.Format(time.RFC3339Nano)}
	first := MemoryHit{ID: "old", Project: "art"}
	check := func(hits []MemoryHit, flag []string, newer bool, want string) {
		t.Helper()
		out, votes := e.compareDirect(hits, flag)
		if len(out) != 1 || !out[0].EvidenceThrough.Equal(at) || !slices.Equal(out[0].Sources, e.findings[0].Sources) ||
			slices.Contains(out[0].NewerEvidence, "latest") != newer ||
			(out[0].PossibleUpdate == "latest") != (want == "update") || (out[0].DirectMatch == "latest") != (want == "compare") ||
			(len(votes) == 1) != (want == "vote") {
			t.Fatalf("reports %+v votes %+v", out, votes)
		}
	}
	pair := []MemoryHit{current, first}
	flag := []string{"old"}
	check(pair, flag, true, "update")
	check(pair, nil, true, "compare")
	check(pair, []string{"elsewhere"}, true, "compare")
	check([]MemoryHit{first, current}, flag, true, "vote")
	check(nil, flag, false, "vote")
	// A report can introduce a missing citation. A duplicate can be
	// below the requested page and still receive an extra vote.
	page := []MemoryHit{current, {ID: "a"}, {ID: "b"}, {ID: "c"}, {ID: "d"}}
	check(page, nil, true, "vote")
	check(append(page, first), nil, true, "compare")
	check(append(page[1:], first, current), nil, false, "vote")
	historical := current
	historical.Historical = true
	check([]MemoryHit{historical, first}, flag, true, "vote")
	for _, field := range []string{"scope", "cutoff", "revision", "manifest"} {
		h := current
		switch field {
		case "scope":
			h.Project = "elsewhere"
		case "cutoff":
			h.CreatedAt = at.Format(time.RFC3339Nano)
		case "revision":
			h.UpdatedAt = later.Add(time.Second).Format(time.RFC3339Nano)
		case "manifest":
			h.ID = "uncertain"
		}
		check([]MemoryHit{h, first}, flag, false, "vote")
	}
	for _, caseName := range []string{"exception", "conflict", "pattern", "change", "correction"} {
		f := item
		switch caseName {
		case "exception":
			f.Exceptions = []string{"exception"}
		case "conflict":
			f.Kind = "conflict"
			f.Contrary = []string{"contrary"}
		case "pattern":
			f.Kind = "pattern"
			f.Sources = []string{"old", "independent"}
		case "change", "correction":
			f.Kind = caseName
			f.Earlier = []string{"earlier"}
		}
		e.findings[0].Finding = f
		check(pair, flag, true, "vote")
		check(pair, nil, true, "vote")
	}
}

func TestSupportingCitationsCannotVoteForTheirOwnSearchResults(t *testing.T) {
	hits := []MemoryHit{
		{ID: "a", Memory: "Studio invitations were cream."},
		{ID: "b", Memory: "Order cream cards for the studio."},
		{ID: "c", Memory: "The studio changed stock."},
	}
	reports := []Finding{
		{Kind: "report", Sources: []string{"a", "b"}},
		{Kind: "pattern", Sources: []string{"c", "b", "extra"}},
		{Kind: "change", Sources: []string{"a", "c"}, Earlier: []string{"d"}},
		{Kind: "report", Sources: []string{"a", "b"}, Exceptions: []string{"e"}},
		{Kind: "conflict", Sources: []string{"b", "c"}, Contrary: []string{"f"}},
	}
	e := publishedEvidence{runs: map[string]*DreamRun{"": {ID: "review"}}}
	e.findings = selectCitations("studio", citationPairs("studio", hits), reports)
	got, votes := e.compareDirect(hits, nil)
	if len(got) != len(reports) || len(votes) != 4 || !slices.Equal(votes[0].Sources, []string{"extra"}) {
		t.Fatalf("missing additional evidence or duplicated source votes: %+v %+v", got, votes)
	}
	for i, pair := range [][2]string{{"a", "b"}, {"b", "c"}, {"a", "c"}, {"a", "b"}, {"b", "c"}} {
		want := CitationMatch{Source: pair[0], Related: pair[1], Role: "support"}
		if got[i].Via == nil || *got[i].Via != want || !slices.Equal(got[i].Sources, reports[i].Sources) {
			t.Fatalf("wrong route or lost a reference at %d: %+v", i, got[i])
		}
		if i >= 2 && !slices.Equal(votes[i-1].Sources, reports[i].Sources) {
			t.Fatalf("lost the separate comparison at %d: %+v", i, votes)
		}
	}
	if !slices.Equal(got[1].Sources, []string{"c", "b", "extra"}) {
		t.Fatal("filtering votes modified the underlying draft")
	}
	e.findings = directFindings(reports)
	got, votes = e.compareDirect(hits, nil)
	if len(votes) != len(reports) || got[0].Via != nil || len(votes[0].Sources) != 2 {
		t.Fatal("a direct text match lost its independent vote")
	}
}

func TestDreamValidation(t *testing.T) {
	r := DreamRun{Project: "demo", Inputs: []DreamInput{{MemoryID: "a"}, {MemoryID: "b"}}}
	for name, out := range map[string]DreamOutput{
		"no model":          {Findings: []Finding{}},
		"no findings field": {Model: "fixture"},
		"wrong scope":       {Model: "fixture", Findings: []Finding{{Kind: "report", Scope: "trial", Section: "current_events", Text: "overreach", Sources: []string{"a"}}}},
		"rule":              {Model: "fixture", Findings: []Finding{{Kind: "report", Scope: "trial", Section: "rule", Text: "new rule", Sources: []string{"a"}}}},
		"no source":         {Model: "fixture", Findings: []Finding{{Kind: "report", Scope: "trial", Section: "questions", Text: "unsupported"}}},
		"duplicate":         {Model: "fixture", Findings: []Finding{{Kind: "report", Scope: "trial", Section: "questions", Text: "recycled", Sources: []string{"a", "a"}}}},
		"ambiguous":         {Model: "fixture", Findings: []Finding{{Kind: "conflict", Scope: "trial", Section: "decisions", Text: "contradiction", Sources: []string{"b"}, Contrary: []string{"b"}}}},
		"unknown":           {Model: "fixture", Findings: []Finding{{Kind: "conflict", Scope: "trial", Section: "decisions", Text: "other", Sources: []string{"b"}, Contrary: []string{"c"}}}},
	} {
		if err := r.validate(out); !errors.Is(err, ErrInvalidPayload) {
			t.Errorf("%s accepted: %v", name, err)
		}
	}
	if err := r.validate(DreamOutput{Model: "fixture", Findings: []Finding{}}); err != nil {
		t.Fatalf("abstention: %v", err)
	}
}

func TestDreamEvidenceRoles(t *testing.T) {
	run := DreamRun{Inputs: []DreamInput{
		{MemoryID: "a"}, {MemoryID: "b"}, {MemoryID: "c"}, {MemoryID: "copy", SameTextAs: "a"},
	}}
	check := func(want bool, f Finding) {
		t.Helper()
		f.Section, f.Text = "preferences", "Interpretation"
		err := run.validate(DreamOutput{Model: "fixture", Findings: []Finding{f}})
		if (err == nil) != want {
			t.Errorf("want valid=%v for %+v, got %v", want, f, err)
		}
	}
	a, b, c := []string{"a"}, []string{"b"}, []string{"c"}
	for _, kind := range []string{"change", "correction"} {
		check(true, Finding{Kind: kind, Scope: "topic", Earlier: a, Sources: b, Exceptions: c})
		check(false, Finding{Kind: kind, Scope: "topic", Sources: b})
		check(false, Finding{Kind: kind, Scope: "topic", Earlier: a, Sources: b, Exceptions: a})
	}
	for _, kind := range []string{"pattern", "relationship"} {
		check(true, Finding{Kind: kind, Scope: "topic", Sources: []string{"a", "b"}})
		check(false, Finding{Kind: kind, Scope: "topic", Sources: a, Exceptions: c})
		check(false, Finding{Kind: kind, Scope: "topic", Sources: []string{"a", "copy"}})
	}
	check(true, Finding{Kind: "conflict", Scope: "topic", Sources: a, Contrary: b})
	check(false, Finding{Kind: "conflict", Scope: "topic", Sources: a, Exceptions: b})
	check(false, Finding{Kind: "report", Scope: "topic", Sources: a, Earlier: b})
	check(false, Finding{Kind: "report", Scope: "topic", Sources: a, Contrary: b})
	check(false, Finding{Kind: "report", Scope: "topic", Sources: a, Exceptions: []string{"unknown"}})
	check(false, Finding{Kind: "report", Scope: " ", Sources: a})
	check(false, Finding{Kind: "prediction", Scope: "topic", Sources: a})
}
