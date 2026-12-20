package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// GraphSnapshot is the recorded graph. Interpretations have a different
// lifetime and provenance and are projected by the browser from DreamActivity.
// Keep bodies, cards and summaries out of the map. Follow a source ID to get
// the current original, including any edits or withdrawal since this read.
type GraphSnapshot struct {
	At      time.Time              `json:"at"`
	Nodes   []GraphNode            `json:"nodes"`
	Edges   []GraphEdge            `json:"edges"`
	Sources map[string]GraphSource `json:"sources"`
}

type GraphSource struct {
	ID        string    `json:"id,omitempty"`
	Project   string    `json:"project,omitempty"`
	Kind      string    `json:"kind"`
	CreatedAt time.Time `json:"created_at"`
}

type GraphNode struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	Aliases  []string `json:"aliases,omitempty"`
	Promoted bool     `json:"promoted,omitempty"`
	Mentions []string `json:"mentions,omitempty"`
}

type GraphEdge struct {
	ID         string     `json:"id"`
	Subject    string     `json:"subject"`
	Predicate  string     `json:"predicate"`
	Object     string     `json:"object"`
	Source     string     `json:"source,omitempty"`
	Weight     float64    `json:"weight"`
	Valence    string     `json:"valence,omitempty"`
	RoleTitle  string     `json:"role_title,omitempty"`
	ValidFrom  time.Time  `json:"valid_from"`
	ValidUntil *time.Time `json:"valid_until,omitempty"`
	Active     bool       `json:"active"`
}

// One round trip independent of the number of entities. The four projections
// share record IDs. Joining here avoids dereferencing a record per mention.
func (s *Store) Graph(ctx context.Context) (*GraphSnapshot, error) {
	tables := make([]string, len(ValidEntityTypes))
	for i, t := range ValidEntityTypes {
		tables[i] = string(t)
	}
	query := fmt.Sprintf(`
		SELECT id, name, meta::tb(id) AS type, aliases, promoted
			FROM %s WHERE merged_into IS NONE ORDER BY id;
		SELECT id, in AS subject, predicate, out AS object, source, weight,
			valence, role_title, valid_from, valid_until FROM %s ORDER BY id;
		SELECT in, out FROM mentions;
		SELECT id, project, kind, created_at FROM memory WHERE is_active = true;`,
		strings.Join(tables, ","), strings.Join(AllEdgeTables, ","))
	rows, err := s.db.SQL(ctx, query, true)
	if err != nil {
		return nil, fmt.Errorf("read graph: %w", err)
	}
	g := &GraphSnapshot{At: now(), Sources: make(map[string]GraphSource), Edges: []GraphEdge{}}
	var edges []GraphEdge
	var mentions []struct{ In, Out string }
	var originals []GraphSource
	dst := []any{&g.Nodes, &edges, &mentions, &originals}
	if len(rows) != len(dst) {
		return nil, fmt.Errorf("graph: expected %d projections, got %d", len(dst), len(rows))
	}
	for i, d := range dst {
		if err := json.Unmarshal(rows[i].Result, d); err != nil {
			return nil, fmt.Errorf("graph projection %d: %w", i, err)
		}
	}

	nodes := make(map[string]*GraphNode, len(g.Nodes))
	for i := range g.Nodes {
		nodes[g.Nodes[i].ID] = &g.Nodes[i]
	}
	active := make(map[string]GraphSource, len(originals))
	for _, src := range originals {
		id := src.ID
		src.ID = "" // the map key already carries the ID
		active[id] = src
	}
	for _, m := range mentions {
		node := nodes[m.Out]
		if src, ok := active[m.In]; ok && node != nil {
			node.Mentions = append(node.Mentions, m.In)
			g.Sources[m.In] = src
		}
	}
	for _, e := range edges {
		if nodes[e.Subject] == nil || nodes[e.Object] == nil {
			continue
		}
		// A directly entered relationship has no source. One attached
		// to a forgotten original must disappear, even in history.
		if e.Source != "" {
			src, ok := active[e.Source]
			if !ok {
				continue
			}
			g.Sources[e.Source] = src
		}
		if e.Predicate == "" {
			e.Predicate, _, _ = strings.Cut(e.ID, ":")
		}
		e.Active = !g.At.Before(e.ValidFrom) && (e.ValidUntil == nil || g.At.Before(*e.ValidUntil))
		g.Edges = append(g.Edges, e)
	}
	return g, nil
}
