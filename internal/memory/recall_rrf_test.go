package memory

import "testing"

func f64(v float64) *float64 { return &v }

// fuseRRF must combine the vector and FTS result lists by Reciprocal Rank
// Fusion: an item that appears in BOTH lists should outrank items that appear
// in only one, and ordering within a single list is preserved by rank.
func TestFuseRRF_AgreementWins(t *testing.T) {
	vector := []MemoryHit{
		{ID: "A", Distance: f64(0.1)},
		{ID: "B", Distance: f64(0.2)},
	}
	fts := []MemoryHit{
		{ID: "B"},
		{ID: "C"},
	}

	got := fuseRRF(vector, fts, 5)

	if len(got) != 3 {
		t.Fatalf("want 3 fused hits, got %d", len(got))
	}
	// B is in both lists → highest RRF score → first.
	if got[0].ID != "B" {
		t.Errorf("want B first (appears in both lists), got %q", got[0].ID)
	}
	// A (vector rank 0) beats C (fts rank 1).
	if got[1].ID != "A" || got[2].ID != "C" {
		t.Errorf("want order [B A C], got [%s %s %s]", got[0].ID, got[1].ID, got[2].ID)
	}
}

// #4: an FTS-only hit must NOT report a fabricated distance of 0 (which reads
// as "perfectly similar"). Vector hits keep their real cosine distance.
func TestFuseRRF_DistanceProvenance(t *testing.T) {
	vector := []MemoryHit{{ID: "A", Distance: f64(0.1)}, {ID: "B", Distance: f64(0.2)}}
	fts := []MemoryHit{{ID: "B"}, {ID: "C"}}

	got := fuseRRF(vector, fts, 5)
	byID := map[string]MemoryHit{}
	for _, h := range got {
		byID[h.ID] = h
	}

	if byID["A"].Distance == nil || *byID["A"].Distance != 0.1 {
		t.Errorf("vector-only hit A should keep distance 0.1, got %v", byID["A"].Distance)
	}
	if byID["B"].Distance == nil || *byID["B"].Distance != 0.2 {
		t.Errorf("both-list hit B should keep its vector distance 0.2, got %v", byID["B"].Distance)
	}
	if byID["C"].Distance != nil {
		t.Errorf("fts-only hit C must have nil distance (not a fabricated 0), got %v", *byID["C"].Distance)
	}
	// Every fused hit should carry a positive RRF score.
	for _, h := range got {
		if h.Score <= 0 {
			t.Errorf("hit %q has non-positive RRF score %v", h.ID, h.Score)
		}
	}
}

func TestFuseRRF_DedupAndTruncate(t *testing.T) {
	vector := []MemoryHit{{ID: "A", Distance: f64(0.1)}, {ID: "B", Distance: f64(0.2)}, {ID: "C", Distance: f64(0.3)}}
	fts := []MemoryHit{{ID: "B"}, {ID: "A"}, {ID: "D"}}

	got := fuseRRF(vector, fts, 2)
	if len(got) != 2 {
		t.Fatalf("want truncation to k=2, got %d", len(got))
	}
	seen := map[string]bool{}
	for _, h := range got {
		if seen[h.ID] {
			t.Fatalf("duplicate id %q in fused output", h.ID)
		}
		seen[h.ID] = true
	}
}

// With no embedder, the vector list is empty — fusion degrades to the FTS
// ordering, with no fabricated distances.
func TestFuseRRF_FTSOnly(t *testing.T) {
	fts := []MemoryHit{{ID: "X"}, {ID: "Y"}, {ID: "Z"}}
	got := fuseRRF(nil, fts, 5)
	if len(got) != 3 || got[0].ID != "X" || got[2].ID != "Z" {
		t.Fatalf("fts-only fusion should preserve order [X Y Z], got %v", got)
	}
	for _, h := range got {
		if h.Distance != nil {
			t.Errorf("fts-only hit %q should have nil distance", h.ID)
		}
	}
}

func TestRankListsDistinctVotes(t *testing.T) {
	a, b := MemoryHit{ID: "a"}, MemoryHit{ID: "b"}
	lists := []rankedList{
		{name: "keyword", hits: []MemoryHit{a, a, b}},
		{name: "graph", hits: []MemoryHit{b, b}, via: map[string]string{"b": "tool:camera"}},
	}
	hits := rankLists(lists, RecallQuery{K: 1, Explain: true}, now())
	if len(hits) != 1 || hits[0].ID != "b" || len(hits[0].Signals) != 2 || hits[0].Signals[0].Rank != 2 || hits[0].Signals[1].Via != "tool:camera" {
		t.Fatalf("duplicate votes or early cutoff: %+v", hits)
	}
	if hits[0].Score != 1.0/(rrfK+1)+1.0/rrfK {
		t.Fatalf("unexpected score %v", hits[0].Score)
	}
	minimal := rankLists(lists, RecallQuery{}, now())
	if len(minimal) != 2 || minimal[0].Signals != nil || minimal[0].Score != hits[0].Score {
		t.Fatal("explaining must not change ranking")
	}
}

