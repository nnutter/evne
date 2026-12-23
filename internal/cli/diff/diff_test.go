package diff_test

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
)

func TestDiffCommandRejectsExtraArgs(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	cmd := cli.New("v0.1.0")
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"diff", "one", "two"})

	err := cmd.ExecuteContext(t.Context())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "accepts at most 1 arg")
}

func TestDiffCommandNoArgWithEmptyLockFileReturnsError(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	var stdout, stderr bytes.Buffer
	cmd := cli.New("v0.1.0")
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"diff"})

	err := cmd.ExecuteContext(t.Context())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no skills")
}

func TestDiffCommandShowsDiffColorAndWithUpdate(t *testing.T) {
	home := t.TempDir()
	stateHome := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", stateHome)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	workDir := t.TempDir()
	runGit(t, workDir, "init", "-q", "-b", "main")
	runGit(t, workDir, "config", "user.name", "Test User")
	runGit(t, workDir, "config", "user.email", "test@example.com")
	bareDir := filepath.Join(t.TempDir(), "demo.git")
	runGit(t, workDir, "init", "-q", "--bare", bareDir)
	runGit(t, workDir, "remote", "add", "origin", bareDir)

	for _, skill := range []struct {
		name    string
		content string
	}{
		{name: "deep-research", content: "---\nname: deep-research\n---\n# Original\n"},
		{name: "gemini-frontend-design", content: "---\nname: gemini-frontend-design\n---\n# Frontend\n"},
	} {
		skillFile := filepath.Join(workDir, "skills", skill.name, "SKILL.md")
		require.NoError(t, os.MkdirAll(filepath.Dir(skillFile), 0o750))
		require.NoError(t, os.WriteFile(skillFile, []byte(skill.content), 0o600))
	}
	runGit(t, workDir, "add", ".")
	runGit(t, workDir, "commit", "-q", "-m", "Add skills")
	runGit(t, workDir, "push", "-q", "origin", "HEAD:refs/heads/main")
	runGit(t, bareDir, "symbolic-ref", "HEAD", "refs/heads/main")

	addCmd := cli.New("v0.1.0")
	addCmd.SetOut(new(bytes.Buffer))
	addCmd.SetErr(new(bytes.Buffer))
	addCmd.SetArgs([]string{"add", "--allow-non-github", "file://" + bareDir})
	require.NoError(t, addCmd.ExecuteContext(t.Context()))

	// Verify shell completion lists matching locked skill names.
	var compOut, compErr bytes.Buffer
	compCmd := cli.New("v0.1.0")
	compCmd.SetOut(&compOut)
	compCmd.SetErr(&compErr)
	compCmd.SetArgs([]string{"__complete", "diff", "deep"})
	require.NoError(t, compCmd.ExecuteContext(t.Context()))
	assert.Contains(t, compOut.String(), "deep-research")
	assert.NotContains(t, compOut.String(), "gemini-frontend-design")

	// Tamper with deep-research and verify evne diff prints the unified diff.
	installedFile := filepath.Join(home, ".agents", "skills", "deep-research", "SKILL.md")
	require.NoError(t, os.WriteFile(installedFile, []byte("---\nname: deep-research\n---\n# Modified\n"), 0o600))

	var diffOut, diffErr bytes.Buffer
	diffCmd := cli.New("v0.1.0")
	diffCmd.SetOut(&diffOut)
	diffCmd.SetErr(&diffErr)
	diffCmd.SetArgs([]string{"diff", "deep-research"})

	require.NoError(t, diffCmd.ExecuteContext(t.Context()))
	assert.Contains(t, diffOut.String(), "-# Original\n+# Modified\n")
	assert.NotContains(t, diffOut.String(), "\x1b[")
	assert.Empty(t, diffErr.String())

	// --color=always emits ANSI escape codes.
	var colorOut bytes.Buffer
	colorCmd := cli.New("v0.1.0")
	colorCmd.SetOut(&colorOut)
	colorCmd.SetErr(new(bytes.Buffer))
	colorCmd.SetArgs([]string{"diff", "--color=always", "deep-research"})

	require.NoError(t, colorCmd.ExecuteContext(t.Context()))
	assert.Contains(t, colorOut.String(), "\x1b[")
	assert.Contains(t, colorOut.String(), "# Original")
	assert.Contains(t, colorOut.String(), "# Modified")

	// --color=auto respects process environment (e.g. CLICOLOR_FORCE=1).
	t.Setenv("CLICOLOR_FORCE", "1")
	t.Setenv("NO_COLOR", "")
	var autoColorOut bytes.Buffer
	autoColorCmd := cli.New("v0.1.0")
	autoColorCmd.SetOut(&autoColorOut)
	autoColorCmd.SetErr(new(bytes.Buffer))
	autoColorCmd.SetArgs([]string{"diff", "--color=auto", "deep-research"})

	require.NoError(t, autoColorCmd.ExecuteContext(t.Context()))
	assert.Contains(t, autoColorOut.String(), "\x1b[")
	t.Setenv("CLICOLOR_FORCE", "")

	// Push an upstream change and verify --with-update compares against latest.
	require.NoError(t, os.WriteFile(
		filepath.Join(workDir, "skills", "gemini-frontend-design", "SKILL.md"),
		[]byte("---\nname: gemini-frontend-design\n---\n# Frontend v2\n"),
		0o600,
	))
	runGit(t, workDir, "add", ".")
	runGit(t, workDir, "commit", "-q", "-m", "Update frontend")
	runGit(t, workDir, "push", "-q", "origin", "HEAD:refs/heads/main")

	var updateOut bytes.Buffer
	updateCmd := cli.New("v0.1.0")
	updateCmd.SetOut(&updateOut)
	updateCmd.SetErr(new(bytes.Buffer))
	updateCmd.SetArgs([]string{"diff", "--with-update", "gemini-frontend-design"})
	require.NoError(t, updateCmd.ExecuteContext(t.Context()))
	assert.Contains(t, updateOut.String(), "-# Frontend v2\n+# Frontend\n")

	// Invalid --color value returns an error.
	badCmd := cli.New("v0.1.0")
	badCmd.SetOut(new(bytes.Buffer))
	badCmd.SetErr(new(bytes.Buffer))
	badCmd.SetArgs([]string{"diff", "--color=bogus", "deep-research"})
	err := badCmd.ExecuteContext(t.Context())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid --color")

	// --min-age requires --with-update.
	minAgeCmd := cli.New("v0.1.0")
	minAgeCmd.SetOut(new(bytes.Buffer))
	minAgeCmd.SetErr(new(bytes.Buffer))
	minAgeCmd.SetArgs([]string{"diff", "--min-age", "0", "deep-research"})
	err = minAgeCmd.ExecuteContext(t.Context())
	require.ErrorContains(t, err, "--with-update")

	// Invalid config.toml fails closed on --with-update.
	badCfgHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", badCfgHome)
	badCfgPath := filepath.Join(badCfgHome, "evne", "config.toml")
	require.NoError(t, os.MkdirAll(filepath.Dir(badCfgPath), 0o750))
	require.NoError(t, os.WriteFile(badCfgPath, []byte("[settings\n"), 0o600))
	cfgFailCmd := cli.New("v0.1.0")
	cfgFailCmd.SetOut(new(bytes.Buffer))
	cfgFailCmd.SetErr(new(bytes.Buffer))
	cfgFailCmd.SetArgs([]string{"diff", "--with-update", "deep-research"})
	err = cfgFailCmd.ExecuteContext(t.Context())
	require.ErrorContains(t, err, "parse config")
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
