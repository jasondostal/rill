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

// Graph returns the stored nodes and links together with their provenance.
func (s *Store) Graph(ctx context.Context) (*GraphSnapshot, error) {
	return s.graphSnapshot(ctx, true)
}

func edgeActive(at, from time.Time, until *time.Time) bool {
	return !at.Before(from) && (until == nil || at.Before(*until))
}

// One round trip independent of the number of entities. The dashboard
// needs only IDs, types and validity dates. Both reads share the same
// source and endpoint checks without dereferencing every link in the DB.
func (s *Store) graphSnapshot(ctx context.Context, details bool) (*GraphSnapshot, error) {
	tables := make([]string, len(ValidEntityTypes))
	for i, t := range ValidEntityTypes {
		tables[i] = string(t)
	}
	nodesSQL := "id, meta::tb(id) AS type"
	edgesSQL := "id, in AS subject, out AS object, source, valid_from, valid_until"
	sourcesSQL := "id"
	mentionsSQL := ""
	if details {
		nodesSQL += ", name, aliases, promoted"
		edgesSQL += ", predicate, weight, valence, role_title"
		sourcesSQL += ", project, kind, created_at"
		mentionsSQL = "SELECT in, out FROM mentions;"
	}
	query := fmt.Sprintf(`
		SELECT %s FROM %s WHERE merged_into IS NONE ORDER BY id;
		SELECT %s FROM %s ORDER BY id;
		SELECT %s FROM memory WHERE is_active = true;
		%s`, nodesSQL, strings.Join(tables, ","), edgesSQL, strings.Join(AllEdgeTables, ","), sourcesSQL, mentionsSQL)
	rows, err := s.db.SQL(ctx, query, true)
	if err != nil {
		return nil, fmt.Errorf("read graph: %w", err)
	}
	g := &GraphSnapshot{At: now(), Sources: make(map[string]GraphSource), Edges: []GraphEdge{}}
	var edges []GraphEdge
	var mentions []struct{ In, Out string }
	var originals []GraphSource
	dst := []any{&g.Nodes, &edges, &originals}
	if details {
		dst = append(dst, &mentions)
	}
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
		e.Active = edgeActive(g.At, e.ValidFrom, e.ValidUntil)
		g.Edges = append(g.Edges, e)
	}
	return g, nil
}
