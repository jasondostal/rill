package memory

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"path/filepath"
	"time"
)

// A trusted local process, shared by the server's reads. No shell, socket,
// database credentials, API keys or user-controlled executable paths.
func localCommand(dir string) func() *exec.Cmd {
	python := envOr("RILL_LOCAL_PYTHON", filepath.Join(dir, ".runtime/bin/python"))
	models := envOr("RILL_LOCAL_MODELS", filepath.Join(dir, "models"))
	return func() *exec.Cmd {
		if !filepath.IsAbs(dir) || !filepath.IsAbs(python) || !filepath.IsAbs(models) {
			return nil
		}
		// #nosec G204,G702 -- Only the operator sets these absolute paths. Requests go to stdin, never argv.
		cmd := exec.Command(python, "-B", "-m", "evidence.worker", "--models", models)
		cmd.Dir = dir
		cmd.Env = []string{
			"PYTHONNOUSERSITE=1", "PYTHONUTF8=1", "HF_HUB_OFFLINE=1", "TRANSFORMERS_OFFLINE=1",
			"OPENBLAS_NUM_THREADS=1", "OMP_NUM_THREADS=2", "MKL_NUM_THREADS=2", "TOKENIZERS_PARALLELISM=false",
		}
		return cmd
	}
}

type localNote struct {
	Body     string `json:"body"`
	Project  string `json:"project,omitempty"`
	Recorded string `json:"recorded"`
}

type localMessage struct {
	Slot     int         `json:"slot,omitempty"`
	Seq      uint64      `json:"seq"`
	View     uint64      `json:"view"`
	Mode     string      `json:"mode"`
	Rows     []localNote `json:"rows,omitempty"`
	Body     string      `json:"body,omitempty"`
	Query    string      `json:"query,omitempty"`
	Passages []string    `json:"passages,omitempty"`
	K        int         `json:"k,omitempty"`
	Scoped   bool        `json:"scoped,omitempty"`
}

type localReply struct {
	Weak         bool      `json:"weak,omitempty"`
	TopicOnly    bool      `json:"topic_only,omitempty"`
	Seq          uint64    `json:"seq"`
	View         uint64    `json:"view"`
	Hits         []int     `json:"hits"`
	Scores       []float64 `json:"scores,omitempty"`
	Identifier   []int     `json:"identifier,omitempty"`
	CheckEarlier []int     `json:"check_earlier,omitempty"`
	Naming       int       `json:"naming,omitempty"`
	Unfamiliar   bool      `json:"unfamiliar,omitempty"`
}

var errWorker = errors.New("local ranking unavailable")

// Task briefings omit rules, snoozed and expired rows. Preserve the two
// general views when a client switches to a project or applies filters.
// Bounded independently of the number of projects. Ordinals are private
// to the pipe and the search still checks the entire visible revision list.
const (
	allRecall = iota
	allTasks
	filteredRecall
	projectTasks
	localViewCount
)

type localIndex struct {
	id       uint64
	versions []localRevision
	bodies   [][32]byte
}

type rankProcess struct {
	view    uint64
	command func() *exec.Cmd
	cmd     *exec.Cmd
	input   io.WriteCloser
	output  *bufio.Reader
	seq     uint64
	indexes [localViewCount]localIndex
	retry   time.Time
}

func (p *rankProcess) start() error {
	cmd := p.command()
	if cmd == nil {
		return errWorker
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return errWorker
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close() // No worker started and no data was sent.
		return errWorker
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return errWorker
	}
	p.cmd, p.input, p.output = cmd, stdin, bufio.NewReaderSize(stdout, 4096)
	return nil
}

func (p *rankProcess) close() {
	if p.cmd == nil {
		return
	}
	_ = p.input.Close() // Always kill and reap the worker, even if the pipe is broken.
	_ = p.cmd.Process.Kill()
	_ = p.cmd.Wait()
	p.cmd = nil
	p.indexes = [localViewCount]localIndex{}
}

// This command has no access to the set of searchable positions. Only a
// successful load can replace the current view and its revision checks.
func (p *rankProcess) prepareText(root context.Context, body string) {
	ctx, cancel := context.WithTimeout(root, 4*time.Second)
	defer cancel()
	_, _ = p.exchange(ctx, localMessage{Mode: "prepare", View: p.view, Body: body}, 0)
}

// Single caller. A broken pipe, stalled child or malformed frame invalidates
// the whole session. Never propagate child output or input in an error.
func (p *rankProcess) exchange(ctx context.Context, m localMessage, n int) (localReply, error) {
	if ctx.Err() != nil || time.Now().Before(p.retry) {
		return localReply{}, errWorker
	}
	if p.cmd == nil {
		if (m.Mode != "load" && m.Mode != "prepare") || p.start() != nil {
			p.retry = time.Now().Add(5 * time.Second)
			return localReply{}, errWorker
		}
	}
	p.seq++
	m.Seq = p.seq
	child := p.cmd.Process
	stop := context.AfterFunc(ctx, func() { _ = child.Kill() })
	var reply localReply
	err := json.NewEncoder(p.input).Encode(m)
	if err == nil {
		var line []byte
		if line, err = p.output.ReadSlice('\n'); err == nil {
			err = json.Unmarshal(line, &reply)
		}
	}
	if !stop() || err != nil || !reply.valid(m, n) {
		p.close()
		p.retry = time.Now().Add(5 * time.Second)
		return localReply{}, errWorker
	}
	return reply, nil
}

func (r localReply) valid(m localMessage, count int) bool {
	if r.Seq != m.Seq || r.View != m.View || r.Hits == nil || len(r.Hits) > m.K {
		return false
	}
	if m.Mode == "compare" {
		return len(m.Passages) > 0 && len(m.Passages) <= 8 && len(r.Scores) == len(m.Passages) &&
			len(r.Hits) == 0 && r.Naming == 0 && !r.TopicOnly && !r.Weak && !r.Unfamiliar && r.Identifier == nil && r.CheckEarlier == nil
	}
	if r.Scores != nil {
		return false
	}
	if r.TopicOnly && !(m.Mode == "orient" && len(r.Hits) == 0 || m.Mode == "recall" && r.Weak) {
		return false
	}
	seen := make(map[int]bool, len(r.Hits))
	for _, pos := range r.Hits {
		if pos < 1 || pos > count || seen[pos] {
			return false
		}
		seen[pos] = true
	}
	if r.Identifier != nil {
		return r.CheckEarlier == nil && r.Naming == 0 && len(r.Identifier) == 2 && r.Identifier[0] != r.Identifier[1] &&
			seen[r.Identifier[0]] && seen[r.Identifier[1]]
	}
	if r.CheckEarlier != nil {
		if m.Mode != "recall" || r.Naming != 0 || len(r.CheckEarlier) == 0 || len(r.Hits) < 2 {
			return false
		}
		for _, pos := range r.CheckEarlier {
			// Positions increase with filing time. Only earlier, distinct
			// records already present in this result may be flagged.
			if !seen[pos] || pos >= r.Hits[0] {
				return false
			}
			delete(seen, pos)
		}
	}
	return r.Naming == 0 || (m.Mode == "orient" && seen[r.Naming])
}
