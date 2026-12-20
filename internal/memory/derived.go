package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

// recomputeDerivedCard renders the system-maintained card for one entity
// from its current graph state and writes it to entity.derived_card.
//
// Deterministic. No LLM. Two calls with the same underlying graph produce
// identical text — that's the contract that makes diffing / orient
// rendering predictable.
//
// Sections (any empty section is omitted):
//
//	## Identity        ← kind=identity memories mentioning this entity
//	## Active edges    ← visible current edges touching this entity
//	## Facts           ← kind=fact memories mentioning this entity
//	## Decisions       ← kind=decision memories mentioning this entity
//	## Preferences     ← active `prefers` edges (grouped by valence)
//
// Memories are sorted newest-first; edges are sorted predicate then object.
func (s *Store) recomputeDerivedCard(ctx context.Context, recID string) error {
	if !strings.Contains(recID, ":") {
		return errs("recomputeDerivedCard: invalid record id %q", recID)
	}

	_, current, err := s.fetchEdgesForEntity(ctx, recID)
	if err != nil {
		return fmt.Errorf("fetch edges: %w", err)
	}
	rendered, err := s.currentCard(ctx, recID, current)
	if err != nil {
		return err
	}

	// Write back. derived_card may be NONE (no sections produced) — that's fine.
	derivedExpr := "NONE"
	if rendered != "" {
		derivedExpr = EscapeStr(rendered)
	}

	// Sync mention_count to the number of ACTIVE memories mentioning this entity.
	// forget() keeps the mentions edge for provenance, so the raw edge count (and
	// the old += 1 counter) over-counts forgotten memories. Recomputing here — on
	// every remember and forget — keeps the badge honest. Best-effort: if the
	// count query fails, leave mention_count untouched rather than zeroing it.
	mentionClause := ""
	if mc, cerr := s.activeMentionCount(ctx, recID); cerr == nil {
		mentionClause = fmt.Sprintf(", mention_count = %d", mc)
	}

	stmt := fmt.Sprintf(`UPDATE %s SET derived_card = %s%s;`, recID, derivedExpr, mentionClause)
	_, err = s.db.SQL(ctx, stmt, true)
	return err
}

// activeMentionCount returns how many ACTIVE memories mention the entity. Used
// to keep mention_count honest (forgotten memories keep their mentions edge but
// must not inflate the count).
func (s *Store) activeMentionCount(ctx context.Context, recID string) (int, error) {
	stmt := fmt.Sprintf(`SELECT count() AS n FROM mentions WHERE out = %s AND in.is_active = true GROUP ALL;`, recID)
	res, err := s.db.SQL(ctx, stmt, true)
	if err != nil {
		return 0, err
	}
	if len(res) == 0 || len(res[0].Result) == 0 {
		return 0, nil
	}
	var rows []struct {
		N int `json:"n"`
	}
	if err := json.Unmarshal(res[0].Result, &rows); err != nil {
		return 0, err
	}
	if len(rows) == 0 {
		return 0, nil
	}
	return rows[0].N, nil
}

// Render on demand for entity detail as well as on writes. A cached
// card may predate a source withdrawal, a merge or the end of a link.
func (s *Store) currentCard(ctx context.Context, recID string, edges []EntityEdge) (string, error) {
	identityMems, err := s.fetchMemoriesForEntity(ctx, recID, KindIdentity, 5)
	if err != nil {
		return "", fmt.Errorf("fetch identity memories: %w", err)
	}
	factMems, err := s.fetchMemoriesForEntity(ctx, recID, KindFact, 10)
	if err != nil {
		return "", fmt.Errorf("fetch fact memories: %w", err)
	}
	decisionMems, err := s.fetchMemoriesForEntity(ctx, recID, KindDecision, 10)
	if err != nil {
		return "", fmt.Errorf("fetch decision memories: %w", err)
	}

	// Only the card groups links by relation and name. The relationship
	// list retains its own order and includes past links.
	sort.SliceStable(edges, func(i, j int) bool {
		if edges[i].Predicate != edges[j].Predicate {
			return edges[i].Predicate < edges[j].Predicate
		}
		return strings.ToLower(edges[i].OtherName) < strings.ToLower(edges[j].OtherName)
	})
	return renderDerivedCard(identityMems, factMems, decisionMems, edges), nil
}

