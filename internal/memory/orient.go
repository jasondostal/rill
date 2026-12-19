package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jasondostal/rill/internal/auth"
	"github.com/jasondostal/rill/internal/settings"
)

// orientRecencyDays is the window (in days) within which a project counts as
// "active" for orient. Projects whose entity last_edited_at is older than this
// drop out of the orient project view — their edges stay fully valid in the
// graph (valid_until is untouched); only visibility changes. Recency drives
// what surfaces; validity is preserved. Configurable via RILL_ORIENT_RECENCY_DAYS.
func orientRecencyDays() int {
	return settings.Get().OrientRecencyDays()
}

// orientRecencyCutoff is the timestamp before which a project is considered
// dormant for orient rendering.
func orientRecencyCutoff() time.Time {
	return now().AddDate(0, 0, -orientRecencyDays())
}

// orientMemChars caps the length (in characters) of each recent-memory line in
// orient. The full summary is always one recall()/get_memory away, so orient
// shows a headline to stay lean for small-context models. Rules and entity cards
// are deliberately NOT truncated — a rule's detail IS the rule. Configurable via
// RILL_ORIENT_MEM_CHARS; <= 0 disables truncation (full summaries).
func orientMemChars() int {
	return settings.Get().OrientMemChars()
}

// orientCardChars caps the prose-bearing card lines (Identity/Facts/Decisions)
// when an entity card renders into orient. The full card is always one
// get_entity away, so orient shows headlines to stay lean for small-context
// models. Configurable via RILL_ORIENT_CARD_CHARS; <= 0 disables truncation.
func orientCardChars() int {
	return settings.Get().OrientCardChars()
}

// isRecencyGatedPredicate reports whether an edge predicate represents
// "something worked on / operated" — these are recency-filtered in orient so
// dormant projects don't flood the view. Other predicates (works_at, uses,
// depends_on, family, etc.) always render.
func isRecencyGatedPredicate(pred string) bool {
	return pred == "works_on" || pred == "operates"
}

// OrientQuery is the input to Orient().
type OrientQuery struct {
	Task       string `json:"task,omitempty"`    // optional work description in free-form mode
	Project    string `json:"project,omitempty"` // optional scope; empty = global
	ForceRegen bool   `json:"force_regen,omitempty"`
}

// OrientResult holds the rendered orient blob plus metadata.
type OrientResult struct {
	Scope      string    `json:"scope"`
	Rendered   string    `json:"rendered"`
	FromCache  bool      `json:"from_cache"`
	RenderedAt time.Time `json:"rendered_at"`
}

// Orient returns the rendered orient blob for the given scope. Serves from
// cache when stale=false; regenerates when stale or force_regen. The
// per-caller "## Since last orient" delta is computed fresh on every call
// (never cached — see spliceDelta) and spliced into the body regardless of
// whether the rest of the render came from cache.
func (s *Store) Orient(ctx context.Context, q OrientQuery) (*OrientResult, error) {
	if s.Freeform() {
		return s.brief(ctx, q)
	}
	scope := "global"
	if q.Project != "" {
		scope = "project:" + q.Project
	}

	// Resolve caller and render the delta BEFORE we touch (overwrite) their
	// last_oriented_at watermark below — the delta describes everything
	// since the *prior* value. The new watermark must be the instant the
	// delta was computed, NOT the time the render finishes: anything written
	// while this call renders is after the delta snapshot, and stamping a
	// later now() would exclude those writes from every future delta.
	snapshot := now()
	caller := callerKeyFromContext(ctx)
	deltaSection := s.renderOrientDelta(ctx, caller, q.Project)

	if !q.ForceRegen {
		cached, err := s.fetchOrientCache(ctx, scope)
		if err != nil {
			return nil, err
		}
		if cached != nil && !cached.Stale && cached.Rendered != "" {
			s.touchOrientCaller(ctx, caller, snapshot)
			return &OrientResult{
				Scope:      scope,
				Rendered:   spliceDelta(cached.Rendered, deltaSection),
				FromCache:  true,
				RenderedAt: cached.RenderedAt,
			}, nil
		}
	}

	rendered, err := s.renderOrient(ctx, q.Project)
	if err != nil {
		return nil, err
	}
	ts := now()
	if err := s.storeOrientCache(ctx, scope, rendered, ts); err != nil {
		// non-fatal — we still return the rendered text
	}
	s.touchOrientCaller(ctx, caller, snapshot)
	return &OrientResult{
		Scope:      scope,
		Rendered:   spliceDelta(rendered, deltaSection),
		FromCache:  false,
		RenderedAt: ts,
	}, nil
}

// callerKeyFromContext derives the per-caller delta key from the request's
// auth identity: "<type>/<name>", falling back to "anonymous" when no
// identity was set on the context (unauthenticated/internal callers).
func callerKeyFromContext(ctx context.Context) string {
	id := auth.IdentityFromContext(ctx)
	if id.Type == "" && id.Name == "" {
		return "anonymous"
	}
	return id.Type + "/" + id.Name
}

// spliceDelta inserts the per-caller delta section right after orient's
// fixed header block ("# orient — <scope>\n_generated <ts>_\n\n") and before
// the first rendered section. The delta is per-caller and time-dependent, so
// it must never be part of the cached orient_cache blob (see renderOrient) —
// this is the only place it enters the response, computed fresh every call.
func spliceDelta(body, deltaSection string) string {
	if deltaSection == "" {
		return body
	}
	idx := strings.Index(body, "\n\n")
	if idx < 0 {
		return deltaSection + body
	}
	insertAt := idx + 2
	return body[:insertAt] + deltaSection + body[insertAt:]
}

// ============================================================
// Cache fetch / store
// ============================================================

type orientCacheRow struct {
	Scope      string    `json:"scope"`
	Rendered   string    `json:"rendered"`
	Stale      bool      `json:"stale"`
	RenderedAt time.Time `json:"rendered_at"`
}

func (s *Store) fetchOrientCache(ctx context.Context, scope string) (*orientCacheRow, error) {
	stmt := fmt.Sprintf(`SELECT scope, rendered, stale, rendered_at FROM orient_cache WHERE scope = %s LIMIT 1;`,
		EscapeStr(scope))
	res, err := s.db.SQL(ctx, stmt, true)
	if err != nil {
		return nil, err
	}
	if len(res) == 0 || len(res[0].Result) == 0 {
		return nil, nil
	}
	var rows []orientCacheRow
	if err := json.Unmarshal(res[0].Result, &rows); err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return &rows[0], nil
}

func (s *Store) storeOrientCache(ctx context.Context, scope, rendered string, ts time.Time) error {
	stmt := fmt.Sprintf(`UPSERT orient_cache:`+"`%s`"+` SET
		scope = %s,
		rendered = %s,
		stale = false,
		rendered_at = %s;`,
		safeID(scope), EscapeStr(scope), EscapeStr(rendered), EscapeDatetime(ts))
	_, err := s.db.SQL(ctx, stmt, true)
	return err
}

// ============================================================
// Per-caller delta ("## Since last orient")
// ============================================================

type orientCallerRow struct {
	Caller         string    `json:"caller"`
	LastOrientedAt time.Time `json:"last_oriented_at"`
}

