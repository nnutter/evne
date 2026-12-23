package approval_test

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/evne/internal/cli/approval"
)

func TestConfirmResponses(t *testing.T) {
	t.Parallel()

	tests := []struct {
		input string
		want  bool
	}{
		{input: "y\n", want: true},
		{input: "Y\n", want: true},
		{input: "yes\n", want: true},
		{input: "  Yes  \n", want: true},
		{input: "n\n", want: false},
		{input: "no\n", want: false},
		{input: "\n", want: false},
		{input: "", want: false},
		{input: "maybe\n", want: false},
	}
	for _, tc := range tests {
		var out bytes.Buffer
		got, err := approval.Confirm(strings.NewReader(tc.input), &out, "Proceed?")
		require.NoError(t, err, "input=%q", tc.input)
		assert.Equal(t, tc.want, got, "input=%q", tc.input)
		assert.Equal(t, "Proceed? [y/N] ", out.String())
	}
}

func TestConfirmSequentialPromptsDoNotOverread(t *testing.T) {
	t.Parallel()

	in := strings.NewReader("y\nn\ny\n")
	var out bytes.Buffer

	first, err := approval.Confirm(in, &out, "One?")
	require.NoError(t, err)
	assert.True(t, first)

	second, err := approval.Confirm(in, &out, "Two?")
	require.NoError(t, err)
	assert.False(t, second)

	third, err := approval.Confirm(in, &out, "Three?")
	require.NoError(t, err)
	assert.True(t, third)
}

func TestConfirmFailsClosedOnNonInteractiveFile(t *testing.T) {
	t.Parallel()

	r, w, err := os.Pipe()
	require.NoError(t, err)
	t.Cleanup(func() { _ = r.Close() })
	t.Cleanup(func() { _ = w.Close() })

	var out bytes.Buffer
	got, err := approval.Confirm(r, &out, "Proceed?")
	require.ErrorIs(t, err, approval.ErrNonInteractive)
	assert.False(t, got)
	assert.Empty(t, out.String())
}

func TestConfirmNonGitHubIncludesSourceAndAction(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer
	got, err := approval.ConfirmNonGitHub(
		strings.NewReader("y\n"),
		&out,
		"gitlab.example/team/skills",
		"https://gitlab.example/team/skills.git",
		"install",
	)
	require.NoError(t, err)
	assert.True(t, got)
	assert.Contains(t, out.String(), "gitlab.example/team/skills")
	assert.Contains(t, out.String(), "https://gitlab.example/team/skills.git")
	assert.Contains(t, out.String(), "install")
	assert.Contains(t, out.String(), "[y/N] ")
}
