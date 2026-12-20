package memory

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// Run a tiny protocol peer in another process. The regular suite needs no
// Python, model downloads, API keys or listening model service.
func TestLocalHelper(t *testing.T) {
	if os.Getenv("RILL_TEST_CHILD") != "1" {
		return
	}
	input := bufio.NewScanner(os.Stdin)
	enc := json.NewEncoder(os.Stdout)
	var view uint64
	var active [localViewCount]uint64
	for input.Scan() {
		var req localMessage
		if err := json.Unmarshal(input.Bytes(), &req); err != nil {
			os.Exit(2)
		}
		b := localReply{View: req.View, Seq: req.Seq, Hits: []int{}}
		if req.Mode == "prepare" {
			if req.View != view || req.Body == "" || len(req.Rows) != 0 || req.Query != "" {
				os.Exit(7)
			}
		} else if req.Mode == "compare" {
			if req.View != view || len(req.Rows) != 0 || len(req.Passages) != 2 {
				os.Exit(8)
			}
			b.Scores = []float64{-8, 4}
		} else if req.Mode == "load" {
			if len(req.Rows) == 0 || req.View == view {
				os.Exit(3)
			}
			view = req.View
			active[req.Slot] = view
		} else {
			if req.View != active[req.Slot] {
				os.Exit(4)
			}
			b.Hits = []int{1}
			switch req.Query {
			case "hang":
				time.Sleep(10 * time.Second)
			case "exit":
				os.Exit(5)
			case "outside naming":
				b.Naming = 2
			case "naming":
				b.Naming = 1
			case "duplicate":
				b.Hits = []int{1, 1}
			case "old":
				b.View--
			case "replay":
				b.Seq--
			case "outside":
				b.Hits = []int{0}
			case "too many":
				b.Hits = []int{1, 2, 3}
			case "noise":
				_, _ = os.Stdout.WriteString(strings.Repeat("secret", 2000) + "\n")
			case "silence":
				b.Hits = []int{}
			}
		}
		if enc.Encode(b) != nil {
			os.Exit(6)
		}
	}
	os.Exit(0)
}

func fakeLocal(t *testing.T) *rankProcess {
	t.Helper()
	p := &rankProcess{command: func() *exec.Cmd {
		cmd := exec.Command(os.Args[0], "-test.run=^TestLocalHelper$")
		cmd.Env = []string{"RILL_TEST_CHILD=1"}
		return cmd
	}}
	t.Cleanup(p.close)
	return p
}

func TestFailedCaptureSkipsLocalPreparation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "offline", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	s := NewFreeform(NewClient(Config{URL: server.URL}), nil)
	s.local = &localRanker{pending: make(chan string, 1)}
	if _, err := s.Capture(t.Context(), "uncommitted"); err == nil || len(s.local.pending) != 0 {
		t.Fatal("unexpected successful capture or queued uncommitted input")
	}
}

func TestLocalPreparationSkipsBusyQueuesAndLargeBodies(t *testing.T) {
	l := &localRanker{pending: make(chan string, 1), done: make(chan struct{})}
	done := make(chan struct{})
	go func() {
		defer close(done)
		l.prepareText(strings.Repeat("📕", (64<<10)/4+1))
		l.prepareText("issued")
		l.prepareText("overflow")
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("queued background work delayed the caller")
	}
	if len(l.pending) != 1 || <-l.pending != "issued" {
		t.Fatal("unexpected queued item")
	}
	close(l.done)
	l.prepareText("late")
	if len(l.pending) != 0 {
		t.Fatal("queued after shutdown")
	}
}

func TestPrepareDoesNotChangeLocalView(t *testing.T) {
	p := fakeLocal(t)
	p.prepareText(t.Context(), "before load")
	if p.cmd == nil || p.seq != 1 || p.view != 0 || len(p.indexes[0].versions) != 0 {
		t.Fatal("preparation must allow an empty store without creating a view")
	}
	p.view++
	if _, err := p.exchange(t.Context(), localMessage{Mode: "load", View: p.view, Rows: []localNote{{Body: "public"}}}, 1); err != nil {
		t.Fatal(err)
	}
	p.indexes[0].versions = []localRevision{{ID: "public"}}
	p.prepareText(t.Context(), "another project")
	if p.cmd == nil || p.seq != 3 || p.view != 1 || len(p.indexes[0].versions) != 1 || p.indexes[0].versions[0].ID != "public" {
		t.Fatal("preparation replaced the filtered view")
	}
}

