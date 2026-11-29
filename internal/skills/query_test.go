package skills_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/evne/internal/lockfile"
	"github.com/nnutter/evne/internal/skills"
)

func TestLockedQueriesAndFiltering(t *testing.T) {
	t.Parallel()

	baseDir := t.TempDir()
	paths := skills.Paths{
		SkillsDir: filepath.Join(baseDir, ".agents", "skills"),
		LockPath:  filepath.Join(baseDir, "state", "skills", ".skill-lock.json"),
	}

	lock := lockfile.NewEmpty()
	now := time.Now().UTC()
	lockfile.Upsert(&lock, "alpha", lockfile.Entry{
		Source:    "acme/core",
		SourceURL: "https://github.com/acme/core.git",
	}, now)
	lockfile.Upsert(&lock, "beta", lockfile.Entry{
		Source:    "acme/core",
		SourceURL: "https://github.com/acme/core.git",
	}, now)
	lockfile.Upsert(&lock, "gamma", lockfile.Entry{
		Source:    "other/extra",
		SourceURL: "https://github.com/other/extra.git",
	}, now)
	require.NoError(t, lockfile.Write(paths.LockPath, lock))

	names, err := skills.LockedNames(paths)
	require.NoError(t, err)
	assert.Equal(t, []string{"alpha", "beta", "gamma"}, names)

	sources, err := skills.LockedSources(paths)
	require.NoError(t, err)
	assert.Equal(t, []string{"acme/core", "other/extra"}, sources)

	lockedSkills, err := skills.LockedSkills(paths)
	require.NoError(t, err)
	assert.Equal(t, []skills.LockedSkill{
		{Name: "alpha", Source: "acme/core"},
		{Name: "beta", Source: "acme/core"},
		{Name: "gamma", Source: "other/extra"},
	}, lockedSkills)

	// Filter by skill name.
	bySkill, err := skills.FilterLocked(lock.Skills, skills.FilterOptions{Skills: []string{"gamma"}})
	require.NoError(t, err)
	assert.Len(t, bySkill, 1)
	assert.Contains(t, bySkill, "gamma")

	// Filter by source shorthand and full URL.
	bySource, err := skills.FilterLocked(lock.Skills, skills.FilterOptions{Sources: []string{"https://github.com/acme/core"}})
	require.NoError(t, err)
	assert.Len(t, bySource, 2)
	assert.Contains(t, bySource, "alpha")
	assert.Contains(t, bySource, "beta")

	// Unknown skill returns error.
	_, err = skills.FilterLocked(lock.Skills, skills.FilterOptions{Skills: []string{"missing"}})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not found")

	// Unknown source returns error.
	_, err = skills.FilterLocked(lock.Skills, skills.FilterOptions{Sources: []string{"nobody/repo"}})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no installed skills")
}
