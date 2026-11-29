// Package prune implements the "evne prune" subcommand.
package prune

import (
	"context"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/nnutter/evne/internal/cli/skillselect"
	"github.com/nnutter/evne/internal/skills"
)

// NewCommand builds the "prune" subcommand.
func NewCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "prune",
		Short: "Review and remove untracked skills on disk",
		Args:  cobra.NoArgs,
		RunE:  runPrune,
	}
}

func runPrune(cmd *cobra.Command, _ []string) error {
	paths, err := skills.DefaultPaths()
	if err != nil {
		return err
	}
	report, err := skills.Prune(paths, skills.PruneOptions{
		SelectSkills: newPruneSelector(cmd.Context(), cmd.InOrStdin(), cmd.ErrOrStderr()),
	})
	if err != nil {
		return err
	}
	if len(report.Untracked) == 0 {
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), "No untracked skills to prune")
		return nil
	}
	for _, name := range report.Pruned {
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Pruned %s\n", name)
	}
	return nil
}

func newPruneSelector(
	ctx context.Context,
	in io.Reader,
	out io.Writer,
) func(names []string) ([]string, error) {
	return func(names []string) ([]string, error) {
		selected, cancelled, err := skillselect.SelectMany(
			ctx,
			"Select untracked skills to prune",
			names,
			in,
			out,
		)
		if err != nil {
			return nil, err
		}
		if cancelled {
			return nil, nil
		}
		return selected, nil
	}
}
