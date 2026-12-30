package add_test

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

func TestAddCommandInstallsOnlyRequestedSkill(t *testing.T) {
	home := t.TempDir()
	stateHome := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", stateHome)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	workDir := t.TempDir()
	runGit(t, workDir, "init", "-q", "-b", "main")
	runGit(t, workDir, "config", "user.name", "Test User")
	runGit(t, workDir, "config", "user.email", "test@example.com")
	cleanSkill := filepath.Join(workDir, "skills", "clean", "SKILL.md")
	scriptSkill := filepath.Join(workDir, "skills", "script", "SKILL.md")
	scriptFile := filepath.Join(workDir, "skills", "script", "run.mjs")
	require.NoError(t, os.MkdirAll(filepath.Dir(cleanSkill), 0o750))
	require.NoError(t, os.MkdirAll(filepath.Dir(scriptSkill), 0o750))
	require.NoError(t, os.WriteFile(cleanSkill, []byte("---\nname: clean\n---\n# Clean\n"), 0o600))
	require.NoError(t, os.WriteFile(scriptSkill, []byte("---\nname: script\n---\n# Script\n"), 0o600))
	require.NoError(t, os.WriteFile(scriptFile, []byte("console.log('hi')\n"), 0o600))
	runGit(t, workDir, "add", ".")
	runGit(t, workDir, "commit", "-q", "-m", "Add skills")
	bareDir := filepath.Join(t.TempDir(), "demo.git")
	runGit(t, workDir, "clone", "-q", "--bare", workDir, bareDir)

	// Selecting clean avoids extra-file approval for the unselected script skill.
	var stdout, stderr bytes.Buffer
	cmd := cli.New("v0.1.0")
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"add", "--allow-non-github", "--skill", "clean", "file://" + bareDir})

	require.NoError(t, cmd.ExecuteContext(t.Context()))
	assert.Contains(t, stdout.String(), "Installed clean")
	assert.NotContains(t, stdout.String(), "script")
	assert.Empty(t, stderr.String())
	assert.FileExists(t, filepath.Join(home, ".agents", "skills", "clean", "SKILL.md"))
	assert.NoDirExists(t, filepath.Join(home, ".agents", "skills", "script"))

	// Repeatable --skill selects multiple skills.
	bothCmd := cli.New("v0.1.0")
	bothCmd.SetOut(new(bytes.Buffer))
	bothCmd.SetErr(new(bytes.Buffer))
	bothCmd.SetArgs([]string{
		"add", "--allow-non-github", "--allow-extra-files",
		"--skill", "clean", "--skill", "script", "file://" + bareDir,
	})
	require.NoError(t, bothCmd.ExecuteContext(t.Context()))
	assert.FileExists(t, filepath.Join(home, ".agents", "skills", "script", "run.mjs"))

	// Unknown selected skills fail without installing anything.
	missingCmd := cli.New("v0.1.0")
	missingCmd.SetOut(new(bytes.Buffer))
	missingCmd.SetErr(new(bytes.Buffer))
	missingCmd.SetArgs([]string{"add", "--allow-non-github", "--skill", "missing", "file://" + bareDir})
	err := missingCmd.ExecuteContext(t.Context())
	require.ErrorContains(t, err, "missing")
}

func TestAddCommandRequiresSourceArg(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	cmd := cli.New("v0.1.0")
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"add"})

	err := cmd.ExecuteContext(t.Context())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "accepts 1 arg")
}

