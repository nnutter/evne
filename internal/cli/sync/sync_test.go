package sync_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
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

func TestSyncCommandRejectsArgs(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	cmd := cli.New("v0.1.0")
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"sync", "unexpected"})

	err := cmd.ExecuteContext(t.Context())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown command")
}

func TestSyncCommandRestoresDriftedSkillAndWarnsOnUntracked(t *testing.T) {
	home := t.TempDir()
	stateHome := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", stateHome)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	workDir, bareDir := initRepoWithSkill(t, "demo", "---\nname: demo\n---\n# Original\n")
	_ = workDir

	addCmd := cli.New("v0.1.0")
	addCmd.SetOut(new(bytes.Buffer))
	addCmd.SetErr(new(bytes.Buffer))
	addCmd.SetArgs([]string{"add", "--allow-non-github", "file://" + bareDir})
	require.NoError(t, addCmd.ExecuteContext(t.Context()))

	// Tamper with installed skill and create untracked skills.
	installedFile := filepath.Join(home, ".agents", "skills", "demo", "SKILL.md")
	require.NoError(t, os.WriteFile(installedFile, []byte("corrupted\n"), 0o600))
	untrackedDirA := filepath.Join(home, ".agents", "skills", "manual-alpha")
	untrackedDirB := filepath.Join(home, ".agents", "skills", "manual-beta")
	require.NoError(t, os.MkdirAll(untrackedDirA, 0o750))
	require.NoError(t, os.MkdirAll(untrackedDirB, 0o750))

	// Dry run reports what would be restored without modifying disk.
	var dryOut, dryErr bytes.Buffer
	dryCmd := cli.New("v0.1.0")
	dryCmd.SetOut(&dryOut)
	dryCmd.SetErr(&dryErr)
	dryCmd.SetArgs([]string{"sync", "--dry-run"})

	require.NoError(t, dryCmd.ExecuteContext(t.Context()))
	assert.Contains(t, dryOut.String(), "would restore demo (drifted)")
	assert.Equal(t, 1, strings.Count(dryErr.String(), "untracked skill directories left untouched"))
	assert.Contains(t, dryErr.String(), "manual-alpha")
	assert.Contains(t, dryErr.String(), "manual-beta")

	stillCorrupted, err := os.ReadFile(installedFile)
	require.NoError(t, err)
	assert.Equal(t, "corrupted\n", string(stillCorrupted))

	var stdout, stderr bytes.Buffer
	syncCmd := cli.New("v0.1.0")
	syncCmd.SetOut(&stdout)
	syncCmd.SetErr(&stderr)
	syncCmd.SetArgs([]string{"sync"})

	require.NoError(t, syncCmd.ExecuteContext(t.Context()))
	assert.Contains(t, stdout.String(), "restored demo (drifted)")
	assert.Equal(t, 1, strings.Count(stderr.String(), "untracked skill directories left untouched"))
	assert.Contains(t, stderr.String(), "manual-alpha")
	assert.Contains(t, stderr.String(), "manual-beta")

	restored, err := os.ReadFile(installedFile)
	require.NoError(t, err)
	assert.Contains(t, string(restored), "# Original")
	assert.DirExists(t, untrackedDirA)
	assert.DirExists(t, untrackedDirB)
}

