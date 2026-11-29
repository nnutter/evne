// Package list implements the "evne list" (alias "ls") subcommand.
package list

import (
	"cmp"
	"fmt"

	"charm.land/lipgloss/v2"
	"charm.land/lipgloss/v2/table"
	"github.com/spf13/cobra"

	"github.com/nnutter/evne/internal/cli/skillselect"
	"github.com/nnutter/evne/internal/skills"
)

const shortCommitLen = 7

// NewCommand builds the "list" subcommand with an "ls" alias.
func NewCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List installed and locked skills with their sync status",
		Args:    cobra.NoArgs,
		RunE:    runList,
	}
	cmd.Flags().StringSlice("skill", nil, "List only the named skill (repeatable)")
	cmd.Flags().StringSlice("source", nil, "List only installed skills from the named source (repeatable)")
	cmd.Flags().Bool("check", false, "Check each source repository for available updates")
	cmd.Flags().Bool("check-detailed", false, "Check for updates and report a summary of file and line changes")
	_ = cmd.RegisterFlagCompletionFunc("skill", skillselect.CompleteSkillFlag)
	_ = cmd.RegisterFlagCompletionFunc("source", skillselect.CompleteSourceFlag)
	return cmd
}

func runList(cmd *cobra.Command, _ []string) error {
	opts, err := parseListOptions(cmd)
	if err != nil {
		return err
	}
	paths, err := skills.DefaultPaths()
	if err != nil {
		return err
	}
	items, err := skills.List(cmd.Context(), paths, opts)
	if err != nil {
		return err
	}
	if len(items) == 0 {
		return nil
	}
	_, _ = fmt.Fprintln(cmd.OutOrStdout(), renderTable(items, opts))
	return nil
}

func parseListOptions(cmd *cobra.Command) (skills.ListOptions, error) {
	skillNames, err := cmd.Flags().GetStringSlice("skill")
	if err != nil {
		return skills.ListOptions{}, err
	}
	sources, err := cmd.Flags().GetStringSlice("source")
	if err != nil {
		return skills.ListOptions{}, err
	}
	check, err := cmd.Flags().GetBool("check")
	if err != nil {
		return skills.ListOptions{}, err
	}
	checkDetailed, err := cmd.Flags().GetBool("check-detailed")
	if err != nil {
		return skills.ListOptions{}, err
	}
	return skills.ListOptions{
		Filter: skills.FilterOptions{
			Skills:  skillNames,
			Sources: sources,
		},
		Check:         check,
		CheckDetailed: checkDetailed,
	}, nil
}

func shouldShowUpdate(opts skills.ListOptions) bool {
	if opts.Check {
		return true
	}
	return opts.CheckDetailed
}

func renderTable(items []skills.SkillInfo, opts skills.ListOptions) string {
	showUpdate := shouldShowUpdate(opts)
	headers := tableHeaders(showUpdate, opts.CheckDetailed)
	rows := make([][]string, 0, len(items))
	for _, item := range items {
		rows = append(rows, tableRow(item, showUpdate, opts.CheckDetailed))
	}

	headerStyle := lipgloss.NewStyle().Bold(true).PaddingRight(2)
	cellStyle := lipgloss.NewStyle().PaddingRight(2)

	t := table.New().
		Border(lipgloss.HiddenBorder()).
		BorderTop(false).
		BorderBottom(false).
		BorderLeft(false).
		BorderRight(false).
		BorderColumn(false).
		BorderHeader(false).
		Headers(headers...).
		Rows(rows...).
		StyleFunc(func(row, _ int) lipgloss.Style {
			if row == table.HeaderRow {
				return headerStyle
			}
			return cellStyle
		})

	return t.Render()
}

func tableHeaders(showUpdate, showDelta bool) []string {
	if showDelta {
		return []string{"SKILL", "STATUS", "COMMIT", "UPDATE", "DELTA", "SOURCE"}
	}
	if showUpdate {
		return []string{"SKILL", "STATUS", "COMMIT", "UPDATE", "SOURCE"}
	}
	return []string{"SKILL", "STATUS", "COMMIT", "SOURCE"}
}

func tableRow(item skills.SkillInfo, showUpdate, showDelta bool) []string {
	if showDelta {
		delta := "-"
		if item.Delta != nil {
			delta = item.Delta.String()
		}
		return []string{
			item.Name,
			item.Status,
			shortCommit(item.Commit),
			formatUpdateColumn(item),
			delta,
			cmp.Or(item.Source, "-"),
		}
	}
	if showUpdate {
		return []string{
			item.Name,
			item.Status,
			shortCommit(item.Commit),
			formatUpdateColumn(item),
			cmp.Or(item.Source, "-"),
		}
	}
	return []string{
		item.Name,
		item.Status,
		shortCommit(item.Commit),
		cmp.Or(item.Source, "-"),
	}
}

func formatUpdateColumn(item skills.SkillInfo) string {
	if item.UpdateStatus == skills.UpdateAvailable {
		if item.LatestCommit != "" {
			return fmt.Sprintf("update (%s)", shortCommit(item.LatestCommit))
		}
	}
	return cmp.Or(item.UpdateStatus, "-")
}

func shortCommit(commit string) string {
	if commit == "" {
		return "-"
	}
	if len(commit) <= shortCommitLen {
		return commit
	}
	return commit[:shortCommitLen]
}
