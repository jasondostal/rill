package memory

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jasondostal/rill/internal/settings"
)

// brief combines prepared interpretations and current evidence without
// generating new text. Rules and open work remain visible.
// A project filter is exact for notes, with global rules still in force.
func (s *Store) brief(ctx context.Context, q OrientQuery) (*OrientResult, error) {
	q.Task = strings.TrimSpace(q.Task)
	q.Project = strings.TrimSpace(q.Project)
	if utf8.RuneCountInString(q.Task) > 2000 {
		return nil, errs("task exceeds 2000 characters")
	}
	at := now()
	scope, filter := "global", " AND project IS NONE"
	if q.Project != "" {
		scope = "project:" + q.Project
		filter = " AND project = " + EscapeStr(q.Project)
	}
	// Task search uses an independent, filtered query. Fetch it alongside
	// the normal briefing so a local model never serializes unrelated reads.
	type taskResult struct {
		text string
		hits []MemoryHit
		err  error
	}
	var task chan taskResult
	if q.Task != "" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
		task = make(chan taskResult, 1)
		go func() {
			var text strings.Builder
			hits, err := s.taskEvidence(ctx, q, at, &text)
			task <- taskResult{text: text.String(), hits: hits, err: err}
		}()
	}
	evidence, err := s.publishedEvidence(ctx, q.Project, "")
	if err != nil {
		return nil, err
	}

	// Exclude exactly the processed IDs, including inputs the agent chose
	// not to cite. A note can arrive mid-run, even with an older timestamp.
	// Keep full note bodies out of the response for covered records.
	recentTitle, recentWhere := "Recently recorded or changed", "open != true AND pinned != true"
	if run := evidence.runs[q.Project]; run != nil {
		recentTitle = "New or changed evidence"
		// loadRun validates the record identifier before it reaches this path.
		recentWhere += " AND type::string(id) NOT IN " + run.ID + ".inputs.*.memory_id"
	}
	sections := []struct {
		title, where, order string
		limit               int
	}{
		{"Due", "open = true AND due_at != NONE AND due_at <= " + EscapeDatetime(at), "due_at ASC", 5},
		{"Open", "open = true AND due_at IS NONE AND (pinned = true OR updated_at >= " + EscapeDatetime(orientRecencyCutoff()) + ")", "updated_at DESC", 4},
		{"Pinned", "open != true AND pinned = true", "updated_at DESC", 3},
		{recentTitle, recentWhere, "updated_at DESC, id DESC", 3},
	}
	// A new session has no inferred task. A pin is a bookmark and an
	// undated commitment belongs in its own list. An explicit task already
	// searches those sources. Only an explicit project asks for a feed.
	switch {
	case task != nil:
		sections = nil
	case q.Project == "":
		sections = sections[:1]
	}
	// One round trip for the rules and the small, independent note lists.
	var sql strings.Builder
	ruleFilter := "project IS NONE"
	if q.Project != "" {
		ruleFilter = "(project IS NONE OR project = " + EscapeStr(q.Project) + ")"
	}
	fmt.Fprintf(&sql, "SELECT id, summary AS content, project, created_at FROM memory WHERE %s AND kind = 'rule' AND %s ORDER BY created_at DESC, id ASC;", currentAt(at), ruleFilter)
	sql.WriteString(briefOwnerSQL(settings.Get().OwnerEntity()))
	for _, section := range sections {
		fmt.Fprintf(&sql, `SELECT id, body AS memory, summary, kind, project, author, open, due_at, updated_at, outcome
            FROM memory WHERE %s AND kind != 'rule' %s AND %s
            ORDER BY %s LIMIT %d;`, currentAt(at), filter, section.where, section.order, section.limit+1)
	}
	parts, err := s.db.SQL(ctx, sql.String(), true)
	if err != nil {
		return nil, err
	}
	if len(parts) != len(sections)+2 {
		return nil, fmt.Errorf("incomplete briefing result")
	}
	var rules []ruleRow
	if err := json.Unmarshal(parts[0].Result, &rules); err != nil {
		return nil, err
	}
	var owners []string
	if err := json.Unmarshal(parts[1].Result, &owners); err != nil {
		return nil, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n", oneLiner(scope))
	if len(owners) == 1 && owners[0] != "" {
		fmt.Fprintf(&b, "Working with %s.\n", truncateForOrient(owners[0], 100))
	}
	b.WriteByte('\n')
	writeSessionRules(&b, rules, evidence)
	var taskText string
	if task != nil {
		result := <-task
		if result.err != nil {
			return nil, result.err
		}
		evidence = evidence.forTask(q.Task, result.hits)
		taskText = result.text
	}
	evidence.render(&b)
	b.WriteString(taskText)
	for i, section := range sections {
		var rows []MemoryRow
		if err := json.Unmarshal(parts[i+2].Result, &rows); err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			continue
		}
		fmt.Fprintf(&b, "## %s\n", section.title)
		for i, row := range rows {
			if i == section.limit {
				b.WriteString("_More available via list_memories._\n")
				break
			}
			label := row.Kind
			if row.Author != "" {
				label += " · " + row.Author
			}
			if row.DueAt != nil && !row.DueAt.After(at) && row.Open {
				label += " · due " + row.DueAt.Format(time.DateOnly)
			}
			fmt.Fprintf(&b, "- %s [%s] %s", row.UpdatedAt.Format(time.DateOnly), label, truncateForOrient(cmp.Or(row.Memory, row.Summary), 200))
			if row.Outcome != "" {
				fmt.Fprintf(&b, " (closed with %s)", truncateForOrient(row.Outcome, 100))
			}
			fmt.Fprintf(&b, " (%s)\n", row.ID)
		}
		b.WriteString("\n")
	}
	if q.Project == "" && task == nil {
		b.WriteString("No task selected. Use orient with a project to resume work, or with a task to find evidence.\n")
	}
	return &OrientResult{Scope: scope, Rendered: b.String(), RenderedAt: at}, nil
}

// Never pick the most mentioned person, or send a private biography.
// With no explicit owner, only a single promoted person is unambiguous.
func briefOwnerSQL(id string) string {
	if id == "" {
		return "SELECT VALUE name FROM person WHERE promoted = true AND merged_into IS NONE LIMIT 2;"
	}
	if !strings.HasPrefix(id, "person:") || safeRecordID(id) != nil {
		return "RETURN [];"
	}
	return "SELECT VALUE name FROM " + id + " WHERE merged_into IS NONE;"
}

// The text of an operator-reviewed digest covers only the exact cited
// revisions. A stale review must restore all original headlines immediately.
func writeSessionRules(b *strings.Builder, rules []ruleRow, e publishedEvidence) {
	current := map[string]bool{}
	for _, r := range rules {
		current[r.ID] = true
	}
	var combined []ruleRow
	for _, f := range e.findings {
		if f.Section != "rule_digest" {
			continue
		}
		ok := true
		for _, id := range f.Sources {
			ok = ok && current[id]
		}
		if !ok {
			continue
		}
		combined = append(combined, ruleRow{Content: f.Text})
		for _, id := range f.Sources {
			delete(current, id)
		}
	}
	for _, r := range rules {
		if current[r.ID] {
			combined = append(combined, r)
		}
	}
	writeRules(b, combined, 512)
}
