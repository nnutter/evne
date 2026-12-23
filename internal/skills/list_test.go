package skills_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/evne/internal/skills"
)

func TestListReportsSyncStatusCommitAndSource(t *testing.T) {
	t.Parallel()

	repoURL := createBareRepo(t, map[string]string{
		"skills/alpha/SKILL.md": "---\nname: alpha\n---\n# Alpha\n",
		"skills/beta/SKILL.md":  "---\nname: beta\n---\n# Beta\n",
		"skills/gamma/SKILL.md": "---\nname: gamma\n---\n# Gamma\n",
	})

	baseDir := t.TempDir()
	paths := skills.Paths{
		SkillsDir: filepath.Join(baseDir, ".agents", "skills"),
		LockPath:  filepath.Join(baseDir, "state", "skills", ".skill-lock.json"),
	}

	installed, err := skills.Add(t.Context(), repoURL, paths, skills.AddOptions{AllowNonGitHub: true})
	require.NoError(t, err)
	require.Len(t, installed, 3)

	// alpha: ok, beta: drifted, gamma: missing, local-only: untracked.
	require.NoError(t, os.WriteFile(filepath.Join(paths.SkillsDir, "beta", "SKILL.md"), []byte("changed\n"), 0o600))
	require.NoError(t, os.RemoveAll(filepath.Join(paths.SkillsDir, "gamma")))
	require.NoError(t, os.MkdirAll(filepath.Join(paths.SkillsDir, "local-only"), 0o750))

	got, err := skills.List(t.Context(), paths, skills.ListOptions{})
	require.NoError(t, err)
	require.Len(t, got, 4)

	assert.Equal(t, "alpha", got[0].Name)
	assert.Equal(t, "ok", got[0].Status)
	assert.Len(t, got[0].Commit, 40)
	assert.NotEmpty(t, got[0].Source)

	assert.Equal(t, "beta", got[1].Name)
	assert.Equal(t, "drifted", got[1].Status)

	assert.Equal(t, "gamma", got[2].Name)
	assert.Equal(t, "missing", got[2].Status)

	assert.Equal(t, "local-only", got[3].Name)
	assert.Equal(t, "untracked", got[3].Status)
	assert.Empty(t, got[3].Commit)
	assert.Empty(t, got[3].Source)

	// Filtering by skill excludes untracked and other locked skills.
	scoped, err := skills.List(t.Context(), paths, skills.ListOptions{
		Filter: skills.FilterOptions{Skills: []string{"alpha"}},
	})
	require.NoError(t, err)
	require.Len(t, scoped, 1)
	assert.Equal(t, "alpha", scoped[0].Name)
}

func TestListCheckAndCheckDetailedReportUpdatesAndDeltas(t *testing.T) {
	t.Parallel()

	repo := newUpdatableRepo(t, map[string]string{
		"skills/alpha/SKILL.md": "---\nname: alpha\n---\nline 1\nline 2\n",
		"skills/beta/SKILL.md":  "---\nname: beta\n---\n# Beta\n",
	})

	baseDir := t.TempDir()
	paths := skills.Paths{
		SkillsDir: filepath.Join(baseDir, ".agents", "skills"),
		LockPath:  filepath.Join(baseDir, "state", "skills", ".skill-lock.json"),
	}

	_, err := skills.Add(t.Context(), repo.url, paths, skills.AddOptions{AllowNonGitHub: true})
	require.NoError(t, err)

	// Update alpha upstream (modify SKILL.md and add notes.md), leave beta unchanged.
	repo.commitAndPush(t, "Update alpha", map[string]string{
		"skills/alpha/SKILL.md": "---\nname: alpha\n---\nline 1\nline 2 updated\nline 3\n",
		"skills/alpha/notes.md": "extra line\n",
	}, nil)

	checked, err := skills.List(t.Context(), paths, skills.ListOptions{Check: true})
	require.NoError(t, err)
	require.Len(t, checked, 2)
	assert.Equal(t, skills.UpdateAvailable, checked[0].UpdateStatus)
	assert.NotEmpty(t, checked[0].LatestCommit)
	assert.Nil(t, checked[0].Delta)
	assert.Equal(t, skills.UpdateUpToDate, checked[1].UpdateStatus)

	detailed, err := skills.List(t.Context(), paths, skills.ListOptions{CheckDetailed: true})
	require.NoError(t, err)
	require.Len(t, detailed, 2)
	require.NotNil(t, detailed[0].Delta)
	assert.Equal(t, 2, detailed[0].Delta.FilesChanged())
	assert.Equal(t, 3, detailed[0].Delta.LinesAdded)
	assert.Equal(t, 1, detailed[0].Delta.LinesDeleted)
	assert.Equal(t, "2 files (+3 -1)", detailed[0].Delta.String())
	assert.Nil(t, detailed[1].Delta)
}
