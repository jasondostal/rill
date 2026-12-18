package memory

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// brief combines prepared interpretations and current evidence without
// generating new text. Rules and open work remain visible.
// A project filter is exact for notes, with global rules still in force.
func (s *Store) brief(ctx context.Context, q OrientQuery) (*OrientResult, error) {
	q.Task = strings.TrimSpace(q.Task)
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
		{"Open", "open = true AND due_at IS NONE", "updated_at DESC", 4},
		{"Pinned", "open != true AND pinned = true", "updated_at DESC", 4},
		{recentTitle, recentWhere, "updated_at DESC", 6},
	}
	if task != nil {
		sections = sections[:len(sections)-1] // task replaces only the generic recent list
	}
	// One round trip for the rules and the small, independent note lists.
	var sql strings.Builder
	sql.WriteString(activeRulesSQL(q.Project))
	for _, section := range sections {
		fmt.Fprintf(&sql, `SELECT id, body AS memory, summary, kind, project, author, open, due_at, updated_at, outcome
            FROM memory WHERE is_active = true AND kind != 'rule' %s AND %s
            ORDER BY %s LIMIT %d;`, filter, section.where, section.order, section.limit+1)
	}
	parts, err := s.db.SQL(ctx, sql.String(), true)
	if err != nil {
		return nil, err
	}
	if len(parts) != len(sections)+1 {
		return nil, fmt.Errorf("incomplete briefing result")
	}
	var rules []ruleRow
	if err := json.Unmarshal(parts[0].Result, &rules); err != nil {
		return nil, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", scope)
	writeRules(&b, rules, 200)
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
		if err := json.Unmarshal(parts[i+1].Result, &rows); err != nil {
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
	return &OrientResult{Scope: scope, Rendered: b.String(), RenderedAt: at}, nil
}
