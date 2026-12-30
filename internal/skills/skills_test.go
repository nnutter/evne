package skills_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/evne/internal/lockfile"
	"github.com/nnutter/evne/internal/skills"
	"github.com/nnutter/evne/internal/treehash"
)

func TestAddInstallsOnlyRequestedSkills(t *testing.T) {
	t.Parallel()

	repoURL := createBareRepo(t, map[string]string{
		"skills/clean/SKILL.md":  "---\nname: clean\n---\n# Clean\n",
		"skills/script/SKILL.md": "---\nname: script\n---\n# Script\n",
		"skills/script/run.mjs":  "console.log('hi')\n",
	})
	paths := skills.Paths{
		SkillsDir: filepath.Join(t.TempDir(), ".agents", "skills"),
		LockPath:  filepath.Join(t.TempDir(), "state", "skills", ".skill-lock.json"),
	}

	var prompted []string
	installed, err := skills.Add(t.Context(), repoURL, paths, skills.AddOptions{
		AllowNonGitHub: true,
		Skills:         []string{"script"},
		ApproveExtraFiles: func(req skills.ExtraFilesRequest) (bool, error) {
			prompted = append(prompted, req.SkillName)
			return true, nil
		},
	})
	require.NoError(t, err)
	require.Len(t, installed, 1)
	assert.Equal(t, "script", installed[0].Name)
	assert.Equal(t, []string{"script"}, prompted)
	assert.FileExists(t, filepath.Join(paths.SkillsDir, "script", "run.mjs"))
	assert.NoDirExists(t, filepath.Join(paths.SkillsDir, "clean"))

	lock, err := lockfile.Read(paths.LockPath)
	require.NoError(t, err)
	assert.Contains(t, lock.Skills, "script")
	assert.NotContains(t, lock.Skills, "clean")
}

func TestAddRequestedSkillSkipsUnselectedExtraFileApproval(t *testing.T) {
	t.Parallel()

	repoURL := createBareRepo(t, map[string]string{
		"skills/clean/SKILL.md":  "---\nname: clean\n---\n# Clean\n",
		"skills/script/SKILL.md": "---\nname: script\n---\n# Script\n",
		"skills/script/run.mjs":  "console.log('hi')\n",
	})
	paths := skills.Paths{
		SkillsDir: filepath.Join(t.TempDir(), ".agents", "skills"),
		LockPath:  filepath.Join(t.TempDir(), "state", "skills", ".skill-lock.json"),
	}

	prompted := false
	installed, err := skills.Add(t.Context(), repoURL, paths, skills.AddOptions{
		AllowNonGitHub: true,
		Skills:         []string{"clean"},
		ApproveExtraFiles: func(_ skills.ExtraFilesRequest) (bool, error) {
			prompted = true
			return false, nil
		},
	})
	require.NoError(t, err)
	require.Len(t, installed, 1)
	assert.Equal(t, "clean", installed[0].Name)
	assert.False(t, prompted)
	assert.NoDirExists(t, filepath.Join(paths.SkillsDir, "script"))
}

func TestAddRejectsUnknownRequestedSkill(t *testing.T) {
	t.Parallel()

	repoURL := createBareRepo(t, map[string]string{
		"skills/alpha/SKILL.md": "---\nname: alpha\n---\n# Alpha\n",
		"skills/beta/SKILL.md":  "---\nname: beta\n---\n# Beta\n",
	})
	paths := skills.Paths{
		SkillsDir: filepath.Join(t.TempDir(), ".agents", "skills"),
		LockPath:  filepath.Join(t.TempDir(), "state", "skills", ".skill-lock.json"),
	}

	_, err := skills.Add(t.Context(), repoURL, paths, skills.AddOptions{
		AllowNonGitHub: true,
		Skills:         []string{"beta", "missing"},
	})
	require.ErrorContains(t, err, "missing")
	require.ErrorContains(t, err, "available: alpha, beta")
	assert.NoDirExists(t, filepath.Join(paths.SkillsDir, "alpha"))
	assert.NoDirExists(t, filepath.Join(paths.SkillsDir, "beta"))
}

