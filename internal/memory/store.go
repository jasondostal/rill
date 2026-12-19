package memory

import (
	"context"
	"os"
	"time"

	"github.com/jasondostal/rill/internal/embedding"
	rilllog "github.com/jasondostal/rill/internal/log"
	"github.com/jasondostal/rill/internal/visibility"
)

// Embedder is the subset of embedding.Client that the memory store depends on.
// Keeping it an interface (rather than the concrete *embedding.Client) lets
// tests inject a fake — to exercise the best-effort/timeout write path and the
// recall fusion logic without a live API key.
type Embedder interface {
	Embed(ctx context.Context, text string) ([]float64, error)
	EmbedBatch(ctx context.Context, texts []string) ([][]float64, error)
	Model() string
}

// Store is the top-level entry point for the memoryv3 package.
// It holds the SurrealDB client and an embedder. All public operations
// (Remember, Recall, EditCard, Promote, Demote, Forget, Orient) are
// methods on Store.
type Store struct {
	filter   *visibility.Filter
	auto     *consolidation
	local    *localRanker
	db       *Client
	embedder Embedder
	freeform bool
}

// WithFilter sets the view before starting either worker or serving requests.
// Never expose a mixed archive to a remote embedding service.
func (s *Store) WithFilter(filter *visibility.Filter) *Store {
	s.filter = filter
	if filter != nil {
		s.embedder = nil
	}
	return s
}

// Filtered indicates a partial graph. Editing shared entities can modify
// hidden notes, so graph curation requires a complete view.
func (s *Store) Filtered() bool { return s.filter != nil }

// New builds a Store from a Config and an embedding client.
//
// If embedder is nil, memories will be stored without a vector; recall by
// semantic similarity will silently skip those rows. Useful for tests.
func New(db *Client, embedder Embedder) *Store {
	return &Store{db: db, embedder: embedder}
}

// NewFromEnv always serves single-field capture. An existing provider
// key alone must never opt raw notes into remote processing.
func NewFromEnv() *Store {
	db := NewClient(ConfigFromEnv())
	if _, view := os.LookupEnv(visibility.Env); view || os.Getenv("RILL_LOCAL_RECALL_DIR") != "" || os.Getenv("RILL_DREAM_POLICY_FILE") != "" || os.Getenv("RILL_FREEFORM_EMBEDDINGS") != "1" {
		rilllog.Logger().Info("free-form capture enabled, local retrieval only")
		return NewFreeform(db, nil)
	}
	key, src := embedding.LoadAPIKeyWithSource()
	if key == "" && os.Getenv("EMBEDDING_BASE_URL") == "" && os.Getenv("LLM_BASE_URL") == "" {
		rilllog.Logger().Warn("embedder disabled: no API key found, semantic retrieval unavailable")
		return NewFreeform(db, nil)
	}
	emb := embedding.NewClient(embedding.Config{APIKey: key, Model: embedding.DefaultModel(), BaseURL: embedding.BaseURL()})
	rilllog.Logger().Info("embedder enabled", "source", src, "model", emb.Model())
	return NewFreeform(db, emb)
}

// Ping verifies the DB is reachable.
func (s *Store) Ping(ctx context.Context) error {
	return s.db.Ping(ctx)
}

// now returns the current time in UTC at nanosecond precision. Two
// Remember() calls in the same second must produce distinct memory ids,
// so we keep the full resolution.
func now() time.Time {
	return time.Now().UTC()
}