func TestSyncCommandUpdateAndPromptForNewSkill(t *testing.T) {
	home := t.TempDir()
	stateHome := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", stateHome)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	workDir, bareDir := initRepoWithSkill(t, "demo", "---\nname: demo\n---\n# v1\n")

	addCmd := cli.New("v0.1.0")
	addCmd.SetOut(new(bytes.Buffer))
	addCmd.SetErr(new(bytes.Buffer))
	addCmd.SetArgs([]string{"add", "--allow-non-github", "file://" + bareDir})
	require.NoError(t, addCmd.ExecuteContext(t.Context()))

	// Update demo and add a new skill in the upstream repo.
	require.NoError(t, os.WriteFile(
		filepath.Join(workDir, "skills", "demo", "SKILL.md"),
		[]byte("---\nname: demo\n---\n# v2\n"),
		0o600,
	))
	extraFile := filepath.Join(workDir, "skills", "extra", "SKILL.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(extraFile), 0o750))
	require.NoError(t, os.WriteFile(extraFile, []byte("---\nname: extra\n---\n# Extra\n"), 0o600))
	runGit(t, workDir, "add", "-A")
	runGit(t, workDir, "commit", "-q", "-m", "Update demo and add extra")
	runGit(t, workDir, "push", "-q", "origin", "HEAD:refs/heads/main")

	// Dry-run with --discover reports newly available skills.
	var dryOut, dryErr bytes.Buffer
	dryCmd := cli.New("v0.1.0")
	dryCmd.SetOut(&dryOut)
	dryCmd.SetErr(&dryErr)
	dryCmd.SetArgs([]string{"sync", "--update", "--discover", "--dry-run", "--allow-non-github", "--source", "file://" + bareDir})

	require.NoError(t, dryCmd.ExecuteContext(t.Context()))
	assert.Contains(t, dryOut.String(), "would update demo (")
	assert.Contains(t, dryOut.String(), "new skill available extra (")

	// --add-discovered automatically installs newly discovered skills for that source.
	var stdout, stderr bytes.Buffer
	syncCmd := cli.New("v0.1.0")
	syncCmd.SetOut(&stdout)
	syncCmd.SetErr(&stderr)
	syncCmd.SetArgs([]string{
		"sync", "--update", "--allow-non-github",
		"--source", "file://" + bareDir,
		"--add-discovered", "file://" + bareDir,
	})

	require.NoError(t, syncCmd.ExecuteContext(t.Context()))
	assert.Contains(t, stdout.String(), "updated demo (")
	assert.Contains(t, stdout.String(), "installed extra (")

	updatedDemo, err := os.ReadFile(filepath.Join(home, ".agents", "skills", "demo", "SKILL.md"))
	require.NoError(t, err)
	assert.Contains(t, string(updatedDemo), "# v2")
	assert.FileExists(t, filepath.Join(home, ".agents", "skills", "extra", "SKILL.md"))
}

func TestSyncCommandHandlesRenamedUpstreamSkill(t *testing.T) {
	home := t.TempDir()
	stateHome := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", stateHome)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	workDir, bareDir := initRepoWithSkill(t, "old-skill", "---\nname: old-skill\n---\n# v1\n")

	addCmd := cli.New("v0.1.0")
	addCmd.SetOut(new(bytes.Buffer))
	addCmd.SetErr(new(bytes.Buffer))
	addCmd.SetArgs([]string{"add", "--allow-non-github", "file://" + bareDir})
	require.NoError(t, addCmd.ExecuteContext(t.Context()))

	// Rename old-skill to new-skill upstream.
	require.NoError(t, os.RemoveAll(filepath.Join(workDir, "skills", "old-skill")))
	newSkillFile := filepath.Join(workDir, "skills", "new-skill", "SKILL.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(newSkillFile), 0o750))
	require.NoError(t, os.WriteFile(newSkillFile, []byte("---\nname: new-skill\n---\n# v2\n"), 0o600))
	runGit(t, workDir, "add", "-A")
	runGit(t, workDir, "commit", "-q", "-m", "Rename old-skill to new-skill")
	runGit(t, workDir, "push", "-q", "origin", "HEAD:refs/heads/main")

	// Dry-run reports the removed upstream skill without failing.
	var dryOut, dryErr bytes.Buffer
	dryCmd := cli.New("v0.1.0")
	dryCmd.SetOut(&dryOut)
	dryCmd.SetErr(&dryErr)
	dryCmd.SetArgs([]string{"sync", "--update", "--dry-run", "--allow-non-github", "--source", "file://" + bareDir})

	require.NoError(t, dryCmd.ExecuteContext(t.Context()))
	assert.Contains(t, dryOut.String(), "removed upstream old-skill (")
	assert.Empty(t, dryErr.String())
	assert.FileExists(t, filepath.Join(home, ".agents", "skills", "old-skill", "SKILL.md"))

	// --add-discovered removes the deleted skill and installs the renamed replacement.
	var stdout, stderr bytes.Buffer
	syncCmd := cli.New("v0.1.0")
	syncCmd.SetOut(&stdout)
	syncCmd.SetErr(&stderr)
	syncCmd.SetArgs([]string{
		"sync", "--update", "--allow-non-github",
		"--source", "file://" + bareDir,
		"--add-discovered", "file://" + bareDir,
	})

	require.NoError(t, syncCmd.ExecuteContext(t.Context()))
	assert.Contains(t, stdout.String(), "removed old-skill (")
	assert.Contains(t, stdout.String(), "installed new-skill (")
	assert.Empty(t, stderr.String())

	assert.NoDirExists(t, filepath.Join(home, ".agents", "skills", "old-skill"))
	assert.FileExists(t, filepath.Join(home, ".agents", "skills", "new-skill", "SKILL.md"))
}

func TestSyncCommandContinuesPastFailingSource(t *testing.T) {
	home := t.TempDir()
	stateHome := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", stateHome)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	_, badBareDir := initRepoWithSkill(t, "broken", "---\nname: broken\n---\n# v1\n")
	goodWorkDir, goodBareDir := initRepoWithSkill(t, "healthy", "---\nname: healthy\n---\n# v1\n")

	for _, bareDir := range []string{badBareDir, goodBareDir} {
		addCmd := cli.New("v0.1.0")
		addCmd.SetOut(new(bytes.Buffer))
		addCmd.SetErr(new(bytes.Buffer))
		addCmd.SetArgs([]string{"add", "--allow-non-github", "file://" + bareDir})
		require.NoError(t, addCmd.ExecuteContext(t.Context()))
	}

	require.NoError(t, os.RemoveAll(badBareDir))
	require.NoError(t, os.WriteFile(
		filepath.Join(goodWorkDir, "skills", "healthy", "SKILL.md"),
		[]byte("---\nname: healthy\n---\n# v2\n"),
		0o600,
	))
	runGit(t, goodWorkDir, "add", "-A")
	runGit(t, goodWorkDir, "commit", "-q", "-m", "Update healthy")
	runGit(t, goodWorkDir, "push", "-q", "origin", "HEAD:refs/heads/main")

	var stdout, stderr bytes.Buffer
	syncCmd := cli.New("v0.1.0")
	syncCmd.SetOut(&stdout)
	syncCmd.SetErr(&stderr)
	syncCmd.SetArgs([]string{"sync", "--update", "--dry-run", "--allow-non-github"})

	err := syncCmd.ExecuteContext(t.Context())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "1 error")
	assert.Contains(t, stdout.String(), "would update healthy (")
	assert.Contains(t, stderr.String(), "sync failed")
	assert.Contains(t, stderr.String(), badBareDir)
}

func TestSyncCommandSimplifiesAuthErrors(t *testing.T) {
	home := t.TempDir()
	stateHome := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", stateHome)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		switch {
		case strings.HasPrefix(r.URL.Path, "/unauth.git"):
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte("Repository not found."))
		case strings.HasPrefix(r.URL.Path, "/forbid.git"):
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte("Access denied."))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	lockPath, err := lockfile.DefaultPath()
	require.NoError(t, err)
	require.NoError(t, lockfile.Write(lockPath, lockfile.File{
		Version: lockfile.CurrentVersion,
		Skills: map[string]lockfile.Entry{
			"private-one": {
				Source:     "org/private-one",
				SourceType: "github",
				SourceURL:  srv.URL + "/unauth.git",
			},
			"private-two": {
				Source:     "org/private-two",
				SourceType: "github",
				SourceURL:  srv.URL + "/forbid.git",
			},
		},
	}))

	var stdout, stderr bytes.Buffer
	syncCmd := cli.New("v0.1.0")
	syncCmd.SetOut(&stdout)
	syncCmd.SetErr(&stderr)
	syncCmd.SetArgs([]string{"sync", "--update", "--dry-run", "--min-age", "0"})

	err = syncCmd.ExecuteContext(t.Context())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "2 error")

	gotErr := stderr.String()
	assert.Contains(t, gotErr, "org/private-one")
	assert.Contains(t, gotErr, "401 Unauthorized")
	assert.Contains(t, gotErr, "org/private-two")
	assert.Contains(t, gotErr, "403 Forbidden")
	assert.NotContains(t, gotErr, "unexpected requesting")
	assert.NotContains(t, gotErr, "fetch skills from")
}

