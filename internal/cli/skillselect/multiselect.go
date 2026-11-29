package skillselect

import (
	"context"
	"errors"
	"fmt"
	"io"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
)

type multiSelectItem struct {
	name    string
	checked bool
}

func (m multiSelectItem) Description() string { return "" }

func (m multiSelectItem) FilterValue() string { return m.name }

func (m multiSelectItem) Title() string {
	if m.checked {
		return "[x] " + m.name
	}
	return "[ ] " + m.name
}

type multiSelectModel struct {
	list      list.Model
	names     []string
	checked   map[string]bool
	confirmed bool
	cancelled bool
}

func (m multiSelectModel) Init() tea.Cmd {
	return nil
}

func (m multiSelectModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.list.SetSize(msg.Width, msg.Height)
		return m, nil
	case tea.KeyPressMsg:
		if m.list.FilterState() == list.Filtering {
			break
		}
		switch msg.String() {
		case "space", " ", "x":
			m.toggleHighlighted()
			return m, nil
		case "a":
			m.toggleAll()
			return m, nil
		case "enter":
			m.confirmed = true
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

func (m multiSelectModel) View() tea.View {
	return tea.NewView(m.list.View())
}

func (m multiSelectModel) selectedNames() []string {
	var selected []string
	for _, name := range m.names {
		if m.checked[name] {
			selected = append(selected, name)
		}
	}
	return selected
}

func (m *multiSelectModel) syncListItems() {
	for i, raw := range m.list.Items() {
		item, ok := raw.(multiSelectItem)
		if !ok {
			continue
		}
		item.checked = m.checked[item.name]
		m.list.SetItem(i, item)
	}
}

func (m *multiSelectModel) toggleAll() {
	allSelected := true
	for _, name := range m.names {
		if !m.checked[name] {
			allSelected = false
			break
		}
	}
	for _, name := range m.names {
		m.checked[name] = !allSelected
	}
	m.syncListItems()
}

func (m *multiSelectModel) toggleHighlighted() {
	item, ok := m.list.SelectedItem().(multiSelectItem)
	if !ok {
		return
	}
	m.checked[item.name] = !m.checked[item.name]
	m.syncListItems()
}

func newMultiSelectModel(title string, names []string) multiSelectModel {
	items := make([]list.Item, 0, len(names))
	for _, name := range names {
		items = append(items, multiSelectItem{name: name})
	}
	delegate := list.NewDefaultDelegate()
	delegate.ShowDescription = false
	delegate.SetSpacing(0)
	l := list.New(items, delegate, defaultListWidth, defaultListHeight)
	l.Title = title
	l.SetShowStatusBar(false)
	helpKeys := func() []key.Binding {
		return []key.Binding{
			key.NewBinding(key.WithKeys("space"), key.WithHelp("space", "toggle")),
			key.NewBinding(key.WithKeys("a"), key.WithHelp("a", "toggle all")),
			key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "confirm")),
		}
	}
	l.AdditionalShortHelpKeys = helpKeys
	l.AdditionalFullHelpKeys = helpKeys

	return multiSelectModel{
		list:    l,
		names:   names,
		checked: make(map[string]bool, len(names)),
	}
}

// SelectMany runs an interactive Bubble Tea multi-select list for names,
// returning the chosen names in their original order.
func SelectMany(ctx context.Context, title string, names []string, in io.Reader, out io.Writer) ([]string, bool, error) {
	if len(names) == 0 {
		return nil, false, nil
	}
	prog := tea.NewProgram(
		newMultiSelectModel(title, names),
		tea.WithContext(ctx),
		tea.WithInput(in),
		tea.WithOutput(out),
	)
	finalModel, err := prog.Run()
	if err != nil {
		return nil, false, fmt.Errorf("run skill multi-selector: %w", err)
	}
	m, ok := finalModel.(multiSelectModel)
	if !ok {
		return nil, false, errors.New("unexpected multi-selector model type")
	}
	if m.cancelled {
		return nil, true, nil
	}
	if !m.confirmed {
		return nil, true, nil
	}
	return m.selectedNames(), false, nil
}
