package tools

import (
	"testing"

	"github.com/jasondostal/rill/internal/memory"
)

// Clients have sent entities as a JSON-encoded string; that used to fail the
// whole call with "cannot unmarshal string into ... EntityDecl".
func TestDecodeToolArgs_StringifiedArrays(t *testing.T) {
	raw := []byte(`{"summary":"s","kind":"fact","author":"a",
		"entities":"[{\"name\":\"rill\",\"type\":\"project\"}]",
		"edges":"[]","tags":"[\"x\",\"y\"]"}`)
	p, err := decodeToolArgs[memory.RememberPayload](raw)
	if err != nil {
		t.Fatalf("stringified arrays should decode: %v", err)
	}
	if len(p.Entities) != 1 || p.Entities[0].Name != "rill" || p.Entities[0].Type != memory.EntityProject {
		t.Errorf("entities not unwrapped: %+v", p.Entities)
	}
	if len(p.Tags) != 2 {
		t.Errorf("tags not unwrapped: %+v", p.Tags)
	}
}

func TestDecodeToolArgs_PlainArraysUntouched(t *testing.T) {
	raw := []byte(`{"summary":"a [bracketed] summary","kind":"fact","author":"a","entities":[{"name":"rill","type":"project"}]}`)
	p, err := decodeToolArgs[memory.RememberPayload](raw)
	if err != nil {
		t.Fatal(err)
	}
	if p.Summary != "a [bracketed] summary" || len(p.Entities) != 1 {
		t.Errorf("unexpected decode: %+v", p)
	}
}