func TestLocalProtocol(t *testing.T) {
	for _, op := range []string{"hang", "exit", "duplicate", "old", "replay", "outside", "too many", "noise", "outside naming", "naming"} {
		t.Run(op, func(t *testing.T) {
			p := fakeLocal(t)
			load := localMessage{View: 1, Mode: "load", Rows: []localNote{{Body: "private"}}}
			if _, err := p.exchange(t.Context(), load, 1); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
			defer cancel()
			req := localMessage{Mode: "recall", Query: op, K: 2, View: 1}
			if _, err := p.exchange(ctx, req, 1); err != errWorker || p.cmd != nil {
				t.Fatalf("untrusted result accepted %v", err)
			}
			if _, err := p.exchange(t.Context(), load, 1); err == nil {
				t.Fatal("missing backoff")
			}
			p.retry = time.Time{}
			if _, err := p.exchange(t.Context(), load, 1); err != nil {
				t.Fatal("could not restart")
			}
		})
	}
}

func TestLocalIdentifierRequiresBothSources(t *testing.T) {
	request := localMessage{Seq: 2, Mode: "orient", K: 3, View: 1}
	reply := localReply{Seq: 2, View: 1, Hits: []int{3, 1}, Identifier: []int{3, 1}}
	if !reply.valid(request, 3) {
		t.Fatal("lost a valid reference")
	}
	for _, bad := range [][]int{{}, {3}, {3, 3}, {1, 2}, {2, 1}, {3, 1, 3}} {
		reply.Identifier = bad
		if reply.valid(request, 3) {
			t.Fatalf("accepted an invalid pair %v", bad)
		}
	}
}

func TestLocalEarlierSourcesMustBeVisibleAndOlder(t *testing.T) {
	request := localMessage{Seq: 2, Mode: "recall", K: 4, View: 1}
	reply := localReply{Seq: 2, View: 1, Hits: []int{4, 5, 1, 2}, CheckEarlier: []int{2, 1}}
	if !reply.valid(request, 5) {
		t.Fatal("rejected two visible earlier records")
	}
	for _, bad := range [][]int{{}, {0}, {2, 2}, {3}, {4}, {5}, {6}} {
		reply.CheckEarlier = bad
		if reply.valid(request, 5) {
			t.Fatalf("accepted prior references %v", bad)
		}
	}
	reply.CheckEarlier = []int{1}
	request.Mode = "orient"
	if reply.valid(request, 5) {
		t.Fatal("automatic context cannot supply citation adjustments")
	}
}

func TestLocalEnvironment(t *testing.T) {
	t.Setenv("RILL_LOCAL_RECALL_DIR", t.TempDir())
	t.Setenv("RILL_FREEFORM_EMBEDDINGS", "1")
	t.Setenv("OPENROUTER_API_KEY", "must-stay-private")
	t.Setenv("RILL_TOKEN", "must-stay-private")
	t.Setenv("RILL_LOCAL_PYTHON", "")
	t.Setenv("RILL_LOCAL_MODELS", "")
	s := NewFromEnv()
	if s.embedder != nil {
		t.Fatal("an explicit local trial must stay local")
	}
	cmd := localCommand(os.Getenv("RILL_LOCAL_RECALL_DIR"))()
	if cmd == nil || strings.Contains(strings.Join(cmd.Env, " "), "private") || len(cmd.Env) == 0 {
		t.Fatal("helper environment")
	}
	t.Setenv("RILL_LOCAL_PYTHON", "python")
	if localCommand(os.Getenv("RILL_LOCAL_RECALL_DIR"))() != nil {
		t.Fatal("relative command")
	}
}

func TestLocalCommandPaths(t *testing.T) {
	dir := t.TempDir()
	python := filepath.Join(dir, "local runtime", "python")
	models := filepath.Join(dir, "models with spaces")
	t.Setenv("RILL_LOCAL_PYTHON", python)
	t.Setenv("RILL_LOCAL_MODELS", models)
	want := []string{python, "-B", "-m", "evidence.worker", "--models", models}
	cmd := localCommand(dir)()
	if cmd == nil || cmd.Path != python || cmd.Dir != dir || !slices.Equal(cmd.Args, want) {
		t.Fatal("expected the configured interpreter and fixed worker arguments")
	}
	if localCommand(".")() != nil {
		t.Fatal("relative working directory")
	}
	t.Setenv("RILL_LOCAL_MODELS", "models")
	if localCommand(dir)() != nil {
		t.Fatal("relative model directory")
	}
}

