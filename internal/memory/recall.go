package memory

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	rilllog "github.com/jasondostal/rill/internal/log"
)

const defaultRecallK = 5

// RecallQuery is the input to Recall().
type RecallQuery struct {
	Query    string    `json:"query"`              // natural language; embedded for vector search
	Strategy string    `json:"strategy,omitempty"` // auto (default), text or literal
	Kind     Kind      `json:"kind,omitempty"`     // optional filter
	Project  string    `json:"project,omitempty"`  // optional scope
	Author   string    `json:"author,omitempty"`   // optional filter
	Since    *FlexDate `json:"since,omitempty"`    // inclusive recording time
	Before   *FlexDate `json:"before,omitempty"`   // exclusive recording time
	Explain  bool      `json:"explain,omitempty"`
	K        int       `json:"k,omitempty"` // top-K results; default 5
}

// RecallSignal describes one vote, including the route to indirect evidence.
type RecallSignal struct {
	Channel string `json:"channel"`
	Rank    int    `json:"rank"`
	Via     string `json:"via,omitempty"`
}

type RecallTrace struct {
	Support     string         `json:"included_source,omitempty"`
	Candidates  map[string]int `json:"candidates"`
	Unavailable []string       `json:"unavailable,omitempty"`
}

// MemoryHit is a recalled memory with similarity and relevance metadata.
type MemoryHit struct {
	Signals    []RecallSignal `json:"signals,omitempty"`
	Historical bool           `json:"historical,omitempty"`
	ID         string         `json:"id"`
	Memory     string         `json:"memory,omitempty"`
	Summary    string         `json:"summary,omitempty"`
	Details    string         `json:"details,omitempty"`
	Outcome    string         `json:"outcome,omitempty"`
	Kind       string         `json:"kind"`
	Project    string         `json:"project,omitempty"`
	Author     string         `json:"author,omitempty"`
	Tags       []string       `json:"tags,omitempty"`
	Valence    string         `json:"valence,omitempty"`
	// Distance is the cosine distance from the query vector (lower = more
	// similar). A POINTER so an FTS-only hit reports no distance (nil) rather
	// than a fabricated 0, which would read as "perfectly similar".
	Distance *float64 `json:"distance,omitempty"`
	// Score is the RRF sum, before validity and direct-evidence ordering.
	Score      float64    `json:"score,omitempty"`
	CreatedAt  string     `json:"created_at"`
	UpdatedAt  string     `json:"updated_at,omitempty"`
	ValidFrom  *time.Time `json:"valid_from,omitempty"`
	ValidUntil *time.Time `json:"valid_until,omitempty"`
	Source     string     `json:"source,omitempty"`
	Origin     string     `json:"origin,omitempty"`
}

// EntityHit is a related entity surfaced alongside memory hits.
type EntityHit struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Type         string `json:"type"`
	Card         string `json:"card,omitempty"`
	MentionCount int    `json:"mention_count"`
	Promoted     bool   `json:"promoted"`
}

// RecallResult is the return value of Recall().
type RecallResult struct {
	Caution  string          `json:"caution,omitempty"`
	Trace    *RecallTrace    `json:"trace,omitempty"`
	Findings []RecallFinding `json:"findings,omitempty"`
	Memories []MemoryHit     `json:"memories"`
	Entities []EntityHit     `json:"entities"` // entities mentioned by the recalled memories
}

// fusionPool is how many candidates to pull from EACH retrieval path before
// fusing. Deeper than the final k so a strong hit ranked just outside k in one
// signal can still be rescued by agreement in the other.
const fusionPool = 25

// Number of leading direct sources that supply graph roots.
const graphSeedCount = 3

// rrfK is the Reciprocal Rank Fusion constant. 60 is the value from the
// original RRF paper (Cormack et al.) and the de-facto standard — it damps the
// contribution of low ranks without letting rank-0 dominate everything.
const rrfK = 60.0