// fetchOrientCallerLastOriented returns the caller's prior last_oriented_at
// and whether this is their first-ever orient call (no orient_caller row
// yet). It does NOT write — Orient() reads this before calling
// touchOrientCaller so the delta is computed against the *prior* watermark.
func (s *Store) fetchOrientCallerLastOriented(ctx context.Context, caller string) (time.Time, bool, error) {
	stmt := fmt.Sprintf(`SELECT caller, last_oriented_at FROM orient_caller WHERE caller = %s LIMIT 1;`, EscapeStr(caller))
	res, err := s.db.SQL(ctx, stmt, true)
	if err != nil {
		return time.Time{}, false, err
	}
	if len(res) == 0 || len(res[0].Result) == 0 {
		return time.Time{}, true, nil
	}
	var rows []orientCallerRow
	if err := json.Unmarshal(res[0].Result, &rows); err != nil {
		return time.Time{}, false, err
	}
	if len(rows) == 0 {
		return time.Time{}, true, nil
	}
	return rows[0].LastOrientedAt, false, nil
}

// touchOrientCaller upserts the caller's last_oriented_at to ts — the instant
// the delta snapshot was taken, so writes landing mid-render stay inside the
// next delta window. Best-effort and fire-and-forget like markOrientStale — a
// failure here should never break orient's response.
func (s *Store) touchOrientCaller(ctx context.Context, caller string, ts time.Time) {
	stmt := fmt.Sprintf(`UPSERT orient_caller:`+"`%s`"+` SET caller = %s, last_oriented_at = %s;`,
		safeID(caller), EscapeStr(caller), EscapeDatetime(ts))
	_, _ = s.db.SQL(ctx, stmt, true)
}

// renderOrientDelta resolves the caller's prior watermark and renders the
// "## Since last orient" section. Soft-fails to "" (section omitted) on any
// error — the delta is a nice-to-have, never worth failing orient over.
func (s *Store) renderOrientDelta(ctx context.Context, caller, project string) string {
	since, firstTime, err := s.fetchOrientCallerLastOriented(ctx, caller)
	if err != nil {
		return ""
	}
	if firstTime {
		return "## Since last orient\n\n_first orient for this caller_\n\n"
	}
	delta, err := s.fetchOrientDelta(ctx, project, since)
	if err != nil || delta == nil {
		return ""
	}
	return renderDeltaSection(delta)
}

// orientDelta is everything that's changed since a caller's prior orient.
type orientDelta struct {
	DaysAgo            int
	NewMemoryTotal     int
	NewMemoryByProject []CountItem
	NewMemories        []recentMem
	TouchedEntities    []deltaEntityRow
	EdgesOpened        []deltaEdgeRow
	EdgesClosed        []deltaEdgeRow
	NewRuleCount       int
}

type deltaEntityRow struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

type deltaEdgeRow struct {
	Predicate string `json:"predicate"`
	Subject   string `json:"subject"`
	Object    string `json:"object"`
}

// orientDeltaEdgeLimit caps how many opened/closed edges are fetched per
// predicate table, keeping the delta query set cheap even on a very active
// graph — the full picture is always a get_entity/recall away.
const orientDeltaEdgeLimit = 20

// fetchOrientDelta gathers everything that changed since `since`: new
// memories (count-by-project + up to 15 individual lines), entities touched,
// edges opened/closed across every predicate table (AllEdgeTables — the same
// vocabulary add_edge/remember write to), and a count of new rules. Every
// sub-query soft-fails independently (errors are swallowed, matching the
// other orient fetchers) so one slow/broken table doesn't blank the whole
// delta.
func (s *Store) fetchOrientDelta(ctx context.Context, project string, since time.Time) (*orientDelta, error) {
	d := &orientDelta{}
	d.DaysAgo = int(now().Sub(since).Hours() / 24)
	if d.DaysAgo < 0 {
		d.DaysAgo = 0
	}

	// (a) new memories — count by project (idx_memory_created makes the
	// range scan cheap) plus up to 15 lines in the same shape as the
	// recent-memories feed. Rules are counted separately below (d).
	memFilters := []string{"is_active = true", "kind != 'rule'", fmt.Sprintf("created_at > %s", EscapeDatetime(since))}
	if project != "" {
		memFilters = append(memFilters, fmt.Sprintf("(project = %s OR project IS NONE)", EscapeStr(project)))
	}
	memWhere := strings.Join(memFilters, " AND ")
	if counts, err := s.groupCount(ctx, "memory", "project", memWhere); err == nil {
		for id, c := range counts {
			d.NewMemoryByProject = append(d.NewMemoryByProject, CountItem{ID: id, Count: c})
			d.NewMemoryTotal += c
		}
		sort.Slice(d.NewMemoryByProject, func(i, j int) bool {
			a, b := d.NewMemoryByProject[i], d.NewMemoryByProject[j]
			if (a.ID == "") != (b.ID == "") {
				return b.ID == "" // named projects sort before the unscoped bucket
			}
			return a.ID < b.ID
		})
	}
	memStmt := fmt.Sprintf(`SELECT id, summary, kind, author, project, created_at FROM memory WHERE %s ORDER BY created_at DESC LIMIT 15;`, memWhere)
	if res, err := s.db.SQL(ctx, memStmt, true); err == nil && len(res) > 0 && len(res[0].Result) > 0 {
		var rows []recentMem
		if json.Unmarshal(res[0].Result, &rows) == nil {
			d.NewMemories = rows
		}
	}

	// (b) entities touched — last_edited_at > since, across every entity
	// table (idx_<table>_last_edited makes each scan cheap), names + types
	// only. Entities have no project field (see orient.go's project-scoping
	// notes elsewhere in this file), so this is always global.
	for _, t := range ValidEntityTypes {
		// last_edited_at must be in the SELECT list — SurrealDB rejects an
		// ORDER BY field that isn't projected ("missing order idiom").
		// deltaEntityRow doesn't declare it, so it's decoded and dropped.
		stmt := fmt.Sprintf(`SELECT name, meta::tb(id) AS type, last_edited_at FROM %s WHERE merged_into IS NONE AND last_edited_at > %s ORDER BY last_edited_at DESC LIMIT 25;`,
			t, EscapeDatetime(since))
		res, err := s.db.SQL(ctx, stmt, true)
		if err != nil || len(res) == 0 || len(res[0].Result) == 0 {
			continue
		}
		var rows []deltaEntityRow
		if json.Unmarshal(res[0].Result, &rows) == nil {
			d.TouchedEntities = append(d.TouchedEntities, rows...)
		}
	}

	// (c) edges opened/closed — across AllEdgeTables, the same predicate
	// vocabulary add_edge/remember dispatch writes to (dedicated tables +
	// the generic `assertion` fallback, which carries predicate as a
	// field). idx_<table>_valid_from / idx_<table>_valid_until keep each
	// range scan cheap.
	for _, tbl := range AllEdgeTables {
		predicateExpr := EscapeStr(tbl)
		if tbl == "assertion" {
			predicateExpr = "predicate"
		}
		// valid_from/valid_until must be in the SELECT list for the same
		// reason as (b) above — deltaEdgeRow doesn't declare them, so
		// they're decoded and dropped.
		openStmt := fmt.Sprintf(`SELECT %s AS predicate, in.name AS subject, out.name AS object, valid_from FROM %s WHERE valid_from > %s ORDER BY valid_from DESC LIMIT %d;`,
			predicateExpr, tbl, EscapeDatetime(since), orientDeltaEdgeLimit)
		if res, err := s.db.SQL(ctx, openStmt, true); err == nil && len(res) > 0 && len(res[0].Result) > 0 {
			var rows []deltaEdgeRow
			if json.Unmarshal(res[0].Result, &rows) == nil {
				d.EdgesOpened = append(d.EdgesOpened, rows...)
			}
		}
		closeStmt := fmt.Sprintf(`SELECT %s AS predicate, in.name AS subject, out.name AS object, valid_until FROM %s WHERE valid_until > %s ORDER BY valid_until DESC LIMIT %d;`,
			predicateExpr, tbl, EscapeDatetime(since), orientDeltaEdgeLimit)
		if res, err := s.db.SQL(ctx, closeStmt, true); err == nil && len(res) > 0 && len(res[0].Result) > 0 {
			var rows []deltaEdgeRow
			if json.Unmarshal(res[0].Result, &rows) == nil {
				d.EdgesClosed = append(d.EdgesClosed, rows...)
			}
		}
	}

	// (d) new rules count.
	ruleFilters := []string{"is_active = true", "kind = 'rule'", fmt.Sprintf("created_at > %s", EscapeDatetime(since))}
	if project != "" {
		ruleFilters = append(ruleFilters, fmt.Sprintf("(project = %s OR project IS NONE)", EscapeStr(project)))
	}
	if counts, err := s.countTables(ctx, []string{"memory"}, strings.Join(ruleFilters, " AND ")); err == nil {
		d.NewRuleCount = counts["memory"]
	}

	return d, nil
}

