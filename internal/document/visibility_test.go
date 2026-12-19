package document

import (
	"crypto/rand"
	"os"
	"strings"
	"testing"

	"github.com/jasondostal/rill/internal/db"
	"github.com/jasondostal/rill/internal/visibility"
)

// Like the DB tests, use only the explicitly supplied disposable server.
// A separate database keeps the fixtures out of memory and schema tests.
func TestFilteredDocuments(t *testing.T) {
	url := os.Getenv("RILL_TEST_SURREAL_URL")
	if url == "" {
		t.Skip("requires disposable SurrealDB")
	}
	cfg := db.ConfigFromEnv()
	cfg.URL = strings.Replace(url, "http", "ws", 1)
	cfg.NS = "rill_view_test"
	cfg.DB = "docs_" + strings.ToLower(rand.Text())
	if v := os.Getenv("RILL_SURREAL_USER"); v != "" {
		cfg.User = v
	}
	if v := os.Getenv("RILL_SURREAL_PASS"); v != "" {
		cfg.Pass = v
	}
	d, e := db.Connect(cfg)
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	ctx := t.Context()
	if e = d.SetupSchema(ctx); e != nil {
		t.Fatal(e)
	}
	base := New(d)
	f, e := visibility.New([]string{"private studio"})
	if e != nil {
		t.Fatal(e)
	}
	view := New(d).WithFilter(f)
	usable, e := base.Put(ctx, PutInput{Title: "Instructions", Content: "Main entrance"})
	if e != nil {
		t.Fatal(e)
	}
	for _, p := range []PutInput{{Title: "PrivateStudio", Content: "Details"}, {Title: "Review", Content: "Private-studio"}, {Project: "private_studio", Title: "Update", Content: "Steps"}} {
		doc, e := base.Put(ctx, p)
		if e != nil {
			t.Fatal(e)
		}
		if got, e := view.Get(ctx, doc.ID); e != nil || got != nil {
			t.Fatal(got, e)
		}
		if _, e = view.Put(ctx, p); e == nil {
			t.Fatal("saved filtered document")
		}
		if _, e = view.Put(ctx, PutInput{ID: doc.ID, Title: "Replacement", Content: "Instructions"}); e == nil {
			t.Fatal("overwrote filtered document")
		}
		if e = view.Delete(ctx, doc.ID); e == nil {
			t.Fatal("deleted filtered document")
		}
		if e = base.Delete(ctx, doc.ID); e != nil {
			t.Fatal(e)
		}
		if _, e = view.Restore(ctx, doc.ID); e == nil {
			t.Fatal("restored filtered document")
		}
		if _, e = base.Restore(ctx, doc.ID); e != nil {
			t.Fatal(e)
		}
	}
	if rows, e := view.List(ctx, ListQuery{Limit: 1}); e != nil || len(rows) != 1 || rows[0].ID != usable.ID {
		t.Fatalf("filtered list %+v %v", rows, e)
	}
	if original, e := view.Get(ctx, usable.ID); e != nil || original == nil || original.Content != "Main entrance" {
		t.Fatalf("visible document %+v %v", original, e)
	}
}