// Recall builds the candidate sets before truncating. Neither graph edges nor
// interpretations are returned as if they were original notes.
func (s *Store) Recall(ctx context.Context, q RecallQuery) (*RecallResult, error) {
	switch q.Strategy {
	case "", "auto", "text":
		q.Query = strings.TrimSpace(q.Query)
	case "literal":
		// Leading spaces and punctuation can be part of a known string.
	default:
		return nil, errs("recall strategy must be auto, text or literal")
	}
	if strings.TrimSpace(q.Query) == "" {
		return &RecallResult{}, nil
	}
	if q.Since != nil && q.Before != nil && !q.Since.Before(q.Before.Time) {
		return nil, errs("since must precede before")
	}
	if q.K <= 0 {
		q.K = defaultRecallK
	}
	if q.wordSearch() {
		return s.recallWords(ctx, q)
	}
	pool := max(q.K, fusionPool)
	trace := &RecallTrace{Candidates: map[string]int{}}
	result := &RecallResult{}
	if q.Explain {
		result.Trace = trace
	}
	degraded := func(name string, err error) {
		trace.Unavailable = append(trace.Unavailable, name)
		if err != nil {
			rilllog.Logger().Warn("recall channel unavailable", "channel", name, "error", err)
		}
	}

	// Lexical retrieval doesn't wait for the embedding service.
	var vector []MemoryHit
	var vectorErr error
	done := make(chan struct{})
	if s.embedder != nil {
		go func() {
			defer close(done)
			emb, err := s.embedder.Embed(ctx, q.Query)
			if err != nil {
				vectorErr = err
				return
			}
			vector, vectorErr = s.recallByVector(ctx, emb, pool, q)
		}()
	} else {
		close(done)
	}
	// Run the independent text and local model searches together.
	// A short local answer already exhausted the distinct sources, so
	// discard keyword copies (and errors from that unused path).
	var fromLocal chan localResult
	if s.local != nil {
		fromLocal = make(chan localResult, 1)
		go func() {
			fromLocal <- s.local.rank(ctx, q.where(""), "recall", q.Query, q.Project != "", max(defaultRecallK, q.K))
		}()
	}
	lexical, lexicalErr := s.recallByFTS(ctx, q.Query, pool, q)
	var weak, topicOnly bool
	var local []MemoryHit
	var identifier [2]string
	var checkEarlier []string
	if fromLocal != nil {
		got := <-fromLocal
		if got.err != nil {
			degraded("local", nil)
		} else {
			local, identifier, weak = got.hits, got.identifier, got.weak
			checkEarlier = got.checkEarlier
			topicOnly = got.topicOnly
			trace.Candidates["local"] = len(local)
			if len(local) > 0 && len(local) < min(max(defaultRecallK, q.K), 12) {
				lexical, lexicalErr = nil, nil
			}
		}
	}
	<-done
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if vectorErr != nil || (s.embedder == nil && s.local == nil) {
		degraded("semantic", vectorErr)
	}
	if lexicalErr != nil {
		degraded("keyword", lexicalErr)
	}

	// Use a few direct matches as starting points, not as the final answer.
	direct := directLists(vector, lexical, local)
	if q.Explain && identifier[0] != "" {
		direct[0].via = map[string]string{identifier[0]: "shared application identifier with " + identifier[1]}
	}
	seeds := rankLists(direct, RecallQuery{K: graphSeedCount}, time.Time{})
	at := now()
	// Both traversals start from the direct evidence. Only the final
	// fusion depends on both. Keep all mutable ranking state on this goroutine.
	var graph rankedList
	var graphErr error
	expansion := make(chan struct{})
	go func() {
		defer close(expansion)
		graph, graphErr = s.graphCandidates(ctx, q, seeds, at, pool)
	}()
	var citations rankedList
	var findings []Finding
	if len(local) == 0 && len(vector) == 0 && s.Freeform() {
		topicOnly = keywordProjectOnly(q.Query, lexical)
		weak = weak || topicOnly
	}
	priceMissing := s.Freeform() && !q.filteredEvidence() && missingPrice(q.Query, local, lexical, vector)
	if s.Freeform() && !q.filteredEvidence() && !topicOnly && !priceMissing {
		// Short topic queries can match several revisions of the same
		// decision. Check the first page of direct hits for shared citations.
		anchors := seeds[:min(2, len(seeds))]
		if len(local) >= 2 {
			anchors = local[:min(defaultRecallK, len(local))]
		} else if len(lexical) >= 2 {
			anchors = lexical[:min(defaultRecallK, len(lexical))]
		}
		evidence, err := s.publishedEvidence(ctx, q.Project, q.Query, anchors...)
		if err != nil {
			<-expansion
			return nil, err
		}
		if len(evidence.findings) > 0 {
			// Compare with the same direct ranking a caller would see
			// without reviews. Include candidates beyond the requested page.
			ranked := rankLists(direct, RecallQuery{}, at)
			var reports []RecallFinding
			reports, findings = evidence.compareDirect(ranked, checkEarlier)
			result.Findings = reports[:min(q.K, len(reports))]
		}
		automatic, err := s.insights(ctx, q.Project, true)
		if err != nil {
			degraded("consolidation", nil)
		} else {
			matches := automatic.relevant(q.Query, anchors, q.K)
			for _, claim := range s.compareEvidence(ctx, q.Query, matches, anchors) {
				if len(result.Findings) >= q.K {
					break
				}
				result.Findings = append(result.Findings, claim.RecallFinding)
				if voter, use := claim.vote(anchors); use {
					findings = append(findings, voter)
				}
			}
		}
		citations = linkedEvidence(findings, pool)
	}

	<-expansion
	if graphErr != nil {
		degraded("graph", graphErr)
	}
	// Load indirect hits in one query, with exactly the same eligibility
	// conditions as semantic and keyword recall.
	if err := s.loadCandidates(ctx, q, &graph, &citations); err != nil {
		return nil, err
	}
	citations.focusExceptions(q.Query, findings)
	if lexicalErr != nil && len(vector)+len(local)+len(graph.hits)+len(citations.hits) == 0 {
		return nil, fmt.Errorf("search memories: %w", lexicalErr)
	}
	lists := append(direct, graph, citations)
	for _, list := range lists {
		if list.name != "" {
			trace.Candidates[list.name] = len(list.hits)
		}
	}
	window := q
	if len(result.Findings) > 0 && result.Findings[0].Relation != nil {
		window.K = 0
	}
	result.Memories = rankRecall(direct, graph, citations, window, at)
	if window.K == 0 {
		trace.Support = includeSupport(result.Memories, result.Findings[0], q.K)
		if result.Findings[0].PossibleUpdate != "" {
			result.Caution = "A newer original may change the answer. Compare it with the older review before relying on it."
		}
		result.Memories = result.Memories[:min(q.K, len(result.Memories))]
	}
	if len(result.Memories) > 0 {
		if priceMissing {
			result.Caution = "No direct evidence for the requested amount. These are related leads only."
		} else if weak && len(result.Findings) == 0 && !graph.exactEntity {
			result.Caution = "Weak matches. Check the original notes before relying on these leads. A similar topic does not establish a decision."
		}
		ents, err := s.entitiesMentionedBy(ctx, result.Memories)
		if err != nil {
			degraded("entities", err)
		} else {
			result.Entities = ents
		}
	}
	if q.Explain {
		for i := range result.Findings {
			result.Findings[i].ID = result.Findings[i].activityID()
		}
	}
	return result, nil
}

