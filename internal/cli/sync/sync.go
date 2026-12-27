// Package sync implements the "evne sync" subcommand.
package sync

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"charm.land/log/v2"
	"github.com/spf13/cobra"

	"github.com/nnutter/evne/internal/cli/approval"
	"github.com/nnutter/evne/internal/cli/skillselect"
	"github.com/nnutter/evne/internal/config"
	"github.com/nnutter/evne/internal/githubmeta"
	"github.com/nnutter/evne/internal/skills"
)

// NewCommand builds the "sync" subcommand.
func NewCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "sync",
		Short: "Reconcile installed skills with .skill-lock.json",
		Args:  cobra.NoArgs,
		RunE:  runSync,
	}
	cmd.Flags().Bool("dry-run", false, "Report skills that would be restored or updated without modifying disk")
	cmd.Flags().Bool("update", false, "Fetch the latest revision from each source")
	cmd.Flags().Bool("discover", false, "Discover new skills in synced sources and select which to install (requires --update)")
	cmd.Flags().StringSlice("add-discovered", nil, "Automatically install newly discovered skills and remove skills deleted from the named source (repeatable, requires --update)")
	cmd.Flags().StringSlice("skill", nil, "Sync only the named skill (repeatable)")
	cmd.Flags().StringSlice("skip-source", nil, "Skip updating skills from the named source (repeatable, requires --update)")
	cmd.Flags().StringSlice("source", nil, "Sync only installed skills from the named source (repeatable)")
	cmd.Flags().String("min-age", "7d", "Minimum age for GitHub repositories and commits (requires --update)")
	cmd.Flags().Bool("allow-non-github", false, "Allow updating from non-GitHub sources without interactive approval (requires --update)")
	cmd.Flags().Bool("allow-extra-files", false, "Allow non-SKILL.md file changes without interactive approval (requires --update)")
	_ = cmd.RegisterFlagCompletionFunc("add-discovered", skillselect.CompleteSourceFlag)
	_ = cmd.RegisterFlagCompletionFunc("skill", skillselect.CompleteSkillFlag)
	_ = cmd.RegisterFlagCompletionFunc("skip-source", skillselect.CompleteSourceFlag)
	_ = cmd.RegisterFlagCompletionFunc("source", skillselect.CompleteSourceFlag)
	return cmd
}

func runSync(cmd *cobra.Command, _ []string) error {
	opts, err := parseSyncOptions(cmd)
	if err != nil {
		return err
	}
	paths, err := skills.DefaultPaths()
	if err != nil {
		return err
	}
	report, err := skills.Sync(cmd.Context(), paths, opts)
	if err != nil {
		return err
	}
	printSyncReport(cmd.OutOrStdout(), report)
	if len(report.Errors) > 0 {
		return fmt.Errorf("sync completed with %d error(s)", len(report.Errors))
	}
	return nil
}

type syncPolicyFlags struct {
	minAge                      time.Duration
	minAgeForSource             func(source string) time.Duration
	extraFilesExcludedForSource func(source string) bool
	allowNonGitHub              bool
	allowExtraFiles             bool
}

func parseSyncOptions(cmd *cobra.Command) (skills.SyncOptions, error) {
	dryRun, err := cmd.Flags().GetBool("dry-run")
	if err != nil {
		return skills.SyncOptions{}, err
	}
	update, err := cmd.Flags().GetBool("update")
	if err != nil {
		return skills.SyncOptions{}, err
	}
	discover, err := cmd.Flags().GetBool("discover")
	if err != nil {
		return skills.SyncOptions{}, err
	}
	addDiscovered, err := cmd.Flags().GetStringSlice("add-discovered")
	if err != nil {
		return skills.SyncOptions{}, err
	}
	skillNames, err := cmd.Flags().GetStringSlice("skill")
	if err != nil {
		return skills.SyncOptions{}, err
	}
	skipSources, err := cmd.Flags().GetStringSlice("skip-source")
	if err != nil {
		return skills.SyncOptions{}, err
	}
	sources, err := cmd.Flags().GetStringSlice("source")
	if err != nil {
		return skills.SyncOptions{}, err
	}
	policyFlags, err := parseSyncPolicyFlags(cmd, update)
	if err != nil {
		return skills.SyncOptions{}, err
	}
	return skills.SyncOptions{
		DryRun:                      dryRun,
		Update:                      update,
		Discover:                    discover,
		AddDiscovered:               addDiscovered,
		SkipSources:                 skipSources,
		MinAge:                      policyFlags.minAge,
		MinAgeForSource:             policyFlags.minAgeForSource,
		AllowNonGitHub:              policyFlags.allowNonGitHub,
		AllowExtraFiles:             policyFlags.allowExtraFiles,
		ExtraFilesExcludedForSource: policyFlags.extraFilesExcludedForSource,
		Filter: skills.FilterOptions{
			Skills:  skillNames,
			Sources: sources,
		},
		ApproveNonGitHub: func(req skills.NonGitHubSourceRequest) (bool, error) {
			return approval.ConfirmNonGitHub(cmd.InOrStdin(), cmd.ErrOrStderr(), req.Source, req.URL, req.Action)
		},
		ApproveExtraFiles: func(req skills.ExtraFilesRequest) (bool, error) {
			return approval.ConfirmExtraFiles(cmd.InOrStdin(), cmd.ErrOrStderr(), req)
		},
		SelectNewSkills:     newSkillSelector(cmd.Context(), "New skills in %s", cmd.InOrStdin(), cmd.ErrOrStderr()),
		SelectRemovedSkills: newSkillSelector(cmd.Context(), "Remove skills deleted from %s", cmd.InOrStdin(), cmd.ErrOrStderr()),
	}, nil
}

