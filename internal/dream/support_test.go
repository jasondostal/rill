package dream

import (
	"testing"
)

func TestDisagreementNeedsEvidenceOnBothSides(t *testing.T) {
	left := fixture("one", "The museum invoice sets the poster order at 500 copies.")
	right := fixture("two", "The museum keeper has a poster order for 200 copies. The discrepancy is unresolved.")
	batch := Batch{Targets: 2, Notes: []Note{left, right}}
	labels := map[string]int{"n1": 0, "n2": 1}
	spans := map[string]map[string]string{"n1": passages(left), "n2": passages(right)}
	v := Fact{Kind: "report", Category: "state", Scope: "poster order", Text: "The museum poster order is disputed. One copy says 200 copies and another 500.", Subject: "Poster quantity", Predicate: "is disputed by", Object: "the museum", Salience: "handoff", Quotes: []Quote{{"n2", "support", right.Text}}}
	if validate(v, batch, labels) {
		t.Fatal("unsupported quantity")
	}
	fixed := v
	checkDisagreement(&fixed, spans)
	if fixed.Kind != "conflict" || len(fixed.Quotes) != 2 || fixed.Quotes[1].Role != "contrary" || !validate(fixed, batch, labels) {
		t.Fatalf("missing conflict: %+v", fixed)
	}
	spans["n3"] = passages(left)
	checkDisagreement(&v, spans)
	if validate(v, batch, labels) || len(v.Quotes) != 1 {
		t.Fatal("invented second source")
	}
	v.Text = "The museum reports an unresolved discrepancy in its poster order."
	if !validate(v, batch, labels) {
		t.Fatal("a single explicit report of disagreement should be flagged")
	}
	v.Kind = "report"
	v.Text = "The poster order is now 200 copies. The disagreement is resolved."
	checkDisagreement(&v, spans)
	if v.Kind != "report" || !validate(v, batch, labels) {
		t.Fatal("reopened closed dispute")
	}
	v.Text = "The order is 2000 copies."
	if validate(v, batch, labels) {
		t.Fatal("substring used as support")
	}
}
