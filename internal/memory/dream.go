package memory

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const dreamPromptVersion = "discovery-v2"

//go:embed discovery.txt
var discoveryInstructions string

var dreamInstructions = discoveryInstructions + `Return one JSON object with model, optional settings, seed and cost_usd, and findings, an array of {section, kind, scope, text, sources, earlier, exceptions, contrary}. Cite the supplied note IDs.`

type DreamInput struct {
	MemoryID   string `json:"memory_id"`
	Rule       bool   `json:"rule,omitempty"`
	Revision   string `json:"revision"`
	SameTextAs string `json:"same_text_as,omitempty"`
}

type evidenceKey struct {
	text, project, outcome, due string
	rule                        bool
	open, pinned                bool
}

func snapshotInput(row MemoryRow, seen map[evidenceKey]string) DreamInput {
	key := evidenceKey{rule: row.Kind == string(KindRule), text: row.Memory, project: row.Project, outcome: row.Outcome, open: row.Open, pinned: row.Pinned}
	if row.DueAt != nil {
		key.due = row.DueAt.UTC().Format(time.RFC3339Nano)
	}
	duplicate := seen[key]
	if duplicate == "" {
		seen[key] = row.ID
	}
	return DreamInput{Rule: key.rule, MemoryID: row.ID, Revision: row.UpdatedAt.UTC().Format(time.RFC3339Nano), SameTextAs: duplicate}
}

type DreamRun struct {
	ID            string       `json:"id"`
	Project       string       `json:"project"`
	Cutoff        time.Time    `json:"cutoff"`
	PromptVersion string       `json:"prompt_version"`
	Inputs        []DreamInput `json:"inputs"`
}

// DreamPacket is the entire contract with an offline agent. No previous
// model output is presented as another independent source.
type DreamPacket struct {
	DreamRun
	Instructions string      `json:"instructions"`
	Sections     []string    `json:"sections"`
	Notes        []MemoryRow `json:"notes"`
}

type Finding struct {
	RunID      string   `json:"run_id,omitempty"`
	Project    string   `json:"project,omitempty"`
	Section    string   `json:"section"`
	Kind       string   `json:"kind"`
	Scope      string   `json:"scope"`
	Earlier    []string `json:"earlier,omitempty"`
	Exceptions []string `json:"exceptions,omitempty"`
	Text       string   `json:"text"`
	Sources    []string `json:"sources"`
	Contrary   []string `json:"contrary,omitempty"`
}

type DreamOutput struct {
	Model    string    `json:"model"`
	Settings string    `json:"settings,omitempty"`
	Seed     *int64    `json:"seed,omitempty"`
	CostUSD  *float64  `json:"cost_usd,omitempty"`
	Findings []Finding `json:"findings"`
}

type DreamReview struct {
	DreamRun
	Output    *DreamOutput `json:"output,omitempty"`
	Published bool         `json:"published"`
}

var globalSections = []string{"identity", "working_relationship", "preferences", "current_events"}
var projectSections = []string{"project_state", "decisions", "questions", "recent_developments"}

func dreamSections(project string) []string {
	if project == "" {
		return globalSections
	}
	return projectSections
}

// This predicate is shared by automatic processing, manual reviews and
// briefings. Explicit recall can still return history.
func currentAt(at time.Time) string {
	t := EscapeDatetime(at)
	return "is_active = true AND (valid_from IS NONE OR valid_from <= " + t +
		") AND (valid_until IS NONE OR valid_until > " + t +
		") AND (open != true OR due_at IS NONE OR due_at <= " + t + ")"
}

func dreamFilter(project string, at time.Time) string {
	scope := "project IS NONE"
	if project != "" {
		scope = "project = " + EscapeStr(project)
	}
	return currentAt(at) + " AND " + scope
}

// Ordinary offline review never silently expands its input to older records.
func (s *Store) PrepareDream(ctx context.Context, project string) (*DreamPacket, error) {
	return s.prepareDream(ctx, project, nil)
}