func TestRankListsValidity(t *testing.T) {
	at := now()
	old := MemoryHit{ID: "old", ValidUntil: &at}
	current := MemoryHit{ID: "current"}
	lists := []rankedList{{name: "keyword", hits: []MemoryHit{old, current}}}
	hits := rankLists(lists, RecallQuery{}, at)
	if hits[0].ID != "current" || !hits[1].Historical {
		t.Fatalf("expected current first: %+v", hits)
	}
	hits = rankLists(lists, RecallQuery{Before: &FlexDate{Time: at}}, at)
	if hits[0].ID != "old" || !hits[0].Historical {
		t.Fatalf("explicit window should preserve order and validity: %+v", hits)
	}
	lists = append(lists, rankedList{name: "graph", hits: []MemoryHit{old}})
	if rankLists(lists, RecallQuery{}, at)[0].ID != "old" {
		t.Fatal("a weak current match hid a much stronger historical one")
	}
	_, err := new(Store).Recall(t.Context(), RecallQuery{Query: "topic", Since: &FlexDate{Time: at}, Before: &FlexDate{Time: at}})
	if err == nil {
		t.Fatal("accepted an empty interval")
	}
}

func TestCitationFilter(t *testing.T) {
	hits := []MemoryHit{{ID: "a", Memory: "How should we lay out the UI?"}, {ID: "b", Memory: "How should we change the UI?"}}
	if len(citationPairs("How should we paint the car?", hits)) != 0 {
		t.Fatal("question words linked an unrelated finding")
	}
	if len(citationPairs("UI", hits)) == 0 {
		t.Fatal("lost a short topic")
	}
	hits[1].Memory = hits[0].Memory
	if len(citationPairs("UI", hits)) != 0 {
		t.Fatal("duplicate wording counted twice")
	}
}

func TestCitationsKeepRolesSeparate(t *testing.T) {
	const question = "What time does the museum shuttle leave?"
	a := MemoryHit{ID: "new", Memory: "Try the museum shuttle at eight."}
	b := MemoryHit{ID: "old", Memory: "The museum shuttle departs at nine."}
	change := Finding{Kind: "change", Scope: "Museum shuttle", Sources: []string{"new"}, Earlier: []string{"old"}}
	conflict := Finding{Kind: "conflict", Scope: "Museum shuttle", Sources: []string{"new"}, Contrary: []string{"old"}}
	exception := Finding{Kind: "report", Scope: "Museum shuttle", Sources: []string{"new"}, Exceptions: []string{"old"}}
	for role, f := range map[string]Finding{"earlier": change, "contrary": conflict, "exception": exception} {
		for _, hits := range [][]MemoryHit{{a, b}, {b, a}} {
			rows := selectCitations(question, citationPairs(question, hits), []Finding{f})
			want := CitationMatch{Source: "new", Related: "old", Role: role}
			if len(rows) != 1 || rows[0].Via == nil || *rows[0].Via != want {
				t.Fatalf("expected %v, got %+v", want, rows)
			}
		}
	}
	pair := []MemoryHit{a, b}
	extra := []MemoryHit{{ID: "c", Memory: "Parking"}, {ID: "d", Memory: "Museum shop"}}
	for _, tc := range []struct {
		query string
		hits  []MemoryHit
		rows  []Finding
	}{
		{question, pair, []Finding{change, conflict}}, // ambiguous
		{"museum hours", pair, []Finding{change}},     // name only
		{question, []MemoryHit{a}, []Finding{change}},
		{question, append(extra, a, b), []Finding{change}}, // both low ranked
		{question, pair, []Finding{{Sources: []string{"other"}, Earlier: []string{"old", "new"}, Scope: change.Scope}}},
		{"cost for 42 tickets", []MemoryHit{{ID: "new", Memory: "42 now"}, {ID: "old", Memory: "Some 42 tickets"}},
			[]Finding{{Sources: change.Sources, Earlier: change.Earlier, Scope: "cost for 42 tickets"}}},
	} {
		if got := selectCitations(tc.query, citationPairs(tc.query, tc.hits), tc.rows); len(got) != 0 {
			t.Fatalf("unexpected association for %+v: %+v", tc, got)
		}
	}
	// A pair that jointly supports a review retains the established route.
	together := Finding{Kind: "pattern", Sources: []string{"new", "old"}}
	got := selectCitations(question, citationPairs(question, pair), []Finding{change, together})
	want := CitationMatch{Source: "new", Related: "old", Role: "support"}
	if len(got) != 1 || got[0].Kind != "pattern" || got[0].Via == nil || *got[0].Via != want {
		t.Fatalf("expected joint support, got %+v", got)
	}
}

