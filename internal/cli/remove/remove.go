// Package remove implements the "evne remove" (alias "rm") subcommand.
package remove

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/nnutter/evne/internal/cli/skillselect"
	"github.com/nnutter/evne/internal/skills"
)

// NewCommand builds the "remove" subcommand with an "rm" alias.
func NewCommand() *cobra.Command {
	return &cobra.Command{
		Use:               "remove [skill...]",
		Aliases:           []string{"rm"},
		Short:             "Remove installed skills and their lock file entries",
		ValidArgsFunction: skillselect.CompleteMany,
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := skills.DefaultPaths()
			if err != nil {
				return err
			}

			names, cancelled, err := resolveSkillArgs(cmd, args, paths)
			if err != nil {
				return err
			}
			if cancelled {
				return nil
			}

			removed, err := skills.Remove(names, paths)
			if err != nil {
				return err
			}
			for _, name := range removed {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Removed %s\n", name)
			}
			return nil
		},
	}
}

func resolveSkillArgs(cmd *cobra.Command, args []string, paths skills.Paths) ([]string, bool, error) {
	if len(args) > 0 {
		return args, false, nil
	}
	locked, err := skills.LockedSkills(paths)
	if err != nil {
		return nil, false, err
	}
	selected, cancelled, err := skillselect.Select(
		cmd.Context(),
		"Select a skill to remove",
		locked,
		cmd.InOrStdin(),
		cmd.ErrOrStderr(),
	)
	if err != nil {
		return nil, false, err
	}
	if cancelled {
		return nil, true, nil
	}
	return []string{selected}, false, nil
}