// PrepareSelectedDream allows an operator to curate a standing profile or a
// project brief from an exact set of current sources, including legacy ones.
// No graph expansion and no other projects. Empty selections fail closed.
func (s *Store) PrepareSelectedDream(ctx context.Context, project string, ids []string) (*DreamPacket, error) {
	if len(ids) == 0 || len(ids) > 500 {
		return nil, errs("select between 1 and 500 distinct memory IDs")
	}
	return s.prepareDream(ctx, project, ids)
}

func (s *Store) prepareDream(ctx context.Context, project string, ids []string) (*DreamPacket, error) {
	if !s.Freeform() {
		return nil, errs("dreaming requires free-form capture")
	}
	at := now()
	p := &DreamPacket{
		DreamRun:     DreamRun{ID: "dream_run:r" + rand.Text(), Project: project, Cutoff: at, PromptVersion: dreamPromptVersion, Inputs: []DreamInput{}},
		Instructions: dreamInstructions, Sections: dreamSections(project), Notes: []MemoryRow{},
	}
	where := dreamFilter(project, at) + s.filter.Memory("")
	if len(ids) == 0 {
		where += " AND origin != NONE"
	} else {
		for _, id := range ids {
			if !strings.HasPrefix(id, "memory:") {
				return nil, errs("expected memory IDs")
			}
		}
		refs, err := recallIDs(ids)
		if err != nil {
			return nil, err
		}
		where += " AND id IN " + refs
		p.PromptVersion += "-selected"
	}
	// The manifest, not an estimated time range, defines the snapshot.
	stmt := `SELECT id, body AS memory, summary, details, origin, origin.channel AS source, kind, author, project,
        pinned, open, due_at, outcome, is_active, created_at, updated_at FROM memory WHERE ` +
		where + " AND updated_at <= " + EscapeDatetime(at) + " ORDER BY updated_at ASC, id ASC;"
	if err := s.db.First(ctx, stmt, &p.Notes); err != nil {
		return nil, err
	}
	if len(ids) > 0 && len(p.Notes) != len(ids) {
		return nil, errs("select distinct current memories in this scope")
	}
	// Keep every revision in the manifest for invalidation. Identical
	// submissions get one voice in the packet and in citation validation.
	seen := map[evidenceKey]string{}
	notes := p.Notes[:0]
	hasRules := false
	for _, m := range p.Notes {
		if m.Memory == "" {
			m.Memory = sourceBody(MemoryHit{Summary: m.Summary, Details: m.Details})
			m.Summary, m.Details = "", ""
		}
		hasRules = hasRules || m.Kind == string(KindRule)
		input := snapshotInput(m, seen)
		p.Inputs = append(p.Inputs, input)
		if input.SameTextAs == "" {
			notes = append(notes, m)
		}
	}
	p.Notes = notes
	if hasRules {
		p.Sections = append(p.Sections[:len(p.Sections):len(p.Sections)], "rule_digest")
		p.Instructions += " A rule_digest is a concise report of selected standing rules only. Preserve all conditions and restrictions. It replaces those headlines on administrator publication."
	}
	inputs, err := json.Marshal(p.Inputs)
	if err != nil {
		return nil, err
	}
	_, err = s.db.SQL(ctx, fmt.Sprintf("CREATE %s SET project = %s, cutoff = %s, prompt_version = %s, inputs = %s RETURN NONE;",
		p.ID, EscapeStr(project), EscapeDatetime(at), EscapeStr(p.PromptVersion), inputs), true)
	if err != nil {
		return nil, err
	}
	return p, nil
}

