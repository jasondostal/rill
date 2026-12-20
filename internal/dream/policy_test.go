package dream

import (
	"strings"
	"testing"
	"time"
)

func TestLocalReason(t *testing.T) {
	p, err := ReadPolicy(strings.NewReader(`{"since":"2026-01-01T00:00:00Z","daily_cents":1,"personal_senders":["auth_token:trusted"],"personal":{"studio":"Gallery.*"},"personal_exclude":"waiting","exclude":"denied"}`))
	if err != nil {
		t.Fatal(err)
	}
	base := Note{ID: "memory:one", Project: "studio", Sender: p.Senders[0], Text: "Gallery plan", Kind: "note", Created: p.Since, Updated: p.Since}
	if p.Classify(base) != ByRule || !p.Allows(base) || (*Policy)(nil).Classify(base) != "disabled" || Eligibility("").Allowed() {
		t.Fatal("wrong eligibility at cutoff")
	}
	for _, c := range []struct {
		why        string
		alter      func(*Note)
		canApprove bool
	}{
		{"before_cutoff", func(n *Note) { n.Created = n.Created.Add(-time.Hour); n.Sender = ""; n.Kind = "fact" }, true},
		{"structured", func(n *Note) { n.Outcome = "done" }, true},
		{"edited", func(n *Note) { n.Updated = n.Updated.Add(time.Second) }, true},
		{"sender", func(n *Note) { n.Sender = ""; n.Project = "" }, true},
		{"project", func(n *Note) { n.Project = "" }, true},
		{"wording", func(n *Note) { n.Text += "\nextra text" }, true},
		{"hold", func(n *Note) { n.Text += " waiting" }, true},
		{"excluded", func(n *Note) { n.Text += " denied" }, false},
		{"excluded", func(n *Note) { n.Text += " https://example.org" }, false},
		{"invalid", func(n *Note) { n.Text += "\x00" }, false},
		{"invalid", func(n *Note) { n.Kind = "rule" }, false},
		{"size", func(n *Note) { n.Text += strings.Repeat("a", maxBody) }, false},
	} {
		n := base
		c.alter(&n)
		if got := p.Classify(n); string(got) != c.why || p.Allows(n) {
			t.Errorf("want %q, got %q", c.why, got)
		}
		p.allow[n.Fingerprint()] = true
		if p.Allows(n) != c.canApprove || c.canApprove && p.Classify(n) != ByRevision {
			t.Errorf("incorrect override for %s", c.why)
		}
		delete(p.allow, n.Fingerprint())
	}
}
