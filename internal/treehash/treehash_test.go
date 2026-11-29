package treehash_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/evne/internal/treehash"
)

func TestHashDirMatchesGitWriteTree(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("# Skill\n"), 0o600))
	// Exercise Git's directory sort rule: "sub-file" sorts before "sub/" because '-' < '/'.
	require.NoError(t, os.WriteFile(filepath.Join(dir, "sub-file"), []byte("sibling\n"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "sub", "nested"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "sub", "nested", "script.sh"), []byte("#!/bin/sh\necho hi\n"), 0o750))
	// Empty directories are ignored by Git.
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "empty-dir"), 0o750))

	got, err := treehash.HashDir(dir)
	require.NoError(t, err)

	// Verify against git write-tree in a sanitized environment (rebase-safe).
	runGit(t, dir, "init", "-q")
	runGit(t, dir, "add", ".")
	want := strings.TrimSpace(runGit(t, dir, "write-tree"))

	assert.Equal(t, want, got)
}

func TestHashDirDetectsContentChanges(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	skillPath := filepath.Join(dir, "SKILL.md")
	require.NoError(t, os.WriteFile(skillPath, []byte("v1\n"), 0o600))

	h1, err := treehash.HashDir(dir)
	require.NoError(t, err)

	require.NoError(t, os.WriteFile(skillPath, []byte("v2\n"), 0o600))

	h2, err := treehash.HashDir(dir)
	require.NoError(t, err)
	assert.NotEqual(t, h1, h2)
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