func TestAddCommandInstallsFromRepository(t *testing.T) {
	home := t.TempDir()
	stateHome := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", stateHome)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	workDir := t.TempDir()
	runGit(t, workDir, "init", "-q", "-b", "main")
	runGit(t, workDir, "config", "user.name", "Test User")
	runGit(t, workDir, "config", "user.email", "test@example.com")
	skillFile := filepath.Join(workDir, "skills", "demo", "SKILL.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(skillFile), 0o750))
	require.NoError(t, os.WriteFile(skillFile, []byte("---\nname: demo\n---\n# Demo\n"), 0o600))
	runGit(t, workDir, "add", ".")
	runGit(t, workDir, "commit", "-q", "-m", "Add demo skill")
	bareDir := filepath.Join(t.TempDir(), "demo.git")
	runGit(t, workDir, "clone", "-q", "--bare", workDir, bareDir)

	var stdout, stderr bytes.Buffer
	cmd := cli.New("v0.1.0")
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"add", "--allow-non-github", "file://" + bareDir})

	require.NoError(t, cmd.ExecuteContext(t.Context()))
	assert.Contains(t, stdout.String(), "Installed demo")
	assert.FileExists(t, filepath.Join(home, ".agents", "skills", "demo", "SKILL.md"))
	assert.FileExists(t, filepath.Join(stateHome, "skills", ".skill-lock.json"))
}