func (r *DreamRun) validate(output DreamOutput) error {
	if strings.TrimSpace(output.Model) == "" || output.Findings == nil {
		return errs("model and findings are required, use [] to abstain")
	}
	if output.CostUSD != nil && *output.CostUSD < 0 {
		return errs("cost_usd cannot be negative")
	}
	rules := map[string]bool{}
	allowed := map[string]bool{}
	for _, in := range r.Inputs {
		allowed[in.MemoryID] = in.SameTextAs == ""
		if in.Rule {
			rules[in.MemoryID] = true
		}
	}
	sections := map[string]bool{"rule_digest": len(rules) > 0}
	for _, name := range dreamSections(r.Project) {
		sections[name] = true
	}
	for i, f := range output.Findings {
		if f.RunID != "" || f.Project != "" || !sections[f.Section] || strings.TrimSpace(f.Text) == "" || len(f.Sources) == 0 {
			return errs("finding %d needs an allowed section, text and supporting sources. The server assigns the run and project", i)
		}
		if strings.TrimSpace(f.Scope) == "" {
			return errs("finding %d needs a scope", i)
		}
		if f.Section == "rule_digest" {
			if f.Kind != "report" || f.hasComparison() || len([]rune(f.Text)) > 512 {
				return errs("a rule digest requires a short report of rules only")
			}
			for _, id := range f.Sources {
				if !rules[id] {
					return errs("a rule digest may only cite rules")
				}
			}
		}
		switch f.Kind {
		case "report", "correction", "change", "conflict":
		case "pattern", "relationship":
			if len(f.Sources) < 2 {
				return errs("finding %d needs at least two supporting notes for a %s", i, f.Kind)
			}
		default:
			return errs("finding %d has an unknown kind", i)
		}
		if (f.Kind == "change" || f.Kind == "correction") != (len(f.Earlier) > 0) {
			return errs("finding %d needs earlier evidence exactly for a change or correction", i)
		}
		if (f.Kind == "conflict") != (len(f.Contrary) > 0) {
			return errs("finding %d needs contrary evidence exactly for a conflict", i)
		}
		seen := map[string]bool{}
		for _, group := range [][]string{f.Sources, f.Earlier, f.Exceptions, f.Contrary} {
			for _, id := range group {
				if !allowed[id] || seen[id] {
					return errs("finding %d has an unknown or duplicate source", i)
				}
				seen[id] = true
			}
		}
	}
	return nil
}

func (s *Store) loadRun(ctx context.Context, id string) (*DreamRun, error) {
	if !s.Freeform() || !strings.HasPrefix(id, "dream_run:r") || !reIDBare.MatchString(strings.TrimPrefix(id, "dream_run:")) {
		return nil, errs("invalid dream run ID")
	}
	var rows []DreamRun
	if err := s.db.First(ctx, "SELECT * FROM "+id+";", &rows); err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrNotFound
	}
	return &rows[0], nil
}

// A revision includes all changes, including a scope move or a snooze.
// Retire the whole interpretation on an input change. Even an uncited note
// could have influenced how the agent interpreted the rest of the evidence.
// When the manifest is current, also return eligible notes outside the run.
func (s *Store) reviewInputs(ctx context.Context, r *DreamRun) (map[string]time.Time, bool, error) {
	var rows []MemoryRow
	where := dreamFilter(r.Project, now())
	if s.filter != nil {
		// This query reads IDs and revision times only. Operator-selected
		// rule digests can state the routing rule without exposing its body.
		if r.Project == "" && strings.HasSuffix(r.PromptVersion, "-selected") {
			where += " AND (kind = 'rule' OR (true" + s.filter.Memory("") + "))"
		} else {
			where += s.filter.Memory("")
		}
	}
	if strings.HasSuffix(r.PromptVersion, "-selected") {
		// A selection describes only these records. Other notes are not
		// evidence that this manually curated subset changed.
		where += " AND type::string(id) IN " + r.ID + ".inputs.*.memory_id"
	} else {
		where += " AND origin != NONE"
	}
	if err := s.db.First(ctx, "SELECT id, updated_at FROM memory WHERE "+where+";", &rows); err != nil {
		return nil, false, err
	}
	live := make(map[string]time.Time, len(rows))
	for _, m := range rows {
		live[m.ID] = m.UpdatedAt.UTC()
	}
	for _, input := range r.Inputs {
		if at, ok := live[input.MemoryID]; !ok || at.Format(time.RFC3339Nano) != input.Revision {
			return nil, false, nil
		}
		delete(live, input.MemoryID)
	}
	return live, true, nil
}

func (s *Store) requireCurrent(ctx context.Context, id string) (*DreamRun, error) {
	r, err := s.loadRun(ctx, id)
	if err != nil {
		return nil, err
	}
	_, ok, err := s.reviewInputs(ctx, r)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("%w: dream evidence changed, prepare a new run", ErrConflict)
	}
	return r, nil
}

