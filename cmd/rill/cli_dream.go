package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode"

	"github.com/jasondostal/rill/internal/memory"
	"github.com/spf13/cobra"
)

func dreamPath(id string) string { return "/api/dreams/" + url.PathEscape(id) }

func prepareDream(ctx context.Context, c *restClient, project string, sources []string) (json.RawMessage, error) {
	var packet json.RawMessage
	params := map[string]any{"project": project}
	if len(sources) > 0 {
		params["sources"] = sources
	}
	err := c.post(ctx, "/api/dreams/prepare", params, &packet)
	return packet, err
}

func submitDream(cmd *cobra.Command, c *restClient, id string, body []byte) error {
	var review json.RawMessage
	if !json.Valid(body) {
		return fmt.Errorf("expected one JSON draft")
	}
	if err := c.post(cmd.Context(), dreamPath(id)+"/submit", json.RawMessage(body), &review); err != nil {
		return err
	}
	return writeJSON(cmd.OutOrStdout(), review)
}

func dreamCmd() *cobra.Command {
	root := &cobra.Command{Use: "dream", Short: "Prepare evidence, review a draft or publish a briefing"}
	var project string
	root.PersistentFlags().StringVar(&project, "project", "", "Focus on one project (default: unscoped notes)")
	root.AddCommand(fingerprintCmd(&project), replayCmd(&project), inspectDreamCmd(), dreamStatusCmd(), reviewListCmd(&project), reviewVisibilityCmd("hide", true), reviewVisibilityCmd("restore", false))
	root.AddCommand(&cobra.Command{
		Use: "retry", Short: "Retry malformed automatic reviews within the spending limit (admin)", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var response json.RawMessage
			if err := newRESTClient().post(cmd.Context(), "/api/dreams/retry", struct{}{}, &response); err != nil {
				return err
			}
			return writeJSON(cmd.OutOrStdout(), response)
		}})
	var sources []string
	prepare := &cobra.Command{
		Use: "prepare", Short: "Snapshot evidence for an offline agent", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			packet, err := prepareDream(cmd.Context(), newRESTClient(), project, sources)
			if err != nil {
				return err
			}
			return writeJSON(cmd.OutOrStdout(), packet)
		},
	}
	prepare.Flags().StringArrayVar(&sources, "source", nil, "Select only these current memory IDs, including structured history (repeatable)")
	root.AddCommand(prepare, &cobra.Command{
		Use: "submit <run-id>", Short: "Save the JSON draft from stdin for review", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			data, err := io.ReadAll(cmd.InOrStdin())
			if err != nil {
				return err
			}
			return submitDream(cmd, newRESTClient(), args[0], data)
		},
	}, &cobra.Command{
		Use: "run -- <program> [args...]", Short: "Pipe a snapshot through a local agent and save its draft",
		Long: "The selected program receives all eligible notes for the scope on stdin. It must return a single JSON draft on stdout. The draft requires a separate publish command.",
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 || cmd.ArgsLenAtDash() != 0 {
				return fmt.Errorf("specify an agent with -- <program> [args...]")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			client := newRESTClient()
			packet, err := prepareDream(cmd.Context(), client, project, nil)
			if err != nil {
				return err
			}
			var run struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(packet, &run); err != nil {
				return err
			}
			fmt.Fprintln(cmd.ErrOrStderr(), "Prepared", run.ID)
			// Only local, explicit CLI arguments can choose an executable.
			// No shell expansion. Keep the server token out of agent inputs.
			agent := exec.CommandContext(cmd.Context(), args[0], args[1:]...) // #nosec G204 -- user-selected CLI program
			agent.Env = []string{}
			for _, entry := range os.Environ() {
				if !strings.HasPrefix(entry, "RILL_") && !strings.HasPrefix(entry, "SURREAL_") {
					agent.Env = append(agent.Env, entry)
				}
			}
			agent.Stdin = bytes.NewReader(packet)
			agent.Stderr = cmd.ErrOrStderr()
			draft, err := agent.Output()
			if err != nil {
				return fmt.Errorf("dream agent: %w", err)
			}
			return submitDream(cmd, client, run.ID, draft)
		},
	}, &cobra.Command{
		Use: "publish <run-id>", Short: "Activate a reviewed draft for its scope (admin)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var review json.RawMessage
			if err := newRESTClient().post(cmd.Context(), dreamPath(args[0])+"/publish", nil, &review); err != nil {
				return err
			}
			return writeJSON(cmd.OutOrStdout(), review)
		},
	})
	return root
}

