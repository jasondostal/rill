package memory

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestReplayCutoff(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	at := func(n int) time.Time { return start.Add(time.Duration(n) * time.Second) }
	events := []replayEvent{
		{ID: "e1", At: at(1), MemoryID: "a", Action: "capture", Body: "original", Model: "m1"},
		{ID: "e2", At: at(2), MemoryID: "b", Action: "capture", Body: "private", Project: "other"},
		{ID: "e3", At: at(3), MemoryID: "a", Action: "edit", Patch: `{"memory":"new","project":"demo","pinned":true,"due":"2026-01-02"}`, Model: "m2"},
		{ID: "e4", At: at(4), MemoryID: "a", Action: "edit", Patch: `{"outcome":" complete "}`},
		{ID: "e5", At: at(5), MemoryID: "a", Action: "edit", Patch: `{"outcome":"","due":"","open":true,"pinned":false,"project":""}`},
		{ID: "e6", At: at(6), MemoryID: "a", Action: "edit", Patch: `{"memory":"later retelling"}`},
	}
	replay := func(before int, projects ...string) *ReplayPacket {
		t.Helper()
		p, err := (ReplayQuery{Before: at(before), Projects: projects}).replay(events)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if len(replay(1).Notes) != 0 {
		t.Fatal("included boundary")
	}
	before := replay(3)
	if len(before.Notes) != 1 || before.Notes[0].Memory != "original" || before.Notes[0].Author != "m1" {
		t.Fatalf("original: %+v", before)
	}
	if len(replay(4, "demo").Notes) != 0 || len(replay(5).Notes) != 0 {
		t.Fatal("snooze or project move leaked")
	}
	closed := replay(5, "demo")
	if len(closed.Notes) != 1 || !slices.Equal(closed.Inputs[0].Events, []string{"e1", "e3", "e4"}) {
		t.Fatal("bad lineage")
	}
	m := closed.Notes[0]
	if m.Open || !m.Pinned || m.Outcome != "complete" || m.Author != "m2" || m.Memory != "new" || !m.ClosedAt.Equal(at(4)) {
		t.Fatalf("closed: %+v", m)
	}
	multi := replay(6, "other", "")
	if multi.ID != replay(6, "", "other", "other").ID || len(multi.Notes) != 2 {
		t.Fatal("inconsistent union")
	}
	m = multi.Notes[1]
	if !m.Open || m.Pinned || m.Outcome != "" || m.DueAt != nil || m.ClosedAt != nil || m.Memory != "new" {
		t.Fatalf("reopened: %+v", m)
	}
	events = events[:2]
	if before.ID != replay(3).ID {
		t.Fatal("future events influenced digest")
	}
}

func TestReplaySnapshot(t *testing.T) {
	at := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	q := ReplayQuery{Before: at}
	known := `{"id":"memory:a","summary":"Earlier","details":"detail","created_at":"2026-01-01T00:00:00Z","updated_at":"2026-02-01T00:00:00Z","is_active":true}`
	edited := `{"id":"memory:b","summary":"Contains the answer","created_at":"2026-01-03T00:00:00Z","updated_at":"2026-03-01T00:00:00Z","is_active":true}`
	inactive := `{"id":"memory:c","is_active":false}`
	read := func(rows ...string) (*ReplayPacket, error) {
		return ReplaySnapshot(strings.NewReader("["+strings.Join(rows, ",")+"]"), q)
	}
	p, err := read(known, edited, inactive)
	if err != nil || !p.Approximate || len(p.Notes) != 1 || p.Notes[0].Memory != "Earlier\n\ndetail" {
		t.Fatalf("legacy snapshot: %+v %v", p, err)
	}
	if baseline, err := read(known); err != nil || p.ID != baseline.ID {
		t.Fatal("omitted rows changed fingerprint")
	}
	for _, invalid := range []string{
		known,
		strings.Replace(edited, `"updated_at":"2026-03-01T00:00:00Z",`, "", 1),
		strings.Replace(edited, `"is_active":true`, `"caller":"private"`, 1),
		strings.Replace(edited, "2026-03-01", "2025-01-01", 1),
	} {
		if _, err := read(known, invalid); err == nil {
			t.Fatal("accepted unsafe legacy snapshot")
		}
	}
}

func TestReplayInvalidInput(t *testing.T) {
	for _, q := range []ReplayQuery{{}, {Before: time.Now().Add(time.Hour)}} {
		if q.validate() == nil {
			t.Fatal("accepted invalid cutoff")
		}
	}
	q := ReplayQuery{Before: time.Now()}
	e := replayEvent{At: q.Before.Add(-time.Minute), ID: "first", MemoryID: "m", Action: "capture", Body: "note"}
	for _, patch := range []string{`{"due":"invalid"}`, `{"unexpected":true}`, `{}`, `null`, `{"memory":""}`} {
		edit := replayEvent{At: e.At.Add(time.Second), ID: "edit", MemoryID: "m", Action: "edit", Patch: patch}
		if _, err := q.replay([]replayEvent{e, edit}); err == nil {
			t.Fatalf("accepted bad edit %s", patch)
		}
	}
	if _, err := q.replay([]replayEvent{e, e}); err == nil {
		t.Fatal("accepted ambiguous order")
	}
}

func TestReplayArchive(t *testing.T) {
	dir := t.TempDir()
	save := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	row := func(id int, date, content string) string {
		return fmt.Sprintf(`{"id":%d,"content":%q,"project":"demo","created_at":%q}`, id, content, date)
	}
	earlier := "2026-02-01T15:00:00+01:00"
	boundary := "2026-02-01T14:00:01Z"
	save("example-export-latest.json", "["+row(2, earlier, "A")+","+row(1, earlier, "A")+"]")
	delta := "example-export-delta-01.json"
	save(delta, "["+row(3, boundary, "answer")+"]")
	hashes := map[string]string{}
	for k, v := range map[string]string{"1": "A", "2": "A", "3": "answer"} {
		hashes[k] = fmt.Sprintf("%x", sha256.Sum256([]byte(v)))
	}
	b, _ := json.Marshal(hashes)
	save("content_hashes.json", string(b))
	at, _ := time.Parse(time.RFC3339, boundary)
	q := ReplayQuery{Before: at, Projects: []string{"demo"}}
	p, err := ReplayArchive(dir, q)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Approximate || len(p.Inputs) != 2 || len(p.Notes) != 1 || p.Notes[0].ID != "archive:1" || p.Inputs[1].SameTextAs != "archive:1" {
		t.Fatalf("bad replay: %+v", p)
	}
	draft := DreamOutput{Model: "fixture", Findings: []Finding{{Kind: "report", Scope: "trial", Section: "decisions", Text: "supported", Sources: []string{"archive:1"}}}}
	if err := p.ValidateDraft(p.ID, draft); err != nil {
		t.Fatal(err)
	}
	if p.ValidateDraft("different", draft) == nil {
		t.Fatal("accepted changed evidence")
	}
	draft.Findings[0].Contrary = []string{"archive:1"}
	if p.ValidateDraft(p.ID, draft) == nil {
		t.Fatal("accepted conflicting citation")
	}
	draft.Findings[0].Contrary = []string{"archive:2"}
	if p.ValidateDraft(p.ID, draft) == nil {
		t.Fatal("accepted hidden duplicate")
	}
	draft.Findings[0].Contrary = []string{"archive:3"}
	if p.ValidateDraft(p.ID, draft) == nil {
		t.Fatal("accepted future citation")
	}
	for _, bad := range []string{"[]", "[" + row(3, boundary, "changed") + "]", "[" + row(1, earlier, "A") + "]"} {
		save(delta, bad)
		if _, err := ReplayArchive(dir, q); err == nil {
			t.Fatal("accepted invalid archive")
		}
	}
}