func parseSyncPolicyFlags(cmd *cobra.Command, update bool) (syncPolicyFlags, error) {
	if !update {
		return syncPolicyFlags{}, rejectUpdateOnlyPolicyFlags(cmd)
	}
	minAge, minAgeForSource, extraFilesExcludedForSource, err := resolveSyncPolicy(cmd)
	if err != nil {
		return syncPolicyFlags{}, err
	}
	allowNonGitHub, err := cmd.Flags().GetBool("allow-non-github")
	if err != nil {
		return syncPolicyFlags{}, err
	}
	allowExtraFiles, err := cmd.Flags().GetBool("allow-extra-files")
	if err != nil {
		return syncPolicyFlags{}, err
	}
	return syncPolicyFlags{
		minAge:                      minAge,
		minAgeForSource:             minAgeForSource,
		extraFilesExcludedForSource: extraFilesExcludedForSource,
		allowNonGitHub:              allowNonGitHub,
		allowExtraFiles:             allowExtraFiles,
	}, nil
}

func resolveSyncPolicy(cmd *cobra.Command) (time.Duration, func(string) time.Duration, func(string) bool, error) {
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

func rejectUpdateOnlyPolicyFlags(cmd *cobra.Command) error {
	for _, flag := range []string{"min-age", "allow-non-github", "allow-extra-files"} {
		if cmd.Flags().Changed(flag) {
			return fmt.Errorf("--%s requires --update", flag)
		}
	}
	return nil
}

func newSkillSelector(
	ctx context.Context,
	titleFmt string,
	in io.Reader,
	out io.Writer,
) func(source string, names []string) ([]string, error) {
	return func(src string, names []string) ([]string, error) {
		selected, cancelled, err := skillselect.SelectMany(
			ctx,
			fmt.Sprintf(titleFmt, src),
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

func printSyncReport(out io.Writer, report skills.SyncReport) {
	for _, sk := range report.Skills {
		printSyncSkill(out, sk)
	}
	if len(report.Untracked) > 0 {
		log.Warn(
			"untracked skill directories left untouched",
			"count", len(report.Untracked),
			"names", strings.Join(report.Untracked, ", "),
		)
	}
	for _, syncErr := range report.Errors {
		log.Error("sync failed", "target", syncErr.Target, "err", syncErr.Err)
	}
}

var syncStatusLabels = map[skills.SyncStatus]string{
	skills.StatusRestored:        "restored",
	skills.StatusNeedsRestore:    "would restore",
	skills.StatusUpdated:         "updated",
	skills.StatusNeedsUpdate:     "would update",
	skills.StatusInstalled:       "installed",
	skills.StatusNewAvailable:    "new skill available",
	skills.StatusRemoved:         "removed",
	skills.StatusRemovedUpstream: "removed upstream",
	skills.StatusDelayed:         "delayed",
	skills.StatusSkipped:         "skipped",
}

func printSyncSkill(out io.Writer, sk skills.SyncSkillResult) {
	if sk.Status == skills.StatusOK {
		_, _ = fmt.Fprintf(out, "ok %s\n", sk.Name)
		return
	}
	label, ok := syncStatusLabels[sk.Status]
	if !ok {
		return
	}
	_, _ = fmt.Fprintf(out, "%s %s (%s)\n", label, sk.Name, sk.Reason)
}
