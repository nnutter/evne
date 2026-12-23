package skills_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/evne/internal/lockfile"
	"github.com/nnutter/evne/internal/skills"
)

func TestRemoveDeletesDiskContentsAndLockEntry(t *testing.T) {
	t.Parallel()

	repoURL := createBareRepo(t, map[string]string{
		"skills/alpha/SKILL.md": "---\nname: alpha\n---\n# Alpha\n",
		"skills/beta/SKILL.md":  "---\nname: beta\n---\n# Beta\n",
	})

	baseDir := t.TempDir()
	paths := skills.Paths{
		SkillsDir: filepath.Join(baseDir, ".agents", "skills"),
		LockPath:  filepath.Join(baseDir, "state", "skills", ".skill-lock.json"),
	}

	_, err := skills.Add(t.Context(), repoURL, paths, skills.AddOptions{AllowNonGitHub: true})
	require.NoError(t, err)

	removed, err := skills.Remove([]string{"alpha"}, paths)
	require.NoError(t, err)
	assert.Equal(t, []string{"alpha"}, removed)

	_, statErr := os.Stat(filepath.Join(paths.SkillsDir, "alpha"))
	require.ErrorIs(t, statErr, os.ErrNotExist)
	assert.DirExists(t, filepath.Join(paths.SkillsDir, "beta"))

	lock, err := lockfile.Read(paths.LockPath)
	require.NoError(t, err)
	assert.NotContains(t, lock.Skills, "alpha")
	assert.Contains(t, lock.Skills, "beta")

	// Removing a skill whose directory is already missing still cleans up the lock entry.
	require.NoError(t, os.RemoveAll(filepath.Join(paths.SkillsDir, "beta")))
	removed, err = skills.Remove([]string{"beta"}, paths)
	require.NoError(t, err)
	assert.Equal(t, []string{"beta"}, removed)

	lock, err = lockfile.Read(paths.LockPath)
	require.NoError(t, err)
	assert.Empty(t, lock.Skills)
}

func TestRemoveUnknownSkillReturnsError(t *testing.T) {
	t.Parallel()

	baseDir := t.TempDir()
	paths := skills.Paths{
		SkillsDir: filepath.Join(baseDir, ".agents", "skills"),
		LockPath:  filepath.Join(baseDir, "state", "skills", ".skill-lock.json"),
	}

	_, err := skills.Remove([]string{"missing"}, paths)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not installed")
}
