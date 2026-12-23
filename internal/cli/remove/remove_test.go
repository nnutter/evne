package remove_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/evne/internal/cli"
	"github.com/nnutter/evne/internal/lockfile"
)

func TestRemoveAndRmAlias(t *testing.T) {
	home := t.TempDir()
	stateHome := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", stateHome)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	workDir := t.TempDir()
	runGit(t, workDir, "init", "-q", "-b", "main")
	runGit(t, workDir, "config", "user.name", "Test User")
	runGit(t, workDir, "config", "user.email", "test@example.com")
	for _, name := range []string{"alpha", "beta"} {
		skillFile := filepath.Join(workDir, "skills", name, "SKILL.md")
		require.NoError(t, os.MkdirAll(filepath.Dir(skillFile), 0o750))
		require.NoError(t, os.WriteFile(skillFile, []byte("---\nname: "+name+"\n---\n# "+name+"\n"), 0o600))
	}
	runGit(t, workDir, "add", ".")
	runGit(t, workDir, "commit", "-q", "-m", "Add skills")
	bareDir := filepath.Join(t.TempDir(), "demo.git")
	runGit(t, workDir, "clone", "-q", "--bare", workDir, bareDir)

	addCmd := cli.New("v0.1.0")
	addCmd.SetOut(new(bytes.Buffer))
	addCmd.SetErr(new(bytes.Buffer))
	addCmd.SetArgs([]string{"add", "--allow-non-github", "file://" + bareDir})
	require.NoError(t, addCmd.ExecuteContext(t.Context()))

	// Verify completion excludes already-listed skills.
	var compOut bytes.Buffer
	compCmd := cli.New("v0.1.0")
	compCmd.SetOut(&compOut)
	compCmd.SetErr(new(bytes.Buffer))
	compCmd.SetArgs([]string{"__complete", "rm", "alpha", ""})
	require.NoError(t, compCmd.ExecuteContext(t.Context()))
	assert.Contains(t, compOut.String(), "beta")
	assert.NotContains(t, compOut.String(), "alpha")

	// Remove alpha using "remove".
	var rmOut bytes.Buffer
	rmCmd := cli.New("v0.1.0")
	rmCmd.SetOut(&rmOut)
	rmCmd.SetErr(new(bytes.Buffer))
	rmCmd.SetArgs([]string{"remove", "alpha"})
	require.NoError(t, rmCmd.ExecuteContext(t.Context()))
	assert.Contains(t, rmOut.String(), "Removed alpha")

	// Remove beta using the "rm" alias.
	var aliasOut bytes.Buffer
	aliasCmd := cli.New("v0.1.0")
	aliasCmd.SetOut(&aliasOut)
	aliasCmd.SetErr(new(bytes.Buffer))
	aliasCmd.SetArgs([]string{"rm", "beta"})
	require.NoError(t, aliasCmd.ExecuteContext(t.Context()))
	assert.Contains(t, aliasOut.String(), "Removed beta")

	// Both directories and lock entries must be gone.
	for _, name := range []string{"alpha", "beta"} {
		_, err := os.Stat(filepath.Join(home, ".agents", "skills", name))
		require.ErrorIs(t, err, os.ErrNotExist)
	}
	lock, err := lockfile.Read(filepath.Join(stateHome, "skills", ".skill-lock.json"))
	require.NoError(t, err)
	assert.Empty(t, lock.Skills)
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	var env []string
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(key, "GIT_") {
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "git %v failed: %s", args, string(out))
}