// renderDeltaSection renders the "## Since last orient" section body from a
// computed orientDelta. Deterministic string-builder render, same idiom as
// the rest of this file.
// Display caps for the delta. The delta is computed per caller and spliced in
// outside the cached body, so it needs its own bounds: a caller returning after
// weeks away would otherwise get hundreds of edge lines.
const (
	deltaMemoryLines = 8
	deltaEntityNames = 20
	deltaEdgeLines   = 8
)

// writeDeltaEdges renders one opened/closed edge block, capped at
// deltaEdgeLines with a count of the remainder.
func writeDeltaEdges(b *strings.Builder, label string, edges []deltaEdgeRow) {
	if len(edges) == 0 {
		return
	}
	b.WriteString(fmt.Sprintf("**%s:** %d\n", label, len(edges)))
	for i, e := range edges {
		if i >= deltaEdgeLines {
			b.WriteString(fmt.Sprintf("_+%d more_\n", len(edges)-i))
			break
		}
		b.WriteString(fmt.Sprintf("- %s: **%s** → **%s**\n", e.Predicate, e.Subject, e.Object))
	}
	b.WriteString("\n")
}

func renderDeltaSection(d *orientDelta) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("## Since last orient (%dd ago)\n\n", d.DaysAgo))

	// Zero-count blocks are omitted; an entirely quiet window collapses to a
	// single line rather than a column of zeros.
	if d.NewMemoryTotal == 0 && len(d.TouchedEntities) == 0 &&
		len(d.EdgesOpened) == 0 && len(d.EdgesClosed) == 0 && d.NewRuleCount == 0 {
		b.WriteString("_nothing new — graph unchanged since your last orient_\n\n")
		return b.String()
	}

	if d.NewMemoryTotal > 0 {
		b.WriteString(fmt.Sprintf("**New memories:** %d", d.NewMemoryTotal))
		if len(d.NewMemoryByProject) > 0 {
			parts := make([]string, 0, len(d.NewMemoryByProject))
			for _, c := range d.NewMemoryByProject {
				label := c.ID
				if label == "" {
					label = "(none)"
				}
				parts = append(parts, fmt.Sprintf("%s: %d", label, c.Count))
			}
			b.WriteString(fmt.Sprintf(" (%s)", strings.Join(parts, ", ")))
		}
		b.WriteString("\n")
		memMax := orientMemChars()
		for i, m := range d.NewMemories {
			if i >= deltaMemoryLines {
				b.WriteString(fmt.Sprintf("_+%d more → list_memories_\n", d.NewMemoryTotal-i))
				break
			}
			b.WriteString(fmt.Sprintf("- _%s_ [%s, by %s] %s\n",
				datePart(m.CreatedAt), m.Kind, m.Author, truncateForOrient(m.Summary, memMax)))
		}
		b.WriteString("\n")
	}

	if len(d.TouchedEntities) > 0 {
		b.WriteString(fmt.Sprintf("**Entities touched:** %d\n", len(d.TouchedEntities)))
		parts := make([]string, 0, deltaEntityNames+1)
		for i, e := range d.TouchedEntities {
			if i >= deltaEntityNames {
				parts = append(parts, fmt.Sprintf("+%d more", len(d.TouchedEntities)-i))
				break
			}
			parts = append(parts, fmt.Sprintf("%s (%s)", e.Name, e.Type))
		}
		b.WriteString("- " + strings.Join(parts, ", ") + "\n\n")
	}

	writeDeltaEdges(&b, "Edges opened", d.EdgesOpened)
	writeDeltaEdges(&b, "Edges closed", d.EdgesClosed)

	if d.NewRuleCount > 0 {
		b.WriteString(fmt.Sprintf("**New rules:** %d\n\n", d.NewRuleCount))
	}

	return b.String()
}

// ============================================================
// Render
// ============================================================

func (s *Store) renderOrient(ctx context.Context, project string) (string, error) {
	// Project-scoped orient assembles a focused subgraph instead of the global
	// render — see renderFocusOrient. The promoted-entity dumps (topics/tools/
	// orgs/places, and the all-projects roll-up) don't apply once a single
	// project is in view.
	if project != "" {
		return s.renderFocusOrient(ctx, project)
	}

	d := s.fetchOrientData(ctx)
	return fitOrientBudget(d, defaultOrientLimits(), settings.Get().OrientBudgetChars()), nil
}

// ============================================================
// Lean global orient
// ============================================================
//
// Design rule: orient is a BOOT BLOB, not a dump of the graph. Every section
// is capped by COUNT as well as line length, and the whole render is held to a
// total character budget (orient.budget_chars). Anything that grows with the
// graph is shown as "top N + a count + the tool that returns the rest". The
// previous render capped only line length, so it grew with the graph until it
// overflowed client tool-output limits (58K chars at 650 entities).

// orientLimits are the per-section caps for one render pass. fitOrientBudget
// tightens them progressively when a render exceeds the total budget.
type orientLimits struct {
	RuleChars         int // per-rule headline cap (<= 0 = full text)
	CardChars         int // owner Identity line cap
	MemChars          int // recent-memory / open-loop line cap
	IdentityLines     int // owner Identity bullets shown
	Pinned            int // promoted (non-owner, non-project) entities shown
	ActiveProjects    int // recently-touched projects shown with a hook
	Recent            int // recent memories shown
	Loops             int // open loops shown (newest first)
	OtherProjectChars int // char budget for the names-only "other projects" line
}

func defaultOrientLimits() orientLimits {
	return orientLimits{
		RuleChars:         settings.Get().OrientRuleChars(),
		CardChars:         orientCardChars(),
		MemChars:          orientMemChars(),
		IdentityLines:     6,
		Pinned:            12,
		ActiveProjects:    10,
		Recent:            10,
		Loops:             10,
		OtherProjectChars: 1500,
	}
}

// orientProject is one project row for the Active/Other projects listing.
type orientProject struct {
	Name      string    `json:"name"`
	Summary   string    `json:"summary"`
	HandNotes string    `json:"hand_notes"`
	LastSeen  time.Time `json:"last_seen"`
	Promoted  bool      `json:"promoted"`
}

type pinnedRow struct {
	Name, Type, Hook string
}

// orientData is everything the global render needs, pre-fetched, so the render
// itself (renderGlobalOrient) is pure and unit-testable without a database.
type orientData struct {
	Generated    time.Time
	Rules        []ruleRow
	Owner        *promotedEntity
	Pinned       []pinnedRow
	Projects     []orientProject // all non-merged projects, most recently seen first
	RecencyDays  int
	Recent       []recentMem
	Loops        []openLoopRow // newest first
	DocTotal     int
	EntityCounts map[string]int
}

