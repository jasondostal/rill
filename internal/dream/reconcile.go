package dream

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"time"
)

// A comparison supersedes a particular reading of a passage. A single
// source can contain unrelated facts that must remain discoverable.
type Revision struct {
	Previous string `json:"previous"`
	By       int    `json:"by"`
}

func (f Fact) Key() string {
	raw, _ := json.Marshal(f)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

type comparison struct {
	Old     string `json:"old"`
	Current string `json:"current"`
}

var correctionCue = regexp.MustCompile(`(?i)\b(?:supersed(?:e[sd]?|ing)|correct(?:s|ed|ion)|no longer|revers(?:e[sd]?|al)|revoked|replaced|changed (?:my|his|her|their|our) mind|lifted|withdrew|withdrawn)\b`)

// FocusWithPrior lets an explicit correction reach a previous reading
// even if some of its context has aged out of the project overview. Take
// at most one earlier review, including every original it depended on.
// This never changes which single revision receives credit.
func FocusWithPrior(target Note, visible []Note, prior []Page) Batch {
	b := Focus(target, visible)
	if len(b.Notes) < 2 || len(prior) == 0 || !correctionCue.MatchString(target.Text+" "+target.Outcome) {
		return b
	}
	live := make(map[string]time.Time)
	notes := make(map[string]Note)
	for _, n := range visible {
		if n.Project == target.Project {
			live[n.ID], notes[n.ID] = n.Updated, n
		}
	}
	for _, anchor := range b.Notes[1:] {
		if !anchor.Updated.Before(target.Updated) {
			continue
		}
		for _, p := range prior {
			if p.Overview || p.Project != target.Project || !p.Current(live) ||
				!slices.ContainsFunc(p.Inputs[:p.Targets], func(r Ref) bool { return r.ID == anchor.ID }) {
				continue
			}
			var relevant []Fact
			for _, f := range p.Facts {
				if slices.ContainsFunc(f.Quotes, func(q Quote) bool { return q.Role == "support" && q.ID == anchor.ID }) {
					relevant = append(relevant, f)
				}
			}
			if len(relevant) == 0 {
				continue
			}
			packet := slices.Clone(b.Notes)
			for _, ref := range p.Inputs {
				if !slices.ContainsFunc(packet, func(n Note) bool { return n.ID == ref.ID }) {
					packet = append(packet, notes[ref.ID])
				}
			}
			size := 0
			for _, n := range packet {
				size += len(n.Text) + len(n.Outcome)
			}
			if len(packet) <= maxNew+maxContext && size <= maxBody {
				p.Facts = relevant
				b.Prior, b.Notes = []Page{p}, packet
				return b
			}
		}
	}
	return b
}

func revisionChoices(b Batch, policy *Policy) (map[string]Fact, map[string]any) {
	// Share no extra sources, notes, identifiers or model metadata. A
	// prior claim helps identify the question, never proves its answer.
	prior := map[string]Fact{}
	wire := map[string]any{}
	if !b.Overview && (!policy.AllSources || b.Targets != 1 || len(b.Notes) == 0 ||
		!correctionCue.MatchString(b.Notes[0].Text+" "+b.Notes[0].Outcome)) {
		return prior, wire
	}
	labels := map[string]string{}
	live := map[string]time.Time{}
	for i, n := range b.Notes {
		live[n.ID] = n.Updated
		labels[n.ID] = fmt.Sprintf("n%d", i+1)
	}
	seen := map[string]bool{}
	for _, p := range b.Prior {
		if p.Overview || p.Project != b.Notes[0].Project || p.Version != Version {
			continue
		}
		// Prior findings may only be used if ALL inputs to the earlier
		// review (including incidental context) are in this packet.
		if p.Current(live) {
			for _, f := range p.Facts {
				if len(prior) >= 64 {
					return prior, wire
				}
				key := f.Key()
				if seen[key] || policy.excludes(f.Text) || !safeText(f.Text, 520) {
					continue
				}
				var refs []string
				for _, q := range f.Quotes {
					if q.Role == "support" && labels[q.ID] != "" {
						refs = append(refs, labels[q.ID])
					}
				}
				if len(refs) == 0 {
					continue
				}
				name := fmt.Sprintf("old%d", len(prior)+1)
				prior[name] = f
				wire[name] = obj{"claim": f.Text, "records": refs}
				seen[key] = true
			}
		}
	}
	return prior, wire
}

// An omission is never a retraction. Require an explicit comparison
// from the reviewer, a checked replacement, and new direct evidence.
// Refuse to let a later retelling overrule a genuine conflict.
func reconcile(page *Page, prior map[string]Fact, accepted map[string]int, revisions []comparison) {
	dates := map[string]time.Time{}
	for _, n := range page.Inputs {
		dates[n.ID] = n.Revision
	}
	latest := func(f Fact) time.Time {
		var at time.Time
		for _, q := range f.Quotes {
			if t := dates[q.ID]; t.After(at) {
				at = t
			}
		}
		return at
	}
	seen := map[string]bool{}
	for _, r := range revisions {
		before, ok := prior[r.Old]
		index, valid := accepted[r.Current]
		if !ok || !valid || seen[r.Old] {
			continue
		}
		after := page.Facts[index]
		if !latest(after).After(latest(before)) {
			continue
		}
		if before.Kind == "conflict" && !slices.Contains([]string{"conflict", "correction", "change"}, after.Kind) {
			continue
		}
		if before.Salience == "standing" && after.Salience != "standing" && !slices.Contains([]string{"change", "correction", "conflict"}, after.Kind) {
			continue
		}
		page.Revisions = append(page.Revisions, Revision{Previous: before.Key(), By: index})
		seen[r.Old] = true
	}
}
