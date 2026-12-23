package skills_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/evne/internal/skills"
)

func TestDiffShowsModifiedAddedAndDeletedFiles(t *testing.T) {
	t.Parallel()

	repoURL := createBareRepo(t, map[string]string{
		"skills/alpha/SKILL.md":  "---\nname: alpha\n---\nline 1\nline 2\nline 3\n",
		"skills/alpha/notes.txt": "keep me\n",
	})

	baseDir := t.TempDir()
	paths := skills.Paths{
		SkillsDir: filepath.Join(baseDir, ".agents", "skills"),
		LockPath:  filepath.Join(baseDir, "state", "skills", ".skill-lock.json"),
	}

	_, err := skills.Add(t.Context(), repoURL, paths, skills.AddOptions{
		AllowNonGitHub:  true,
		AllowExtraFiles: true,
	})
	require.NoError(t, err)

	// Unmodified skill should produce an empty diff.
	cleanDiff, err := skills.Diff(t.Context(), "alpha", paths, skills.DiffOptions{})
	require.NoError(t, err)
	assert.Empty(t, cleanDiff)

	// Modify SKILL.md, delete notes.txt, and add extra.txt.
	alphaDir := filepath.Join(paths.SkillsDir, "alpha")
	require.NoError(t, os.WriteFile(
		filepath.Join(alphaDir, "SKILL.md"),
		[]byte("---\nname: alpha\n---\nline 1\nchanged line\nline 3\n"),
		0o600,
	))
	require.NoError(t, os.Remove(filepath.Join(alphaDir, "notes.txt")))
	require.NoError(t, os.WriteFile(filepath.Join(alphaDir, "extra.txt"), []byte("new file\n"), 0o600))

	got, err := skills.Diff(t.Context(), "alpha", paths, skills.DiffOptions{})
	require.NoError(t, err)

	assert.Contains(t, got, "--- a/SKILL.md\n+++ b/SKILL.md\n")
	assert.Contains(t, got, "-line 2\n+changed line\n")
	assert.Contains(t, got, "--- /dev/null\n+++ b/extra.txt\n")
	assert.Contains(t, got, "+new file\n")
	assert.Contains(t, got, "--- a/notes.txt\n+++ /dev/null\n")
	assert.Contains(t, got, "-keep me\n")
}

func TestDiffWithUpdateComparesAgainstLatestSource(t *testing.T) {
	t.Parallel()

	repo := newUpdatableRepo(t, map[string]string{
		"skills/alpha/SKILL.md": "---\nname: alpha\n---\nline 1\nv1\n",
	})

	baseDir := t.TempDir()
	paths := skills.Paths{
		SkillsDir: filepath.Join(baseDir, ".agents", "skills"),
		LockPath:  filepath.Join(baseDir, "state", "skills", ".skill-lock.json"),
	}

	_, err := skills.Add(t.Context(), repo.url, paths, skills.AddOptions{AllowNonGitHub: true})
	require.NoError(t, err)

	// Push an upstream update while local disk remains at v1.
	repo.commitAndPush(t, "Update alpha to v2", map[string]string{
		"skills/alpha/SKILL.md": "---\nname: alpha\n---\nline 1\nv2\n",
	}, nil)

	// Default diff against locked version is empty.
	lockedDiff, err := skills.Diff(t.Context(), "alpha", paths, skills.DiffOptions{})
	require.NoError(t, err)
	assert.Empty(t, lockedDiff)

	// Diff with WithUpdate compares latest (a/) against local (b/).
	updateDiff, err := skills.Diff(t.Context(), "alpha", paths, skills.DiffOptions{WithUpdate: true})
	require.NoError(t, err)
	assert.Contains(t, updateDiff, "-v2\n+v1\n")
}

func TestDiffUnknownSkillReturnsError(t *testing.T) {
	t.Parallel()

	baseDir := t.TempDir()
	paths := skills.Paths{
		SkillsDir: filepath.Join(baseDir, ".agents", "skills"),
		LockPath:  filepath.Join(baseDir, "state", "skills", ".skill-lock.json"),
	}

	_, err := skills.Diff(t.Context(), "does-not-exist", paths, skills.DiffOptions{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not found")
}