// fetchOrientData gathers the global render's inputs. Every sub-fetch
// soft-fails independently: a broken table renders as an empty section rather
// than failing the whole orient call.
func (s *Store) fetchOrientData(ctx context.Context) orientData {
	d := orientData{Generated: now(), RecencyDays: orientRecencyDays(), EntityCounts: map[string]int{}}
	d.Rules, _ = s.fetchActiveRules(ctx, "")

	// The Identity card is the configured owner. With no owner configured (a
	// fresh install), the most-mentioned promoted person stands in, so orient
	// still says who it is for.
	owner := settings.Get().OwnerEntity()
	if owner != "" {
		d.Owner, _ = s.fetchEntityByID(ctx, owner)
	}
	// Pinned = promoted entities other than the owner. Promoted projects are
	// not listed here: they pin to the top of Active projects instead.
	for _, t := range ValidEntityTypes {
		if t == EntityProject {
			continue
		}
		rows, _ := s.fetchPromoted(ctx, string(t))
		for i, e := range rows {
			if d.Owner == nil && owner == "" && t == EntityPerson {
				d.Owner = &rows[i]
				owner = e.ID
			}
			if e.ID == owner {
				continue
			}
			d.Pinned = append(d.Pinned, pinnedRow{Name: e.Name, Type: string(t), Hook: entityHook(e.HandNotes, e.Summary)})
		}
	}

	d.Projects, _ = s.fetchOrientProjects(ctx)
	d.Recent, _ = s.fetchRecentMemories(ctx, 14, "")
	d.Loops, _ = s.fetchOpenLoops(ctx, "")
	// fetchOpenLoops returns oldest first (Focus mode's order); the global
	// render shows the newest, so reverse.
	for i, j := 0, len(d.Loops)-1; i < j; i, j = i+1, j-1 {
		d.Loops[i], d.Loops[j] = d.Loops[j], d.Loops[i]
	}

	if counts, err := s.countTables(ctx, []string{"document"}, "is_active != false"); err == nil {
		d.DocTotal = counts["document"]
	}
	entTables := make([]string, len(ValidEntityTypes))
	for i, t := range ValidEntityTypes {
		entTables[i] = string(t)
	}
	if counts, err := s.countTables(ctx, entTables, "merged_into IS NONE"); err == nil {
		d.EntityCounts = counts
	}
	return d
}

// orientProjectLimit is a backstop on the project fetch, not a display cap —
// display is bounded by orientLimits.
const orientProjectLimit = 1000

