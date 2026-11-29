package skillselect

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/evne/internal/skills"
)

func TestSelectModelPicksHighlightedSkill(t *testing.T) {
	t.Parallel()

	m := newSelectModel("Select a skill", []skills.LockedSkill{
		{Name: "alpha", Source: "owner/repo"},
		{Name: "beta", Source: "owner/repo"},
	})

	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	next, cmd := next.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.NotNil(t, cmd)

	final, ok := next.(selectModel)
	require.True(t, ok)
	assert.False(t, final.cancelled)
	assert.Equal(t, "beta", final.selected)
}

func TestSelectModelCancel(t *testing.T) {
	t.Parallel()

	m := newSelectModel("Select a skill", []skills.LockedSkill{
		{Name: "alpha", Source: "owner/repo"},
	})

	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	require.NotNil(t, cmd)

	final, ok := next.(selectModel)
	require.True(t, ok)
	assert.True(t, final.cancelled)
	assert.Empty(t, final.selected)
}

func TestMultiSelectModelTogglesAndConfirms(t *testing.T) {
	t.Parallel()

	m := newMultiSelectModel("New skills in owner/repo", []string{"alpha", "beta", "gamma"})

	// Toggle alpha, skip beta, toggle gamma, confirm.
	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeySpace})
	next, _ = next.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	next, _ = next.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	next, _ = next.Update(tea.KeyPressMsg{Code: tea.KeySpace})
	next, cmd := next.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.NotNil(t, cmd)

	final, ok := next.(multiSelectModel)
	require.True(t, ok)
	assert.False(t, final.cancelled)
	assert.True(t, final.confirmed)
	assert.Equal(t, []string{"alpha", "gamma"}, final.selectedNames())
}

func TestMultiSelectModelToggleAllAndCancel(t *testing.T) {
	t.Parallel()

	m := newMultiSelectModel("New skills in owner/repo", []string{"alpha", "beta"})

	next, _ := m.Update(tea.KeyPressMsg{Code: 'a', Text: "a"})
	selectedAll, ok := next.(multiSelectModel)
	require.True(t, ok)
	assert.Equal(t, []string{"alpha", "beta"}, selectedAll.selectedNames())

	next, _ = next.Update(tea.KeyPressMsg{Code: 'a', Text: "a"})
	selectedNone, ok := next.(multiSelectModel)
	require.True(t, ok)
	assert.Empty(t, selectedNone.selectedNames())

	next, cmd := next.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	require.NotNil(t, cmd)
	cancelled, ok := next.(multiSelectModel)
	require.True(t, ok)
	assert.True(t, cancelled.cancelled)
}

func TestMultiSelectModelRendersItemsWithoutBlankLines(t *testing.T) {
	t.Parallel()

	m := newMultiSelectModel("Select skills", []string{"alpha", "beta"})
	lines := strings.Split(m.View().Content, "\n")

	alphaLine := -1
	betaLine := -1
	for i, line := range lines {
		if strings.Contains(line, "[ ] alpha") {
			alphaLine = i
		}
		if strings.Contains(line, "[ ] beta") {
			betaLine = i
		}
	}
	require.NotEqual(t, -1, alphaLine)
	require.NotEqual(t, -1, betaLine)
	assert.Equal(t, alphaLine+1, betaLine)
}