func TestEvidenceFocus(t *testing.T) {
	change := Finding{Sources: []string{"a", "b"}, Earlier: []string{"old"}, Exceptions: []string{"other", "same"}}
	bodies := map[string]string{"a": "first catalog", "b": "second catalog", "other": "different log", "same": "third catalog"}
	check := func(query string, wantOther bool, extra ...Finding) {
		t.Helper()
		findings := append([]Finding{change}, extra...)
		list := linkedEvidence(findings, 25)
		for i, h := range list.hits {
			list.hits[i].Memory = bodies[h.ID]
		}
		list.focusExceptions(query, findings)
		ids := map[string]bool{}
		for _, h := range list.hits {
			ids[h.ID] = true
		}
		if ids["old"] || ids["other"] != wantOther || !ids["same"] || !ids["a"] || !ids["b"] || len(change.Exceptions) != 2 {
			t.Fatalf("wrong evidence for %q: %v", query, ids)
		}
	}
	check("what about the catalog?", false)
	check("layout", true)
	check("catalog", true, Finding{Sources: []string{"other"}})
	check("catalog", true, Finding{Sources: []string{"b"}, Contrary: []string{"other"}})
}

func TestLocalQuestionKeepsSourcesAheadOfHubMentions(t *testing.T) {
	a, b, c, d, e := MemoryHit{ID: "A"}, MemoryHit{ID: "B"}, MemoryHit{ID: "C"}, MemoryHit{ID: "D"}, MemoryHit{ID: "E"}
	direct := directLists(nil, []MemoryHit{e}, []MemoryHit{a, b, c, d})
	graph := rankedList{name: "graph", hits: []MemoryHit{e, c}, via: map[string]string{"C": "project:park"}}
	q := RecallQuery{K: 4, Explain: true}
	got := rankRecall(direct, graph, rankedList{}, q, now())
	if len(got) != 4 || got[0].ID != "A" || got[1].ID != "B" || got[2].ID != "C" || got[3].ID != "E" || len(got[2].Signals) != 2 || got[2].Signals[1].Via != "project:park" {
		t.Fatalf("direct answers or expansion lost: %+v", got)
	}
	q.K = 1
	if got = rankRecall(direct, graph, rankedList{}, q, now()); len(got) != 1 || got[0].ID != "A" {
		t.Fatal("short page")
	}
	graph.exactEntity = true
	if got = rankRecall(direct, graph, rankedList{}, q, now()); got[0].ID == "A" {
		t.Fatal("exact entity lookup lost its graph vote")
	}
	graph.exactEntity = false
	review := rankedList{name: "evidence", hits: []MemoryHit{d}}
	if got = rankRecall(direct, graph, review, q, now()); got[0].ID != "D" {
		t.Fatal("reviewed source hidden")
	}
}

func TestDetailedQuestionKeepsLocalMatchesAndAddsEvidence(t *testing.T) {
	var primary []MemoryHit
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		primary = append(primary, MemoryHit{ID: id})
	}
	direct := directLists(nil, nil, primary)
	review := rankedList{name: "evidence", hits: []MemoryHit{primary[3], {ID: "review"}}}
	graph := rankedList{name: "graph", hits: []MemoryHit{{ID: "neighbor"}, primary[4]}}
	q := RecallQuery{Query: "Which chart layout was chosen for Gallery on the small display?", K: 7, Explain: true}
	got := rankRecall(direct, graph, review, q, now())
	for i, row := range primary {
		if got[i].ID != row.ID {
			t.Errorf("direct rank %d changed to %s", i+1, got[i].ID)
		}
	}
	if len(got) != 7 || len(got[3].Signals) != 2 || len(got[4].Signals) != 2 {
		t.Errorf("lost paths: %+v", got)
	}
	// Explicit lookups still follow the entity even if it has a long name.
	graph.exactEntity = true
	q.Query = "Gallery On The Hill"
	if page := rankRecall(direct, graph, review, q, now()); page[0].ID == "a" {
		t.Error("ignored explicit relationship")
	}
}

func TestPreferCorrectionOverWhatItReplaced(t *testing.T) {
	claim := RecallFinding{Finding: Finding{Kind: "correction", Sources: []string{"now"}, Earlier: []string{"old"}}, Relation: &Relation{}}
	hits := []MemoryHit{{ID: "old"}, {ID: "now"}}
	if includeSupport(hits, claim, 1) != "now" || hits[0].ID != "now" {
		t.Fatal("obsolete account before its explicit correction")
	}
}
