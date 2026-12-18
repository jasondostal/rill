package memory

import (
	"strings"
	"testing"
)

func TestFreeformStartupKeepsTrialOffline(t *testing.T) {
	t.Setenv("RILL_LOCAL_RECALL_DIR", "")
	t.Setenv("RILL_FREEFORM_EMBEDDINGS", "")
	t.Setenv("EMBEDDING_API_KEY", "unused-test-value")
	store := NewFromEnv()
	if !store.Freeform() || store.embedder != nil {
		t.Fatal("trial must not inherit the host embedder")
	}
	t.Setenv("RILL_FREEFORM_EMBEDDINGS", "1")
	if enabled := NewFromEnv(); !enabled.Freeform() || enabled.embedder == nil {
		t.Fatal("explicit embedding opt-in must preserve free-form capture")
	}
}

func TestReindexWholeNote(t *testing.T) {
	body := strings.Repeat("x", 1000) + " tail"
	if got := reindexText(false, reindexRow{Body: body}); got != body {
		t.Fatal("reindex lost note text")
	}
}
