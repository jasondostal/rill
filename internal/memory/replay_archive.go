package memory

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// ReplaySnapshot accepts only a flat projection of structured memory rows.
// A mutable row's earliest defensible time is the last write we can prove.
// Do not follow graph links or use valid_from to backdate knowledge.
func ReplaySnapshot(r io.Reader, q ReplayQuery) (*ReplayPacket, error) {
	if err := q.validate(); err != nil {
		return nil, err
	}
	var records []struct {
		ID      string     `json:"id"`
		Project string     `json:"project"`
		Kind    string     `json:"kind"`
		Author  string     `json:"author"`
		Summary string     `json:"summary"`
		Details string     `json:"details"`
		Created time.Time  `json:"created_at"`
		Updated time.Time  `json:"updated_at"`
		Active  *bool      `json:"is_active"`
		Open    bool       `json:"open"`
		Due     *time.Time `json:"due_at"`
		Pinned  bool       `json:"pinned"`
		Outcome string     `json:"outcome"`
	}
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if dec.Decode(&records) != nil || records == nil || dec.Decode(new(any)) != io.EOF {
		return nil, fmt.Errorf("expected one JSON array of structured memory rows")
	}
	seen := make(map[string]bool)
	var rows []MemoryRow
	for _, rec := range records {
		if rec.Active == nil || !strings.HasPrefix(rec.ID, "memory:") || safeRecordID(rec.ID) != nil || seen[rec.ID] {
			return nil, fmt.Errorf("missing active state, invalid or duplicate snapshot ID")
		}
		seen[rec.ID] = true
		if !*rec.Active {
			continue
		}
		if rec.Created.IsZero() || rec.Updated.Before(rec.Created) || strings.TrimSpace(rec.Summary) == "" {
			return nil, fmt.Errorf("snapshot needs summary, created_at and reliable updated_at for %s", rec.ID)
		}
		if !rec.Updated.Before(q.Before) {
			continue
		}
		body := rec.Summary
		if rec.Details != "" {
			body += "\n\n" + rec.Details
		}
		rows = append(rows, MemoryRow{ID: rec.ID, Memory: body, Source: "rill-snapshot",
			Kind: rec.Kind, Author: rec.Author, Project: rec.Project, IsActive: true,
			CreatedAt: rec.Created.UTC(), UpdatedAt: rec.Updated.UTC(), Pinned: rec.Pinned,
			DueAt: rec.Due, Open: rec.Open, Outcome: rec.Outcome})
	}
	return q.packet("rill-snapshot", true, rows, nil)
}

// ReplayArchive is local-only. These exports lack edit and deletion history.
// Verify the complete archive, but never include future rows or the archive
// checksum in the packet. Replaying a larger archive must not hint at the future.
func ReplayArchive(dir string, q ReplayQuery) (*ReplayPacket, error) {
	if err := q.validate(); err != nil {
		return nil, err
	}
	read := func(name string, target any) error {
		b, err := os.ReadFile(filepath.Join(dir, name)) // #nosec G304,G703 -- local CLI archive, never a request path
		if err != nil {
			return err
		}
		return json.Unmarshal(b, target)
	}
	var hashes map[string]string
	if err := read("content_hashes.json", &hashes); err != nil {
		return nil, err
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var base string
	for _, f := range files {
		if strings.HasSuffix(f.Name(), "-export-latest.json") {
			if base != "" {
				return nil, fmt.Errorf("ambiguous archive: multiple base exports")
			}
			base = f.Name()
		}
	}
	if base == "" {
		return nil, fmt.Errorf("missing base archive export")
	}
	parts := []string{base}
	deltaPrefix := strings.TrimSuffix(base, "latest.json") + "delta-"
	for _, f := range files {
		if strings.HasPrefix(f.Name(), deltaPrefix) && strings.HasSuffix(f.Name(), ".json") {
			parts = append(parts, f.Name())
		}
	}
	var rows []MemoryRow
	for _, name := range parts {
		var records []struct {
			ID      int64     `json:"id"`
			Content string    `json:"content"`
			Created time.Time `json:"created_at"`
			Project string    `json:"project"`
			Author  string    `json:"author"`
			Kind    string    `json:"type"`
		}
		if err := read(name, &records); err != nil {
			return nil, err
		}
		for _, r := range records {
			id := strconv.FormatInt(r.ID, 10)
			if r.ID <= 0 || r.Created.IsZero() || hashes[id] != fmt.Sprintf("%x", sha256.Sum256([]byte(r.Content))) {
				return nil, fmt.Errorf("invalid, duplicate or unverified archive record %s", id)
			}
			delete(hashes, id)
			if !r.Created.Before(q.Before) {
				continue
			}
			rows = append(rows, MemoryRow{ID: "archive:" + id, Memory: r.Content, Source: "legacy-archive",
				CreatedAt: r.Created.UTC(), UpdatedAt: r.Created.UTC(), Project: r.Project, Author: r.Author,
				Kind: r.Kind, IsActive: true})
		}
	}
	if len(hashes) > 0 {
		return nil, fmt.Errorf("incomplete archive: %d records missing", len(hashes))
	}
	return q.packet("legacy-archive", true, rows, nil)
}
