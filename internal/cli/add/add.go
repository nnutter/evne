// Package add implements the "evne add" subcommand.
package add

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/nnutter/evne/internal/cli/approval"
	"github.com/nnutter/evne/internal/config"
	"github.com/nnutter/evne/internal/githubmeta"
	"github.com/nnutter/evne/internal/skills"
)

// NewCommand builds the "add" subcommand.
func NewCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "add <source>",
		Short: "Install skills from a repository into ~/.agents/skills",
		Args:  cobra.ExactArgs(1),
		RunE:  runAdd,
	}
	cmd.Flags().String("min-age", "7d", "Minimum age for GitHub repositories and commits (e.g. 7d, 24h, 0 to disable)")
	cmd.Flags().StringSlice("skill", nil, "Install only the named skill (repeatable)")
	cmd.Flags().Bool("allow-non-github", false, "Allow installing from non-GitHub sources without interactive approval")
	cmd.Flags().Bool("allow-extra-files", false, "Allow installing skills with files beyond SKILL.md without interactive approval")
	return cmd
}

func runAdd(cmd *cobra.Command, args []string) error {
	minAge, minAgeForSource, extraFilesExcludedForSource, err := resolveAddPolicy(cmd)
	if err != nil {
		return err
	}
	skillNames, err := cmd.Flags().GetStringSlice("skill")
	if err != nil {
		return err
	}
	allowNonGitHub, err := cmd.Flags().GetBool("allow-non-github")
	if err != nil {
		return err
	}
	allowExtraFiles, err := cmd.Flags().GetBool("allow-extra-files")
	if err != nil {
		return err
	}
	paths, err := skills.DefaultPaths()
	if err != nil {
		return err
	}
	installed, err := skills.Add(cmd.Context(), args[0], paths, skills.AddOptions{
		Skills:                      skillNames,
		MinAge:                      minAge,
		MinAgeForSource:             minAgeForSource,
		AllowNonGitHub:              allowNonGitHub,
		AllowExtraFiles:             allowExtraFiles,
		ExtraFilesExcludedForSource: extraFilesExcludedForSource,
		ApproveNonGitHub: func(req skills.NonGitHubSourceRequest) (bool, error) {
			return approval.ConfirmNonGitHub(cmd.InOrStdin(), cmd.ErrOrStderr(), req.Source, req.URL, req.Action)
		},
		ApproveExtraFiles: func(req skills.ExtraFilesRequest) (bool, error) {
			return approval.ConfirmExtraFiles(cmd.InOrStdin(), cmd.ErrOrStderr(), req)
		},
	})
	if err != nil {
		return err
	}
	for _, sk := range installed {
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Installed %s (%s)\n", sk.Name, sk.InstallDir)
	}
	return nil
}

func resolveAddPolicy(cmd *cobra.Command) (time.Duration, func(string) time.Duration, func(string) bool, error) {
	if cmd.Flags().Changed("min-age") {
		minAgeStr, err := cmd.Flags().GetString("min-age")
		if err != nil {
			return 0, nil, nil, err
		}
		minAge, err := githubmeta.ParseDuration(minAgeStr)
		if err != nil {
			return 0, nil, nil, fmt.Errorf("invalid --min-age: %w", err)
		}
		return minAge, nil, nil, nil
	}
	cfg, err := config.LoadDefault()
	if err != nil {
		return 0, nil, nil, err
	}
	return 0, cfg.MinAgeForSource, cfg.ExtraFilesExcludedForSource, nil
}
