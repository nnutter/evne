// Package diff implements the "evne diff" subcommand.
package diff

import (
	"github.com/spf13/cobra"

	"github.com/nnutter/evne/internal/cli/skillselect"
	"github.com/nnutter/evne/internal/skills"
)

// NewCommand builds the "diff" subcommand.
func NewCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:               "diff [skill]",
		Short:             "Show file content differences between a locked skill and disk",
		Args:              cobra.MaximumNArgs(1),
		ValidArgsFunction: skillselect.CompleteSingle,
		RunE:              runDiff,
	}
	cmd.Flags().String("color", colorAuto, "Colorize diff output (auto, always, never)")
	cmd.Flags().Bool("with-update", false, "Compare local files against the source's latest version instead of the locked version")
	return cmd
}

func runDiff(cmd *cobra.Command, args []string) error {
	colorMode, err := cmd.Flags().GetString("color")
	if err != nil {
		return err
	}
	if err := validateColorMode(colorMode); err != nil {
		return err
	}
	withUpdate, err := cmd.Flags().GetBool("with-update")
	if err != nil {
		return err
	}

	paths, err := skills.DefaultPaths()
	if err != nil {
		return err
	}

	skillName, cancelled, err := resolveSkillArg(cmd, args, paths)
	if err != nil {
		return err
	}
	if cancelled {
		return nil
	}

	out, err := skills.Diff(cmd.Context(), skillName, paths, skills.DiffOptions{
		WithUpdate: withUpdate,
	})
	if err != nil {
		return err
	}
	if out != "" {
		writeDiff(cmd.OutOrStdout(), out, colorMode)
	}
	return nil
}

func resolveSkillArg(cmd *cobra.Command, args []string, paths skills.Paths) (string, bool, error) {
	if len(args) == 1 {
		return args[0], false, nil
	}
	locked, err := skills.LockedSkills(paths)
	if err != nil {
		return "", false, err
	}
	return skillselect.Select(cmd.Context(), "Select a skill to diff", locked, cmd.InOrStdin(), cmd.ErrOrStderr())
}
