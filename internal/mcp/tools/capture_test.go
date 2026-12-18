package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jasondostal/rill/internal/mcp"
	"github.com/jasondostal/rill/internal/memory"
)

func TestFreeformDiscovery(t *testing.T) {
	reg := mcp.NewRegistry()
	RegisterMemoryTools(reg, memory.NewFreeform(nil, nil))
	def, err := reg.Load("remember")
	if err != nil {
		t.Fatal(err)
	}
	schema, _ := json.Marshal(def.InputSchema)
	if def.Description != "Record a memory in your own words." || string(schema) != `{"additionalProperties":false,"properties":{"memory":{"type":"string"}},"required":["memory"],"type":"object"}` || len(def.RequiredScopes) != 1 || def.RequiredScopes[0] != "write" {
		t.Fatalf("discovery: %+v", def)
	}
	if len(reg.Discover()) != 7 {
		t.Fatalf("unexpected memory tools: %+v", reg.Discover())
	}
	for _, entry := range reg.Discover() {
		d, _ := reg.Load(entry.Name)
		data, _ := json.Marshal(d)
		for _, prompt := range []string{"durable claim", "atomic claim", "before remember()", "via remember()", "before writing a remember()"} {
			if strings.Contains(string(data), prompt) {
				t.Errorf("steering in %s: %s", entry.Name, prompt)
			}
		}
	}
	for _, raw := range []string{`{}`, `{"summary":"old","kind":"fact","author":"fixture"}`, `{"payload":"{}"}`, `{"memory":null}`, `{"memory":"  \n "}`, `{"memory":2}`, `{"memory":"note","summary":"mixed"}`, `{"memory":"note","payload":"{}"}`, `{"memory":"note","project":"test"}`} {
		if _, err := reg.Call(context.Background(), "remember", json.RawMessage(raw)); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	legacy := NewRememberTool(memory.New(nil, nil)).Definition()
	if !strings.Contains(legacy.Description, "durable claim") {
		t.Error("default discovery changed")
	}
}

func TestFreeformTaskDefinition(t *testing.T) {
	for _, s := range []*memory.Store{memory.NewFreeform(nil, nil), memory.New(nil, nil)} {
		d := NewOrientTool(s).Definition()
		schema, _ := json.Marshal(d.InputSchema)
		if strings.Contains(string(schema), `"task"`) != s.Freeform() {
			t.Fatalf("unexpected task argument %s", schema)
		}
	}
	_, err := NewOrientTool(memory.NewFreeform(nil, nil)).Call(t.Context(), json.RawMessage(`{"task":"`+strings.Repeat("🌊", 2001)+`"}`))
	if err == nil || !strings.Contains(err.Error(), "2000") {
		t.Fatalf("long task was not rejected: %v", err)
	}
	if _, err := NewOrientTool(memory.NewFreeform(nil, nil)).Call(t.Context(), json.RawMessage(`{"task":"lamp","projects":["wrong"]}`)); err == nil {
		t.Fatal("misspelled scope filter ignored")
	}
}