// A finding can include more than one author, kind or recording date.
func (q RecallQuery) filteredEvidence() bool {
	return q.Kind != "" || q.Author != "" || q.Since != nil || q.Before != nil
}

// Local ranking already uses keyword scores. Retain deeper lexical hits as
// a continuation of that list, never a second vote for the same source.
// Graph paths and reviewed citations remain separate votes in either mode.
func directLists(vector, lexical, local []MemoryHit) []rankedList {
	if len(local) == 0 {
		return []rankedList{{name: "semantic", hits: vector}, {name: "keyword", hits: lexical}}
	}
	seen := make(map[string]bool, len(local))
	for _, h := range local {
		seen[h.ID] = true
	}
	tail := make([]MemoryHit, 0, len(lexical))
	for _, h := range lexical {
		if !seen[h.ID] {
			tail = append(tail, h)
		}
	}
	return []rankedList{{name: "local", hits: local}, {name: "keyword", hits: tail, offset: len(local)}}
}

type rankedList struct {
	exactEntity bool
	offset      int
	name        string
	hits        []MemoryHit
	via         map[string]string
}

// Keep local passage order for a detailed question. A broad graph hub
// or a review of a different detail can otherwise fill the page. Short
// topics keep the reviewed seed set, and exact names use the full graph.
// All votes and scores remain available for inspection. includeSupport
// can still bring a reviewed correction onto the first page.
func rankRecall(direct []rankedList, graph, citations rankedList, q RecallQuery, at time.Time) []MemoryHit {
	lists := append(slices.Clone(direct), graph, citations)
	if len(direct) == 0 || direct[0].name != "local" || graph.exactEntity || len(graph.hits)+len(citations.hits) == 0 {
		return rankLists(lists, q, at)
	}
	head, all := q, q
	head.K, all.K = graphSeedCount, 0
	primary := append(slices.Clone(direct), citations)
	if len(insightTerms(q.Query)) >= 3 {
		head.K = min(defaultRecallK, len(direct[0].hits))
		primary = direct
	}
	leading := rankLists(primary, head, at)
	ranked := rankLists(lists, all, at)
	for i, h := range leading {
		// The full candidate set includes every direct hit.
		for j := i; j < len(ranked); j++ {
			if ranked[j].ID == h.ID {
				hit := ranked[j]
				copy(ranked[i+1:j+1], ranked[i:j])
				ranked[i] = hit
				break
			}
		}
	}
	if q.K > 0 && len(ranked) > q.K {
		ranked = ranked[:q.K]
	}
	return ranked
}

