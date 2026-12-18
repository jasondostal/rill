package main

import (
	"fmt"

	"github.com/jasondostal/rill/internal/version"
	"github.com/spf13/cobra"
)

// BuildCommands wires every CLI subcommand under a single root.
// Memory subcommands speak REST to the rill server using a bearer token —
// no direct SurrealDB access. The CLI is portable: it runs from any machine
// that can reach RILL_HOST.
//
// The MCP server itself is started via `rill serve` and is handled in
// main.go BEFORE Cobra runs.
func BuildCommands() *cobra.Command {
	root := &cobra.Command{
		Use:     "rill",
		Version: version.Current,
		Short:   "Capture notes and look up evidence in Rill",
		Long: `Rill stores notes in your own words. Use RILL_HOST for the server
base URL and RILL_TOKEN for your personal access token.

  rill remember "The west gallery now needs a blue bulb."
  rill remember --project gallery --file notes.txt
  rill orient --task "Which bulbs should we order?"
  rill recall "west gallery" --strategy literal
  rill memories
  rill memory <id>
  rill edit-memory <id> --memory "Use an amber bulb."
  rill edit-memory <id> --due 2030-10-01
  rill forget <id>`,
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmd.Help()
		},
	}

	// serve is handled in main.go before Cobra runs; we list it here for --help discoverability.
	root.AddCommand(&cobra.Command{
		Use:   "serve",
		Short: "Start the rill server",
		RunE: func(cmd *cobra.Command, args []string) error {
			return fmt.Errorf("server mode is handled by the main binary — run 'rill serve' directly")
		},
	})

	addMemoryCommands(root)
	addDocCommands(root)
	addCompletionCommand(root)
	return root
}