func inspectDreamCmd() *cobra.Command {
	var evidence bool
	cmd := &cobra.Command{
		Use: "inspect <run-id>", Short: "Review evidence, interpretation and publication state", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client := newRESTClient()
			var raw json.RawMessage
			if err := client.get(cmd.Context(), dreamPath(args[0]), &raw); err != nil {
				return err
			}
			if !evidence {
				return writeJSON(cmd.OutOrStdout(), raw)
			}
			var review memory.DreamReview
			if err := json.Unmarshal(raw, &review); err != nil {
				return err
			}
			return reviewEvidence(cmd.Context(), cmd.OutOrStdout(), client, review)
		},
	}
	cmd.Flags().BoolVar(&evidence, "evidence", false, "Read each finding alongside its cited notes")
	return cmd
}

// Buffer until all cited revisions check out. A note can change between
// inspecting a run and reading its evidence.
func reviewEvidence(ctx context.Context, out io.Writer, client *restClient, review memory.DreamReview) error {
	if review.Output == nil {
		return fmt.Errorf("this run has no draft")
	}
	versions := make(map[string]string)
	for _, input := range review.Inputs {
		versions[input.MemoryID] = input.Revision
	}
	notes := make(map[string]memory.MemoryRow)
	getNote := func(id string) (memory.MemoryRow, error) {
		if n, ok := notes[id]; ok {
			return n, nil
		}
		var n memory.MemoryRow
		path := "/api/memory/" + url.PathEscape(strings.TrimPrefix(id, "memory:"))
		if err := client.get(ctx, path, &n); err != nil {
			return n, err
		}
		if n.ID != id || !n.IsActive || n.UpdatedAt.UTC().Format(time.RFC3339Nano) != versions[id] {
			return n, fmt.Errorf("evidence changed for %s, prepare a new run", id)
		}
		if n.Memory == "" {
			n.Memory = strings.TrimSpace(n.Summary + "\n\n" + n.Details)
		}
		notes[id] = n
		return n, nil
	}
	return printEvidence(out, fmt.Sprintf("%s · published=%t", review.ID, review.Published), review.Output, getNote)
}

// A replay must use the checked packet. Fetching a current note here could
// silently show a later revision than the one the agent actually read.
func replayEvidence(out io.Writer, packet *memory.ReplayPacket, draft *memory.DreamOutput) error {
	notes := make(map[string]memory.MemoryRow)
	for _, note := range packet.Notes {
		notes[note.ID] = note
	}
	header := fmt.Sprintf("%s · before %s · approximate=%t", packet.ID, packet.Cutoff.Format(time.RFC3339Nano), packet.Approximate)
	return printEvidence(out, header, draft, func(id string) (memory.MemoryRow, error) {
		n, ok := notes[id]
		if !ok {
			return n, fmt.Errorf("missing replay note %s", id)
		}
		return n, nil
	})
}

func printEvidence(out io.Writer, header string, draft *memory.DreamOutput, getNote func(string) (memory.MemoryRow, error)) error {
	var b strings.Builder
	fmt.Fprintf(&b, "%s · %s · findings %d\n", header, draft.Model, len(draft.Findings))
	for _, f := range draft.Findings {
		fmt.Fprintf(&b, "\n[%s · %s] %s\n%s\n", f.Section, f.Kind, f.Scope, f.Text)
		for _, group := range []struct {
			role string
			ids  []string
		}{{"Earlier", f.Earlier}, {"Support", f.Sources}, {"Exception", f.Exceptions}, {"Disagreement", f.Contrary}} {
			for _, id := range group.ids {
				n, err := getNote(id)
				if err != nil {
					return err
				}
				fmt.Fprintf(&b, "  %s · %s · recorded %s", group.role, id, n.CreatedAt.UTC().Format(time.RFC3339))
				if !n.CreatedAt.Equal(n.UpdatedAt) {
					fmt.Fprintf(&b, " · updated %s", n.UpdatedAt.UTC().Format(time.RFC3339))
				}
				if n.Author != "" {
					fmt.Fprintf(&b, " · writer %q", n.Author)
				}
				fmt.Fprintf(&b, "\n    %q\n", n.Memory)
				if f.Kind != "report" && sharesPassage(f.Text, n.Memory) {
					fmt.Fprintln(&b, "    Review shared wording. Check what the other citations add.")
				}
				if n.Outcome != "" {
					fmt.Fprintf(&b, "    Outcome %q\n", n.Outcome)
				}
			}
		}
	}
	_, err := io.WriteString(out, b.String())
	return err
}

