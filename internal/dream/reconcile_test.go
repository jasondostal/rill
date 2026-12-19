package dream

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestNumberedPassagesAndClaimRetirement(t *testing.T) {
	a := fixture("earlier", "The museum mailing permission remains undecided.")
	b := fixture("present", "The museum declined the mailing list.")
	b.Updated = b.Updated.Add(time.Hour)
	b.Created = b.Updated
	c := fixture("other", "The museum does guided tours.")
	parts := passages(a)
	for _, label := range []string{"p1", "p01", "p001"} {
		if v := resolvePassage(parts, label); v != a.Text {
			t.Errorf("wrong passage for %q", label)
		}
	}
	for _, label := range []string{"p2", "p0", "p1 not here", "p-1", "p0001"} {
		if v := resolvePassage(parts, label); v != "" {
			t.Errorf("fabricated citation for %q", label)
		}
	}
	prior := (Batch{Notes: []Note{a}, Targets: 1}).Page()
	old := Fact{Scope: "mailing list", Category: "open", Kind: "report", Salience: "handoff", Subject: "Museum", Predicate: "has not decided", Object: "mailing", Text: "The museum has yet to decide about mailing.", Quotes: []Quote{{a.ID, "support", a.Text}}}
	prior.Facts = []Fact{old}
	batch := Overview([]Note{a, b, c})
	batch.Prior = []Page{prior}
	page, err := Review(batch, policy(t), func(_ string, data any, name string, _ obj, _ int) (json.RawMessage, int64, error) {
		if name == "facts" {
			return []byte(`{"facts":[{"scope":"mailing","category":"decision","kind":"report","salience":"handoff","relation":{"from":"Museum","predicate":"declined","to":"mailing"},"text":"Museum declined a mailing list.","quotes":[{"id":"n3","passage":"p1","role":"support"}]}]}`), 0, nil
		}
		packet, _ := json.Marshal(data)
		if !strings.Contains(string(packet), old.Text) || !strings.Contains(string(packet), b.Text) || strings.Contains(string(packet), prior.ID) {
			t.Fatal("comparison leaked metadata or lost evidence")
		}
		return []byte(`{"reviews":{"f1":{"statement":"supported","link":"supported"}},"updates":{"old1":"f1"}}`), 0, nil
	})
	if err != nil || len(page.Revisions) != 1 || page.Revisions[0].Previous != old.Key() {
		t.Fatalf("missing or invalid revision: %#v %v", page, err)
	}
	page.Revisions = nil
	page.Facts[0].Quotes = old.Quotes
	reconcile(&page, map[string]Fact{"old1": old}, map[string]int{"f1": 0}, []comparison{{"old1", "f1"}})
	if len(page.Revisions) != 0 {
		t.Fatal("repetition overrode a decision")
	}
	prior.Inputs[0].Revision = prior.Inputs[0].Revision.Add(-time.Hour)
	if _, choices := revisionChoices(batch, policy(t)); len(choices) != 0 {
		t.Fatal("old revision resurfaced")
	}
}

func TestVerifierDoesNotTransmitGeneratedSensitiveText(t *testing.T) {
	note := fixture("earlier", "The museum does guided tours.")
	called := 0
	_, err := Review(Batch{Notes: []Note{note}, Targets: 1}, policy(t), func(_ string, data any, name string, _ obj, _ int) (json.RawMessage, int64, error) {
		called++
		return []byte(`{"facts":[{"scope":"museum","category":"decision","kind":"report","salience":"handoff","relation":{"from":"Museum","predicate":"hosts","to":"tours"},"text":"Museum hosts restricted tours.","quotes":[{"id":"n1","passage":"p001","role":"support"}]}]}`), 0, nil
	})
	if err != ErrResponse || called != 1 {
		t.Fatal("transmitted a forbidden generated claim")
	}
}