// fetchOrientProjects returns every non-merged project, most recently seen
// first. last_seen must be projected — SurrealDB rejects ORDER BY on
// non-projected fields.
func (s *Store) fetchOrientProjects(ctx context.Context) ([]orientProject, error) {
	stmt := fmt.Sprintf(`SELECT name, summary, hand_notes, last_seen, promoted FROM project
		WHERE merged_into IS NONE ORDER BY last_seen DESC LIMIT %d;`, orientProjectLimit)
	res, err := s.db.SQL(ctx, stmt, true)
	if err != nil {
		return nil, err
	}
	if len(res) == 0 || len(res[0].Result) == 0 {
		return nil, nil
	}
	var rows []orientProject
	if err := json.Unmarshal(res[0].Result, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

// fitOrientBudget renders d under lim and, if the result exceeds budget
// characters, tightens the limits and re-renders until it fits. budget <= 0
// disables the budget. The floors keep every section present; if the floors
// still overflow (e.g. enormous hand_notes), the render is cut at the budget
// with a visible marker rather than silently returned oversized.
func fitOrientBudget(d orientData, lim orientLimits, budget int) string {
	out := renderGlobalOrient(d, lim)
	if budget <= 0 {
		return out
	}
	shrink := func(n *int, floor int) bool {
		v := *n * 3 / 4
		if v < floor {
			v = floor
		}
		changed := v != *n
		*n = v
		return changed
	}
	// Cheapest cuts first: the names-only project line, then how many rows
	// each list shows, and only then how much of each line survives. One step
	// is applied per pass, so the render lands just under the budget instead
	// of far below it.
	if lim.MemChars <= 0 || lim.MemChars > 200 {
		lim.MemChars = 200
	}
	if lim.CardChars <= 0 || lim.CardChars > 200 {
		lim.CardChars = 200
	}
	steps := []func() bool{
		func() bool { return shrink(&lim.OtherProjectChars, 300) },
		func() bool { return shrink(&lim.OtherProjectChars, 300) },
		func() bool { return shrink(&lim.Pinned, 4) },
		func() bool { return shrink(&lim.MemChars, 120) },
		func() bool { return shrink(&lim.CardChars, 120) },
		func() bool { return shrink(&lim.Loops, 5) },
		func() bool { return shrink(&lim.Recent, 5) },
		func() bool { return shrink(&lim.ActiveProjects, 5) },
		func() bool {
			if lim.RuleChars <= 0 || lim.RuleChars > 200 {
				lim.RuleChars = 200
				return true
			}
			return shrink(&lim.RuleChars, 100)
		},
		func() bool { return shrink(&lim.OtherProjectChars, 0) },
		func() bool { return shrink(&lim.IdentityLines, 2) },
	}
	for pass := 0; pass < 6 && utf8.RuneCountInString(out) > budget; pass++ {
		progressed := false
		for _, step := range steps {
			if utf8.RuneCountInString(out) <= budget {
				break
			}
			if step() {
				progressed = true
				out = renderGlobalOrient(d, lim)
			}
		}
		if !progressed {
			break
		}
	}
	if r := []rune(out); len(r) > budget {
		const marker = "\n\n_…orient cut at orient.budget_chars; use recall / get_entity for the rest_\n"
		keep := budget - utf8.RuneCountInString(marker)
		if keep < 0 {
			keep = 0
		}
		out = string(r[:keep]) + marker
	}
	return out
}

// renderGlobalOrient is the pure template for the global orient body. The
// header keeps the "# orient — ...\n_generated ..._\n\n" shape spliceDelta
// depends on for its insertion point.
func renderGlobalOrient(d orientData, lim orientLimits) string {
	var b strings.Builder
	b.WriteString("# orient — global\n")
	b.WriteString(fmt.Sprintf("_generated %s_\n\n", d.Generated.Format(time.RFC3339)))

	writeRules(&b, d.Rules, lim.RuleChars)

	if d.Owner != nil {
		b.WriteString("## Identity\n")
		writeOwnerCard(&b, *d.Owner, lim.CardChars, lim.IdentityLines)
	}

	if len(d.Pinned) > 0 && lim.Pinned > 0 {
		b.WriteString("## Pinned\n")
		for i, p := range d.Pinned {
			if i >= lim.Pinned {
				b.WriteString(fmt.Sprintf("_+%d more pinned → list_entities(promoted=true)_\n", len(d.Pinned)-i))
				break
			}
			b.WriteString(fmt.Sprintf("- %s (%s)%s\n", p.Name, p.Type, hookSuffix(p.Hook)))
		}
		b.WriteString("\n")
	}

	writeProjects(&b, d, lim)

	if len(d.Recent) > 0 {
		b.WriteString("## Recent memories (last 14 days)\n")
		for i, m := range d.Recent {
			if i >= lim.Recent {
				b.WriteString(fmt.Sprintf("_+%d more → list_memories_\n", len(d.Recent)-i))
				break
			}
			b.WriteString(fmt.Sprintf("- _%s_ [%s, by %s] %s\n",
				datePart(m.CreatedAt), m.Kind, m.Author, truncateForOrient(m.Summary, lim.MemChars)))
		}
		b.WriteString("\n")
	}

	writeLoops(&b, d.Loops, d.Generated, lim)

	// Map — counts and pointers only. Names worth knowing are in the sections
	// above; everything else is one tool call away.
	b.WriteString("## Map\n")
	var typeParts []string
	for _, t := range ValidEntityTypes {
		typeParts = append(typeParts, fmt.Sprintf("%s %d", t, d.EntityCounts[string(t)]))
	}
	b.WriteString(fmt.Sprintf("Entities: %s · Documents: %d\n", strings.Join(typeParts, ", "), d.DocTotal))
	b.WriteString("_pull: recall · get_entity · list_entities · list_memories · doc_list / doc_get · orient(project=…)_\n")
	return b.String()
}

// splitLoops sorts open loops into the three states a reader cares about:
// due (a due date that has arrived, most overdue first), undated (in the order
// given), and snoozed (a due date still in the future).
func splitLoops(loops []openLoopRow, at time.Time) (due, undated, snoozed []openLoopRow) {
	for _, l := range loops {
		if l.DueAt == "" {
			undated = append(undated, l)
			continue
		}
		t, err := time.Parse(time.RFC3339Nano, l.DueAt)
		if err != nil || !t.After(at) {
			due = append(due, l)
		} else {
			snoozed = append(snoozed, l)
		}
	}
	sort.SliceStable(due, func(i, j int) bool { return due[i].DueAt < due[j].DueAt })
	return due, undated, snoozed
}

// writeLoops renders the Open loops section: everything that is due first,
// then the newest undated loops, up to the cap. Snoozed loops are counted, not
// listed — staying out of the way until their date is the point of a due date.
func writeLoops(b *strings.Builder, loops []openLoopRow, at time.Time, lim orientLimits) {
	if len(loops) == 0 {
		return
	}
	due, undated, snoozed := splitLoops(loops, at)
	b.WriteString(fmt.Sprintf("## Open loops (%d", len(loops)))
	if len(due) > 0 {
		b.WriteString(fmt.Sprintf(", %d due", len(due)))
	}
	b.WriteString(")\n")

	shown := 0
	line := func(l openLoopRow, marker string) {
		prefix := ""
		if l.Project != "" {
			prefix = fmt.Sprintf("[%s] ", l.Project)
		}
		opened := l.OpenedAt
		if len(opened) < 10 {
			opened = l.CreatedAt // defensive: opened_at should always be set alongside open=true
		}
		b.WriteString(fmt.Sprintf("- %s%s%s _(opened %s)_\n",
			marker, prefix, truncateForOrient(l.Summary, lim.MemChars), datePart(opened)))
		shown++
	}
	for _, l := range due {
		if shown >= lim.Loops {
			break
		}
		line(l, fmt.Sprintf("**DUE %s** ", datePart(l.DueAt)))
	}
	for _, l := range undated {
		if shown >= lim.Loops {
			break
		}
		line(l, "")
	}
	var rest []string
	if hidden := len(due) + len(undated) - shown; hidden > 0 {
		rest = append(rest, fmt.Sprintf("+%d more", hidden))
	}
	if len(snoozed) > 0 {
		rest = append(rest, fmt.Sprintf("%d snoozed until their due date", len(snoozed)))
	}
	if len(rest) > 0 {
		b.WriteString("_" + strings.Join(rest, ", ") + " → list_memories(open=true)_\n")
	}
	b.WriteString("_done with one? edit_memory(outcome=\"what happened\") closes it; edit_memory(due=\"YYYY-MM-DD\") snoozes it_\n\n")
}

// writeRules renders the Rules section. With max > 0 each rule is cut to a
// headline; a footer says so, so a reader never mistakes a headline for the
// whole rule.
func writeRules(b *strings.Builder, rules []ruleRow, max int) {
	if len(rules) == 0 {
		return
	}
	b.WriteString("## Rules\n")
	cut := false
	for _, r := range rules {
		full := oneLiner(r.Content)
		line := truncateForOrient(full, max)
		if line != full {
			cut = true
		}
		b.WriteString(fmt.Sprintf("- %s\n", line))
	}
	if cut {
		b.WriteString("_headlines only — list_memories(kind=rule) for full text_\n")
	}
	b.WriteString("\n")
}

// writeOwnerCard renders the owner's lean card: name, hand_notes (curated, so
// never trimmed here), then leanCardForOrient's view of the derived card.
func writeOwnerCard(b *strings.Builder, e promotedEntity, cardMax, identityLines int) {
	header := e.Name
	var alts []string
	for _, a := range e.Aliases {
		if !strings.EqualFold(a, e.Name) {
			alts = append(alts, a)
		}
	}
	if len(alts) > 0 {
		header += " _(" + strings.Join(alts, ", ") + ")_"
	}
	b.WriteString(fmt.Sprintf("### %s\n", header))
	if e.HandNotes != "" {
		b.WriteString(strings.TrimRight(e.HandNotes, "\n") + "\n")
	}
	if lean := leanCardForOrient(e.DerivedCard, e.Name, cardMax, identityLines); lean != "" {
		b.WriteString(lean)
	} else if e.HandNotes == "" && e.Summary != "" {
		b.WriteString(e.Summary + "\n")
	}
	b.WriteString("\n")
}

// leanCardForOrient reduces a derived_card to what a booting agent needs: the
// first identityLines Identity bullets (each cut to max chars), preferences
// folded into one Prefers / Avoids line, and a single line counting everything
// else on the card (edges, facts, decisions) with the tool that returns it.
// The stored card is untouched — get_entity still returns it in full.
func leanCardForOrient(card, name string, max, identityLines int) string {
	if card == "" {
		return ""
	}
	var identity, likes, avoids []string
	counts := map[string]int{}
	var order []string
	section := ""
	for _, ln := range strings.Split(card, "\n") {
		if h, ok := strings.CutPrefix(ln, "## "); ok {
			section = strings.TrimSpace(h)
			continue
		}
		if !strings.HasPrefix(ln, "- ") {
			continue
		}
		body := strings.TrimPrefix(ln, "- ")
		switch section {
		case "Identity":
			if len(identity) < identityLines {
				// Drop the trailing " _(author, day)_" attribution: provenance
				// is on the full card, and it is pure overhead at boot.
				if j := strings.LastIndex(body, " _("); j >= 0 && strings.HasSuffix(body, ")_") {
					body = body[:j]
				}
				identity = append(identity, truncateForOrient(body, max))
				continue
			}
		case "Preferences":
			pref := strings.Trim(strings.TrimSpace(body[strings.Index(body, ")_")+2:]), "* ")
			if strings.HasPrefix(body, "_(negative)_") {
				avoids = append(avoids, pref)
			} else if strings.HasPrefix(body, "_(") {
				likes = append(likes, pref)
			} else {
				likes = append(likes, strings.Trim(body, "* "))
			}
			continue
		}
		if counts[section] == 0 {
			order = append(order, section)
		}
		counts[section]++
	}

	var b strings.Builder
	for _, l := range identity {
		b.WriteString("- " + l + "\n")
	}
	if len(likes) > 0 {
		b.WriteString("**Prefers:** " + strings.Join(likes, ", ") + "\n")
	}
	if len(avoids) > 0 {
		b.WriteString("**Avoids:** " + strings.Join(avoids, ", ") + "\n")
	}
	if len(order) > 0 {
		var parts []string
		for _, sec := range order {
			label := strings.ToLower(sec)
			if sec == "Identity" {
				label = "more identity lines"
			}
			parts = append(parts, fmt.Sprintf("%d %s", counts[sec], label))
		}
		b.WriteString(fmt.Sprintf("_card also holds %s → get_entity(%q)_\n", strings.Join(parts, ", "), name))
	}
	return b.String()
}

// writeProjects renders Active projects: promoted projects first (a pin), then
// projects seen within the recency window, newest first, each with a one-line
// hook; then every other project as names only inside a character budget.
// Names are kept because a name is what makes a later recall possible.
func writeProjects(b *strings.Builder, d orientData, lim orientLimits) {
	if len(d.Projects) == 0 {
		return
	}
	cutoff := d.Generated.AddDate(0, 0, -d.RecencyDays)
	shown := map[string]bool{}
	var active []orientProject
	for _, p := range d.Projects {
		if p.Promoted && len(active) < lim.ActiveProjects {
			active = append(active, p)
			shown[p.Name] = true
		}
	}
	for _, p := range d.Projects {
		if len(active) >= lim.ActiveProjects {
			break
		}
		if !shown[p.Name] && p.LastSeen.After(cutoff) {
			active = append(active, p)
			shown[p.Name] = true
		}
	}

	b.WriteString("## Active projects\n")
	for _, p := range active {
		b.WriteString(fmt.Sprintf("- %s%s\n", p.Name, hookSuffix(entityHook(p.HandNotes, p.Summary))))
	}
	rest := len(d.Projects) - len(active)
	if rest > 0 {
		var names []string
		used := 0
		for _, p := range d.Projects {
			if shown[p.Name] {
				continue
			}
			if used+len(p.Name)+2 > lim.OtherProjectChars {
				break
			}
			names = append(names, p.Name)
			used += len(p.Name) + 2
		}
		line := fmt.Sprintf("_%d other projects", rest)
		if len(names) > 0 {
			line += ": " + strings.Join(names, ", ")
			if more := rest - len(names); more > 0 {
				line += fmt.Sprintf(", +%d more", more)
			}
		}
		b.WriteString(line + " → orient(project=…) or get_entity_\n")
	}
	b.WriteString("\n")
}

func hookSuffix(hook string) string {
	if hook == "" {
		return ""
	}
	return " — " + hook
}

// datePart returns the YYYY-MM-DD prefix of an RFC3339 timestamp, or the
// string unchanged if it is shorter than that.
func datePart(ts string) string {
	if len(ts) >= 10 {
		return ts[:10]
	}
	return ts
}

// ============================================================
// Focus (project-scoped orient)
// ============================================================

// renderFocusOrient assembles the focused subgraph for orient(project=X):
// Rules (project-scoped + global) + owner Identity card + "## Focus: X" (the
// project entity's full card, its 1-hop edges, project-scoped docs/open
// loops/recent memories) + a pointer back to the global map. The per-caller
// delta is spliced in by Orient() afterward, same as the global render — this
// function only needs to keep the same "# orient — ...\n_generated ..._\n\n"
// header shape for spliceDelta's insertion point to land correctly.
//
// Promoted-entity dumps (Active topics/tools/organizations/places, and the
// all-projects roll-up) are deliberately NOT rendered here — Focus mode
// replaces them with the single project's full subgraph.
func (s *Store) renderFocusOrient(ctx context.Context, project string) (string, error) {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("# orient — project:%s\n", project))
	b.WriteString(fmt.Sprintf("_generated %s_\n\n", now().Format(time.RFC3339)))

	// Rules — project-scoped + global, same headline cap as the global render.
	lim := defaultOrientLimits()
	rules, _ := s.fetchActiveRules(ctx, project)
	writeRules(&b, rules, lim.RuleChars)

	// Owner Identity card — the same lean card as the global render; the point
	// of Focus is to spend the context on the project, not on the owner.
	if owner := settings.Get().OwnerEntity(); owner != "" {
		if row, _ := s.fetchEntityByID(ctx, owner); row != nil {
			b.WriteString("## Identity\n")
			writeOwnerCard(&b, *row, lim.CardChars, lim.IdentityLines)
		}
	}

	focus, _ := s.renderFocusCard(ctx, project)
	b.WriteString(focus)

	b.WriteString("_global map: orient() without project_\n")

	return b.String(), nil
}

// renderFocusCard builds the "## Focus: X" section: the project entity's full
// card (hand_notes + derived_card, UNTRUNCATED — unlike the compact renders
// used elsewhere in orient, Focus mode is meant to be the deep dive), all its
// 1-hop edges in/out with neighbor name/type + a one-line neighbor summary,
// project-scoped document titles, project-scoped open loops, and
// project-scoped recent memories. Soft-fails to a stub section (never an
// error) if the project entity doesn't exist yet — a caller can still orient
// on a project name that's about to be created.
func (s *Store) renderFocusCard(ctx context.Context, project string) (string, error) {
	detail, err := s.GetEntity(ctx, project, EntityProject)
	if err != nil || detail == nil {
		return fmt.Sprintf("## Focus: %s\n\n_no project entity named %q found yet — declare it via remember() to build a card_\n\n",
			project, project), nil
	}

	summaries := s.fetchEntitySummaries(ctx, detail.Edges)
	docs, _ := s.fetchDocuments(ctx, project, 100)
	loops, _ := s.fetchOpenLoops(ctx, project)
	recent, _ := s.fetchRecentMemories(ctx, 14, project)

	return renderFocusBody(detail, summaries, docs, loops, recent, orientMemChars()), nil
}

// renderFocusBody is the pure template renderer for renderFocusCard — split
// out for testability, same idiom as renderDerivedCard.
func renderFocusBody(detail *EntityDetail, summaries map[string]string, docs []docTitleRow, loops []openLoopRow, recent []recentMem, memMax int) string {
	var b strings.Builder

	header := detail.Name
	if len(detail.Aliases) > 0 {
		var alts []string
		for _, a := range detail.Aliases {
			if !strings.EqualFold(a, detail.Name) {
				alts = append(alts, a)
			}
		}
		if len(alts) > 0 {
			header += " _(" + strings.Join(alts, ", ") + ")_"
		}
	}
	b.WriteString(fmt.Sprintf("## Focus: %s\n\n", header))

	wroteAny := false
	if detail.HandNotes != "" {
		b.WriteString(detail.HandNotes)
		if !strings.HasSuffix(detail.HandNotes, "\n") {
			b.WriteString("\n")
		}
		wroteAny = true
	}
	if card := focusCard(detail.DerivedCard, orientCardChars()); card != "" {
		if wroteAny {
			b.WriteString("\n")
		}
		b.WriteString(card)
		if !strings.HasSuffix(card, "\n") {
			b.WriteString("\n")
		}
		wroteAny = true
	}
	if !wroteAny && detail.Summary != "" {
		b.WriteString(detail.Summary)
		b.WriteString("\n")
	}
	if detail.LastEditedBy != "" && detail.LastEditedAt != nil {
		b.WriteString(fmt.Sprintf("_last edited by %s at %s_\n", detail.LastEditedBy, detail.LastEditedAt.Format(time.RFC3339)))
	}
	b.WriteString("\n")

	if len(detail.Edges) > 0 {
		b.WriteString(fmt.Sprintf("**Edges (%d):**\n", len(detail.Edges)))
		for _, e := range detail.Edges {
			arrow := "→"
			if e.Direction == "in" {
				arrow = "←"
			}
			status := ""
			if !e.Active {
				status = " _(closed)_"
			}
			line := fmt.Sprintf("- %s %s **%s** _(%s)_%s", e.Predicate, arrow, e.OtherName, e.OtherType, status)
			if s := summaries[e.OtherID]; s != "" {
				line += ": " + truncateForOrient(firstSentence(s), 90)
			}
			b.WriteString(line + "\n")
		}
		b.WriteString("\n")
	}

	if len(docs) > 0 {
		b.WriteString(fmt.Sprintf("**Documents (%d):**\n", len(docs)))
		for i, d := range docs {
			if i >= focusListCap {
				b.WriteString(fmt.Sprintf("_+%d more → doc_list_\n", len(docs)-i))
				break
			}
			b.WriteString(fmt.Sprintf("- %s (%s)\n", d.Title, d.DocType))
		}
		b.WriteString("\n")
	}

	if len(loops) > 0 {
		b.WriteString(fmt.Sprintf("**Open loops (%d):**\n", len(loops)))
		for i, l := range loops {
			if i >= focusListCap {
				b.WriteString(fmt.Sprintf("_+%d more → list_memories(open=true, project=…)_\n", len(loops)-i))
				break
			}
			opened := l.OpenedAt
			if len(opened) < 10 {
				opened = l.CreatedAt // defensive fallback, same as the global Open loops section
			}
			openedDate := opened
			if len(opened) >= 10 {
				openedDate = opened[:10]
			}
			marker := ""
			if l.DueAt != "" {
				marker = fmt.Sprintf("**due %s** ", datePart(l.DueAt))
			}
			b.WriteString(fmt.Sprintf("- %s%s _(opened %s)_\n", marker, truncateForOrient(l.Summary, memMax), openedDate))
		}
		b.WriteString("\n")
	}

	if len(recent) > 0 {
		b.WriteString(fmt.Sprintf("**Recent memories (last 14 days, %d):**\n", len(recent)))
		for i, m := range recent {
			if i >= focusListCap {
				b.WriteString(fmt.Sprintf("_+%d more → list_memories(project=…)_\n", len(recent)-i))
				break
			}
			b.WriteString(fmt.Sprintf("- _%s_ [%s, by %s] %s\n",
				m.CreatedAt[:10], m.Kind, m.Author, truncateForOrient(m.Summary, memMax)))
		}
		b.WriteString("\n")
	}

	return b.String()
}

// focusListCap bounds each list in the Focus card (documents, open loops,
// recent memories). Focus is the deep view, so it is more generous than the
// global render, but nothing in it may grow without limit either.
const focusListCap = 12

// focusCard prepares a project's derived_card for Focus mode: the "Active
// edges" section is dropped (Focus renders the same edges itself, with
// neighbor summaries, right below the card) and the prose lines are cut to max
// characters. get_entity still returns the stored card in full.
func focusCard(card string, max int) string {
	if card == "" {
		return ""
	}
	var keep []string
	skip := false
	for _, ln := range strings.Split(card, "\n") {
		if h, ok := strings.CutPrefix(ln, "## "); ok {
			skip = strings.TrimSpace(h) == "Active edges"
		}
		if !skip {
			keep = append(keep, ln)
		}
	}
	return compactCardForOrient(strings.Join(keep, "\n"), max)
}

// fetchEntityByID fetches a single entity's promotedEntity-shaped card by
// full record id (e.g. "person:alice") — used for Focus mode's single-entity
// Identity card. Deliberately lighter than GetEntity (no mentions/edges
// lookup), mirroring fetchPromoted's projection but filtered to one id.
func (s *Store) fetchEntityByID(ctx context.Context, recID string) (*promotedEntity, error) {
	if err := safeRecordID(recID); err != nil {
		return nil, err
	}
	stmt := fmt.Sprintf(`SELECT id, name, aliases, hand_notes, derived_card, summary, mention_count, last_seen, last_edited_by, last_edited_at FROM %s;`, recID)
	res, err := s.db.SQL(ctx, stmt, true)
	if err != nil {
		return nil, err
	}
	if len(res) == 0 || len(res[0].Result) == 0 {
		return nil, nil
	}
	var rows []promotedEntity
	if err := json.Unmarshal(res[0].Result, &rows); err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return &rows[0], nil
}

// fetchEntitySummaries batch-fetches the `summary` field for a set of edge
// neighbors, grouped by table (OtherType) so it's at most one query per
// entity table touched rather than one query per edge. Record ids on
// EntityEdge always come from the DB's own meta::tb()/.id projection (see
// fetchEdgeDirection), never from unescaped user input, so they're safe to
// inline the same way recID is inlined elsewhere in this package.
func (s *Store) fetchEntitySummaries(ctx context.Context, edges []EntityEdge) map[string]string {
	byTable := map[string][]string{}
	seen := map[string]bool{}
	for _, e := range edges {
		if e.OtherType == "" || e.OtherID == "" || seen[e.OtherID] {
			continue
		}
		seen[e.OtherID] = true
		byTable[e.OtherType] = append(byTable[e.OtherType], e.OtherID)
	}
	out := map[string]string{}
	for tbl, ids := range byTable {
		stmt := fmt.Sprintf(`SELECT id, summary FROM %s WHERE id IN [%s];`, tbl, strings.Join(ids, ", "))
		res, err := s.db.SQL(ctx, stmt, true)
		if err != nil || len(res) == 0 || len(res[0].Result) == 0 {
			continue
		}
		var rows []struct {
			ID      string `json:"id"`
			Summary string `json:"summary"`
		}
		if json.Unmarshal(res[0].Result, &rows) == nil {
			for _, r := range rows {
				out[r.ID] = r.Summary
			}
		}
	}
	return out
}

// docTitleRow is a document title + type, as listed in Focus mode.
type docTitleRow struct {
	Title   string `json:"title"`
	DocType string `json:"doc_type"`
}

// fetchDocuments returns document titles + doc_type, newest first, capped at
// limit, scoped to a project (Focus use).
func (s *Store) fetchDocuments(ctx context.Context, project string, limit int) ([]docTitleRow, error) {
	// is_active != false (not = true): docs predating the is_active field
	// carry NONE and are live. created_at must be projected — SurrealDB
	// rejects ORDER BY on non-projected fields.
	filters := []string{"is_active != false"}
	if project != "" {
		filters = append(filters, fmt.Sprintf("project = %s", EscapeStr(project)))
	}
	stmt := fmt.Sprintf(`SELECT title, doc_type, created_at FROM document WHERE %s ORDER BY created_at DESC LIMIT %d;`,
		strings.Join(filters, " AND "), limit)
	res, err := s.db.SQL(ctx, stmt, true)
	if err != nil {
		return nil, err
	}
	if len(res) == 0 || len(res[0].Result) == 0 {
		return nil, nil
	}
	var rows []docTitleRow
	if err := json.Unmarshal(res[0].Result, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

// entityHook derives the one-line "name — hook" text for an entity: the first
// sentence (cut to ~90 chars) of its hand_notes when a human has written some
// — curated text is the best description there is — otherwise of its summary.
// Returns "" when the entity has neither; the caller then renders the bare
// name. (It used to fall back to the first Facts bullet on the card, which is
// just the newest fact and usually describes something else entirely.)
func entityHook(handNotes, summary string) string {
	for _, ln := range strings.Split(handNotes, "\n") {
		ln = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(ln), "-*> "))
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		return truncateForOrient(firstSentence(ln), 90)
	}
	if summary == "" {
		return ""
	}
	return truncateForOrient(firstSentence(summary), 90)
}

// firstSentence returns the text up to (and including) the first sentence
// terminator, or the whole (de-newlined) string if there isn't one. A
// terminator only counts when followed by a space or the end of the string,
// so "ducktyping.dev" and "v0.4.2" do not end a sentence.
func firstSentence(s string) string {
	s = oneLiner(s)
	for i, r := range s {
		if r != '.' && r != '!' && r != '?' {
			continue
		}
		if i+1 == len(s) || s[i+1] == ' ' {
			return strings.TrimSpace(s[:i+1])
		}
	}
	return s
}

// ============================================================
// Internal fetch helpers
// ============================================================

type promotedEntity struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Aliases      []string  `json:"aliases"`
	HandNotes    string    `json:"hand_notes"`
	DerivedCard  string    `json:"derived_card"`
	Summary      string    `json:"summary"`
	MentionCount int       `json:"mention_count"`
	LastSeen     time.Time `json:"last_seen"`
	LastEditedBy string    `json:"last_edited_by"`
	LastEditedAt time.Time `json:"last_edited_at"`
}