// Repeating a passage is a review cue. A direct quote may be deliberate,
// so this never blocks a draft or changes the ranking.
func sharesPassage(claim, note string) bool {
	const width = 12
	words := func(text string) []string {
		return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r)
		})
	}
	a := words(claim)
	if len(a) < width {
		return false
	}
	phrases := map[string]bool{}
	for i := width; i <= len(a); i++ {
		phrases[strings.Join(a[i-width:i], " ")] = true
	}
	b := words(note)
	for i := width; i <= len(b); i++ {
		if phrases[strings.Join(b[i-width:i], " ")] {
			return true
		}
	}
	return false
}

func replayCmd(project *string) *cobra.Command {
	var before, archive, snapshot, check string
	var also []string
	var manifest, evidence bool
	cmd := &cobra.Command{
		Use: "replay", Short: "Reconstruct a read-only dream packet before a withheld decision",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if evidence && check == "" {
				return fmt.Errorf("--evidence requires --check with a replay ID and a draft on stdin")
			}
			at, err := time.Parse(time.RFC3339Nano, before)
			if err != nil {
				return fmt.Errorf("--before requires an RFC3339 timestamp with time zone")
			}
			q := memory.ReplayQuery{Before: at, Projects: append([]string{*project}, also...)}
			var packet *memory.ReplayPacket
			switch {
			case snapshot != "":
				file, openErr := os.Open(snapshot) // #nosec G304,G703 -- explicit local CLI input
				if openErr != nil {
					return openErr
				}
				defer file.Close()
				packet, err = memory.ReplaySnapshot(file, q)
			case archive != "":
				packet, err = memory.ReplayArchive(archive, q)
			default:
				packet = &memory.ReplayPacket{}
				err = newRESTClient().post(cmd.Context(), "/api/dreams/replay", q, packet)
			}
			if err != nil {
				return err
			}
			if check != "" {
				var draft memory.DreamOutput
				dec := json.NewDecoder(cmd.InOrStdin())
				dec.DisallowUnknownFields()
				if dec.Decode(&draft) != nil || dec.Decode(new(any)) != io.EOF {
					return fmt.Errorf("expected one JSON dream draft on stdin")
				}
				if err := packet.ValidateDraft(check, draft); err != nil {
					return err
				}
				if evidence {
					return replayEvidence(cmd.OutOrStdout(), packet, &draft)
				}
				return writeJSON(cmd.OutOrStdout(), map[string]any{"id": packet.ID, "validated": true})
			}
			if manifest {
				packet.Notes = nil
			}
			return writeJSON(cmd.OutOrStdout(), packet)
		},
	}
	cmd.Flags().StringVar(&before, "before", "", "Exclusive recording-time cutoff (RFC3339)")
	cmd.Flags().StringArrayVar(&also, "also-project", nil, "Include another explicit scope for discovery (repeatable)")
	cmd.Flags().StringVar(&archive, "archive-dir", "", "Read a verified local archive instead of the trial server (approximate history)")
	cmd.Flags().StringVar(&snapshot, "rill-snapshot", "", "Read a local JSON snapshot of legacy Rill rows (approximate history)")
	cmd.MarkFlagsMutuallyExclusive("rill-snapshot", "archive-dir")
	cmd.Flags().BoolVar(&manifest, "manifest-only", false, "Omit note text from the output")
	cmd.Flags().StringVar(&check, "check", "", "Validate a JSON draft on stdin against this replay ID")
	cmd.Flags().BoolVar(&evidence, "evidence", false, "Show the checked draft alongside the historical note revisions")
	cmd.MarkFlagsMutuallyExclusive("manifest-only", "check")
	return cmd
}

