// Package add implements the "evne add" subcommand.
package add

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/nnutter/evne/internal/skills"
)

// NewCommand builds the "add" subcommand.
func NewCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "add <source>",
		Short: "Install skills from a repository into ~/.agents/skills",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := skills.DefaultPaths()
			if err != nil {
				return err
			}
			installed, err := skills.Add(cmd.Context(), args[0], paths, skills.AddOptions{})
			if err != nil {
				return err
			}
			for _, sk := range installed {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Installed %s (%s)\n", sk.Name, sk.InstallDir)
			}
			return nil
		},
	}
}