func outputID(runID string) string { return "dream_output:" + strings.TrimPrefix(runID, "dream_run:") }

// SubmitDream stores one immutable draft for a run. The unique output ID
// makes a duplicate submission fail atomically, including an empty result.
func (s *Store) SubmitDream(ctx context.Context, id string, out DreamOutput) (*DreamReview, error) {
	r, err := s.requireCurrent(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := r.validate(out); err != nil {
		return nil, err
	}
	// Only the metadata belongs on the output record. Findings are indexed
	// individually so a targeted search never returns an entire briefing.
	fields := map[string]any{"model": out.Model}
	if out.Settings != "" {
		fields["settings"] = out.Settings
	}
	if out.Seed != nil {
		fields["seed"] = *out.Seed
	}
	if out.CostUSD != nil {
		fields["cost_usd"] = *out.CostUSD
	}
	data, err := json.Marshal(fields)
	if err != nil {
		return nil, err
	}
	var sql strings.Builder
	fmt.Fprintf(&sql, "BEGIN TRANSACTION; CREATE %s CONTENT %s RETURN NONE;\n", outputID(id), data)
	for i, f := range out.Findings {
		refs, _ := json.Marshal(f.Sources)
		against, _ := json.Marshal(orEmpty(f.Contrary))
		earlier, _ := json.Marshal(orEmpty(f.Earlier))
		exceptions, _ := json.Marshal(orEmpty(f.Exceptions))
		fmt.Fprintf(&sql, `CREATE dream_finding SET run_id = %s, project = %s, ordinal = %d, section = %s,
            kind = %s, scope = %s, text = %s, sources = %s, earlier = %s, exceptions = %s, contrary = %s RETURN NONE;
`, EscapeStr(id), EscapeStr(r.Project), i, EscapeStr(f.Section), EscapeStr(f.Kind), EscapeStr(f.Scope),
			EscapeStr(f.Text), refs, earlier, exceptions, against)
	}
	sql.WriteString("COMMIT TRANSACTION;")
	if _, err := s.db.SQL(ctx, sql.String(), true); err != nil {
		return nil, err
	}
	return s.InspectDream(ctx, id)
}

func headID(project string) string {
	return fmt.Sprintf("dream_head:p%x", sha256.Sum256([]byte(project)))
}

func (s *Store) InspectDream(ctx context.Context, id string) (*DreamReview, error) {
	r, err := s.requireCurrent(ctx, id)
	if err != nil {
		return nil, err
	}
	review := &DreamReview{DreamRun: *r}
	var outputs []DreamOutput
	if err := s.db.First(ctx, "SELECT * FROM "+outputID(id)+";", &outputs); err != nil {
		return nil, err
	}
	if len(outputs) == 0 {
		return review, nil
	}
	review.Output = &outputs[0]
	if err := s.db.First(ctx, "SELECT * FROM dream_finding WHERE run_id = "+EscapeStr(id)+" ORDER BY ordinal ASC;", &review.Output.Findings); err != nil {
		return nil, err
	}
	var active []string
	if err := s.db.First(ctx, "SELECT VALUE run_id FROM "+headID(r.Project)+";", &active); err != nil {
		return nil, err
	}
	review.Published = len(active) == 1 && active[0] == id
	return review, nil
}

func (s *Store) PublishDream(ctx context.Context, id string) (*DreamReview, error) {
	review, err := s.InspectDream(ctx, id)
	if err != nil {
		return nil, err
	}
	if review.Output == nil {
		return nil, fmt.Errorf("%w: run has no draft", ErrConflict)
	}
	stmt := fmt.Sprintf("UPSERT %s SET project = %s, run_id = %s, published_at = time::now(), published_by = %s;",
		headID(review.Project), EscapeStr(review.Project), EscapeStr(id), EscapeStr(callerKeyFromContext(ctx)))
	if _, err := s.db.SQL(ctx, stmt, true); err != nil {
		return nil, err
	}
	review.Published = true
	return review, nil
}