func TestSyncCommandSkipSourceAndCompletion(t *testing.T) {
	home := t.TempDir()
	stateHome := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", stateHome)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	_, badBareDir := initRepoWithSkill(t, "broken", "---\nname: broken\n---\n# v1\n")
	skippedWorkDir, skippedBareDir := initRepoWithSkill(t, "skipped", "---\nname: skipped\n---\n# v1\n")
	healthyWorkDir, healthyBareDir := initRepoWithSkill(t, "healthy", "---\nname: healthy\n---\n# v1\n")

	for _, bareDir := range []string{badBareDir, skippedBareDir, healthyBareDir} {
		addCmd := cli.New("v0.1.0")
		addCmd.SetOut(new(bytes.Buffer))
		addCmd.SetErr(new(bytes.Buffer))
		addCmd.SetArgs([]string{"add", "--allow-non-github", "file://" + bareDir})
		require.NoError(t, addCmd.ExecuteContext(t.Context()))
	}

	require.NoError(t, os.RemoveAll(badBareDir))
	for _, repo := range []struct {
		workDir string
		name    string
	}{
		{workDir: skippedWorkDir, name: "skipped"},
		{workDir: healthyWorkDir, name: "healthy"},
	} {
		require.NoError(t, os.WriteFile(
			filepath.Join(repo.workDir, "skills", repo.name, "SKILL.md"),
			[]byte("---\nname: "+repo.name+"\n---\n# v2\n"),
			0o600,
		))
		runGit(t, repo.workDir, "add", "-A")
		runGit(t, repo.workDir, "commit", "-q", "-m", "Update "+repo.name)
		runGit(t, repo.workDir, "push", "-q", "origin", "HEAD:refs/heads/main")
	}

	// --skip-source requires --update.
	noUpdateCmd := cli.New("v0.1.0")
	noUpdateCmd.SetOut(new(bytes.Buffer))
	noUpdateCmd.SetErr(new(bytes.Buffer))
	noUpdateCmd.SetArgs([]string{"sync", "--skip-source", "file://" + badBareDir})
	err := noUpdateCmd.ExecuteContext(t.Context())
	require.ErrorContains(t, err, "--update")

	// Repeatable --skip-source skips the named sources while updating remaining ones.
	var stdout, stderr bytes.Buffer
	syncCmd := cli.New("v0.1.0")
	syncCmd.SetOut(&stdout)
	syncCmd.SetErr(&stderr)
	syncCmd.SetArgs([]string{
		"sync", "--update", "--allow-non-github",
		"--skip-source", "file://" + badBareDir,
		"--skip-source", "file://" + skippedBareDir,
	})

	require.NoError(t, syncCmd.ExecuteContext(t.Context()))
	assert.Contains(t, stdout.String(), "updated healthy (")
	assert.NotContains(t, stdout.String(), "skipped")
	assert.NotContains(t, stdout.String(), "broken")
	assert.Empty(t, stderr.String())

	skippedContent, err := os.ReadFile(filepath.Join(home, ".agents", "skills", "skipped", "SKILL.md"))
	require.NoError(t, err)
	assert.Contains(t, string(skippedContent), "# v1")

	healthyContent, err := os.ReadFile(filepath.Join(home, ".agents", "skills", "healthy", "SKILL.md"))
	require.NoError(t, err)
	assert.Contains(t, string(healthyContent), "# v2")

	// --skip-source completes locked sources like --source.
	var compOut bytes.Buffer
	compCmd := cli.New("v0.1.0")
	compCmd.SetOut(&compOut)
	compCmd.SetErr(new(bytes.Buffer))
	compCmd.SetArgs([]string{"__complete", "sync", "--skip-source", ""})
	require.NoError(t, compCmd.ExecuteContext(t.Context()))
	assert.Contains(t, compOut.String(), strings.TrimSuffix("file://"+healthyBareDir, ".git"))
	assert.Contains(t, compOut.String(), strings.TrimSuffix("file://"+skippedBareDir, ".git"))
}