func fuseRRF(vector, fts []MemoryHit, k int) []MemoryHit {
	return rankLists([]rankedList{{name: "semantic", hits: vector}, {name: "keyword", hits: fts}}, RecallQuery{K: k}, time.Time{})
}

// One vote per independent list, even if several paths lead to the same
// memory. Stable ties favor direct evidence. Score stays the unmodified RRF sum.
func rankLists(lists []rankedList, q RecallQuery, at time.Time) []MemoryHit {
	index := map[string]int{}
	var out []MemoryHit
	for _, list := range lists {
		seen := map[string]bool{}
		for _, hit := range list.hits {
			if seen[hit.ID] {
				continue
			}
			r := list.offset + len(seen)
			seen[hit.ID] = true
			i, exists := index[hit.ID]
			if !exists {
				i = len(out)
				index[hit.ID] = i
				hit.Score = 0
				hit.Signals = nil
				hit.Historical = !at.IsZero() && hit.ValidUntil != nil && !hit.ValidUntil.After(at)
				out = append(out, hit)
			}
			h := &out[i]
			if h.Distance == nil {
				h.Distance = hit.Distance
			}
			h.Score += 1.0 / (rrfK + float64(r))
			if q.Explain {
				h.Signals = append(h.Signals, RecallSignal{Channel: list.name, Rank: r + 1, Via: list.via[hit.ID]})
			}
		}
	}
	// Prefer current records among close matches. A validity end moves a
	// top-ranked single vote down by one default page, not below all results.
	// Explicit time windows and wording searches preserve the source order.
	rank := func(h MemoryHit) float64 {
		if h.Historical && q.Since == nil && q.Before == nil && !q.wordSearch() {
			return h.Score * rrfK / (rrfK + defaultRecallK)
		}
		return h.Score
	}
	slices.SortStableFunc(out, func(a, b MemoryHit) int {
		return cmp.Compare(rank(b), rank(a))
	})
	if q.K > 0 && len(out) > q.K {
		out = out[:q.K]
	}
	return out
}