func dreamStatusCmd() *cobra.Command {
	var asJSON bool
	command := &cobra.Command{Use: "status", Short: "Check background review coverage, failures and spending", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var d memory.DreamStatus
			if err := newRESTClient().get(cmd.Context(), "/api/dreams/status", &d); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				return writeJSON(out, d)
			}
			fmt.Fprint(out, "Background review ", d.State)
			if d.Issue != "" {
				fmt.Fprintf(out, " (%s)", d.Issue)
			}
			fmt.Fprintln(out)
			if d.Checked.IsZero() || d.DailyCents == 0 {
				return nil
			}
			fmt.Fprintf(out, "%d of %d current memories reviewed, %d unreviewed (%d queued, %d local only)\n", d.Reviewed, d.Active, d.Unreviewed, d.Pending, d.Local)
			if d.AllSources {
				fmt.Fprintln(out, "Review enabled for all projects and capture sources")
			}
			fmt.Fprintf(out, "%d findings, %d unresolved conflicts, %d rejected, %d withdrawn reviews\n", d.Facts, d.Conflicts, d.Rejected, d.Withheld)
			if d.WithheldFindings > 0 {
				fmt.Fprintf(out, "Individual findings withheld  %d\n", d.WithheldFindings)
			}
			fmt.Fprintf(out, "%s UTC  $%.6f of $%.2f reserved or used for routine review today\n", d.Spend.Day, float64(d.Spend.Used)/1e6, float64(d.DailyCents)/100)
			if b := d.BackfillSpend; b != nil {
				fmt.Fprintf(out, "Separate backfill  $%.6f reserved or used over %d calls\n", float64(b.Total)/1e6, b.Calls)
			}
			fmt.Fprintln(out, "Checked", d.Checked.Format(time.RFC3339))
			if d.Deferred > 0 {
				fmt.Fprintln(out, "Deferred reviews", d.Deferred)
			}
			if d.RetryAt != nil {
				fmt.Fprintln(out, "Next retry after", d.RetryAt.Format(time.RFC3339))
			}
			if d.Latest != nil {
				fmt.Fprintln(out, "Latest publication", d.Latest.Format(time.RFC3339))
			}
			return nil
		}}
	command.Flags().BoolVar(&asJSON, "json", false, "Output JSON")
	return command
}
func reviewListCmd(project *string) *cobra.Command {
	return &cobra.Command{Use: "reviews", Short: "List automatic findings, evidence and withdrawn review IDs as JSON (admin)", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var reviews json.RawMessage
			if err := newRESTClient().get(cmd.Context(), "/api/dreams/reviews?project="+url.QueryEscape(*project), &reviews); err != nil {
				return err
			}
			return writeJSON(cmd.OutOrStdout(), reviews)
		}}
}
func reviewVisibilityCmd(action string, hidden bool) *cobra.Command {
	return &cobra.Command{Use: action + " <review-id>", Short: "Change visibility of an automatic review, preserving its sources (admin)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var result json.RawMessage
			if err := newRESTClient().post(cmd.Context(), dreamPath(args[0])+"/visibility", map[string]bool{"hidden": hidden}, &result); err != nil {
				return err
			}
			return writeJSON(cmd.OutOrStdout(), result)
		}}
}

// This is a local inspection. The CLI cannot change the server policy.
func fingerprintCmd(project *string) *cobra.Command {
	return &cobra.Command{
		Use:   "fingerprint <memory-id>",
		Short: "Inspect private source text and its revision fingerprint without approving it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var row memory.MemoryRow
			id := strings.TrimPrefix(args[0], "memory:")
			if id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/?#") {
				return fmt.Errorf("expected a memory ID")
			}
			if err := newRESTClient().get(cmd.Context(), "/api/memory/"+url.PathEscape(id), &row); err != nil {
				return err
			}
			if row.ID != "memory:"+id || !row.IsActive || row.UpdatedAt.IsZero() || row.Kind == "rule" {
				return fmt.Errorf("expected an active non-rule memory")
			}
			if *project != "" && *project != row.Project {
				return fmt.Errorf("project scope does not match")
			}
			n := row.ReviewNote("")
			return writeJSON(cmd.OutOrStdout(), map[string]any{
				"id": n.ID, "project": n.Project, "updated_at": n.Updated, "text": n.Text, "outcome": n.Outcome, "sha256": n.Fingerprint(),
			})
		},
	}
}
