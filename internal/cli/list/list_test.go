package list_test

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

func TestListCommandRendersTabularOutput(t *testing.T) {
	home := t.TempDir()
	stateHome := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", stateHome)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	workDir, bareDir := initUpdatableRepo(t, map[string]string{
		"skills/alpha/SKILL.md": "---\nname: alpha\n---\n# alpha\n",
		"skills/beta/SKILL.md":  "---\nname: beta\n---\n# beta\n",
	})

	addCmd := cli.New("v0.1.0")
	addCmd.SetOut(new(bytes.Buffer))
	addCmd.SetErr(new(bytes.Buffer))
	addCmd.SetArgs([]string{"add", "--allow-non-github", "file://" + bareDir})
	require.NoError(t, addCmd.ExecuteContext(t.Context()))

	// Corrupt beta so it shows as drifted.
	require.NoError(t, os.WriteFile(filepath.Join(home, ".agents", "skills", "beta", "SKILL.md"), []byte("changed\n"), 0o600))

	lock, err := lockfile.Read(filepath.Join(stateHome, "skills", ".skill-lock.json"))
	require.NoError(t, err)
	shortHash := lock.Skills["alpha"].Commit[:7]
	sourceName := lock.Skills["alpha"].Source

	var out bytes.Buffer
	listCmd := cli.New("v0.1.0")
	listCmd.SetOut(&out)
	listCmd.SetErr(new(bytes.Buffer))
	listCmd.SetArgs([]string{"list"})
	require.NoError(t, listCmd.ExecuteContext(t.Context()))

	text := out.String()
	assert.Contains(t, text, "SKILL")
	assert.Contains(t, text, "STATUS")
	assert.Contains(t, text, "COMMIT")
	assert.Contains(t, text, "SOURCE")
	assert.Contains(t, text, "alpha")
	assert.Contains(t, text, "ok")
	assert.Contains(t, text, "beta")
	assert.Contains(t, text, "drifted")
	assert.Contains(t, text, shortHash)
	assert.Contains(t, text, sourceName)
	assert.NotContains(t, text, lock.Skills["alpha"].Commit)

	// Verify the "ls" alias works as well.
	var aliasOut bytes.Buffer
	aliasCmd := cli.New("v0.1.0")
	aliasCmd.SetOut(&aliasOut)
	aliasCmd.SetErr(new(bytes.Buffer))
	aliasCmd.SetArgs([]string{"ls"})
	require.NoError(t, aliasCmd.ExecuteContext(t.Context()))
	assert.Equal(t, text, aliasOut.String())

	// Filter by --skill.
	var skillOut bytes.Buffer
	skillCmd := cli.New("v0.1.0")
	skillCmd.SetOut(&skillOut)
	skillCmd.SetErr(new(bytes.Buffer))
	skillCmd.SetArgs([]string{"list", "--skill", "alpha"})
	require.NoError(t, skillCmd.ExecuteContext(t.Context()))
	assert.Contains(t, skillOut.String(), "alpha")
	assert.NotContains(t, skillOut.String(), "beta")

	// Push an update to alpha and verify --check and --check-detailed.
	require.NoError(t, os.WriteFile(
		filepath.Join(workDir, "skills", "alpha", "SKILL.md"),
		[]byte("---\nname: alpha\n---\n# alpha v2\nextra line\n"),
		0o600,
	))
	runGit(t, workDir, "add", ".")
	runGit(t, workDir, "commit", "-q", "-m", "Update alpha")
	runGit(t, workDir, "push", "-q", "origin", "HEAD:refs/heads/main")

	var checkOut bytes.Buffer
	checkCmd := cli.New("v0.1.0")
	checkCmd.SetOut(&checkOut)
	checkCmd.SetErr(new(bytes.Buffer))
	checkCmd.SetArgs([]string{"list", "--check", "--source", "file://" + bareDir})
	require.NoError(t, checkCmd.ExecuteContext(t.Context()))
	assert.Contains(t, checkOut.String(), "UPDATE")
	assert.Contains(t, checkOut.String(), "update (")
	assert.Contains(t, checkOut.String(), "up to date")

	var detailedOut bytes.Buffer
	detailedCmd := cli.New("v0.1.0")
	detailedCmd.SetOut(&detailedOut)
	detailedCmd.SetErr(new(bytes.Buffer))
	detailedCmd.SetArgs([]string{"list", "--check-detailed", "--skill", "alpha"})
	require.NoError(t, detailedCmd.ExecuteContext(t.Context()))
	assert.Contains(t, detailedOut.String(), "DELTA")
	assert.Contains(t, detailedOut.String(), "1 file (+2 -1)")
}

func initUpdatableRepo(t *testing.T, files map[string]string) (string, string) {
	t.Helper()

	workDir := t.TempDir()
	runGit(t, workDir, "init", "-q", "-b", "main")
	runGit(t, workDir, "config", "user.name", "Test User")
	runGit(t, workDir, "config", "user.email", "test@example.com")

	bareDir := filepath.Join(t.TempDir(), "demo.git")
	runGit(t, workDir, "init", "-q", "--bare", bareDir)
	runGit(t, workDir, "remote", "add", "origin", bareDir)

	for rel, content := range files {
		full := filepath.Join(workDir, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o750))
		require.NoError(t, os.WriteFile(full, []byte(content), 0o600))
	}
	runGit(t, workDir, "add", ".")
	runGit(t, workDir, "commit", "-q", "-m", "Add skills")
	runGit(t, workDir, "push", "-q", "origin", "HEAD:refs/heads/main")
	runGit(t, bareDir, "symbolic-ref", "HEAD", "refs/heads/main")
	return workDir, bareDir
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