func TestAddCommandNonGitHubRequiresApproval(t *testing.T) {
	home := t.TempDir()
	stateHome := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", stateHome)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	workDir := t.TempDir()
	runGit(t, workDir, "init", "-q", "-b", "main")
	runGit(t, workDir, "config", "user.name", "Test User")
	runGit(t, workDir, "config", "user.email", "test@example.com")
	skillFile := filepath.Join(workDir, "skills", "demo", "SKILL.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(skillFile), 0o750))
	require.NoError(t, os.WriteFile(skillFile, []byte("---\nname: demo\n---\n# Demo\n"), 0o600))
	runGit(t, workDir, "add", ".")
	runGit(t, workDir, "commit", "-q", "-m", "Add demo skill")
	bareDir := filepath.Join(t.TempDir(), "demo.git")
	runGit(t, workDir, "clone", "-q", "--bare", workDir, bareDir)

	// Declining prompt fails without installing.
	var declineErr bytes.Buffer
	declineCmd := cli.New("v0.1.0")
	declineCmd.SetIn(strings.NewReader("n\n"))
	declineCmd.SetOut(new(bytes.Buffer))
	declineCmd.SetErr(&declineErr)
	declineCmd.SetArgs([]string{"add", "file://" + bareDir})
	err := declineCmd.ExecuteContext(t.Context())
	require.ErrorContains(t, err, "not approved")
	assert.Contains(t, declineErr.String(), "Non-GitHub source")
	assert.NoDirExists(t, filepath.Join(home, ".agents", "skills", "demo"))

	// Accepting prompt installs the skill.
	var acceptOut bytes.Buffer
	acceptCmd := cli.New("v0.1.0")
	acceptCmd.SetIn(strings.NewReader("y\n"))
	acceptCmd.SetOut(&acceptOut)
	acceptCmd.SetErr(new(bytes.Buffer))
	acceptCmd.SetArgs([]string{"add", "file://" + bareDir})
	require.NoError(t, acceptCmd.ExecuteContext(t.Context()))
	assert.Contains(t, acceptOut.String(), "Installed demo")

	// Negative --min-age is rejected.
	badCmd := cli.New("v0.1.0")
	badCmd.SetOut(new(bytes.Buffer))
	badCmd.SetErr(new(bytes.Buffer))
	badCmd.SetArgs([]string{"add", "--min-age", "-1d", "file://" + bareDir})
	err = badCmd.ExecuteContext(t.Context())
	require.ErrorContains(t, err, "invalid --min-age")
}

func TestAddCommandExtraFilesRequiresApproval(t *testing.T) {
	home := t.TempDir()
	stateHome := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", stateHome)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	workDir := t.TempDir()
	runGit(t, workDir, "init", "-q", "-b", "main")
	runGit(t, workDir, "config", "user.name", "Test User")
	runGit(t, workDir, "config", "user.email", "test@example.com")
	skillFile := filepath.Join(workDir, "skills", "demo", "SKILL.md")
	scriptFile := filepath.Join(workDir, "skills", "demo", "doctor.mjs")
	require.NoError(t, os.MkdirAll(filepath.Dir(skillFile), 0o750))
	require.NoError(t, os.WriteFile(skillFile, []byte("---\nname: demo\n---\n# Demo\n"), 0o600))
	require.NoError(t, os.WriteFile(scriptFile, []byte("console.log('hi')\n"), 0o600))
	runGit(t, workDir, "add", ".")
	runGit(t, workDir, "commit", "-q", "-m", "Add demo skill with script")
	bareDir := filepath.Join(t.TempDir(), "demo.git")
	runGit(t, workDir, "clone", "-q", "--bare", workDir, bareDir)

	// Declining prompt skips installing without writing to disk.
	var declineOut, declineErr bytes.Buffer
	declineCmd := cli.New("v0.1.0")
	declineCmd.SetIn(strings.NewReader("n\n"))
	declineCmd.SetOut(&declineOut)
	declineCmd.SetErr(&declineErr)
	declineCmd.SetArgs([]string{"add", "--allow-non-github", "file://" + bareDir})
	require.NoError(t, declineCmd.ExecuteContext(t.Context()))
	assert.Contains(t, declineErr.String(), "doctor.mjs")
	assert.NoDirExists(t, filepath.Join(home, ".agents", "skills", "demo"))

	// Accepting prompt installs the skill.
	var acceptOut bytes.Buffer
	acceptCmd := cli.New("v0.1.0")
	acceptCmd.SetIn(strings.NewReader("y\n"))
	acceptCmd.SetOut(&acceptOut)
	acceptCmd.SetErr(new(bytes.Buffer))
	acceptCmd.SetArgs([]string{"add", "--allow-non-github", "file://" + bareDir})
	require.NoError(t, acceptCmd.ExecuteContext(t.Context()))
	assert.Contains(t, acceptOut.String(), "Installed demo")
	assert.FileExists(t, filepath.Join(home, ".agents", "skills", "demo", "doctor.mjs"))
}

func TestAddCommandConfigFileAndCLIOverride(t *testing.T) {
	home := t.TempDir()
	stateHome := t.TempDir()
	configHome := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", stateHome)
	t.Setenv("XDG_CONFIG_HOME", configHome)

	cfgPath := filepath.Join(configHome, "evne", "config.toml")
	require.NoError(t, os.MkdirAll(filepath.Dir(cfgPath), 0o750))
	require.NoError(t, os.WriteFile(cfgPath, []byte("[unknown]\nfoo = 1\n"), 0o600))

	workDir := t.TempDir()
	runGit(t, workDir, "init", "-q", "-b", "main")
	runGit(t, workDir, "config", "user.name", "Test User")
	runGit(t, workDir, "config", "user.email", "test@example.com")
	skillFile := filepath.Join(workDir, "skills", "demo", "SKILL.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(skillFile), 0o750))
	require.NoError(t, os.WriteFile(skillFile, []byte("---\nname: demo\n---\n# Demo\n"), 0o600))
	runGit(t, workDir, "add", ".")
	runGit(t, workDir, "commit", "-q", "-m", "Add demo")
	bareDir := filepath.Join(t.TempDir(), "demo.git")
	runGit(t, workDir, "clone", "-q", "--bare", workDir, bareDir)

	// Invalid config.toml fails closed when --min-age is not passed.
	failCmd := cli.New("v0.1.0")
	failCmd.SetOut(new(bytes.Buffer))
	failCmd.SetErr(new(bytes.Buffer))
	failCmd.SetArgs([]string{"add", "--allow-non-github", "file://" + bareDir})
	err := failCmd.ExecuteContext(t.Context())
	require.ErrorContains(t, err, "parse config")

	// Explicit --min-age bypasses config.toml.
	var okOut bytes.Buffer
	okCmd := cli.New("v0.1.0")
	okCmd.SetOut(&okOut)
	okCmd.SetErr(new(bytes.Buffer))
	okCmd.SetArgs([]string{"add", "--allow-non-github", "--min-age", "0", "file://" + bareDir})
	require.NoError(t, okCmd.ExecuteContext(t.Context()))
	assert.Contains(t, okOut.String(), "Installed demo")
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
