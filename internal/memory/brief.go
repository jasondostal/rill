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
	if startupOnly(q.Task) {
		q.Task = ""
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
		topicOnly bool
		text      string
		hits      []MemoryHit
		err       error
	}
	var task chan taskResult
	if q.Task != "" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
		task = make(chan taskResult, 1)
		go func() {
			var text strings.Builder
			hits, topicOnly, err := s.taskEvidence(ctx, q, at, &text)
			task <- taskResult{text: text.String(), hits: hits, topicOnly: topicOnly, err: err}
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
		fetch := section.limit + 1
		if section.title == recentTitle {
			fetch = 12
		}
		fmt.Fprintf(&sql, `SELECT id, body AS memory, summary, kind, project, author, open, due_at, updated_at, outcome
            FROM memory WHERE %s AND kind != 'rule' %s AND %s
            ORDER BY %s LIMIT %d;`, currentAt(at), filter, section.where, section.order, fetch)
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
	if q.Project == "" && task == nil {
		// The user can ask for an introduction before choosing any work.
		// Tool usage instructions here can make a reader treat a task
		// as a prerequisite, even with a complete profile in front of it.
		b.WriteString("# Session brief\nA new session starts with who you are working with and how they prefer to collaborate.\n")
	} else {
		fmt.Fprintf(&b, "# %s\n", oneLiner(scope))
	}
	if len(owners) == 1 && owners[0] != "" {
		fmt.Fprintf(&b, "Working with %s.\n", truncateForOrient(owners[0], 100))
	}
	b.WriteByte('\n')
	evidence, introduced := sessionProfile(&b, evidence)
	writeSessionRules(&b, rules, evidence)
	// A published introduction already answers a bare startup request.
	// Avoid appending unrelated personal facts from the expanded archive.
	// Tasks, project handoffs and direct recall still use the full view.
	var auto *insightView
	var autoErr error
	if !introduced || q.Project != "" || task != nil {
		auto, autoErr = s.insights(ctx, q.Project, task != nil)
	}
	var chosen []insight
	var taskText string
	var anchors []MemoryHit
	if task != nil {
		result := <-task
		if result.err != nil {
			return nil, result.err
		}
		evidence = evidence.forTask(q.Task, result.hits)
		taskText = result.text
		anchors = result.hits
		// An ordinary miss can still have a reviewed answer. Do not let
		// a shared project name bring an explicitly rejected topic back.
		if !result.topicOnly {
			chosen = auto.relevant(q.Task, result.hits, 3)
			chosen = s.compareEvidence(ctx, q.Task, chosen, result.hits)
			if repeatsFirstOriginal(chosen, result.hits) {
				chosen = nil
			}
		}
	} else if auto != nil {
		chosen = startInsights(auto.rows, q.Project, at)
	}
	evidence.render(&b)
	if autoErr != nil {
		b.WriteString("Automatic review unavailable. Check original sources.\n\n")
	}
	// Render into a temporary buffer so a new correction can appear
	// before an older interpretation while its review is pending.
	var interpretations strings.Builder
	covered := writeInsights(&interpretations, chosen)
	var recent []MemoryRow
	var through time.Time
	for _, v := range chosen {
		if v.EvidenceThrough.After(through) {
			through = v.EvidenceThrough
		}
	}
	if task == nil && q.Project != "" {
		if err := json.Unmarshal(parts[len(parts)-1].Result, &recent); err != nil {
			return nil, err
		}
		recent = projectOriginals(recent, covered, len(chosen) > 0)
		if len(recent) > 0 && !through.IsZero() && recent[0].UpdatedAt.After(through) {
			b.WriteString("## Newer original evidence\nThis note postdates the conclusions below. Check it first for corrections.\n")
			writeOriginal(&b, recent[0], at, 1800)
			b.WriteByte('\n')
			recent = recent[1:]
		}
	}
	if task != nil && len(chosen) > 0 {
		// Only an update to the lead can preempt it. Secondary updates
		// appear next to the interpretation they qualify.
		writeNewerMatches(&b, chosen[:1], anchors, at)
	}
	b.WriteString(interpretations.String())
	if task != nil && len(chosen) > 0 {
		// A relevant relationship can lead to text the direct ranker
		// missed. Include its exact words before any secondary leads.
		writeMissingSupport(&b, chosen[0], anchors)
		if len(anchors) == 0 {
			taskText = "No additional strong matches in direct search.\n"
		}
	}
	if q.Project == "" && task == nil {
		if err := s.writeProjects(ctx, &b, at); err != nil {
			return nil, err
		}
	}
	b.WriteString(taskText)
	for i, section := range sections {
		var rows []MemoryRow
		if section.title == recentTitle {
			rows = recent
		} else if err := json.Unmarshal(parts[i+2].Result, &rows); err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			continue
		}
		title := section.title
		if title == recentTitle && !through.IsZero() {
			title = "Other original notes"
		}
		fmt.Fprintf(&b, "## %s\n", title)
		for i, row := range rows {
			if i == section.limit {
				b.WriteString("_More available via list_memories._\n")
				break
			}
			size := 360
			if i == 0 && section.title == recentTitle {
				size = 900
			}
			writeOriginal(&b, row, at, size)
		}
		b.WriteString("\n")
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

// A selected profile is the introduction, not another dated activity.
// Keep its proof accessible by run ID while omitting repeated metadata.
// A change, exception or conflict still uses the full comparison format.
func sessionProfile(b *strings.Builder, e publishedEvidence) (publishedEvidence, bool) {
	run := e.runs[""]
	if run == nil || !strings.HasSuffix(run.PromptVersion, "-selected") {
		return e, false
	}
	var profile []string
	var remainder []RecallFinding
	for _, r := range e.findings {
		if r.RunID == run.ID && r.Kind == "report" && !r.hasComparison() && (r.Section == "identity" || r.Section == "working_relationship") {
			profile = append(profile, oneLiner(r.Text))
		} else {
			remainder = append(remainder, r)
		}
	}
	if len(profile) > 0 {
		for _, line := range profile {
			fmt.Fprintln(b, line)
		}
		fmt.Fprintf(b, "Reviewed profile (%s).\n\n", run.ID)
		e.findings = remainder
	}
	return e, len(profile) > 0
}

// Include one recent decision or preference when a stream of status posts
// would otherwise crowd it out. With a reviewed handoff, keep only the
// most recent additional context. Older originals remain in direct search.
func projectOriginals(rows []MemoryRow, covered map[string]bool, reviewed bool) []MemoryRow {
	var out []MemoryRow
	decision := -1
	for _, row := range rows {
		if covered[row.ID] {
			continue
		}
		if decision < 0 && (row.Kind == "decision" || row.Kind == "preference" || row.Kind == "constraint") {
			decision = len(out)
		}
		out = append(out, row)
	}
	if reviewed {
		return out[:min(2, len(out))]
	}
	if decision >= 3 {
		out[2], out[decision] = out[decision], out[2]
	}
	return out
}

func writeOriginal(b *strings.Builder, row MemoryRow, at time.Time, size int) {
	body := cmp.Or(row.Memory, row.Summary)
	writeOriginalText(b, row, at, truncateForOrient(body, size), utf8.RuneCountInString(oneLiner(body)) > size)
}

func writeOriginalText(b *strings.Builder, row MemoryRow, at time.Time, text string, excerpt bool) {
	label := row.Kind
	if row.Author != "" {
		label += " · " + oneLiner(row.Author)
	}
	if row.DueAt != nil && !row.DueAt.After(at) && row.Open {
		label += " · due " + row.DueAt.Format(time.DateOnly)
	}
	if excerpt {
		label += " · excerpt"
	}
	fmt.Fprintf(b, "- %s [%s] %q", row.UpdatedAt.Format(time.DateOnly), label, text)
	if row.Outcome != "" {
		fmt.Fprintf(b, " (closed with %q)", truncateForOrient(row.Outcome, 240))
	}
	fmt.Fprintf(b, " (%s)\n", row.ID)
}

// Only quote the already scoped and rechecked task sources. The new note
// may never be eligible for comparison by the background worker.
func writeNewerMatches(b *strings.Builder, chosen []insight, hits []MemoryHit, at time.Time) {
	shown := map[string]bool{}
	for _, v := range chosen {
		if v.PossibleUpdate == "" || shown[v.PossibleUpdate] {
			continue
		}
		for _, h := range hits {
			if h.ID != v.PossibleUpdate {
				continue
			}
			if len(shown) == 0 {
				b.WriteString("## Newer original evidence\nCheck these later notes before relying on the older conclusions. They may change the answer.\n")
			}
			filed, _ := time.Parse(time.RFC3339Nano, cmp.Or(h.UpdatedAt, h.CreatedAt))
			row := MemoryRow{ID: h.ID, Kind: h.Kind, Author: h.Author, UpdatedAt: filed}
			writeOriginalText(b, row, at, v.updatePassage, v.updatePassage != oneLiner(sourceBody(h)))
			shown[h.ID] = true
			break
		}
	}
	if len(shown) > 0 {
		b.WriteByte('\n')
	}
}

// For an explicit task, the first original is already on the page.
// A lone report of that note earns a separate lead if it more than halves
// the reading and answers the question comparably well. Keep independent
// evidence, scope limits and changes.
// Explicit recall still returns the interpretation and its citations.
func repeatsFirstOriginal(chosen []insight, hits []MemoryHit) bool {
	if len(chosen) != 1 || len(hits) == 0 {
		return false
	}
	r := chosen[0]
	if r.Kind != "report" || r.Historical && !r.preferOriginal || r.hasComparison() ||
		r.PossibleUpdate != "" || len(r.NewerEvidence) > 0 && !r.preferOriginal ||
		r.Section == "constraint" || r.Section == "open" || boundaryLanguage.MatchString(r.Text) ||
		len(r.Sources) != 1 || r.Sources[0] != hits[0].ID {
		return false
	}
	return r.preferOriginal || 2*utf8.RuneCountInString(r.Text) >= utf8.RuneCountInString(sourceBody(hits[0]))
}
