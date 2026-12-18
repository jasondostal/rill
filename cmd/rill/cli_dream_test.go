package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/jasondostal/rill/internal/memory"
)

func TestReplayEvidenceUsesSnapshot(t *testing.T) {
	const passage = "a printed card showing the next date and time at each location"
	packet := &memory.ReplayPacket{
		ID: "replay:fixture", Approximate: true, Cutoff: time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC),
		Notes: []memory.MemoryRow{{ID: "a", Memory: "January. " + passage}, {ID: "b", Memory: "Earlier draft."}},
	}
	draft := &memory.DreamOutput{Model: "local", Findings: []memory.Finding{{
		Kind: "change", Scope: "display", Text: "They adopted " + strings.ToUpper(passage),
		Sources: []string{"a"}, Earlier: []string{"b"},
	}}}
	var out bytes.Buffer
	if err := replayEvidence(&out, packet, draft); err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{"approximate=true", "Earlier · b", "Support · a", "January.", "Review shared wording"} {
		if !strings.Contains(out.String(), fragment) {
			t.Fatalf("missing %q in %s", fragment, out.String())
		}
	}
	if sharesPassage("one two three", "one two three") || sharesPassage(passage, "unrelated report") {
		t.Fatal("flagged short or unrelated text")
	}
	out.Reset()
	packet.Notes = packet.Notes[1:]
	if err := replayEvidence(&out, packet, draft); err == nil || out.Len() != 0 {
		t.Fatal("rendered a partial review")
	}
}
