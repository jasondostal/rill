package dream

import "testing"

func TestLinksRespectScopeOfTheClaim(t *testing.T) {
	for _, tc := range []struct {
		text, verb, object string
		ok                 bool
	}{
		{"A new feature idea is to let visitors save a map.", "added", "a saved map feature", false},
		{"The curator proposed a key to the map.", "shipped", "the key", false},
		{"The curator proposed a key to the map.", "proposed", "a key to the map", true},
		{"The map has not been published yet.", "published", "the map", false},
		{"The curator has not approved the map.", "has not approved", "the map", true},
		{"The initial idea was abandoned after the tour.", "abandoned", "that idea", true},
		{"The map shipped with a print button.", "shipped", "the map", true},
		{"The map shipped. The index is just a proposal.", "shipped", "the map", true},
		{"The map was published, but the index was not.", "published", "the map", true},
		{"The map went live on May 13.", "launched", "the map", true},
		{"The gate may be opened after approval.", "approved", "entry", false},
		{"The map is a proposal. The guide shipped.", "published", "the map", false},
		{"The map hasn't been published.", "published", "the map", false},
		{"The map must be published before the deadline.", "must be published", "before the deadline", true},
		{"The curator added a proposal for a new sign to the agenda.", "added", "a proposal to the agenda", true},
		{"Only fourteen lamps were delivered.", "delivered", "42 lamps", false},
	} {
		f := Fact{Subject: "The curator", Predicate: tc.verb, Object: tc.object, Text: tc.text, Quotes: []Quote{{ID: "n1", Role: "support", Text: tc.text}}}
		if got := groundedRelation(f); got != tc.ok {
			t.Errorf("got %t: %q / %s %s", got, tc.text, tc.verb, tc.object)
		}
	}
}

func TestSupplementOnlyDirectAndUnambiguousCitations(t *testing.T) {
	const first = "The museum hosts a new exhibition."
	const second = "Large ceramic sculptures require advance booking."
	proposal := func() Fact {
		return Fact{Text: first + " " + second, Quotes: []Quote{{ID: "a", Role: "support", Text: first}}}
	}
	spans := map[string]map[string]string{
		"a": {"p001": first, "p002": second},
		"b": {"p001": second},
	}
	f := proposal()
	if !completeSupport(&f, spans) || len(f.Quotes) != 2 || f.Quotes[1] != (Quote{ID: "a", Role: "support", Text: second}) {
		t.Fatal("missing literal clause in cited original")
	}
	if !completeSupport(&f, spans) || len(f.Quotes) != 2 {
		t.Fatal("duplicated a citation")
	}
	f = proposal()
	f.Quotes[0].Role = "earlier"
	if !completeSupport(&f, spans) || len(f.Quotes) != 1 {
		t.Fatal("borrowed proof from a different role or original")
	}
	f = proposal()
	spans["a"]["p003"] = "Large ceramic sculptures require a special plinth."
	if completeSupport(&f, spans) || len(f.Quotes) != 1 {
		t.Fatal("guessed between two passages")
	}
	delete(spans["a"], "p003")
	f = proposal()
	f.Text = first + " It will be very popular."
	if !completeSupport(&f, spans) || len(f.Quotes) != 1 {
		t.Fatal("a paraphrase cannot justify an arbitrary new citation")
	}
}