func TestLocalLiveEvidence(t *testing.T) {
	first := MemoryHit{ID: "memory:x", CreatedAt: "2024-02-02T12:30:00Z", Project: "red", Memory: "hotel"}
	var current MemoryHit
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		stmt := string(b)
		if !strings.Contains(stmt, "is_active = true AND project = \"red\"") {
			t.Error("lost scope")
		}
		hits := []MemoryHit{first}
		if strings.Contains(stmt, "FROM [memory:x] WHERE") {
			hits = nil
			if current.ID != "" {
				hits = append(hits, current)
			}
		}
		_ = json.NewEncoder(w).Encode([]any{map[string]any{"status": "OK", "result": hits}})
	}))
	defer server.Close()
	s := NewFreeform(NewClient(Config{URL: server.URL}), nil)
	p := fakeLocal(t)
	where := RecallQuery{Project: "red"}.where("")
	run := func(query string) localResult {
		return s.localSearch(t.Context(), p, localJob{ctx: t.Context(), where: where, msg: localMessage{Mode: "orient", Query: query, K: 5}})
	}
	current = first
	if r := run("room"); r.err != nil || len(r.hits) != 1 || r.hits[0].Memory != "hotel" {
		t.Fatal("valid evidence", r.err)
	}
	if r := run("naming"); r.err != nil || r.naming != first.ID {
		t.Fatal("missing name evidence")
	}
	if (localReply{Seq: 1, View: 1, Hits: []int{1}, Naming: 2}).valid(localMessage{Seq: 1, View: 1, Mode: "orient", K: 2}, 2) {
		t.Fatal("accepted a reference absent from the response")
	}
	if r := run("silence"); r.err != nil || len(r.hits) != 0 || p.view != 1 {
		t.Fatal("empty response or view reuse")
	}
	for _, mutate := range []func(*MemoryHit){
		func(h *MemoryHit) { *h = MemoryHit{} },
		func(h *MemoryHit) { h.Memory = "changed wording" },
		func(h *MemoryHit) { h.UpdatedAt = "2026-01-02T00:00:00Z" },
		func(h *MemoryHit) { h.Project = "moved" },
	} {
		current = first
		mutate(&current)
		if r := run("room"); r.err == nil || len(r.hits) > 0 {
			t.Fatal("returned changed or ineligible evidence")
		}
	}
	first.Memory = "revised"
	current = first
	if r := run("room"); r.err != nil || len(r.hits) != 1 || p.view <= 1 || r.hits[0].Memory != "revised" {
		t.Fatal("changed view not refreshed")
	}
}

func TestLocalFusion(t *testing.T) {
	a, b, c := MemoryHit{ID: "A"}, MemoryHit{ID: "B"}, MemoryHit{ID: "C"}
	direct := directLists(nil, []MemoryHit{a, c, b}, []MemoryHit{b, a})
	q := RecallQuery{Explain: true}
	got := rankLists(direct, q, time.Time{})
	if !slices.Equal([]string{got[0].ID, got[1].ID, got[2].ID}, []string{"B", "A", "C"}) ||
		len(got[0].Signals) != 1 || got[2].Signals[0].Rank != 3 {
		t.Fatalf("duplicated votes %+v", got)
	}
	graph := rankedList{name: "graph", hits: []MemoryHit{c}}
	evidence := rankedList{name: "evidence", hits: []MemoryHit{c}}
	got = rankLists(append(direct, graph, evidence), q, time.Time{})
	if got[0].ID != "C" || len(got[0].Signals) != 3 {
		t.Fatalf("lost graph or evidence votes %+v", got)
	}
}

func TestLocalCallerCancellation(t *testing.T) {
	l := &localRanker{jobs: make(chan localJob), done: make(chan struct{})}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got := l.rank(ctx, "", "orient", "sensitive", false, 5); got.err != errWorker {
		t.Fatal("ignored cancellation")
	}
	close(l.done)
	if got := l.rank(t.Context(), "", "orient", "any", false, 5); got.err != errWorker {
		t.Fatal("ignored shutdown")
	}
}

