package skills_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/evne/internal/lockfile"
	"github.com/nnutter/evne/internal/skills"
)

func TestPruneNoUntrackedSkillsSkipsSelector(t *testing.T) {
	t.Parallel()

	paths := newTestPrunePaths(t, []string{"locked-a"}, nil)

	selectorCalled := false
	report, err := skills.Prune(paths, skills.PruneOptions{
		SelectSkills: func(_ []string) ([]string, error) {
			selectorCalled = true
			return nil, nil
		},
	})
	require.NoError(t, err)
	assert.False(t, selectorCalled)
	assert.Empty(t, report.Untracked)
	assert.Empty(t, report.Pruned)
	assert.DirExists(t, filepath.Join(paths.SkillsDir, "locked-a"))
}

func TestPruneDeletesOnlySelectedUntrackedSkills(t *testing.T) {
	t.Parallel()

	paths := newTestPrunePaths(t, []string{"locked-a"}, []string{"zeta", "alpha", "beta"})
	// Dot-prefixed entries must be ignored and preserved.
	hiddenDir := filepath.Join(paths.SkillsDir, ".hidden")
	require.NoError(t, os.MkdirAll(hiddenDir, 0o750))

	var seenCandidates []string
	report, err := skills.Prune(paths, skills.PruneOptions{
		SelectSkills: func(names []string) ([]string, error) {
			seenCandidates = names
			// Include a locked skill name and duplicate to verify Prune only deletes
			// valid untracked entries once.
			return []string{"zeta", "alpha", "alpha", "locked-a"}, nil
		},
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"alpha", "beta", "zeta"}, seenCandidates)
	assert.Equal(t, []string{"alpha", "beta", "zeta"}, report.Untracked)
	assert.Equal(t, []string{"alpha", "zeta"}, report.Pruned)

	for _, name := range []string{"alpha", "zeta"} {
		_, statErr := os.Stat(filepath.Join(paths.SkillsDir, name))
		require.ErrorIs(t, statErr, os.ErrNotExist)
	}
	assert.DirExists(t, filepath.Join(paths.SkillsDir, "beta"))
	assert.DirExists(t, filepath.Join(paths.SkillsDir, "locked-a"))
	assert.DirExists(t, hiddenDir)

	lock, err := lockfile.Read(paths.LockPath)
	require.NoError(t, err)
	assert.Contains(t, lock.Skills, "locked-a")
}

func TestPruneDefaultsToNoPruneWhenUnselectedOrNilSelector(t *testing.T) {
	t.Parallel()

	paths := newTestPrunePaths(t, []string{"locked-a"}, []string{"extra-a", "extra-b"})

	report, err := skills.Prune(paths, skills.PruneOptions{})
	require.NoError(t, err)
	assert.Equal(t, []string{"extra-a", "extra-b"}, report.Untracked)
	assert.Empty(t, report.Pruned)
	assert.DirExists(t, filepath.Join(paths.SkillsDir, "extra-a"))
	assert.DirExists(t, filepath.Join(paths.SkillsDir, "extra-b"))

	report, err = skills.Prune(paths, skills.PruneOptions{
		SelectSkills: func(_ []string) ([]string, error) {
			return nil, nil
		},
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"extra-a", "extra-b"}, report.Untracked)
	assert.Empty(t, report.Pruned)
	assert.DirExists(t, filepath.Join(paths.SkillsDir, "extra-a"))
	assert.DirExists(t, filepath.Join(paths.SkillsDir, "extra-b"))
}

func TestPrunePropagatesSelectorError(t *testing.T) {
	t.Parallel()

	paths := newTestPrunePaths(t, nil, []string{"extra-a"})

	_, err := skills.Prune(paths, skills.PruneOptions{
		SelectSkills: func(_ []string) ([]string, error) {
			return nil, errors.New("selector failed")
		},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "selector failed")
	assert.DirExists(t, filepath.Join(paths.SkillsDir, "extra-a"))
}

func newTestPrunePaths(t *testing.T, lockedNames, untrackedNames []string) skills.Paths {
	t.Helper()

	baseDir := t.TempDir()
	paths := skills.Paths{
		SkillsDir: filepath.Join(baseDir, ".agents", "skills"),
		LockPath:  filepath.Join(baseDir, "state", "skills", ".skill-lock.json"),
	}

	lock := lockfile.NewEmpty()
	now := time.Now().UTC()
	for _, name := range lockedNames {
		require.NoError(t, os.MkdirAll(filepath.Join(paths.SkillsDir, name), 0o750))
		lockfile.Upsert(&lock, name, lockfile.Entry{
			Source:    "acme/core",
			SourceURL: "https://github.com/acme/core.git",
		}, now)
	}
	if len(lockedNames) > 0 {
		require.NoError(t, lockfile.Write(paths.LockPath, lock))
	}
	for _, name := range untrackedNames {
		require.NoError(t, os.MkdirAll(filepath.Join(paths.SkillsDir, name), 0o750))
	}
	return paths
}
