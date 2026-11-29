// Package skillselect provides interactive skill selection and shell completion
// for commands that operate on locked skills and sources.
package skillselect

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"github.com/spf13/cobra"

	"github.com/nnutter/evne/internal/skills"
)

const (
	defaultListWidth  = 60
	defaultListHeight = 14
)

type skillItem struct {
	name   string
	source string
}

func (s skillItem) Description() string { return s.source }

func (s skillItem) FilterValue() string { return s.name }

func (s skillItem) Title() string { return s.name }

type selectModel struct {
	list      list.Model
	selected  string
	cancelled bool
}

func newSelectModel(title string, locked []skills.LockedSkill) selectModel {
	items := make([]list.Item, 0, len(locked))
	for _, sk := range locked {
		items = append(items, skillItem{name: sk.Name, source: sk.Source})
	}
	delegate := list.NewDefaultDelegate()
	l := list.New(items, delegate, defaultListWidth, defaultListHeight)
	l.Title = title
	l.SetShowStatusBar(false)
	return selectModel{list: l}
}

func (m selectModel) Init() tea.Cmd {
	return nil
}

func (m selectModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.list.SetSize(msg.Width, msg.Height)
		return m, nil
	case tea.KeyPressMsg:
		if m.list.FilterState() == list.Filtering {
			break
		}
		switch msg.String() {
		case "enter":
			if item, ok := m.list.SelectedItem().(skillItem); ok {
				m.selected = item.name
			}
			return m, tea.Quit
		case "ctrl+c", "esc", "q":
			m.cancelled = true
			return m, tea.Quit
		}
	}

	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}

func (m selectModel) View() tea.View {
	return tea.NewView(m.list.View())
}

// Select runs an interactive Bubble Tea list selector for locked skills.
func Select(ctx context.Context, title string, locked []skills.LockedSkill, in io.Reader, out io.Writer) (string, bool, error) {
	if len(locked) == 0 {
		return "", false, errors.New("no skills recorded in lock file")
	}
	prog := tea.NewProgram(
		newSelectModel(title, locked),
		tea.WithContext(ctx),
		tea.WithInput(in),
		tea.WithOutput(out),
	)
	finalModel, err := prog.Run()
	if err != nil {
		return "", false, fmt.Errorf("run skill selector: %w", err)
	}
	m, ok := finalModel.(selectModel)
	if !ok {
		return "", false, errors.New("unexpected selector model type")
	}
	if m.cancelled {
		return "", true, nil
	}
	if m.selected == "" {
		return "", true, nil
	}
	return m.selected, false, nil
}

// CompleteSingle completes a single locked skill name argument.
func CompleteSingle(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return completeMatchingSkills(nil, toComplete)
}

// CompleteMany completes one or more distinct locked skill name arguments.
func CompleteMany(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	return completeMatchingSkills(args, toComplete)
}

// CompleteSkillFlag completes locked skill names for a --skill flag.
func CompleteSkillFlag(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	return completeMatchingSkills(nil, toComplete)
}

// CompleteSourceFlag completes locked source identifiers for a --source flag.
func CompleteSourceFlag(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	paths, err := skills.DefaultPaths()
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	sources, err := skills.LockedSources(paths)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return filterCompletions(sources, nil, toComplete), cobra.ShellCompDirectiveNoFileComp
}

func completeMatchingSkills(exclude []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	paths, err := skills.DefaultPaths()
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	names, err := skills.LockedNames(paths)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return filterCompletions(names, exclude, toComplete), cobra.ShellCompDirectiveNoFileComp
}

func filterCompletions(candidates, exclude []string, toComplete string) []string {
	var matches []string
	for _, candidate := range candidates {
		if slices.Contains(exclude, candidate) {
			continue
		}
		if strings.HasPrefix(candidate, toComplete) {
			matches = append(matches, candidate)
		}
	}
	return matches
}
