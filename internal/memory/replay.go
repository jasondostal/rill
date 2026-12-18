package memory

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Before is exclusive: the first withheld write's timestamp is a safe boundary.
// Projects is an explicit union. The empty project means unscoped notes only.
type ReplayQuery struct {
	Before   time.Time `json:"before"`
	Projects []string  `json:"projects"`
}

type ReplayInput struct {
	DreamInput
	Events []string `json:"events,omitempty"`
}

// ReplayPacket has the agent's input shape but never gets a live run ID.
// The fingerprint covers only evidence visible at this cutoff.
type ReplayPacket struct {
	ID            string        `json:"id"`
	Source        string        `json:"source"`
	Approximate   bool          `json:"approximate"`
	Cutoff        time.Time     `json:"cutoff"`
	Projects      []string      `json:"projects"`
	PromptVersion string        `json:"prompt_version"`
	Instructions  string        `json:"instructions"`
	Sections      []string      `json:"sections"`
	Inputs        []ReplayInput `json:"inputs"`
	Notes         []MemoryRow   `json:"notes"`
}

// ValidateDraft applies the live evidence checks without creating a live run.
// Rebuilding before checking also catches a forget since the packet was issued.
func (p *ReplayPacket) ValidateDraft(id string, out DreamOutput) error {
	if p.ID == "" || p.ID != id {
		return errs("replay fingerprint changed, prepare a new packet")
	}
	var run DreamRun
	if len(p.Projects) == 1 {
		run.Project = p.Projects[0]
	}
	for _, input := range p.Inputs {
		run.Inputs = append(run.Inputs, input.DreamInput)
	}
	return run.validate(out)
}

func (q ReplayQuery) validate() error {
	if q.Before.IsZero() || q.Before.After(now()) {
		return errs("before must be a past RFC3339 timestamp")
	}
	return nil
}

