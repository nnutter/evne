// Package sync implements the "evne sync" subcommand.
package sync

import (
	"context"
	"fmt"
	"io"
	"strings"

	"charm.land/log/v2"
	"github.com/spf13/cobra"

	"github.com/nnutter/evne/internal/cli/skillselect"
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
	return skills.SyncOptions{
		DryRun:        dryRun,
		Update:        update,
		Discover:      discover,
		AddDiscovered: addDiscovered,
		SkipSources:   skipSources,
		Filter: skills.FilterOptions{
			Skills:  skillNames,
			Sources: sources,
		},
		SelectNewSkills:     newSkillSelector(cmd.Context(), "New skills in %s", cmd.InOrStdin(), cmd.ErrOrStderr()),
		SelectRemovedSkills: newSkillSelector(cmd.Context(), "Remove skills deleted from %s", cmd.InOrStdin(), cmd.ErrOrStderr()),
	}, nil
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

func printSyncSkill(out io.Writer, sk skills.SyncSkillResult) {
	switch sk.Status {
	case skills.StatusRestored:
		_, _ = fmt.Fprintf(out, "restored %s (%s)\n", sk.Name, sk.Reason)
	case skills.StatusNeedsRestore:
		_, _ = fmt.Fprintf(out, "would restore %s (%s)\n", sk.Name, sk.Reason)
	case skills.StatusUpdated:
		_, _ = fmt.Fprintf(out, "updated %s (%s)\n", sk.Name, sk.Reason)
	case skills.StatusNeedsUpdate:
		_, _ = fmt.Fprintf(out, "would update %s (%s)\n", sk.Name, sk.Reason)
	case skills.StatusInstalled:
		_, _ = fmt.Fprintf(out, "installed %s (%s)\n", sk.Name, sk.Reason)
	case skills.StatusNewAvailable:
		_, _ = fmt.Fprintf(out, "new skill available %s (%s)\n", sk.Name, sk.Reason)
	case skills.StatusRemoved:
		_, _ = fmt.Fprintf(out, "removed %s (%s)\n", sk.Name, sk.Reason)
	case skills.StatusRemovedUpstream:
		_, _ = fmt.Fprintf(out, "removed upstream %s (%s)\n", sk.Name, sk.Reason)
	case skills.StatusOK:
		_, _ = fmt.Fprintf(out, "ok %s\n", sk.Name)
	}
}
