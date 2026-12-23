package prune_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/evne/internal/cli"
	"github.com/nnutter/evne/internal/lockfile"
)

func TestPruneCommandRejectsArgs(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	cmd := cli.New("v0.1.0")
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"prune", "unexpected"})

	err := cmd.ExecuteContext(t.Context())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown command")
}

func TestPruneCommandNoUntrackedSkills(t *testing.T) {
	skillsDir := setupPruneEnv(t, []string{"locked-a"}, nil)

	var stdout, stderr bytes.Buffer
	cmd := cli.New("v0.1.0")
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"prune"})

	require.NoError(t, cmd.ExecuteContext(t.Context()))
	assert.Contains(t, stdout.String(), "No untracked skills to prune")
	assert.DirExists(t, filepath.Join(skillsDir, "locked-a"))
}

func TestPruneCommandDefaultConfirmPrunesNothing(t *testing.T) {
	skillsDir := setupPruneEnv(t, []string{"locked-a"}, []string{"extra-a", "extra-b"})

	var stdout, stderr bytes.Buffer
	cmd := cli.New("v0.1.0")
	cmd.SetIn(strings.NewReader("\r"))
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"prune"})

	require.NoError(t, cmd.ExecuteContext(t.Context()))
	assert.Empty(t, stdout.String())
	assert.DirExists(t, filepath.Join(skillsDir, "locked-a"))
	assert.DirExists(t, filepath.Join(skillsDir, "extra-a"))
	assert.DirExists(t, filepath.Join(skillsDir, "extra-b"))
}

func TestPruneCommandSelectsAndPrunesUntrackedSkill(t *testing.T) {
	skillsDir := setupPruneEnv(t, []string{"locked-a"}, []string{"extra-a", "extra-b"})

	var stdout, stderr bytes.Buffer
	cmd := cli.New("v0.1.0")
	cmd.SetIn(strings.NewReader(" \r"))
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"prune"})

	require.NoError(t, cmd.ExecuteContext(t.Context()))
	assert.Equal(t, "Pruned extra-a\n", stdout.String())
	_, err := os.Stat(filepath.Join(skillsDir, "extra-a"))
	require.ErrorIs(t, err, os.ErrNotExist)
	assert.DirExists(t, filepath.Join(skillsDir, "extra-b"))
	assert.DirExists(t, filepath.Join(skillsDir, "locked-a"))
}

func TestPruneCommandCancelPrunesNothing(t *testing.T) {
	skillsDir := setupPruneEnv(t, []string{"locked-a"}, []string{"extra-a"})

	var stdout, stderr bytes.Buffer
	cmd := cli.New("v0.1.0")
	cmd.SetIn(strings.NewReader(" q"))
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"prune"})

	require.NoError(t, cmd.ExecuteContext(t.Context()))
	assert.Empty(t, stdout.String())
	assert.DirExists(t, filepath.Join(skillsDir, "extra-a"))
	assert.DirExists(t, filepath.Join(skillsDir, "locked-a"))
}

func setupPruneEnv(t *testing.T, lockedNames, untrackedNames []string) string {
	t.Helper()

	home := t.TempDir()
	stateHome := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", stateHome)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	skillsDir := filepath.Join(home, ".agents", "skills")
	lockPath := filepath.Join(stateHome, "skills", ".skill-lock.json")

	lock := lockfile.NewEmpty()
	now := time.Now().UTC()
	for _, name := range lockedNames {
		require.NoError(t, os.MkdirAll(filepath.Join(skillsDir, name), 0o750))
		lockfile.Upsert(&lock, name, lockfile.Entry{
			Source:    "acme/core",
			SourceURL: "https://github.com/acme/core.git",
		}, now)
	}
	if len(lockedNames) > 0 {
		require.NoError(t, lockfile.Write(lockPath, lock))
	}
	for _, name := range untrackedNames {
		require.NoError(t, os.MkdirAll(filepath.Join(skillsDir, name), 0o750))
	}
	return skillsDir
}
