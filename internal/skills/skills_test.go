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

	installed, err := skills.Add(t.Context(), repoURL, paths, skills.AddOptions{AllowNonGitHub: true})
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