func TestSyncCommandPolicyFlagsAndNonGitHubApproval(t *testing.T) {
	home := t.TempDir()
	stateHome := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", stateHome)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	workDir, bareDir := initRepoWithSkill(t, "demo", "---\nname: demo\n---\n# v1\n")

	addCmd := cli.New("v0.1.0")
	addCmd.SetOut(new(bytes.Buffer))
	addCmd.SetErr(new(bytes.Buffer))
	addCmd.SetArgs([]string{"add", "--allow-non-github", "file://" + bareDir})
	require.NoError(t, addCmd.ExecuteContext(t.Context()))

	// --min-age and --allow-non-github require --update.
	minAgeCmd := cli.New("v0.1.0")
	minAgeCmd.SetOut(new(bytes.Buffer))
	minAgeCmd.SetErr(new(bytes.Buffer))
	minAgeCmd.SetArgs([]string{"sync", "--min-age", "0"})
	err := minAgeCmd.ExecuteContext(t.Context())
	require.ErrorContains(t, err, "--update")

	allowCmd := cli.New("v0.1.0")
	allowCmd.SetOut(new(bytes.Buffer))
	allowCmd.SetErr(new(bytes.Buffer))
	allowCmd.SetArgs([]string{"sync", "--allow-non-github"})
	err = allowCmd.ExecuteContext(t.Context())
	require.ErrorContains(t, err, "--update")

	// Push v2 upstream.
	require.NoError(t, os.WriteFile(
		filepath.Join(workDir, "skills", "demo", "SKILL.md"),
		[]byte("---\nname: demo\n---\n# v2\n"),
		0o600,
	))
	runGit(t, workDir, "add", "-A")
	runGit(t, workDir, "commit", "-q", "-m", "Update demo")
	runGit(t, workDir, "push", "-q", "origin", "HEAD:refs/heads/main")

	// Declining prompt skips updating the non-GitHub source.
	var declineOut, declineErr bytes.Buffer
	declineCmd := cli.New("v0.1.0")
	declineCmd.SetIn(strings.NewReader("n\n"))
	declineCmd.SetOut(&declineOut)
	declineCmd.SetErr(&declineErr)
	declineCmd.SetArgs([]string{"sync", "--update", "--source", "file://" + bareDir})
	require.NoError(t, declineCmd.ExecuteContext(t.Context()))
	assert.Contains(t, declineOut.String(), "skipped demo")
	assert.Contains(t, declineErr.String(), "Non-GitHub source")

	stillV1, err := os.ReadFile(filepath.Join(home, ".agents", "skills", "demo", "SKILL.md"))
	require.NoError(t, err)
	assert.Contains(t, string(stillV1), "# v1")

	// Accepting prompt applies the update.
	var acceptOut bytes.Buffer
	acceptCmd := cli.New("v0.1.0")
	acceptCmd.SetIn(strings.NewReader("y\n"))
	acceptCmd.SetOut(&acceptOut)
	acceptCmd.SetErr(new(bytes.Buffer))
	acceptCmd.SetArgs([]string{"sync", "--update", "--source", "file://" + bareDir})
	require.NoError(t, acceptCmd.ExecuteContext(t.Context()))
	assert.Contains(t, acceptOut.String(), "updated demo")

	nowV2, err := os.ReadFile(filepath.Join(home, ".agents", "skills", "demo", "SKILL.md"))
	require.NoError(t, err)
	assert.Contains(t, string(nowV2), "# v2")

	// --allow-extra-files requires --update.
	extraFlagCmd := cli.New("v0.1.0")
	extraFlagCmd.SetOut(new(bytes.Buffer))
	extraFlagCmd.SetErr(new(bytes.Buffer))
	extraFlagCmd.SetArgs([]string{"sync", "--allow-extra-files"})
	err = extraFlagCmd.ExecuteContext(t.Context())
	require.ErrorContains(t, err, "--update")

	// Adding a non-SKILL.md file triggers interactive approval.
	require.NoError(t, os.WriteFile(filepath.Join(workDir, "skills", "demo", "run.mjs"), []byte("1\n"), 0o600))
	runGit(t, workDir, "add", "-A")
	runGit(t, workDir, "commit", "-q", "-m", "Add script")
	runGit(t, workDir, "push", "-q", "origin", "HEAD:refs/heads/main")

	var skipOut, skipErr bytes.Buffer
	skipCmd := cli.New("v0.1.0")
	skipCmd.SetIn(strings.NewReader("n\n"))
	skipCmd.SetOut(&skipOut)
	skipCmd.SetErr(&skipErr)
	skipCmd.SetArgs([]string{"sync", "--update", "--allow-non-github", "--source", "file://" + bareDir})
	require.NoError(t, skipCmd.ExecuteContext(t.Context()))
	assert.Contains(t, skipOut.String(), "skipped demo")
	assert.Contains(t, skipErr.String(), "run.mjs")

	var allowOut bytes.Buffer
	allowExtraCmd := cli.New("v0.1.0")
	allowExtraCmd.SetOut(&allowOut)
	allowExtraCmd.SetErr(new(bytes.Buffer))
	allowExtraCmd.SetArgs([]string{"sync", "--update", "--allow-non-github", "--allow-extra-files", "--source", "file://" + bareDir})
	require.NoError(t, allowExtraCmd.ExecuteContext(t.Context()))
	assert.Contains(t, allowOut.String(), "updated demo")
	assert.FileExists(t, filepath.Join(home, ".agents", "skills", "demo", "run.mjs"))
}