func (s *Store) fetchPromoted(ctx context.Context, table string) ([]promotedEntity, error) {
	stmt := fmt.Sprintf(`SELECT id, name, aliases, hand_notes, derived_card, summary, mention_count, last_seen, last_edited_by, last_edited_at FROM %s WHERE promoted = true ORDER BY mention_count DESC, last_seen DESC;`, table)
	res, err := s.db.SQL(ctx, stmt, true)
	if err != nil {
		return nil, err
	}
	if len(res) == 0 || len(res[0].Result) == 0 {
		return nil, nil
	}
	var rows []promotedEntity
	if err := json.Unmarshal(res[0].Result, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

type ruleRow struct {
	ID      string `json:"id"`
	Content string `json:"content"`
	Project string `json:"project"`
}

func activeRulesSQL(project string) string {
	filters := []string{"is_active = true", "kind = 'rule'"}
	if project != "" {
		filters = append(filters, fmt.Sprintf("(project = %s OR project IS NONE)", EscapeStr(project)))
	} else {
		filters = append(filters, "project IS NONE")
	}
	return fmt.Sprintf(`SELECT summary AS content, project, created_at FROM memory WHERE %s ORDER BY created_at DESC LIMIT 30;`,
		strings.Join(filters, " AND "))
}

// fetchActiveRules returns kind=rule memories for the rules section of orient.
// Rules are just memories with kind='rule'. Newest first.
func (s *Store) fetchActiveRules(ctx context.Context, project string) ([]ruleRow, error) {
	stmt := activeRulesSQL(project)
	res, err := s.db.SQL(ctx, stmt, true)
	if err != nil {
		return nil, err
	}
	if len(res) == 0 || len(res[0].Result) == 0 {
		return nil, nil
	}
	var rows []ruleRow
	if err := json.Unmarshal(res[0].Result, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

type recentMem struct {
	ID        string `json:"id"`
	Summary   string `json:"summary"`
	Kind      string `json:"kind"`
	Author    string `json:"author"`
	Project   string `json:"project"`
	CreatedAt string `json:"created_at"`
}

func (s *Store) fetchRecentMemories(ctx context.Context, days int, project string) ([]recentMem, error) {
	cutoff := now().AddDate(0, 0, -days)
	// Exclude rules — they have their own top-level section in orient and
	// don't need to also appear in the chronological feed (per Deepseek feedback,
	// 2026-05-23 — promoted memories that already render in structured sections
	// add noise to the recent-memories feed).
	filters := []string{"is_active = true", "kind != 'rule'", fmt.Sprintf("created_at > %s", EscapeDatetime(cutoff))}
	if project != "" {
		filters = append(filters, fmt.Sprintf("(project = %s OR project IS NONE)", EscapeStr(project)))
	}
	stmt := fmt.Sprintf(`SELECT id, summary, kind, author, project, created_at FROM memory WHERE %s ORDER BY created_at DESC LIMIT 20;`,
		strings.Join(filters, " AND "))
	res, err := s.db.SQL(ctx, stmt, true)
	if err != nil {
		return nil, err
	}
	if len(res) == 0 || len(res[0].Result) == 0 {
		return nil, nil
	}
	var rows []recentMem
	if err := json.Unmarshal(res[0].Result, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

type openLoopRow struct {
	ID        string `json:"id"`
	Summary   string `json:"summary"`
	Project   string `json:"project"`
	OpenedAt  string `json:"opened_at"`
	CreatedAt string `json:"created_at"`
	DueAt     string `json:"due_at"` // "" when the loop has no due date
}

// fetchOpenLoops returns every is_active memory flagged open=true — unlike
// fetchRecentMemories, there is no age cutoff (an open loop should stay
// visible until it's closed, however old). Unmigrated rows read open as NONE,
// which the "open = true" filter naturally excludes (never matches). LIMIT is
// a generous safety cap, not a design intent to hide loops.
func (s *Store) fetchOpenLoops(ctx context.Context, project string) ([]openLoopRow, error) {
	filters := []string{"is_active = true", "open = true"}
	if project != "" {
		filters = append(filters, fmt.Sprintf("(project = %s OR project IS NONE)", EscapeStr(project)))
	}
	stmt := fmt.Sprintf(`SELECT id, summary, project, opened_at, created_at, due_at FROM memory WHERE %s ORDER BY opened_at ASC LIMIT 500;`,
		strings.Join(filters, " AND "))
	res, err := s.db.SQL(ctx, stmt, true)
	if err != nil {
		return nil, err
	}
	if len(res) == 0 || len(res[0].Result) == 0 {
		return nil, nil
	}
	var rows []openLoopRow
	if err := json.Unmarshal(res[0].Result, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

// compactCardForOrient truncates the prose-bearing lines of a pre-rendered
// derived_card to at most max characters each, so a heavy owner/project card
// doesn't dominate orient. Only the Identity, Facts, and Decisions sections are
// trimmed — Active edges and Preferences lines are already terse and pass
// through untouched. The trailing " _(author, day)_" attribution is preserved.
// The stored card is unchanged (get_entity still returns full text); this only
// affects the orient blob. max <= 0 returns the card verbatim.
func compactCardForOrient(card string, max int) string {
	if max <= 0 || card == "" {
		return card
	}
	trunc := map[string]bool{"Identity": true, "Facts": true, "Decisions": true}
	lines := strings.Split(card, "\n")
	section := ""
	for i, ln := range lines {
		if h, ok := strings.CutPrefix(ln, "## "); ok {
			section = strings.TrimSpace(h)
			continue
		}
		if !trunc[section] || !strings.HasPrefix(ln, "- ") {
			continue
		}
		body := strings.TrimPrefix(ln, "- ")
		// Peel off the trailing " _(author, day)_" so it survives truncation.
		summary, suffix := body, ""
		if j := strings.LastIndex(body, " _("); j >= 0 && strings.HasSuffix(body, ")_") {
			summary, suffix = body[:j], body[j:]
		}
		if len([]rune(summary)) <= max {
			continue
		}
		lines[i] = "- " + truncateForOrient(summary, max) + suffix
	}
	return strings.Join(lines, "\n")
}

func oneLiner(s string) string {
	s = strings.TrimSpace(s)
	// Collapse newlines to spaces for compact rendering
	s = strings.ReplaceAll(s, "\n", " ")
	for strings.Contains(s, "  ") {
		s = strings.ReplaceAll(s, "  ", " ")
	}
	return s
}

// truncateForOrient de-newlines s and trims it to at most max characters (runes,
// so multibyte chars never split). It prefers to cut at a sentence end, then a
// word boundary, before falling back to a hard cut; a trailing "…" marks a
// non-sentence cut. max <= 0 returns the full de-newlined string.
func truncateForOrient(s string, max int) string {
	s = oneLiner(s)
	r := []rune(s)
	if max <= 0 || len(r) <= max {
		return s
	}
	cut := string(r[:max])
	// Prefer the last sentence end, if it's at least halfway in (avoid a tiny
	// stub). A terminator only counts when a space follows it, so the cut never
	// lands inside "ducktyping.dev" or "v0.4.2".
	for i := len(cut) - 2; i >= len(cut)/2; i-- {
		if (cut[i] == '.' || cut[i] == '!' || cut[i] == '?') && cut[i+1] == ' ' {
			return strings.TrimSpace(cut[:i+1])
		}
	}
	// Else cut at the last word boundary.
	if i := strings.LastIndex(cut, " "); i >= len(cut)/2 {
		return strings.TrimSpace(cut[:i]) + "…"
	}
	return strings.TrimSpace(cut) + "…"
}