func (q ReplayQuery) packet(source string, approximate bool, rows []MemoryRow, events map[string][]string) (*ReplayPacket, error) {
	projects := slices.Clone(q.Projects)
	if len(projects) == 0 {
		projects = []string{""}
	}
	slices.Sort(projects)
	projects = slices.Compact(projects)
	sections := globalSections
	if len(projects) == 1 {
		sections = dreamSections(projects[0])
	}
	p := &ReplayPacket{
		Source: source, Approximate: approximate, Cutoff: q.Before.UTC(), Projects: projects,
		PromptVersion: dreamPromptVersion, Instructions: dreamInstructions, Sections: sections,
		Inputs: []ReplayInput{}, Notes: []MemoryRow{},
	}
	slices.SortFunc(rows, func(a, b MemoryRow) int {
		if c := a.UpdatedAt.Compare(b.UpdatedAt); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	seen := map[evidenceKey]string{}
	for _, row := range rows {
		if !row.IsActive || !row.UpdatedAt.Before(q.Before) || !slices.Contains(projects, row.Project) {
			continue
		}
		if row.Open && row.DueAt != nil && row.DueAt.After(q.Before) {
			continue
		}
		input := snapshotInput(row, seen)
		p.Inputs = append(p.Inputs, ReplayInput{DreamInput: input, Events: events[row.ID]})
		if input.SameTextAs == "" {
			p.Notes = append(p.Notes, row)
		}
	}
	b, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	p.ID = fmt.Sprintf("replay:%x", sha256.Sum256(b))
	return p, nil
}

type replayEvent struct {
	ID       string    `json:"id"`
	MemoryID string    `json:"memory_id"`
	At       time.Time `json:"recorded_at"`
	Action   string    `json:"action"`
	Body     string    `json:"body"`
	Patch    string    `json:"patch"`
	Project  string    `json:"project"`
	Channel  string    `json:"channel"`
	Model    string    `json:"model"`
}

// ReplayDream deliberately reads no current note fields other than a deletion
// veto. In particular later edits and project moves cannot rewrite history.
func (s *Store) ReplayDream(ctx context.Context, q ReplayQuery) (*ReplayPacket, error) {
	if !s.Freeform() {
		return nil, errs("replay requires free-form capture")
	}
	if err := q.validate(); err != nil {
		return nil, err
	}
	var events []replayEvent
	stmt := `SELECT id, memory_id, action, recorded_at, body, patch, project, channel, model
        FROM memory_event WHERE recorded_at < ` + EscapeDatetime(q.Before) + `
        AND memory_id.is_active = true ORDER BY recorded_at ASC, id ASC;`
	if err := s.db.First(ctx, stmt, &events); err != nil {
		return nil, err
	}
	return q.replay(events)
}

func (q ReplayQuery) replay(events []replayEvent) (*ReplayPacket, error) {
	live := map[string]MemoryRow{}
	refs := map[string][]string{}
	for _, e := range events {
		if !e.At.Before(q.Before) {
			continue
		}
		m, ok := live[e.MemoryID]
		if e.At.IsZero() || e.ID == "" || e.MemoryID == "" || (ok && !e.At.After(m.UpdatedAt)) {
			return nil, fmt.Errorf("ambiguous event ordering for %s", e.MemoryID)
		}
		switch e.Action {
		case "capture":
			if ok || strings.TrimSpace(e.Body) == "" {
				return nil, fmt.Errorf("invalid capture %s", e.ID)
			}
			m = MemoryRow{ID: e.MemoryID, Memory: e.Body, Origin: e.ID, Source: e.Channel,
				Author: e.Model, Project: e.Project, CreatedAt: e.At.UTC(), Kind: "note", IsActive: true}
		case "edit":
			if !ok {
				return nil, fmt.Errorf("edit without capture %s", e.ID)
			}
			var patch NoteEdit
			dec := json.NewDecoder(strings.NewReader(e.Patch))
			dec.DisallowUnknownFields()
			if !json.Valid([]byte(e.Patch)) || dec.Decode(&patch) != nil || patch == (NoteEdit{}) {
				return nil, fmt.Errorf("invalid edit %s", e.ID)
			}
			if err := applyReplayEdit(&m, patch, e); err != nil {
				return nil, err
			}
		case "forget":
			m.IsActive = false
		default:
			return nil, fmt.Errorf("unknown replay action for %s", e.ID)
		}
		m.UpdatedAt = e.At.UTC()
		live[e.MemoryID] = m
		refs[e.MemoryID] = append(refs[e.MemoryID], e.ID)
	}
	rows := make([]MemoryRow, 0, len(live))
	for _, m := range live {
		rows = append(rows, m)
	}
	return q.packet("rill-events", false, rows, refs)
}

func applyReplayEdit(m *MemoryRow, patch NoteEdit, e replayEvent) error {
	if patch.Memory != nil {
		if strings.TrimSpace(*patch.Memory) == "" {
			return fmt.Errorf("empty edit %s", e.ID)
		}
		m.Memory, m.Author, m.Source = *patch.Memory, e.Model, e.Channel
	}
	if patch.Project != nil {
		m.Project = *patch.Project
	}
	if patch.Pinned != nil {
		m.Pinned = *patch.Pinned
	}
	open := patch.Open
	if patch.Due != nil {
		due, err := ParseFlexDate(*patch.Due)
		if err != nil {
			return fmt.Errorf("invalid due date in %s", e.ID)
		}
		m.DueAt = nil
		if !due.IsZero() {
			m.DueAt = &due.Time
			if open == nil {
				v := true
				open = &v
			}
		}
	}
	if patch.Outcome != nil {
		m.Outcome = strings.TrimSpace(*patch.Outcome)
		if *patch.Outcome != "" && open == nil {
			v := false
			open = &v
		}
	}
	if open != nil {
		at := e.At.UTC()
		if *open {
			if m.OpenedAt == nil {
				m.OpenedAt = &at
			}
			m.ClosedAt = nil
		} else if m.Open {
			m.ClosedAt = &at
		}
		m.Open = *open
	}
	return nil
}