func TestSyncCommandConfigExtraFilesExcludes(t *testing.T) {
	home := t.TempDir()
	stateHome := t.TempDir()
	configHome := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", stateHome)
	t.Setenv("XDG_CONFIG_HOME", configHome)

	workDir, bareDir := initRepoWithSkill(t, "demo", "---\nname: demo\n---\n# v1\n")

	addCmd := cli.New("v0.1.0")
	addCmd.SetOut(new(bytes.Buffer))
	addCmd.SetErr(new(bytes.Buffer))
	addCmd.SetArgs([]string{"add", "--allow-non-github", "file://" + bareDir})
	require.NoError(t, addCmd.ExecuteContext(t.Context()))

	lockPath, err := lockfile.DefaultPath()
	require.NoError(t, err)
	lock, err := lockfile.Read(lockPath)
	require.NoError(t, err)
	entry := lock.Skills["demo"]
	entry.Source = "nnutter/demo"
	lock.Skills["demo"] = entry
	require.NoError(t, lockfile.Write(lockPath, lock))

	cfgPath := filepath.Join(configHome, "evne", "config.toml")
	require.NoError(t, os.MkdirAll(filepath.Dir(cfgPath), 0o750))
	require.NoError(t, os.WriteFile(
		cfgPath,
		[]byte("[settings]\nextra_files_excludes = [\"nnutter/*\"]\n"),
		0o600,
	))

	require.NoError(t, os.WriteFile(
		filepath.Join(workDir, "skills", "demo", "run.mjs"),
		[]byte("export const v = 1;\n"),
		0o600,
	))
	betaFile := filepath.Join(workDir, "skills", "beta", "SKILL.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(betaFile), 0o750))
	require.NoError(t, os.WriteFile(betaFile, []byte("---\nname: beta\n---\n# Beta\n"), 0o600))
	require.NoError(t, os.WriteFile(
		filepath.Join(workDir, "skills", "beta", "doctor.js"),
		[]byte("evil()\n"),
		0o600,
	))
	runGit(t, workDir, "add", "-A")
	runGit(t, workDir, "commit", "-q", "-m", "Add script and beta")
	runGit(t, workDir, "push", "-q", "origin", "HEAD:refs/heads/main")

	var stdout, stderr bytes.Buffer
	syncCmd := cli.New("v0.1.0")
	syncCmd.SetOut(&stdout)
	syncCmd.SetErr(&stderr)
	syncCmd.SetArgs([]string{
		"sync", "--update", "--allow-non-github",
		"--source", "file://" + bareDir,
		"--add-discovered", "file://" + bareDir,
	})
	require.NoError(t, syncCmd.ExecuteContext(t.Context()))
	assert.Contains(t, stdout.String(), "updated demo")
	assert.Contains(t, stdout.String(), "installed beta")
	assert.Empty(t, stderr.String())
	assert.FileExists(t, filepath.Join(home, ".agents", "skills", "demo", "run.mjs"))
	assert.FileExists(t, filepath.Join(home, ".agents", "skills", "beta", "doctor.js"))
}

func TestSyncCommandUsesConfigOverridesAndFailsClosed(t *testing.T) {
	home := t.TempDir()
	stateHome := t.TempDir()
	configHome := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", stateHome)
	t.Setenv("XDG_CONFIG_HOME", configHome)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(srv.Close)

	lockPath, err := lockfile.DefaultPath()
	require.NoError(t, err)
	require.NoError(t, lockfile.Write(lockPath, lockfile.File{
		Version: lockfile.CurrentVersion,
		Skills: map[string]lockfile.Entry{
			"owned": {
				Source:     "org/owned",
				SourceType: "github",
				SourceURL:  srv.URL + "/owned.git",
			},
		},
	}))

	// Configure org/* with minimum_release_age = "0" so sync skips api.github.com.
	cfgPath := filepath.Join(configHome, "evne", "config.toml")
	require.NoError(t, os.MkdirAll(filepath.Dir(cfgPath), 0o750))
	require.NoError(t, os.WriteFile(
		cfgPath,
		[]byte("[sources]\n\"github.com/org/*\" = { minimum_release_age = \"0\" }\n"),
		0o600,
	))

	var stderr bytes.Buffer
	syncCmd := cli.New("v0.1.0")
	syncCmd.SetOut(new(bytes.Buffer))
	syncCmd.SetErr(&stderr)
	syncCmd.SetArgs([]string{"sync", "--update", "--dry-run"})
	err = syncCmd.ExecuteContext(t.Context())
	require.ErrorContains(t, err, "1 error")
	assert.Contains(t, stderr.String(), "401 Unauthorized")

	// Invalid config.toml fails closed on --update, while plain sync still restores.
	require.NoError(t, os.WriteFile(cfgPath, []byte("[invalid\n"), 0o600))
	badUpdateCmd := cli.New("v0.1.0")
	badUpdateCmd.SetOut(new(bytes.Buffer))
	badUpdateCmd.SetErr(new(bytes.Buffer))
	badUpdateCmd.SetArgs([]string{"sync", "--update", "--dry-run"})
	err = badUpdateCmd.ExecuteContext(t.Context())
	require.ErrorContains(t, err, "parse config")

	var restoreOut bytes.Buffer
	restoreCmd := cli.New("v0.1.0")
	restoreCmd.SetOut(&restoreOut)
	restoreCmd.SetErr(new(bytes.Buffer))
	restoreCmd.SetArgs([]string{"sync", "--dry-run"})
	require.NoError(t, restoreCmd.ExecuteContext(t.Context()))
	assert.Contains(t, restoreOut.String(), "would restore owned")
}

func initRepoWithSkill(t *testing.T, name, content string) (string, string) {
	t.Helper()

	workDir := t.TempDir()
	runGit(t, workDir, "init", "-q", "-b", "main")
	runGit(t, workDir, "config", "user.name", "Test User")
	runGit(t, workDir, "config", "user.email", "test@example.com")

	bareDir := filepath.Join(t.TempDir(), "demo.git")
	runGit(t, workDir, "init", "-q", "--bare", bareDir)
	runGit(t, workDir, "remote", "add", "origin", bareDir)

	skillFile := filepath.Join(workDir, "skills", name, "SKILL.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(skillFile), 0o750))
	require.NoError(t, os.WriteFile(skillFile, []byte(content), 0o600))
	runGit(t, workDir, "add", ".")
	runGit(t, workDir, "commit", "-q", "-m", "Add "+name)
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