func TestLocalRankWait(t *testing.T) {
	// One reader may be finishing a long search as another arrives.
	// Advance a virtual clock so we can test both deadlines without sleeps on the host.
	const sec = time.Second
	for _, tc := range []struct {
		name, mode              string
		wait, work, caller, end time.Duration
		success                 bool
	}{
		{"briefing behind a lookup", "orient", 2200 * time.Millisecond, sec / 2, 10 * sec, 2700 * time.Millisecond, true},
		{"two long lookups", "recall", 2200 * time.Millisecond, 2200 * time.Millisecond, 10 * sec, 4400 * time.Millisecond, true},
		{"briefing sharing the database", "orient", sec, 2500 * time.Millisecond, 10 * sec, 3500 * time.Millisecond, true},
		{"slow briefing", "orient", 0, 5 * sec, 10 * sec, 3 * sec, false},
		{"briefing combined limit", "orient", 2 * sec, 2500 * time.Millisecond, 10 * sec, 4 * sec, false},
		{"slow lookup", "recall", 0, 7 * sec, 10 * sec, 4 * sec, false},
		{"long queue", "orient", 5 * sec, sec, 10 * sec, 4 * sec, false},
		{"combined limit", "recall", 5 * sec, 2 * sec, 10 * sec, 6 * sec, false},
		{"caller in queue", "orient", 2 * sec, sec, sec, sec, false},
		{"caller during search", "recall", sec, 2 * sec, 1500 * time.Millisecond, 1500 * time.Millisecond, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := &localRanker{jobs: make(chan localJob), done: make(chan struct{})}
				ctx, cancel := context.WithTimeout(t.Context(), tc.caller)
				defer cancel()
				go func() {
					select {
					case <-time.After(tc.wait):
					case <-l.done:
						return
					}
					select {
					case job := <-l.jobs:
						select {
						case <-job.ctx.Done():
						case <-time.After(tc.work):
							job.out <- localResult{}
						}
					case <-l.done:
					}
				}()
				start := time.Now()
				got := l.rank(ctx, "", tc.mode, "gallery lighting", false, 5)
				close(l.done)
				if elapsed := time.Since(start); elapsed != tc.end || (got.err == nil) != tc.success {
					t.Fatalf("elapsed %s, error %v, want %s with success=%t", elapsed, got.err, tc.end, tc.success)
				}
			})
		})
	}
}

// Observe the worker exactly while it is receiving a new view. A competing
// reader at this instant should join the normal bounded queue.
type observeLocalInput struct {
	io.WriteCloser
	check func()
}

func (o observeLocalInput) Write(data []byte) (int, error) {
	o.check()
	return o.WriteCloser.Write(data)
}

func TestLocalAlternatingViews(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		key := "public"
		if strings.Contains(string(body), "due_at") {
			key = "due"
		}
		if strings.Contains(string(body), "project = ") {
			key = "project_" + key
		}
		rows := []MemoryHit{{ID: "memory:" + key, Memory: key, CreatedAt: "2026-01-01T00:00:00Z"}}
		_ = json.NewEncoder(w).Encode([]any{map[string]any{"status": "OK", "result": rows}})
	}))
	defer server.Close()
	store := NewFreeform(NewClient(Config{URL: server.URL}), nil)
	store.local = &localRanker{}
	p := fakeLocal(t)
	command := p.command
	p.command = func() *exec.Cmd {
		if !store.local.warming.Load() {
			t.Fatal("cold start should let readers fall back immediately")
		}
		return command()
	}
	for range 3 {
		for _, test := range []struct {
			mode    string
			project bool
		}{{"recall", false}, {"orient", false}, {"recall", true}, {"orient", true}} {
			q, want := RecallQuery{}, "public"
			if test.project {
				q.Project = "red"
			}
			where := q.where("")
			if test.mode == "orient" {
				where = store.taskWhere(q.Project, time.Now())
				want = "due"
			}
			if test.project {
				want = "project_" + want
			}
			result := store.localSearch(t.Context(), p, localJob{
				ctx: t.Context(), where: where,
				msg: localMessage{Mode: test.mode, Query: "item", Scoped: test.project, K: 5},
			})
			if result.err != nil || len(result.hits) != 1 || result.hits[0].Memory != want {
				t.Fatalf("wrong %s view: %+v", want, result)
			}
			if p.view == 1 {
				p.input = observeLocalInput{p.input, func() {
					if store.local.warming.Load() {
						t.Fatal("switching views on a running worker disabled local search for other readers")
					}
				}}
			}
		}
	}
	if p.view != 4 {
		t.Fatalf("wanted 4 loads, got %d", p.view)
	}
	p.close()
	for _, i := range p.indexes {
		if i.id != 0 || len(i.versions) > 0 || len(i.bodies) > 0 {
			t.Fatal("cache survived worker exit")
		}
	}
}

func TestSubjectOnlyReplyCannotPromoteWeakResults(t *testing.T) {
	req := localMessage{Seq: 1, View: 1, Mode: "orient", K: 2}
	r := localReply{Seq: 1, View: 1, TopicOnly: true, Hits: []int{}}
	if !r.valid(req, 2) {
		t.Fatal("valid abstention")
	}
	r.Hits = []int{1}
	if r.valid(req, 2) {
		t.Fatal("promoted a rejected match to the briefing")
	}
	req.Mode = "recall"
	if r.valid(req, 2) {
		t.Fatal("no warning attached to explicit search")
	}
	r.Weak = true
	if !r.valid(req, 2) {
		t.Fatal("rejected an explicit lead with warning")
	}
}