func TestAddInstallsSkillsAndWritesLockFile(t *testing.T) {
	t.Parallel()

	repoURL := createBareRepo(t, map[string]string{
		"skills/deep-research/SKILL.md":          "---\nname: deep-research\n---\n# Deep Research\n",
		"skills/gemini-frontend-design/SKILL.md": "---\nname: gemini-frontend-design\n---\n# Frontend\n",
		"skills/gemini-frontend-design/notes.md": "extra notes\n",
	})

	baseDir := t.TempDir()
	paths := skills.Paths{
		SkillsDir: filepath.Join(baseDir, ".agents", "skills"),
		LockPath:  filepath.Join(baseDir, "state", "skills", ".skill-lock.json"),
	}

	installed, err := skills.Add(t.Context(), repoURL, paths, skills.AddOptions{
		AllowNonGitHub:  true,
		AllowExtraFiles: true,
	})
	require.NoError(t, err)
	require.Len(t, installed, 2)

	lock, err := lockfile.Read(paths.LockPath)
	require.NoError(t, err)
	require.Len(t, lock.Skills, 2)

	for _, sk := range installed {
		// No .git directory should be stored on disk.
		_, gitStatErr := os.Stat(filepath.Join(sk.InstallDir, ".git"))
		require.ErrorIs(t, gitStatErr, os.ErrNotExist)

		// On-disk Git tree hash must match the recorded skillFolderHash.
		diskHash, err := treehash.HashDir(sk.InstallDir)
		require.NoError(t, err)
		entry, ok := lock.Skills[sk.Name]
		require.True(t, ok)
		assert.Equal(t, entry.SkillFolderHash, diskHash)
		assert.NotEmpty(t, entry.Commit)
		assert.Equal(t, repoURL, entry.SourceURL)
	}
}

func TestAddExtraFilesRequiresApproval(t *testing.T) {
	t.Parallel()

	repoURL := createBareRepo(t, map[string]string{
		"skills/clean/SKILL.md":  "---\nname: clean\n---\n# Clean\n",
		"skills/script/SKILL.md": "---\nname: script\n---\n# Script\n",
		"skills/script/run.mjs":  "console.log('hi')\n",
	})
	paths := skills.Paths{
		SkillsDir: filepath.Join(t.TempDir(), ".agents", "skills"),
		LockPath:  filepath.Join(t.TempDir(), "state", "skills", ".skill-lock.json"),
	}

	// Fails closed when no callback and AllowExtraFiles is false.
	_, err := skills.Add(t.Context(), repoURL, paths, skills.AddOptions{AllowNonGitHub: true})
	require.ErrorContains(t, err, "run.mjs")
	require.ErrorContains(t, err, "--allow-extra-files")
	assert.NoDirExists(t, filepath.Join(paths.SkillsDir, "script"))

	// Declining script still installs clean without prompting for clean.
	var prompted []string
	installed, err := skills.Add(t.Context(), repoURL, paths, skills.AddOptions{
		AllowNonGitHub: true,
		ApproveExtraFiles: func(req skills.ExtraFilesRequest) (bool, error) {
			prompted = append(prompted, req.SkillName)
			assert.Equal(t, "install", req.Action)
			return false, nil
		},
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"script"}, prompted)
	require.Len(t, installed, 1)
	assert.Equal(t, "clean", installed[0].Name)
	assert.FileExists(t, filepath.Join(paths.SkillsDir, "clean", "SKILL.md"))
	assert.NoDirExists(t, filepath.Join(paths.SkillsDir, "script"))

	// Approving installs both.
	installed, err = skills.Add(t.Context(), repoURL, paths, skills.AddOptions{
		AllowNonGitHub: true,
		ApproveExtraFiles: func(_ skills.ExtraFilesRequest) (bool, error) {
			return true, nil
		},
	})
	require.NoError(t, err)
	require.Len(t, installed, 2)
	assert.FileExists(t, filepath.Join(paths.SkillsDir, "script", "run.mjs"))

	// Excluding the source bypasses approval without prompting.
	excludedPrompted := false
	installed, err = skills.Add(t.Context(), repoURL, paths, skills.AddOptions{
		AllowNonGitHub: true,
		ExtraFilesExcludedForSource: func(source string) bool {
			assert.Equal(t, strings.TrimSuffix(repoURL, ".git"), source)
			return true
		},
		ApproveExtraFiles: func(_ skills.ExtraFilesRequest) (bool, error) {
			excludedPrompted = true
			return false, nil
		},
	})
	require.NoError(t, err)
	require.Len(t, installed, 2)
	assert.False(t, excludedPrompted)
	assert.FileExists(t, filepath.Join(paths.SkillsDir, "script", "run.mjs"))
}

func createBareRepo(t *testing.T, files map[string]string) string {
	t.Helper()

	workDir := t.TempDir()
	runGit(t, workDir, "init", "-q", "-b", "main")
	runGit(t, workDir, "config", "user.name", "Test User")
	runGit(t, workDir, "config", "user.email", "test@example.com")

	for rel, content := range files {
		full := filepath.Join(workDir, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o750))
		require.NoError(t, os.WriteFile(full, []byte(content), 0o600))
	}

	runGit(t, workDir, "add", ".")
	runGit(t, workDir, "commit", "-q", "-m", "Initial skills")

	bareDir := filepath.Join(t.TempDir(), "repo.git")
	runGit(t, workDir, "clone", "-q", "--bare", workDir, bareDir)
	return "file://" + bareDir
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	cmd.Env = sanitizedGitEnv(t)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "git %v failed: %s", args, string(out))
}

func sanitizedGitEnv(t *testing.T) []string {
	t.Helper()

	var env []string
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(key, "GIT_") {
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	return env
}