// renderDerivedCard is the pure template renderer — split out for testability.
func renderDerivedCard(identity, facts, decisions []entityMemory, edges []EntityEdge) string {
	var b strings.Builder

	if len(identity) > 0 {
		b.WriteString("## Identity\n")
		for _, m := range identity {
			b.WriteString(fmt.Sprintf("- %s _(%s, %s)_\n", oneLiner(m.Summary), m.Author, fmtDay(m.CreatedAt)))
		}
		b.WriteString("\n")
	}

	if len(edges) > 0 {
		// Group active prefers edges into their own section; everything else in Active edges.
		var prefers, others []EntityEdge
		for _, e := range edges {
			if e.Predicate == "prefers" {
				prefers = append(prefers, e)
			} else {
				others = append(others, e)
			}
		}
		if len(others) > 0 {
			b.WriteString("## Active edges\n")
			for _, e := range others {
				extra := ""
				if e.RoleTitle != "" {
					extra = fmt.Sprintf(" (as %s)", e.RoleTitle)
				}
				arrow := "→"
				if e.Direction == "in" {
					arrow = "←"
				}
				b.WriteString(fmt.Sprintf("- %s %s **%s** _(%s)_%s\n",
					e.Predicate, arrow, e.OtherName, e.OtherType, extra))
			}
			b.WriteString("\n")
		}
		if len(prefers) > 0 {
			b.WriteString("## Preferences\n")
			for _, p := range prefers {
				val := p.Valence
				if val == "" {
					val = "neutral"
				}
				b.WriteString(fmt.Sprintf("- _(%s)_ **%s**\n", val, p.OtherName))
			}
			b.WriteString("\n")
		}
	}

	if len(facts) > 0 {
		b.WriteString("## Facts\n")
		for _, m := range facts {
			b.WriteString(fmt.Sprintf("- %s _(%s, %s)_\n", oneLiner(m.Summary), m.Author, fmtDay(m.CreatedAt)))
		}
		b.WriteString("\n")
	}

	if len(decisions) > 0 {
		b.WriteString("## Decisions\n")
		for _, m := range decisions {
			b.WriteString(fmt.Sprintf("- %s _(%s, %s)_\n", oneLiner(m.Summary), m.Author, fmtDay(m.CreatedAt)))
		}
		b.WriteString("\n")
	}

	return strings.TrimRight(b.String(), "\n")
}

func fmtDay(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format("2006-01-02")
}

// ============================================================
// Internal fetch helpers
// ============================================================

type entityMemory struct {
	ID        string    `json:"id"`
	Summary   string    `json:"summary"`
	Author    string    `json:"author"`
	CreatedAt time.Time `json:"created_at"`
}

func (s *Store) fetchMemoriesForEntity(ctx context.Context, recID string, kind Kind, limit int) ([]entityMemory, error) {
	stmt := fmt.Sprintf(`SELECT
		in.id AS id,
		in.summary AS summary,
		in.author AS author,
		in.created_at AS created_at
		FROM mentions
		WHERE out = %s
		  AND in.kind = %s
		  AND in.is_active = true
		ORDER BY in.created_at DESC
		LIMIT %d;`,
		recID, EscapeStr(string(kind)), limit)
	res, err := s.db.SQL(ctx, stmt, true)
	if err != nil {
		return nil, err
	}
	if len(res) == 0 || len(res[0].Result) == 0 {
		return nil, nil
	}
	var rows []entityMemory
	if err := json.Unmarshal(res[0].Result, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}
