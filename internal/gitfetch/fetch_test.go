package gitfetch_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/evne/internal/gitfetch"
)

func TestFetchDiscoversMultipleSkills(t *testing.T) {
	t.Parallel()

	repoURL := createBareSkillRepo(t, map[string]string{
		"README.md":                           "# Demo repo\n",
		"unrelated/big.txt":                   "not a skill\n",
		"skills/alpha/SKILL.md":               "---\nname: alpha\ndescription: first skill\n---\n# Alpha\n",
		"skills/alpha/scripts/run.sh":         "#!/bin/sh\necho alpha\n",
		"skills/beta-dir/SKILL.md":            "---\nname: beta-custom\n---\n# Beta\n",
		"skills/beta-dir/references/guide.md": "guide content\n",
	})

	got, err := gitfetch.Fetch(t.Context(), gitfetch.FetchOptions{
		URL: repoURL,
	})
	require.NoError(t, err)
	require.Len(t, got, 2)

	assert.Equal(t, "alpha", got[0].Name)
	assert.Equal(t, "skills/alpha/SKILL.md", got[0].SkillPath)
	assert.Len(t, got[0].FolderHash, 40)
	assert.Len(t, got[0].Commit, 40)
	assert.Len(t, got[0].Files, 2)

	assert.Equal(t, "beta-custom", got[1].Name)
	assert.Equal(t, "skills/beta-dir/SKILL.md", got[1].SkillPath)
	assert.Len(t, got[1].Files, 2)
}

func TestFetchExplicitSkillPaths(t *testing.T) {
	t.Parallel()

	repoURL := createBareSkillRepo(t, map[string]string{
		"skills/alpha/SKILL.md":  "---\nname: alpha\n---\n# Alpha\n",
		"skills/beta/SKILL.md":   "---\nname: beta\n---\n# Beta\n",
		"skills/empty/README.md": "# Not a skill\n",
	})

	got, err := gitfetch.Fetch(t.Context(), gitfetch.FetchOptions{
		URL: repoURL,
		SkillPaths: []string{
			"skills/beta/SKILL.md",
			"skills/removed/SKILL.md",
			"skills/empty/SKILL.md",
		},
	})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "beta", got[0].Name)
	assert.Equal(t, "skills/beta/SKILL.md", got[0].SkillPath)
}

func TestFetchFallsBackToRecursiveScan(t *testing.T) {
	t.Parallel()

	repoURL := createBareSkillRepo(t, map[string]string{
		"README.md":                     "# Android skills\n",
		"devtools/android-cli/SKILL.md": "---\nname: android-cli\n---\n# Android CLI\n",
		"a/b/c/d/e/SKILL.md":            "---\nname: depth-five\n---\n# Depth 5\n",
		"deep/b/c/d/e/f/SKILL.md":       "---\nname: too-deep\n---\n# Depth 6\n",
		"node_modules/ignored/SKILL.md": "---\nname: ignored-nm\n---\n# Ignored\n",
		"dist/ignored/SKILL.md":         "---\nname: ignored-dist\n---\n# Ignored\n",
	})

	got, err := gitfetch.Fetch(t.Context(), gitfetch.FetchOptions{
		URL: repoURL,
	})
	require.NoError(t, err)
	require.Len(t, got, 2)

	assert.Equal(t, "android-cli", got[0].Name)
	assert.Equal(t, "devtools/android-cli/SKILL.md", got[0].SkillPath)
	assert.Equal(t, "depth-five", got[1].Name)
	assert.Equal(t, "a/b/c/d/e/SKILL.md", got[1].SkillPath)
}

func TestFetchStandardRootsSkipRecursiveFallback(t *testing.T) {
	t.Parallel()

	repoURL := createBareSkillRepo(t, map[string]string{
		"skills/alpha/SKILL.md":  "---\nname: alpha\n---\n# Alpha\n",
		"examples/demo/SKILL.md": "---\nname: demo\n---\n# Demo\n",
	})

	got, err := gitfetch.Fetch(t.Context(), gitfetch.FetchOptions{
		URL: repoURL,
	})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "alpha", got[0].Name)
	assert.Equal(t, "skills/alpha/SKILL.md", got[0].SkillPath)
}

func TestFetchSimplifiesAuthErrors(t *testing.T) {
	t.Parallel()

	type testCase struct {
		name    string
		status  int
		body    string
		wantErr error
		wantMsg string
	}

	cases := []testCase{
		{
			name:    "401 Unauthorized",
			status:  http.StatusUnauthorized,
			body:    "Repository not found.",
			wantErr: gitfetch.ErrUnauthorized,
			wantMsg: "401 Unauthorized",
		},
		{
			name:    "403 Forbidden",
			status:  http.StatusForbidden,
			body:    "Access denied by policy.",
			wantErr: gitfetch.ErrForbidden,
			wantMsg: "403 Forbidden",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/plain")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(srv.Close)

			_, err := gitfetch.Fetch(t.Context(), gitfetch.FetchOptions{
				URL: srv.URL + "/org/repo.git",
			})
			require.ErrorIs(t, err, tc.wantErr)
			assert.Equal(t, tc.wantMsg, err.Error())
		})
	}
}

func createBareSkillRepo(t *testing.T, files map[string]string) string {
	t.Helper()

	workDir := t.TempDir()
	runGit(t, workDir, "init", "-q", "-b", "main")
	runGit(t, workDir, "config", "user.name", "Test User")
	runGit(t, workDir, "config", "user.email", "test@example.com")

	for rel, content := range files {
		full := filepath.Join(workDir, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o750))
		mode := os.FileMode(0o600)
		if strings.HasSuffix(rel, ".sh") {
			mode = 0o750
		}
		require.NoError(t, os.WriteFile(full, []byte(content), mode))
	}

	runGit(t, workDir, "add", ".")
	runGit(t, workDir, "commit", "-q", "-m", "Add skills")

	bareDir := filepath.Join(t.TempDir(), "repo.git")
	runGit(t, workDir, "clone", "-q", "--bare", workDir, bareDir)
	return "file://" + bareDir
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	cmd.Env = sanitizedGitEnv(t)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "git %v failed: %s", args, string(out))
	return string(out)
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
