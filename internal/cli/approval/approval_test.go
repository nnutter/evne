package approval_test

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/evne/internal/cli/approval"
	"github.com/nnutter/evne/internal/skills"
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

func TestConfirmExtraFilesFormatsAndTruncates(t *testing.T) {
	t.Parallel()

	changes := make([]skills.ExtraFileChange, 0, 22)
	changes = append(changes,
		skills.ExtraFileChange{RelPath: "scripts/run.sh", Kind: skills.FileAdded, Size: 12, Executable: true},
		skills.ExtraFileChange{RelPath: "link", Kind: skills.FileModified, IsSymlink: true, SymlinkTarget: "/etc/hosts"},
		skills.ExtraFileChange{RelPath: "old.txt", Kind: skills.FileRemoved, Size: 5},
	)
	for i := range 19 {
		changes = append(changes, skills.ExtraFileChange{
			RelPath: fmt.Sprintf("file-%02d.txt", i),
			Kind:    skills.FileAdded,
			Size:    1,
		})
	}

	var out bytes.Buffer
	got, err := approval.ConfirmExtraFiles(strings.NewReader("y\n"), &out, skills.ExtraFilesRequest{
		SkillName: "demo",
		Source:    "owner/repo",
		Action:    "install",
		Changes:   changes,
	})
	require.NoError(t, err)
	assert.True(t, got)
	text := out.String()
	assert.Contains(t, text, `Skill "demo" (owner/repo) wants to install non-SKILL.md files:`)
	assert.Contains(t, text, "+ scripts/run.sh (12 B, exec)")
	assert.Contains(t, text, "~ link (symlink -> /etc/hosts)")
	assert.Contains(t, text, "- old.txt (5 B)")
	assert.Contains(t, text, "... and 2 more file(s)")
	assert.Contains(t, text, "Approve these file changes? [y/N] ")
}

func TestConfirmExtraFilesFailsClosedOnNonInteractiveFile(t *testing.T) {
	t.Parallel()

	r, w, err := os.Pipe()
	require.NoError(t, err)
	t.Cleanup(func() { _ = r.Close() })
	t.Cleanup(func() { _ = w.Close() })

	var out bytes.Buffer
	got, err := approval.ConfirmExtraFiles(r, &out, skills.ExtraFilesRequest{
		SkillName: "demo",
		Source:    "owner/repo",
		Action:    "install",
		Changes:   []skills.ExtraFileChange{{RelPath: "script.js", Kind: skills.FileAdded, Size: 10}},
	})
	require.ErrorIs(t, err, approval.ErrNonInteractive)
	assert.False(t, got)
	assert.Empty(t, out.String())
}