const recallFields = `id, body AS memory, summary, details, outcome, kind, project, author, tags, valence, created_at, updated_at,
        valid_from, valid_until, origin, origin.channel AS source`

func (q RecallQuery) where(prefix string) string {
	filters := []string{prefix + "is_active = true"}
	if q.Kind != "" {
		filters = append(filters, prefix+"kind = "+EscapeStr(string(q.Kind)))
	}
	if q.Project != "" {
		filters = append(filters, prefix+"project = "+EscapeStr(q.Project))
	} else if !q.filteredEvidence() && !q.wordSearch() {
		// Project rules apply only in their own project. In particular,
		// moving an obsolete rule to an archive must not keep surfacing
		// it as global guidance. Ordinary evidence still spans projects.
		// Explicit rule and wording searches retain the original record.
		filters = append(filters, "("+prefix+"kind != 'rule' OR "+prefix+"project IS NONE)")
	}
	if q.Author != "" {
		filters = append(filters, prefix+"author = "+EscapeStr(q.Author))
	}
	if q.Since != nil {
		filters = append(filters, prefix+"created_at >= "+EscapeDatetime(q.Since.Time))
	}
	if q.Before != nil {
		filters = append(filters, prefix+"created_at < "+EscapeDatetime(q.Before.Time))
	}
	return strings.Join(filters, " AND ")
}

func (s *Store) recallByVector(ctx context.Context, emb []float64, k int, q RecallQuery) ([]MemoryHit, error) {
	embJSON, err := json.Marshal(emb)
	if err != nil {
		return nil, err
	}
	whereClause := q.where("")
	stmt := fmt.Sprintf(`SELECT `+recallFields+`,
		vector::distance::knn() AS distance
		FROM memory
		WHERE embedding <|%d,100|> %s AND %s
		ORDER BY distance ASC, id ASC;`,
		k, string(embJSON), whereClause)
	var rows []MemoryHit
	if err := s.db.First(ctx, stmt, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

func (s *Store) recallByFTS(ctx context.Context, query string, k int, q RecallQuery) ([]MemoryHit, error) {
	terms := []string{query}
	if s.Freeform() {
		terms = keywordTerms(query)
	}
	return s.keywordHits(ctx, terms, k, q.where(""))
}

func (s *Store) entitiesMentionedBy(ctx context.Context, hits []MemoryHit) ([]EntityHit, error) {
	if len(hits) == 0 {
		return nil, nil
	}
	// `in` on the mentions edge is a memory record link, so the IN list must be
	// record ids (memory:`...`), NOT JSON strings — a record-link vs string
	// comparison never matches, which is why this used to return nothing. Mirror
	// the GetMemory path: backtick-normalize each id and emit them unquoted.
	ids := make([]string, 0, len(hits))
	for _, h := range hits {
		rid := normalizeMemoryID(h.ID)
		if safeRecordID(rid) == nil {
			ids = append(ids, rid)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	stmt := fmt.Sprintf(`SELECT
		out.id AS id,
		out.name AS name,
		meta::tb(out) AS type,
		out.card AS card,
		out.mention_count AS mention_count,
		out.promoted AS promoted
		FROM mentions WHERE in IN [%s] AND out.merged_into IS NONE;`,
		strings.Join(ids, ", "))
	var rows []EntityHit
	if err := s.db.First(ctx, stmt, &rows); err != nil {
		return nil, err
	}
	// Dedupe by id
	seen := map[string]bool{}
	out := rows[:0]
	for _, r := range rows {
		if r.ID == "" || seen[r.ID] {
			continue
		}
		seen[r.ID] = true
		out = append(out, r)
	}
	return out, nil
}
